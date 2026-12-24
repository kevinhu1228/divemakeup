package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// MaxUserInstructionsRunes caps user-level instructions.md content injected into planner prompts.
	MaxUserInstructionsRunes = 2000

	maxUserInstructionsBytes = 32 * 1024
)

var (
	reInstructionsPEMPrivateKey          = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reInstructionsPEMPrivateKeyTruncated = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*`)
	reInstructionsJWT                    = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}(?:\.[A-Za-z0-9_-]{6,})?\b`)
	reInstructionsAuthHeader             = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	reInstructionsKeyPrefix              = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AIza[0-9A-Za-z_-]{20,}|xox[baprs]-[0-9A-Za-z-]{12,}|AKIA[0-9A-Z]{16})\b`)
	reInstructionsKVSecret               = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|client[_-]?secret|private[_-]?key|secret[_-]?key|password|passwd)\b(\s*[:=]\s*)([^\s"',;]{6,})`)
	reUserPreferencesTag                 = regexp.MustCompile(`(?i)</?\s*user_preferences\b[^>]*>`)
)

// redactUserInstructionsSecrets replaces recognized secret patterns in-place without applying
// telemetry's 512-byte event truncation or flattening newlines.
func redactUserInstructionsSecrets(s string) string {
	out := reInstructionsPEMPrivateKey.ReplaceAllString(s, "[REDACTED_PRIVATE_KEY]")
	out = reInstructionsPEMPrivateKeyTruncated.ReplaceAllString(out, "[REDACTED_PRIVATE_KEY]")
	out = reInstructionsJWT.ReplaceAllString(out, "[REDACTED_JWT]")
	out = reInstructionsAuthHeader.ReplaceAllString(out, "$1 [REDACTED]")
	out = reInstructionsKeyPrefix.ReplaceAllString(out, "[REDACTED_KEY]")
	out = reInstructionsKVSecret.ReplaceAllString(out, "$1$2[REDACTED]")
	return out
}

// ErrInvalidInstructionsPath reports an empty, non-regular, oversized, or symlinked instructions.md path.
var ErrInvalidInstructionsPath = errors.New("config: invalid, oversized, or symlinked instructions path")

func cleanInstructionsPath(path string) (cleanPath, dir, base string, err error) {
	raw := strings.TrimSpace(path)
	if raw == "" {
		return "", "", "", ErrInvalidInstructionsPath
	}
	cleanPath = filepath.Clean(raw)
	dir = filepath.Dir(cleanPath)
	base = filepath.Base(cleanPath)
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return "", "", "", ErrInvalidInstructionsPath
	}
	return cleanPath, dir, base, nil
}

func checkInstructionsNoSymlink(path string) error {
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: symlink target rejected", ErrInvalidInstructionsPath)
	}
	dir := filepath.Dir(path)
	if dfi, err := os.Lstat(dir); err == nil && dfi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: symlink parent directory rejected", ErrInvalidInstructionsPath)
	}
	return nil
}

func newTempInstructionsName() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return ".instructions-" + hex.EncodeToString(b[:]) + ".tmp", nil
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var count int
	for idx := range s {
		if count == maxRunes {
			return s[:idx]
		}
		count++
	}
	return s
}

// DefaultInstructionsPath returns <dir>/instructions.md adjacent to configPath, falling back to
// the default config directory when configPath is empty.
func DefaultInstructionsPath(configPath string) string {
	cfgPath := strings.TrimSpace(configPath)
	if cfgPath == "" {
		def, err := DefaultConfigPath()
		if err != nil || strings.TrimSpace(def) == "" {
			return ""
		}
		cfgPath = def
	}
	return filepath.Join(filepath.Dir(cfgPath), "instructions.md")
}

