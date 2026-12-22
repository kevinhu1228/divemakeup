package config

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

var pathLocks sync.Map // clean absolute path -> *sync.Mutex

func lockForPath(path string) *sync.Mutex {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	if existing, ok := pathLocks.Load(abs); ok {
		return existing.(*sync.Mutex)
	}
	mu := &sync.Mutex{}
	actual, _ := pathLocks.LoadOrStore(abs, mu)
	return actual.(*sync.Mutex)
}

const (
	configDirName            = "DiveMakeup"
	configFileName           = "config.json"
	maxConfigBytes           = 256 * 1024 // Reject oversized/corrupted config files fail-closed.
	crossProcessLockTimeout  = 2 * time.Second
	crossProcessLockPoll     = 10 * time.Millisecond
	crossProcessLockStaleAge = 10 * time.Second
)

var errFutureSchemaVersion = fmt.Errorf("%w: unsupported future schema_version", ErrUnsupportedSchemaVersion)

// nonSecuritySubtrees explicitly allowlists Config subtrees where unknown nested keys may be
// stripped with redacted placeholders ("<section>.<unknown>") for forward compatibility.
// Top-level keys and ALL other subtrees (including execution, privacy, share, budget, fallback,
// grounding, speech) remain strictly fail-closed.
var nonSecuritySubtrees = map[string]struct{}{
	"ui":        {},
	"provider":  {},
	"audio":     {},
	"local_llm": {},
	"planner":   {},
	"decision":  {},
}

// LoadResult captures both the effective validated Config and whether corruption recovery occurred,
// along with the exact on-disk file stamp observed when the bytes were read.
type LoadResult struct {
	Config               Config
	Path                 string
	CreatedDefault       bool
	RecoveredFromCorrupt bool
	CorruptBackupPath    string
	RecoveryReason       string
	IgnoredUnknownFields []string
	FileExisted          bool
	FileSize             int64
	FileModTime          time.Time
	FileSHA256           string
	ReadError            bool
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func setLoadResultStamp(res *LoadResult, info os.FileInfo, raw []byte) {
	if info == nil {
		return
	}
	res.FileExisted = true
	res.FileSize = info.Size()
	res.FileModTime = info.ModTime()
	if raw != nil {
		res.FileSHA256 = sha256Hex(raw)
	}
}

// Store provides atomic file persistence and fail-closed corruption recovery for Config.
type Store struct {
	path  string
	nowFn func() time.Time
}

// DefaultConfigPath resolves the OS-standard per-user config location (<UserConfigDir>/DiveMakeup/config.json).
func DefaultConfigPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(base) == "" {
		return "", fmt.Errorf("config: resolve user config dir: %w", err)
	}
	return filepath.Join(base, configDirName, configFileName), nil
}

// NewStore creates a Store targeting path (when empty, uses DefaultConfigPath).
func NewStore(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		var err error
		path, err = DefaultConfigPath()
		if err != nil {
			return nil, err
		}
	}
	return &Store{
		path:  filepath.Clean(path),
		nowFn: time.Now,
	}, nil
}

// Path returns the resolved config.json path.
func (s *Store) Path() string { return s.path }

// Load reads and validates config.json using ParseStoreJSON:
//   - If missing, returns DefaultConfig() with CreatedDefault=true without writing yet.
//   - If schema_version > CurrentSchemaVersion, fails closed in memory to readonly/standard
//     without overwriting or quarantining the user's future config.json on disk.
//   - If non-security sections contain unknown keys, strips and records their redacted dotted paths
//     in IgnoredUnknownFields while preserving the user's safety mode and settings.
//   - If unreadable due to corruption, duplicate JSON keys, inline secrets, unknown keys in
//     security sections, or schema violation, backs up the bad file first and atomically replaces
//     config.json via os.Rename (zero ENOENT gap) with a read-only/standard replacement.
//   - Whenever a file exists but its content cannot be trusted, including every error return,
//     Config is read-only with the standard approval tier, so damage can never loosen safety.
func (s *Store) Load() (LoadResult, error) {
	mu := lockForPath(s.path)
	mu.Lock()
	defer mu.Unlock()

	res := LoadResult{
		Config: DefaultConfig(),
		Path:   s.path,
	}

	raw, origInfo, err := readBoundedFileWithInfo(s.path, maxConfigBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			res.CreatedDefault = true
			return res, nil
		}
		if errors.Is(err, errConfigTooLarge) {
			return s.recoverCorruptLocked(res, origInfo, nil, "config file exceeded size limit")
		}
		res.Config = failClosedConfig()
		res.ReadError = true
		res.FileExisted = origInfo != nil
		return res, fmt.Errorf("config: read file: %w", err)
	}

	cfg, ignored, parseErr := ParseStoreJSON(raw)
	if parseErr != nil {
		if errors.Is(parseErr, errFutureSchemaVersion) {
			res.Config = failClosedConfig()
			res.RecoveredFromCorrupt = true
			res.RecoveryReason = "unsupported future schema_version"
			setLoadResultStamp(&res, origInfo, raw)
			return res, nil
		}
		return s.recoverCorruptLocked(res, origInfo, raw, sanitizeRecoveryReason(parseErr))
	}
	res.Config = cfg
	res.IgnoredUnknownFields = ignored
	setLoadResultStamp(&res, origInfo, raw)
	return res, nil
}

