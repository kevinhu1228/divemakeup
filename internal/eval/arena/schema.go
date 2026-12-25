package arena

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ExportFormat identifies the upstream Skydive-Arena JSON export structure.
type ExportFormat string

const (
	FormatReport ExportFormat = "report"
	FormatSeries ExportFormat = "series"
	FormatCups   ExportFormat = "cups"
)

// ParsedRound is a normalized per-round summary extracted from an Arena export.
type ParsedRound struct {
	Level   int            `json:"level"`
	Score   float64        `json:"score"`
	Pass    bool           `json:"pass"`
	Voided  bool           `json:"voided"`
	Date    string         `json:"date,omitempty"`
	Metrics map[string]any `json:"metrics,omitempty"`
}

// ParsedExport is the normalized, validated representation of one upstream
// Skydive-Arena JSON export (single-round report, series/ladder, or A1 cups).
type ParsedExport struct {
	SourceFile   string         `json:"source_file,omitempty"`
	Format       ExportFormat   `json:"format"`
	Version      string         `json:"version"`
	Edition      string         `json:"edition,omitempty"`
	ID           string         `json:"id"`
	Code         string         `json:"code"`
	Category     Category       `json:"category"`
	Lang         string         `json:"lang,omitempty"`
	Role         string         `json:"role,omitempty"`
	Nickname     string         `json:"nickname,omitempty"`
	Mode         string         `json:"mode"`
	Seed         string         `json:"seed,omitempty"`
	Level        int            `json:"level,omitempty"`
	InitialLevel int            `json:"initial_level,omitempty"`
	Complete     bool           `json:"complete"`
	Pass         bool           `json:"pass"`
	Voided       bool           `json:"voided"`
	PassedRounds int            `json:"passed_rounds"`
	ValidRounds  int            `json:"valid_rounds"`
	TotalRounds  int            `json:"total_rounds"`
	Score        float64        `json:"score"`
	HasScore     bool           `json:"has_score"`
	Date         string         `json:"date,omitempty"`
	DurationMS   int64          `json:"duration_ms,omitempty"`
	Metrics      map[string]any `json:"metrics,omitempty"`
	Rounds       []ParsedRound  `json:"rounds,omitempty"`
}

// rawArenaEnvelope parses the common fields across arena.js single-round
// reports, arena.js series exports (v0.4/v0.5), and standalone cups.html runs.
type rawArenaEnvelope struct {
	// arena.js common fields
	Version      string          `json:"version"`
	Edition      string          `json:"edition"`
	ID           string          `json:"id"`
	Lang         string          `json:"lang"`
	Role         string          `json:"role"`
	Nickname     string          `json:"nickname"`
	Mode         string          `json:"mode"`
	Seed         string          `json:"seed"`
	Level        *int            `json:"level"`
	InitialLevel *int            `json:"initialLevel"`
	Complete     *bool           `json:"complete"`
	Passed       *int            `json:"passed"`
	Valid        *int            `json:"valid"`
	Average      *float64        `json:"average"`
	Score        *float64        `json:"score"`
	Pass         *bool           `json:"pass"`
	Voided       *bool           `json:"voided"`
	Date         string          `json:"date"`
	MS           *int64          `json:"ms"`
	Metrics      map[string]any  `json:"metrics"`
	Rounds       json.RawMessage `json:"rounds"`

	// cups.html (A1-cups v1.1) fields
	Game      string          `json:"game"`
	SeedBase  string          `json:"seedBase"`
	StartedAt string          `json:"startedAt"`
	Player    *rawCupsPlayer  `json:"player"`
	Runs      json.RawMessage `json:"runs"`
}

type rawCupsPlayer struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type rawArenaRound struct {
	Version string         `json:"version"`
	ID      string         `json:"id"`
	Level   *int           `json:"level"`
	Score   *float64       `json:"score"`
	Pass    *bool          `json:"pass"`
	Voided  *bool          `json:"voided"`
	Date    string         `json:"date"`
	Metrics map[string]any `json:"metrics"`
}

type rawCupsRound struct {
	Level   *int     `json:"level"`
	Correct bool     `json:"correct"`
	Outcome string   `json:"outcome"`
	Points  *float64 `json:"points"`
	Flags   []string `json:"flags"`
}

// ValidateScore checks that v is finite and within Arena's [0, 1000] scale.
func ValidateScore(v float64, label string) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("%s must be a finite number", label)
	}
	if v < 0 || v > 1000 {
		return fmt.Errorf("%s %.4f out of valid range [0, 1000]", label, v)
	}
	return nil
}