// LoadUserInstructions reads user-level instructions from path, rejecting symlinks on both the
// target file and its parent directory via os.OpenRoot + SameFile verification, and rejecting files
// larger than 32 KiB before reading. Missing files return ("", nil). Raw instruction content is
// never included in returned errors.
func LoadUserInstructions(path string) (string, error) {
	cleanPath, dir, base, err := cleanInstructionsPath(path)
	if err != nil {
		return "", err
	}
	if err := checkInstructionsNoSymlink(cleanPath); err != nil {
		return "", err
	}
	fi, err := os.Lstat(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: symlink target rejected", ErrInvalidInstructionsPath)
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%w: non-regular file rejected", ErrInvalidInstructionsPath)
	}
	if fi.Size() > maxUserInstructionsBytes {
		return "", fmt.Errorf("%w: file exceeds %d bytes", ErrInvalidInstructionsPath, maxUserInstructionsBytes)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer root.Close()
	rfi, err := root.Lstat(base)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	if rfi.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: symlink target rejected", ErrInvalidInstructionsPath)
	}
	if !rfi.Mode().IsRegular() {
		return "", fmt.Errorf("%w: non-regular file rejected", ErrInvalidInstructionsPath)
	}
	if rfi.Size() > maxUserInstructionsBytes {
		return "", fmt.Errorf("%w: file exceeds %d bytes", ErrInvalidInstructionsPath, maxUserInstructionsBytes)
	}
	if !os.SameFile(fi, rfi) {
		return "", fmt.Errorf("%w: file identity changed during open", ErrInvalidInstructionsPath)
	}
	f, err := root.Open(base)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer f.Close()
	openedInfo, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !openedInfo.Mode().IsRegular() {
		return "", fmt.Errorf("%w: non-regular file rejected", ErrInvalidInstructionsPath)
	}
	if openedInfo.Size() > maxUserInstructionsBytes {
		return "", fmt.Errorf("%w: file exceeds %d bytes", ErrInvalidInstructionsPath, maxUserInstructionsBytes)
	}
	if !os.SameFile(fi, openedInfo) {
		return "", fmt.Errorf("%w: file identity changed during open", ErrInvalidInstructionsPath)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxUserInstructionsBytes+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxUserInstructionsBytes {
		return "", fmt.Errorf("%w: file exceeds %d bytes", ErrInvalidInstructionsPath, maxUserInstructionsBytes)
	}
	trimmed := strings.TrimSpace(string(raw))
	// Redact secrets across the full bounded file before capping to MaxUserInstructionsRunes
	// so secrets crossing the 2000-rune boundary cannot leave unredacted fragments.
	redacted := redactUserInstructionsSecrets(trimmed)
	return truncateRunes(strings.TrimSpace(redacted), MaxUserInstructionsRunes), nil
}

// SaveUserInstructions atomically persists trimmed instructions to path (mode 0600, parent dir 0700),
// rejecting symlinks on both the target file and its parent directory via os.OpenRoot. Empty/whitespace
// content removes the file (ignoring os.ErrNotExist).
func SaveUserInstructions(path string, content string) error {
	cleanPath, dir, base, err := cleanInstructionsPath(path)
	if err != nil {
		return err
	}
	if err := checkInstructionsNoSymlink(cleanPath); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		root, err := os.OpenRoot(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		defer root.Close()
		if rfi, err := root.Lstat(base); err == nil {
			if rfi.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: symlink target rejected", ErrInvalidInstructionsPath)
			}
			if !rfi.Mode().IsRegular() {
				return fmt.Errorf("%w: non-regular file rejected", ErrInvalidInstructionsPath)
			}
		} else if os.IsNotExist(err) {
			return nil
		} else {
			return err
		}
		if err := root.Remove(base); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := checkInstructionsNoSymlink(cleanPath); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if rfi, err := root.Lstat(base); err == nil {
		if rfi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink target rejected", ErrInvalidInstructionsPath)
		}
		if !rfi.Mode().IsRegular() {
			return fmt.Errorf("%w: non-regular file rejected", ErrInvalidInstructionsPath)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	capped := truncateRunes(strings.TrimSpace(redactUserInstructionsSecrets(trimmed)), MaxUserInstructionsRunes)
	tmpName, err := newTempInstructionsName()
	if err != nil {
		return err
	}
	tmp, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	cleanup := func() { _ = root.Remove(tmpName) }
	if _, err := tmp.WriteString(capped); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if rfi, err := root.Lstat(base); err == nil {
		if rfi.Mode()&os.ModeSymlink != 0 {
			cleanup()
			return fmt.Errorf("%w: symlink target rejected", ErrInvalidInstructionsPath)
		}
		if !rfi.Mode().IsRegular() {
			cleanup()
			return fmt.Errorf("%w: non-regular file rejected", ErrInvalidInstructionsPath)
		}
	} else if !os.IsNotExist(err) {
		cleanup()
		return err
	}
	if err := root.Rename(tmpName, base); err != nil {
		cleanup()
		return err
	}
	if df, err := root.Open("."); err == nil {
		_ = df.Sync()
		_ = df.Close()
	}
	return nil
}

// FormatUserInstructionsPromptSection redacts potential secrets (full or truncated PEM private
// keys, JWTs, bearer/basic credentials, API key prefixes, and key/token/password assignments)
// without 512-byte log truncation or flattening newlines, applies the MaxUserInstructionsRunes
// ceiling, neutralizes all case/whitespace/attribute variants of user_preferences boundary tags,
// and wraps preferences in a clearly bounded prompt section.
func FormatUserInstructionsPromptSection(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	redacted := redactUserInstructionsSecrets(trimmed)
	capped := truncateRunes(strings.TrimSpace(redacted), MaxUserInstructionsRunes)
	if capped == "" {
		return ""
	}
	capped = reUserPreferencesTag.ReplaceAllStringFunc(capped, func(tag string) string {
		if strings.HasPrefix(tag, "</") {
			return "[/user_preferences]"
		}
		return "[user_preferences]"
	})
	return "\n\n<user_preferences>\n" +
		"The following user-provided preferences apply only when they do not conflict with system safety, read-only boundaries, privacy floors, or approval policies:\n" +
		capped +
		"\n</user_preferences>"
}