// acquireCrossProcessLock acquires an advisory pure-Go lockfile at s.path+".lock" using
// O_CREATE|O_EXCL with bounded retries (up to 2s at 10ms) and stale-lock breaking (>10s old).
func (s *Store) acquireCrossProcessLock() (func(), error) {
	lockPath := s.path + ".lock"
	deadline := time.Now().Add(crossProcessLockTimeout)
	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			info, statErr := f.Stat()
			_ = f.Close()
			return func() {
				if statErr == nil && info != nil {
					if cur, lErr := os.Lstat(lockPath); lErr == nil && !os.SameFile(info, cur) {
						return
					}
				}
				_ = os.Remove(lockPath)
			}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("config: create lockfile: %w", err)
		}
		if info, lErr := os.Lstat(lockPath); lErr == nil {
			if time.Since(info.ModTime()) > crossProcessLockStaleAge {
				_ = os.Remove(lockPath)
				continue
			}
		} else if errors.Is(lErr, os.ErrNotExist) {
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("config: timed out waiting for lockfile")
		}
		time.Sleep(crossProcessLockPoll)
	}
}

// failClosedConfig returns the defaults with execution locked to read-only guidance and the standard
// approval tier. It replaces DefaultConfig() wherever the user's real choice could not be read.
func failClosedConfig() Config {
	cfg := DefaultConfig()
	cfg.Execution.StartupMode = ExecutionModeReadOnly
	cfg.Execution.ApprovalTier = ApprovalPolicyStandard
	return cfg
}

// Save validates cfg, verifies serialized size fits within maxConfigBytes, and writes it
// atomically via sibling temp file (0600) + fsync + rename + best-effort directory fsync.
func (s *Store) Save(cfg Config) error {
	data, err := marshalConfigFile(cfg)
	if err != nil {
		return err
	}

	mu := lockForPath(s.path)
	mu.Lock()
	defer mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("config: create dir: %w", err)
	}
	unlock, err := s.acquireCrossProcessLock()
	if err != nil {
		return err
	}
	defer unlock()

	if err := rejectExistingSymlink(s.path); err != nil {
		return err
	}
	tmpPath, err := s.writeTempLocked(data)
	if err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("config: atomic rename: %w", err)
	}
	syncParentDir(filepath.Dir(s.path))
	return nil
}

func marshalConfigFile(cfg Config) ([]byte, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("config: marshal: %w", err)
	}
	data = append(data, '\n')
	if len(data) > maxConfigBytes {
		return nil, fmt.Errorf("%w: serialized config (%d bytes) exceeds %d byte limit", ErrInvalidConfig, len(data), maxConfigBytes)
	}
	return data, nil
}

// writeTempLocked writes data to a new fsynced 0600 sibling of the config file and returns its path.
// The caller must move or remove the returned file.
func (s *Store) writeTempLocked(data []byte) (string, error) {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("config: create dir: %w", err)
	}

	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", fmt.Errorf("config: entropy for temp file: %w", err)
	}
	tmpPath := filepath.Join(dir, fmt.Sprintf(".%s.tmp.%s", filepath.Base(s.path), hex.EncodeToString(rnd[:])))

	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("config: open temp file: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("config: write temp file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("config: sync temp file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("config: close temp file: %w", err)
	}
	return tmpPath, nil
}