// readFileBounded reads a single JSON file safely up to maxBytes, rejecting
// directory traversal tokens in relName when opened via root, symlinks outside
// the base directory, and oversized files.
func readFileBounded(path string, maxBytes int64) ([]byte, error) {
	if strings.ContainsRune(path, 0) {
		return nil, errors.New("path contains NUL byte")
	}
	if err := rejectTraversalSegments(path); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve path: %w", err)
	}
	dir := filepath.Dir(abs)
	base := filepath.Base(abs)
	if base == "." || base == ".." || base == string(filepath.Separator) {
		return nil, fmt.Errorf("invalid file path: %s", base)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open parent directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	return readRootFileBounded(root, base, maxBytes)
}

func readRootFileBounded(root *os.Root, relName string, maxBytes int64) ([]byte, error) {
	if relName == "" || strings.ContainsRune(relName, 0) {
		return nil, errors.New("invalid relative file name")
	}
	if err := rejectTraversalSegments(relName); err != nil {
		return nil, err
	}
	f, err := root.Open(relName)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", relName)
	}
	if fi.Size() > maxBytes {
		return nil, fmt.Errorf("%s exceeds max allowed size %d bytes (got %d)", relName, maxBytes, fi.Size())
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds max allowed size %d bytes", relName, maxBytes)
	}
	return data, nil
}

func rejectTraversalSegments(p string) error {
	// Normalize both slash styles to catch Windows-style traversal too.
	normalized := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return fmt.Errorf("path traversal segment '..' rejected in %q", p)
		}
	}
	return nil
}

func decodeSingleJSONObject(data []byte, dst any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("empty JSON payload")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return errors.New("invalid JSON: unexpected trailing content")
	}
	return nil
}

// ParseExportFile reads and parses a single Skydive-Arena export JSON file,
// enforcing MaxExportFileBytes and rejecting path traversal.
func ParseExportFile(path string) (*ParsedExport, error) {
	data, err := readFileBounded(path, MaxExportFileBytes)
	if err != nil {
		return nil, fmt.Errorf("read arena export %s: %w", filepath.Base(path), err)
	}
	return ParseExportJSON(data, filepath.Base(path))
}

// ParseExportJSON parses raw JSON bytes of a Skydive-Arena export (arena.js
// single-round report, arena.js series v0.4/v0.5, or A1 cups.html v1.1).
func ParseExportJSON(data []byte, source string) (*ParsedExport, error) {
	if int64(len(data)) > MaxExportFileBytes {
		return nil, fmt.Errorf("arena export %s exceeds max allowed size %d bytes", source, MaxExportFileBytes)
	}
	var env rawArenaEnvelope
	if err := decodeSingleJSONObject(data, &env); err != nil {
		return nil, fmt.Errorf("parse arena export %s: %w", source, err)
	}

	if env.Game == "A1-cups" {
		if len(env.Runs) > 0 {
			return nil, fmt.Errorf("parse arena export %s: cups batch export ('runs') is not supported; export individual runs", source)
		}
		return parseCupsExport(&env, source)
	}

	if !slices.Contains(SupportedExportVersions, env.Version) {
		return nil, fmt.Errorf("parse arena export %s: unsupported export version %q (supported: %v)", source, env.Version, SupportedExportVersions)
	}
	spec, ok := LookupTask(env.ID)
	if !ok {
		return nil, fmt.Errorf("parse arena export %s: unknown task id %q", source, env.ID)
	}

	if len(bytes.TrimSpace(env.Rounds)) > 0 && string(bytes.TrimSpace(env.Rounds)) != "null" {
		return parseSeriesExport(&env, spec, source)
	}
	return parseSingleReportExport(&env, spec, source)
}

func parseSingleReportExport(env *rawArenaEnvelope, spec TaskSpec, source string) (*ParsedExport, error) {
	if env.Score == nil {
		return nil, fmt.Errorf("parse arena export %s: single-round report missing numeric 'score'", source)
	}
	if err := ValidateScore(*env.Score, "score"); err != nil {
		return nil, fmt.Errorf("parse arena export %s: %w", source, err)
	}
	voided := env.Voided != nil && *env.Voided
	pass := env.Pass != nil && *env.Pass && !voided
	level := 0
	if env.Level != nil {
		level = *env.Level
	}
	var durMS int64
	if env.MS != nil && *env.MS >= 0 {
		durMS = *env.MS
	}
	validRounds := 1
	passedRounds := 0
	if voided {
		validRounds = 0
	} else if pass {
		passedRounds = 1
	}

	return &ParsedExport{
		SourceFile:   source,
		Format:       FormatReport,
		Version:      env.Version,
		Edition:      strings.TrimSpace(env.Edition),
		ID:           spec.ID,
		Code:         spec.Code,
		Category:     spec.Category,
		Lang:         strings.TrimSpace(env.Lang),
		Role:         strings.TrimSpace(env.Role),
		Nickname:     RedactSecrets(strings.TrimSpace(env.Nickname)),
		Mode:         nonEmptyOr(strings.TrimSpace(env.Mode), "single"),
		Seed:         strings.TrimSpace(env.Seed),
		Level:        level,
		InitialLevel: level,
		Complete:     !voided,
		Pass:         pass,
		Voided:       voided,
		PassedRounds: passedRounds,
		ValidRounds:  validRounds,
		TotalRounds:  1,
		Score:        *env.Score,
		HasScore:     !voided,
		Date:         strings.TrimSpace(env.Date),
		DurationMS:   durMS,
		Metrics:      redactMetricsMap(env.Metrics),
		Rounds: []ParsedRound{
			{
				Level:   level,
				Score:   *env.Score,
				Pass:    pass,
				Voided:  voided,
				Date:    strings.TrimSpace(env.Date),
				Metrics: redactMetricsMap(env.Metrics),
			},
		},
	}, nil
}

func parseSeriesExport(env *rawArenaEnvelope, spec TaskSpec, source string) (*ParsedExport, error) {
	var rawRounds []rawArenaRound
	if err := json.Unmarshal(env.Rounds, &rawRounds); err != nil {
		return nil, fmt.Errorf("parse arena export %s: invalid 'rounds' array: %w", source, err)
	}
	if len(rawRounds) == 0 {
		return nil, fmt.Errorf("parse arena export %s: series export contains empty 'rounds' array", source)
	}

	rounds := make([]ParsedRound, 0, len(rawRounds))
	var validSum float64
	validCount := 0
	passedCount := 0
	latestDate := strings.TrimSpace(env.Date)
	for i, rr := range rawRounds {
		if rr.ID != "" && rr.ID != spec.ID {
			return nil, fmt.Errorf("parse arena export %s: round[%d] id %q does not match series id %q", source, i, rr.ID, spec.ID)
		}
		if rr.Score == nil {
			return nil, fmt.Errorf("parse arena export %s: round[%d] missing numeric 'score'", source, i)
		}
		if err := ValidateScore(*rr.Score, fmt.Sprintf("rounds[%d].score", i)); err != nil {
			return nil, fmt.Errorf("parse arena export %s: %w", source, err)
		}
		lvl := 0
		if rr.Level != nil {
			lvl = *rr.Level
		}
		v := rr.Voided != nil && *rr.Voided
		p := rr.Pass != nil && *rr.Pass && !v
		if !v {
			validCount++
			validSum += *rr.Score
			if p {
				passedCount++
			}
		}
		if d := strings.TrimSpace(rr.Date); d != "" && d > latestDate {
			latestDate = d
		}
		rounds = append(rounds, ParsedRound{
			Level:   lvl,
			Score:   *rr.Score,
			Pass:    p,
			Voided:  v,
			Date:    strings.TrimSpace(rr.Date),
			Metrics: redactMetricsMap(rr.Metrics),
		})
	}

	hasScore := false
	score := 0.0
	if env.Average != nil {
		if err := ValidateScore(*env.Average, "average"); err != nil {
			return nil, fmt.Errorf("parse arena export %s: %w", source, err)
		}
		if validCount > 0 {
			score = *env.Average
			hasScore = true
		}
	} else if validCount > 0 {
		score = math.Round(validSum / float64(validCount))
		hasScore = true
	}

	// Consistency check when upstream declares valid/passed counts.
	if env.Valid != nil && *env.Valid >= 0 && *env.Valid != validCount {
		return nil, fmt.Errorf("parse arena export %s: declared valid=%d does not match counted valid=%d", source, *env.Valid, validCount)
	}
	if env.Passed != nil && *env.Passed >= 0 && *env.Passed != passedCount {
		return nil, fmt.Errorf("parse arena export %s: declared passed=%d does not match counted passed=%d", source, *env.Passed, passedCount)
	}

	initialLevel := 0
	if env.InitialLevel != nil {
		initialLevel = *env.InitialLevel
	} else if len(rounds) > 0 {
		initialLevel = rounds[0].Level
	}
	complete := env.Complete != nil && *env.Complete
	voided := validCount == 0
	pass := !voided && complete && passedCount == validCount

	return &ParsedExport{
		SourceFile:   source,
		Format:       FormatSeries,
		Version:      env.Version,
		Edition:      strings.TrimSpace(env.Edition),
		ID:           spec.ID,
		Code:         spec.Code,
		Category:     spec.Category,
		Lang:         strings.TrimSpace(env.Lang),
		Role:         strings.TrimSpace(env.Role),
		Nickname:     RedactSecrets(strings.TrimSpace(env.Nickname)),
		Mode:         nonEmptyOr(strings.TrimSpace(env.Mode), "ladder"),
		Seed:         strings.TrimSpace(env.Seed),
		InitialLevel: initialLevel,
		Complete:     complete,
		Pass:         pass,
		Voided:       voided,
		PassedRounds: passedCount,
		ValidRounds:  validCount,
		TotalRounds:  len(rounds),
		Score:        score,
		HasScore:     hasScore,
		Date:         latestDate,
		Rounds:       rounds,
	}, nil
}