// ParseStrictJSON parses config JSON fail-closed:
//   - Scans the raw token stream to reject duplicate case-folded object keys and inline secret keys
//     (e.g. api_key/token/secret) in EVERY occurrence with ErrInlineSecretForbidden / ErrInvalidConfig;
//   - Preserves fail-safe defaults (such as ProtectTerminals=true) if optional boolean fields are omitted,
//     while still requiring explicit schema_version == CurrentSchemaVersion;
//   - Rejects unknown fields (DisallowUnknownFields) so hidden test bypass flags cannot be injected;
//   - Rejects trailing garbage after the root JSON object;
//   - Runs full Config.Validate().
func ParseStrictJSON(raw []byte) (Config, error) {
	// Tolerate optional UTF-8 BOM (e.g., Windows PowerShell 5.1 Out-File/Set-Content UTF8).
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(raw)) == 0 {
		return Config{}, fmt.Errorf("%w: empty config json", ErrInvalidConfig)
	}

	if err := scanJSONTokensForSecretsAndDuplicates(raw); err != nil {
		return Config{}, err
	}

	// Start from safe defaults (especially ProtectTerminals=true) so omitting optional booleans
	// never silently weakens privacy, while zeroing SchemaVersion so it MUST be explicitly present.
	cfg := DefaultConfig()
	cfg.SchemaVersion = 0
	// Zero Execution.StartupMode so configs saved before explicit startup_mode
	// resolve to ExecutionModeAuto via EffectiveStartupMode().
	cfg.Execution.StartupMode = ""
	// Zero Execution.ApprovalTier so omitted approval_tier with startup_mode:"approval"
	// resolves via EffectiveApprovalTier() to ApprovalPolicyStandard rather than inheriting
	// DefaultConfig()'s ApprovalPolicyRelaxedSafe (v0.7.6).
	cfg.Execution.ApprovalTier = ""
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("%w: schema mismatch or unknown field", ErrInvalidConfig)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return Config{}, fmt.Errorf("%w: trailing json content", ErrInvalidConfig)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	cfg.UI.MouseTakeoverMode = cfg.UI.EffectiveMouseTakeoverMode()
	return cfg.Clone(), nil
}

// ParseStoreJSON parses persisted config.json for Store.Load():
//  1. Trims optional UTF-8 BOM, rejects empty input, and runs the token-level duplicate-key &
//     inline-secret pre-scanner across every occurrence in the stream.
//  2. Checks schema_version first: if schema_version > CurrentSchemaVersion, returns
//     errFutureSchemaVersion so Store.Load() fails closed in memory without touching the file on disk.
//  3. Rejects unknown keys at the top level and inside any non-allowlisted subtree (including
//     execution, privacy, share, budget, fallback, grounding, speech), while stripping unknown
//     keys inside explicitly allowlisted non-security subtrees (ui, provider, audio, local_llm,
//     planner, decision), recording redacted placeholder paths ("<section>.<unknown>") in ignored
//     so raw user-entered key strings never leak into logs.
func ParseStoreJSON(raw []byte) (Config, []string, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(raw)) == 0 {
		return Config{}, nil, fmt.Errorf("%w: empty config json", ErrInvalidConfig)
	}
	if err := scanJSONTokensForSecretsAndDuplicates(raw); err != nil {
		return Config{}, nil, err
	}

	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return Config{}, nil, fmt.Errorf("%w: malformed json syntax", ErrInvalidConfig)
	}
	if root == nil {
		return Config{}, nil, fmt.Errorf("%w: root json must be an object", ErrInvalidConfig)
	}

	if svRaw, ok := lookupCaseInsensitive(root, "schema_version"); ok {
		if num, isNum := svRaw.(json.Number); isNum {
			if ver, err := num.Int64(); err == nil && ver > CurrentSchemaVersion {
				return Config{}, nil, errFutureSchemaVersion
			}
		}
	}

	ignoredSet := make(map[string]struct{})
	if err := pruneUnknownFields(root, configSchemaTree, "", true, ignoredSet); err != nil {
		return Config{}, nil, err
	}
	ignored := make([]string, 0, len(ignoredSet))
	for p := range ignoredSet {
		ignored = append(ignored, p)
	}
	slices.Sort(ignored)

	toParse := raw
	if len(ignored) > 0 {
		reencoded, err := json.Marshal(root)
		if err != nil {
			return Config{}, nil, fmt.Errorf("%w: re-encode pruned config", ErrInvalidConfig)
		}
		toParse = reencoded
	}
	cfg, err := ParseStrictJSON(toParse)
	if err != nil {
		return Config{}, nil, err
	}
	cfg, _ = MigrateDeprecatedModelIDs(cfg)
	return cfg, ignored, nil
}

func lookupCaseInsensitive(m map[string]any, targetLower string) (any, bool) {
	for k, v := range m {
		if strings.ToLower(k) == targetLower {
			return v, true
		}
	}
	return nil, false
}

type schemaNode map[string]*schemaNode

var configSchemaTree = buildSchemaTree(reflect.TypeOf(Config{}))

func buildSchemaTree(t reflect.Type) *schemaNode {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t.PkgPath() == "time" {
		return nil
	}
	node := make(schemaNode)
	addStructFields(t, node)
	return &node
}

func addStructFields(t reflect.Type, node schemaNode) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				addStructFields(ft, node)
				continue
			}
		}
		if name == "" {
			name = f.Name
		}
		node[strings.ToLower(name)] = buildSchemaTree(f.Type)
	}
}

func pruneUnknownFields(obj map[string]any, schema *schemaNode, prefix string, strict bool, ignored map[string]struct{}) error {
	if schema == nil {
		return nil
	}
	for k, val := range obj {
		lower := strings.ToLower(k)
		childSchema, known := (*schema)[lower]
		if !known {
			if strict || prefix == "" {
				if prefix == "" {
					return fmt.Errorf("%w: unknown top-level field", ErrInvalidConfig)
				}
				return fmt.Errorf("%w: unknown field in strict section %s", ErrInvalidConfig, prefix)
			}
			delete(obj, k)
			ignored[prefix+".<unknown>"] = struct{}{}
			continue
		}
		childPrefix := lower
		childStrict := strict
		if prefix == "" {
			_, allowPrune := nonSecuritySubtrees[lower]
			childStrict = !allowPrune
		} else {
			childPrefix = prefix + "." + lower
		}
		if childObj, ok := val.(map[string]any); ok && childSchema != nil {
			if err := pruneUnknownFields(childObj, childSchema, childPrefix, childStrict, ignored); err != nil {
				return err
			}
		}
	}
	return nil
}

// scanJSONTokensForSecretsAndDuplicates walks the JSON token stream so duplicate keys
// (case-folded, matching encoding/json behavior) and forbidden inline secret keys are caught
// even when shadowed by later keys in the same object.
func scanJSONTokensForSecretsAndDuplicates(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w: malformed json syntax", ErrInvalidConfig)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return fmt.Errorf("%w: root json must be an object", ErrInvalidConfig)
	}
	var dupErr error
	if err := scanJSONObject(dec, &dupErr); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("%w: trailing json content", ErrInvalidConfig)
	}
	if dupErr != nil {
		return dupErr
	}
	return nil
}

func scanJSONObject(dec *json.Decoder, dupErr *error) error {
	seen := make(map[string]struct{})
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("%w: malformed json syntax", ErrInvalidConfig)
		}
		key, ok := keyTok.(string)
		if !ok {
			return fmt.Errorf("%w: malformed json syntax", ErrInvalidConfig)
		}
		norm := strings.ToLower(strings.TrimSpace(key))
		if _, bad := forbiddenInlineSecretKeys[norm]; bad {
			return ErrInlineSecretForbidden
		}
		if _, exists := seen[norm]; exists && *dupErr == nil {
			*dupErr = fmt.Errorf("%w: duplicate json key", ErrInvalidConfig)
		}
		seen[norm] = struct{}{}
		if err := scanJSONValue(dec, dupErr); err != nil {
			return err
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w: malformed json syntax", ErrInvalidConfig)
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return fmt.Errorf("%w: malformed json syntax", ErrInvalidConfig)
	}
	return nil
}