func parseCupsExport(env *rawArenaEnvelope, source string) (*ParsedExport, error) {
	if !slices.Contains(SupportedCupsVersions, env.Version) {
		return nil, fmt.Errorf("parse arena export %s: unsupported A1-cups version %q (supported: %v)", source, env.Version, SupportedCupsVersions)
	}
	spec, _ := LookupTask("cups")
	if env.Score == nil {
		return nil, fmt.Errorf("parse arena export %s: A1-cups export missing numeric 'score'", source)
	}
	if err := ValidateScore(*env.Score, "score"); err != nil {
		return nil, fmt.Errorf("parse arena export %s: %w", source, err)
	}

	var rawRounds []rawCupsRound
	if len(bytes.TrimSpace(env.Rounds)) > 0 && string(bytes.TrimSpace(env.Rounds)) != "null" {
		if err := json.Unmarshal(env.Rounds, &rawRounds); err != nil {
			return nil, fmt.Errorf("parse arena export %s: invalid A1-cups 'rounds': %w", source, err)
		}
	}

	rounds := make([]ParsedRound, 0, len(rawRounds))
	validCount := 0
	passedCount := 0
	for i, rr := range rawRounds {
		pts := 0.0
		if rr.Points != nil {
			if err := ValidateScore(*rr.Points, fmt.Sprintf("rounds[%d].points", i)); err != nil {
				return nil, fmt.Errorf("parse arena export %s: %w", source, err)
			}
			pts = *rr.Points
		}
		v := rr.Outcome == "void" || slices.Contains(rr.Flags, "tab-hidden") || slices.Contains(rr.Flags, "slot-mismatch")
		p := rr.Correct && !v
		if !v {
			validCount++
			if p {
				passedCount++
			}
		}
		lvl := 0
		if rr.Level != nil {
			lvl = *rr.Level
		}
		rounds = append(rounds, ParsedRound{
			Level:  lvl,
			Score:  pts,
			Pass:   p,
			Voided: v,
		})
	}

	role := ""
	nick := ""
	if env.Player != nil {
		role = strings.TrimSpace(env.Player.Type)
		nick = RedactSecrets(strings.TrimSpace(env.Player.Name))
	}
	voided := len(rounds) > 0 && validCount == 0
	complete := len(rounds) > 0 && !voided
	level := 0
	if env.Level != nil {
		level = *env.Level
	}

	return &ParsedExport{
		SourceFile:   source,
		Format:       FormatCups,
		Version:      env.Version,
		Edition:      "standalone",
		ID:           spec.ID,
		Code:         spec.Code,
		Category:     spec.Category,
		Role:         role,
		Nickname:     nick,
		Mode:         nonEmptyOr(strings.TrimSpace(env.Mode), "ladder"),
		Seed:         strings.TrimSpace(env.SeedBase),
		Level:        level,
		InitialLevel: level,
		Complete:     complete,
		Pass:         !voided && *env.Score >= 700,
		Voided:       voided,
		PassedRounds: passedCount,
		ValidRounds:  validCount,
		TotalRounds:  len(rounds),
		Score:        *env.Score,
		HasScore:     !voided,
		Date:         strings.TrimSpace(env.StartedAt),
		Rounds:       rounds,
	}, nil
}

func nonEmptyOr(val, fallback string) string {
	if val != "" {
		return val
	}
	return fallback
}

func redactMetricsMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[RedactSecrets(k)] = redactAnyValue(v)
	}
	return out
}

func redactAnyValue(v any) any {
	switch tv := v.(type) {
	case string:
		return RedactSecrets(tv)
	case []any:
		res := make([]any, len(tv))
		for i, item := range tv {
			res[i] = redactAnyValue(item)
		}
		return res
	case map[string]any:
		return redactMetricsMap(tv)
	default:
		return v
	}
}