func scanJSONValue(dec *json.Decoder, dupErr *error) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w: malformed json syntax", ErrInvalidConfig)
	}
	if delim, ok := tok.(json.Delim); ok {
		switch delim {
		case '{':
			return scanJSONObject(dec, dupErr)
		case '[':
			for dec.More() {
				if err := scanJSONValue(dec, dupErr); err != nil {
					return err
				}
			}
			endTok, err := dec.Token()
			if err != nil {
				return fmt.Errorf("%w: malformed json syntax", ErrInvalidConfig)
			}
			if endDelim, ok := endTok.(json.Delim); !ok || endDelim != ']' {
				return fmt.Errorf("%w: malformed json syntax", ErrInvalidConfig)
			}
			return nil
		default:
			return fmt.Errorf("%w: malformed json syntax", ErrInvalidConfig)
		}
	}
	return nil
}

// sanitizeRecoveryReason returns a redacted structural explanation that NEVER embeds raw user
// strings or enum values from config.json (preventing accidentally pasted secrets from entering logs).
func sanitizeRecoveryReason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrInlineSecretForbidden):
		return "inline secret forbidden in config.json"
	case errors.Is(err, errFutureSchemaVersion):
		return "unsupported future schema_version"
	case errors.Is(err, ErrUnsupportedSchemaVersion):
		return "unsupported schema_version"
	case errors.Is(err, ErrDisallowedEndpoint):
		return "disallowed endpoint configuration"
	case errors.Is(err, ErrInvalidConfig):
		msg := err.Error()
		for _, known := range []string{
			"empty config json",
			"duplicate json key",
			"malformed json syntax",
			"trailing json content",
			"root json must be an object",
			"schema mismatch or unknown field",
			"unknown top-level field",
			"unknown field in strict section execution",
			"unknown field in strict section privacy",
			"unknown field in strict section share",
			"unknown field in strict section budget",
			"unknown field in strict section fallback",
			"unknown field in strict section grounding",
			"unknown field in strict section speech",
		} {
			if strings.Contains(msg, known) {
				return known
			}
		}
		return "invalid config value or constraint violation"
	default:
		return "config validation failed"
	}
}

var forbiddenInlineSecretKeys = map[string]struct{}{
	"api_key":        {},
	"apikey":         {},
	"access_token":   {},
	"refresh_token":  {},
	"bearer_token":   {},
	"token":          {},
	"secret":         {},
	"client_secret":  {},
	"password":       {},
	"private_key":    {},
	"resume_handle":  {},
	"session_secret": {},
	"stt_path_token": {},
	"proxy_secret":   {},
	"secret_path":    {},
	"cli_token":      {},
}

func hasForbiddenSecretKey(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if _, bad := forbiddenInlineSecretKeys[strings.ToLower(strings.TrimSpace(k))]; bad {
				return true
			}
			if hasForbiddenSecretKey(val) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if hasForbiddenSecretKey(item) {
				return true
			}
		}
	}
	return false
}

var errConfigTooLarge = errors.New("config: file exceeds max size")

func readBoundedFileWithInfo(path string, maxBytes int64) ([]byte, os.FileInfo, error) {
	linfo, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return nil, linfo, fmt.Errorf("%w: config path must not be a symlink", ErrInvalidConfig)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !os.SameFile(linfo, info) {
		return nil, info, fmt.Errorf("%w: config path changed during open", ErrInvalidConfig)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, info, err
	}
	if int64(len(data)) > maxBytes {
		return nil, info, errConfigTooLarge
	}
	return data, info, nil
}

func writeBackupCopy(srcPath, backupPath string, damagedRaw []byte) error {
	if err := os.Link(srcPath, backupPath); err == nil {
		return nil
	}
	f, err := os.OpenFile(backupPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if damagedRaw != nil {
		_, wErr := f.Write(damagedRaw)
		return errors.Join(wErr, f.Sync(), f.Close())
	}
	src, err := os.Open(srcPath)
	if err != nil {
		_ = f.Close()
		_ = os.Remove(backupPath)
		return err
	}
	_, copyErr := io.Copy(f, src)
	cErr := src.Close()
	if err := errors.Join(copyErr, cErr, f.Sync(), f.Close()); err != nil {
		_ = os.Remove(backupPath)
		return err
	}
	return nil
}

func (s *Store) recoverCorruptLocked(res LoadResult, origInfo os.FileInfo, damagedRaw []byte, reason string) (LoadResult, error) {
	res.Config = failClosedConfig()
	res.RecoveredFromCorrupt = true
	res.RecoveryReason = reason

	// Acquire cross-process lockfile before verifying file identity, backing up, or replacing
	// config.json so concurrent Save() or recovery across processes never clobber each other.
	unlock, lockErr := s.acquireCrossProcessLock()
	if lockErr != nil {
		res.ReadError = true
		return res, lockErr
	}
	defer unlock()

	// Re-verify file identity under the cross-process lock: if another process concurrently
	// replaced config.json (different inode), never quarantine or overwrite it — re-read and
	// parse the replacement instead (falling back to failClosedConfig() in memory if unreadable).
	if origInfo != nil {
		curInfo, statErr := os.Lstat(s.path)
		if statErr != nil {
			res.ReadError = true
			if errors.Is(statErr, os.ErrNotExist) {
				return res, nil
			}
			return res, fmt.Errorf("config: stat before quarantine: %w", statErr)
		}
		if curInfo.Mode()&os.ModeSymlink != 0 {
			res.ReadError = true
			return res, fmt.Errorf("%w: config path must not be a symlink", ErrInvalidConfig)
		}
		if !os.SameFile(origInfo, curInfo) {
			newRaw, newInfo, readErr := readBoundedFileWithInfo(s.path, maxConfigBytes)
			if readErr != nil {
				res.ReadError = true
				res.FileExisted = newInfo != nil
				return res, nil
			}
			newCfg, newIgnored, parseErr := ParseStoreJSON(newRaw)
			if parseErr != nil {
				if errors.Is(parseErr, errFutureSchemaVersion) {
					res.Config = failClosedConfig()
					res.RecoveredFromCorrupt = true
					res.RecoveryReason = "unsupported future schema_version"
					setLoadResultStamp(&res, newInfo, newRaw)
					return res, nil
				}
				res.Config = failClosedConfig()
				res.RecoveredFromCorrupt = true
				res.RecoveryReason = sanitizeRecoveryReason(parseErr)
				res.ReadError = true
				setLoadResultStamp(&res, newInfo, newRaw)
				return res, nil
			}
			res.Config = newCfg
			res.IgnoredUnknownFields = newIgnored
			res.RecoveredFromCorrupt = false
			res.RecoveryReason = ""
			res.ReadError = false
			setLoadResultStamp(&res, newInfo, newRaw)
			return res, nil
		}
	}

	// Prepare the replacement first: if it cannot be written, the damaged file stays in place and
	// the next load fails closed again instead of finding no file and using the first-run defaults.
	data, err := marshalConfigFile(res.Config)
	if err != nil {
		res.ReadError = true
		return res, err
	}
	tmpPath, err := s.writeTempLocked(data)
	if err != nil {
		res.ReadError = true
		return res, err
	}
	defer func() { _ = os.Remove(tmpPath) }()

	// Write/hardlink the quarantine backup BEFORE replacing s.path, then atomically os.Rename
	// tmpPath onto s.path so config.json NEVER disappears for even 1ns (zero ENOENT gap).
	backup := fmt.Sprintf("%s.corrupt.%d", s.path, s.nowFn().UTC().UnixNano())
	if err := writeBackupCopy(s.path, backup, damagedRaw); err != nil {
		res.ReadError = true
		return res, fmt.Errorf("config: backup corrupt file: %w", err)
	}
	if origInfo != nil {
		curInfo, statErr := os.Lstat(s.path)
		if statErr != nil || curInfo.Mode()&os.ModeSymlink != 0 || !os.SameFile(origInfo, curInfo) {
			_ = os.Remove(backup)
			res.ReadError = true
			return res, nil
		}
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		res.ReadError = true
		return res, fmt.Errorf("config: atomic replace corrupt file: %w", err)
	}
	res.CorruptBackupPath = backup
	syncParentDir(filepath.Dir(s.path))
	if postInfo, stErr := os.Lstat(s.path); stErr == nil {
		setLoadResultStamp(&res, postInfo, data)
	} else {
		res.ReadError = true
	}
	return res, nil
}

// syncParentDir performs best-effort directory fsync for crash durability on Unix filesystems.
func syncParentDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
