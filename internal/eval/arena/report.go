package arena

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// RunMetadata records the exact binary/commit and runtime configuration for an
// evaluation run so A/B comparisons never mislabel a baseline.
type RunMetadata struct {
	GitSHA           string `json:"git_sha,omitempty"`
	ConversationMode string `json:"conversation_mode,omitempty"`
	ReflectMode      string `json:"reflect_mode,omitempty"`
	Model            string `json:"model,omitempty"`
	Lang             string `json:"lang,omitempty"`
	Edition          string `json:"edition,omitempty"`
	Seed             string `json:"seed,omitempty"`
}

// TaskTelemetry holds strictly per-task Dive Makeup telemetry (never process-
// cumulative CostTracker counters).
type TaskTelemetry struct {
	TaskID                   string  `json:"task_id"`
	TaskCode                 string  `json:"task_code,omitempty"`
	CacheReadInputTokens     int64   `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64   `json:"cache_creation_input_tokens"`
	UncachedInputTokens      int64   `json:"uncached_input_tokens"`
	CacheUsageKnown          bool    `json:"cache_usage_known"`
	StepLatencyP50MS         float64 `json:"step_latency_p50_ms"`
	StepLatencyP95MS         float64 `json:"step_latency_p95_ms"`
	StepsRun                 int     `json:"steps_run"`
	ReflectorCalls           int     `json:"reflector_calls"`
	ReflectorDoneRejections  int     `json:"reflector_done_rejections"`
	PrefixCompactions        int     `json:"prefix_compactions"`
	Notes                    string  `json:"notes,omitempty"`
}

// TaskResult combines capability metadata, multi-sample aggregated Arena score,
// and optional per-task Dive Makeup telemetry for one of the 13 Arena tasks.
type TaskResult struct {
	ID           string         `json:"id"`
	Code         string         `json:"code"`
	Category     Category       `json:"category"`
	NameEN       string         `json:"name_en"`
	NameZH       string         `json:"name_zh"`
	Status       SupportStatus  `json:"status"`
	CoreSubset   bool           `json:"core_subset"`
	Reason       string         `json:"reason"`
	HasResult    bool           `json:"has_result"`
	Voided       bool           `json:"voided"`
	SampleCount  int            `json:"sample_count"`
	PassedCount  int            `json:"passed_count"`
	Scores       []float64      `json:"scores,omitempty"`
	MinScore     *float64       `json:"min_score,omitempty"`
	MaxScore     *float64       `json:"max_score,omitempty"`
	Score        *float64       `json:"score,omitempty"`
	LatestDate   string         `json:"latest_date,omitempty"`
	Pass         bool           `json:"pass"`
	Mode         string         `json:"mode,omitempty"`
	Version      string         `json:"version,omitempty"`
	Edition      string         `json:"edition,omitempty"`
	Lang         string         `json:"lang,omitempty"`
	ValidRounds  int            `json:"valid_rounds,omitempty"`
	TotalRounds  int            `json:"total_rounds,omitempty"`
	PassedRounds int            `json:"passed_rounds,omitempty"`
	SourceFile   string         `json:"source_file,omitempty"`
	SourceFiles  []string       `json:"source_files,omitempty"`
	Telemetry    *TaskTelemetry `json:"telemetry,omitempty"`
}

// CategorySummary aggregates ONLY supported/partial tasks that completed with
// a valid (non-voided) score. Unsupported and missing tasks are never counted
// as zero.
type CategorySummary struct {
	Category         Category `json:"category"`
	Name             string   `json:"name"`
	TotalTasks       int      `json:"total_tasks"`
	SupportedTasks   int      `json:"supported_tasks"`
	PartialTasks     int      `json:"partial_tasks"`
	UnsupportedTasks int      `json:"unsupported_tasks"`
	ValidRunCount    int      `json:"valid_run_count"`
	VoidedCount      int      `json:"voided_count"`
	MissingCount     int      `json:"missing_count"`
	MeanScore        *float64 `json:"mean_score,omitempty"`
}

// CacheTelemetrySummary aggregates per-task KV-Cache token accounting and
// latency percentiles across tasks with telemetry.
type CacheTelemetrySummary struct {
	KnownTasks                   int      `json:"known_tasks"`
	UnknownTasks                 int      `json:"unknown_tasks"`
	CacheReadInputTokens         int64    `json:"cache_read_input_tokens"`
	CacheCreationInputTokens     int64    `json:"cache_creation_input_tokens"`
	UncachedInputTokens          int64    `json:"uncached_input_tokens"`
	TotalPromptTokens            int64    `json:"total_prompt_tokens"`
	CacheReadHitRate             *float64 `json:"cache_read_hit_rate,omitempty"`
	StepLatencyP50MS             *float64 `json:"step_latency_p50_ms,omitempty"`
	StepLatencyP95MS             *float64 `json:"step_latency_p95_ms,omitempty"`
	TotalStepsRun                int      `json:"total_steps_run"`
	TotalReflectorCalls          int      `json:"total_reflector_calls"`
	TotalReflectorDoneRejections int      `json:"total_reflector_done_rejections"`
	TotalPrefixCompactions       int      `json:"total_prefix_compactions"`
}

// AggregatedReport is the full redacted evaluation artifact produced by
// dive-eval aggregate.
type AggregatedReport struct {
	SchemaVersion              string                `json:"schema_version"`
	GeneratedAt                string                `json:"generated_at"`
	UpstreamRepo               string                `json:"upstream_repo"`
	UpstreamCommit             string                `json:"upstream_commit"`
	Metadata                   RunMetadata           `json:"metadata"`
	Tasks                      []TaskResult          `json:"tasks"`
	Categories                 []CategorySummary     `json:"categories"`
	OverallSupportedValidCount int                   `json:"overall_supported_valid_count"`
	OverallSupportedMean       *float64              `json:"overall_supported_mean,omitempty"`
	CoreSubsetValidCount       int                   `json:"core_subset_valid_count"`
	CoreSubsetMean             *float64              `json:"core_subset_mean,omitempty"`
	CacheSummary               CacheTelemetrySummary `json:"cache_summary"`
}

// TaskDelta captures the A/B score change for a single task when both runs
// contain a valid score for a supported/partial task.
type TaskDelta struct {
	ID              string        `json:"id"`
	Code            string        `json:"code"`
	Category        Category      `json:"category"`
	Status          SupportStatus `json:"status"`
	CoreSubset      bool          `json:"core_subset"`
	BaseSampleCount int           `json:"base_sample_count"`
	CandSampleCount int           `json:"cand_sample_count"`
	BaseScore       *float64      `json:"base_score,omitempty"`
	CandScore       *float64      `json:"cand_score,omitempty"`
	Delta           *float64      `json:"delta,omitempty"`
}

// CategoryDelta captures the A/B mean-score change for a category across
// valid supported/partial runs.
type CategoryDelta struct {
	Category      Category `json:"category"`
	Name          string   `json:"name"`
	BaseValid     int      `json:"base_valid"`
	CandValid     int      `json:"cand_valid"`
	BaseMean      *float64 `json:"base_mean,omitempty"`
	CandMean      *float64 `json:"cand_mean,omitempty"`
	Delta         *float64 `json:"delta,omitempty"`
	UnsupportedCt int      `json:"unsupported_count"`
}

// ComparisonReport compares two AggregatedReport artifacts without ever
// turning missing or unsupported tasks into zero. It records sample counts and
// computes a common-task intersection delta when task sets differ.
type ComparisonReport struct {
	SchemaVersion          string                `json:"schema_version"`
	GeneratedAt            string                `json:"generated_at"`
	BaseMetadata           RunMetadata           `json:"base_metadata"`
	CandMetadata           RunMetadata           `json:"cand_metadata"`
	Tasks                  []TaskDelta           `json:"tasks"`
	Categories             []CategoryDelta       `json:"categories"`
	BaselineOverallN       int                   `json:"baseline_overall_n"`
	CandidateOverallN      int                   `json:"candidate_overall_n"`
	BaselineCoreN          int                   `json:"baseline_core_n"`
	CandidateCoreN         int                   `json:"candidate_core_n"`
	CommonTaskCount        int                   `json:"common_task_count"`
	CommonBaselineAverage  *float64              `json:"common_baseline_average,omitempty"`
	CommonCandidateAverage *float64              `json:"common_candidate_average,omitempty"`
	CommonAverageDelta     *float64              `json:"common_average_delta,omitempty"`
	TaskSetMismatch        bool                  `json:"task_set_mismatch"`
	OverallMeanDelta       *float64              `json:"overall_mean_delta,omitempty"`
	CoreSubsetMeanDelta    *float64              `json:"core_subset_mean_delta,omitempty"`
	CacheHitRateDelta      *float64              `json:"cache_hit_rate_delta,omitempty"`
	LatencyP50DeltaMS      *float64              `json:"latency_p50_delta_ms,omitempty"`
	LatencyP95DeltaMS      *float64              `json:"latency_p95_delta_ms,omitempty"`
	BaseCacheSummary       CacheTelemetrySummary `json:"base_cache_summary"`
	CandCacheSummary       CacheTelemetrySummary `json:"cand_cache_summary"`
}

var redactionPatterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)\b(bearer)\s+[A-Za-z0-9._\-+/=]{8,}`), `${1} [REDACTED]`},
	{regexp.MustCompile(`(?i)\b(authorization\s*:\s*)(?:basic|bearer)\s+[^\s,;]+`), `${1}[REDACTED]`},
	{regexp.MustCompile(`(?i)\b(x-api-key\s*:\s*)[^\s,;]+`), `${1}[REDACTED]`},
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{10,}`), `[REDACTED]`},
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{16,}`), `[REDACTED]`},
	{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{16,}`), `[REDACTED]`},
	{regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|auth[_-]?token|secret|password|passwd|client[_-]?secret)(\s*[:=]\s*["']?)[^\s"',;\}&]{4,}`), `${1}${2}[REDACTED]`},
	{regexp.MustCompile(`(://)[^/\s:@]+:[^/\s@]+@`), `${1}[REDACTED]@`},
}

// RedactSecrets strips common API key, Bearer token, password, and credential
// patterns from text before it is written to any report artifact.
func RedactSecrets(s string) string {
	out := s
	for _, p := range redactionPatterns {
		out = p.re.ReplaceAllString(out, p.repl)
	}
	return out
}

func redactMetadata(m RunMetadata) RunMetadata {
	return RunMetadata{
		GitSHA:           RedactSecrets(strings.TrimSpace(m.GitSHA)),
		ConversationMode: RedactSecrets(strings.TrimSpace(m.ConversationMode)),
		ReflectMode:      RedactSecrets(strings.TrimSpace(m.ReflectMode)),
		Model:            RedactSecrets(strings.TrimSpace(m.Model)),
		Lang:             RedactSecrets(strings.TrimSpace(m.Lang)),
		Edition:          RedactSecrets(strings.TrimSpace(m.Edition)),
		Seed:             RedactSecrets(strings.TrimSpace(m.Seed)),
	}
}

// LoadTelemetryFile reads and validates a single per-task telemetry JSON file.
func LoadTelemetryFile(path string) (*TaskTelemetry, error) {
	data, err := readFileBounded(path, MaxExportFileBytes)
	if err != nil {
		return nil, fmt.Errorf("read telemetry %s: %w", filepath.Base(path), err)
	}
	var t TaskTelemetry
	if err := decodeSingleJSONObject(data, &t); err != nil {
		return nil, fmt.Errorf("parse telemetry %s: %w", filepath.Base(path), err)
	}
	if err := validateTelemetry(&t); err != nil {
		return nil, fmt.Errorf("validate telemetry %s: %w", filepath.Base(path), err)
	}
	return &t, nil
}

func validateTelemetry(t *TaskTelemetry) error {
	if t == nil {
		return errors.New("nil telemetry")
	}
	if !IsValidTaskID(t.TaskID) {
		return fmt.Errorf("unknown task_id %q", t.TaskID)
	}
	if spec, ok := LookupTask(t.TaskID); ok {
		t.TaskCode = spec.Code
	}
	if t.CacheReadInputTokens < 0 || t.CacheCreationInputTokens < 0 || t.UncachedInputTokens < 0 {
		return errors.New("token counts must be non-negative")
	}
	if t.StepsRun < 0 || t.ReflectorCalls < 0 || t.ReflectorDoneRejections < 0 || t.PrefixCompactions < 0 {
		return errors.New("step/reflector/compaction counts must be non-negative")
	}
	if math.IsNaN(t.StepLatencyP50MS) || math.IsInf(t.StepLatencyP50MS, 0) || t.StepLatencyP50MS < 0 {
		return errors.New("step_latency_p50_ms must be finite and non-negative")
	}
	if math.IsNaN(t.StepLatencyP95MS) || math.IsInf(t.StepLatencyP95MS, 0) || t.StepLatencyP95MS < 0 {
		return errors.New("step_latency_p95_ms must be finite and non-negative")
	}
	t.Notes = RedactSecrets(strings.TrimSpace(t.Notes))
	return nil
}

// ValidateReport strictly validates an AggregatedReport schema, task IDs,
// score ranges, sample counts, and telemetry counters.
func ValidateReport(r *AggregatedReport) error {
	if r == nil {
		return errors.New("nil report")
	}
	if r.SchemaVersion == "" {
		return errors.New("missing schema_version")
	}
	if r.SchemaVersion != ReportSchemaVersion {
		return fmt.Errorf("unsupported schema_version %q (supported: %q)", r.SchemaVersion, ReportSchemaVersion)
	}
	if r.OverallSupportedValidCount < 0 || r.CoreSubsetValidCount < 0 {
		return errors.New("overall/core valid counts must be non-negative")
	}
	if r.OverallSupportedMean != nil {
		if err := ValidateScore(*r.OverallSupportedMean, "overall_supported_mean"); err != nil {
			return err
		}
	}
	if r.CoreSubsetMean != nil {
		if err := ValidateScore(*r.CoreSubsetMean, "core_subset_mean"); err != nil {
			return err
		}
	}

	seenTasks := make(map[string]struct{}, len(r.Tasks))
	for i := range r.Tasks {
		t := &r.Tasks[i]
		if !IsValidTaskID(t.ID) {
			return fmt.Errorf("tasks[%d]: unknown task id %q", i, t.ID)
		}
		if _, dup := seenTasks[t.ID]; dup {
			return fmt.Errorf("tasks[%d]: duplicate task id %q", i, t.ID)
		}
		seenTasks[t.ID] = struct{}{}

		if t.SampleCount < 0 {
			return fmt.Errorf("task %s: sample_count must be non-negative", t.ID)
		}
		if t.PassedCount < 0 || t.PassedCount > t.SampleCount {
			return fmt.Errorf("task %s: passed_count (%d) must be in [0, sample_count=%d]", t.ID, t.PassedCount, t.SampleCount)
		}
		if t.Score != nil {
			if err := ValidateScore(*t.Score, t.ID+".score"); err != nil {
				return err
			}
		}
		if t.MinScore != nil {
			if err := ValidateScore(*t.MinScore, t.ID+".min_score"); err != nil {
				return err
			}
		}
		if t.MaxScore != nil {
			if err := ValidateScore(*t.MaxScore, t.ID+".max_score"); err != nil {
				return err
			}
		}
		if t.MinScore != nil && t.MaxScore != nil && *t.MinScore > *t.MaxScore {
			return fmt.Errorf("task %s: min_score (%.2f) exceeds max_score (%.2f)", t.ID, *t.MinScore, *t.MaxScore)
		}
		for j, sc := range t.Scores {
			if err := ValidateScore(sc, fmt.Sprintf("%s.scores[%d]", t.ID, j)); err != nil {
				return err
			}
		}
		if t.Telemetry != nil {
			if err := validateTelemetry(t.Telemetry); err != nil {
				return fmt.Errorf("task %s telemetry: %w", t.ID, err)
			}
			if t.Telemetry.TaskID != t.ID {
				return fmt.Errorf("task %s telemetry task_id mismatch: got %q", t.ID, t.Telemetry.TaskID)
			}
		}
	}

	for i, c := range r.Categories {
		if c.TotalTasks < 0 || c.SupportedTasks < 0 || c.PartialTasks < 0 || c.UnsupportedTasks < 0 ||
			c.ValidRunCount < 0 || c.VoidedCount < 0 || c.MissingCount < 0 {
			return fmt.Errorf("categories[%d]: counts must be non-negative", i)
		}
		if c.MeanScore != nil {
			if err := ValidateScore(*c.MeanScore, fmt.Sprintf("categories[%s].mean_score", c.Category)); err != nil {
				return err
			}
		}
	}

	cs := &r.CacheSummary
	if cs.KnownTasks < 0 || cs.UnknownTasks < 0 {
		return errors.New("cache_summary task counts must be non-negative")
	}
	if cs.CacheReadInputTokens < 0 || cs.CacheCreationInputTokens < 0 || cs.UncachedInputTokens < 0 || cs.TotalPromptTokens < 0 {
		return errors.New("cache_summary token counts must be non-negative")
	}
	if cs.TotalStepsRun < 0 || cs.TotalReflectorCalls < 0 || cs.TotalReflectorDoneRejections < 0 || cs.TotalPrefixCompactions < 0 {
		return errors.New("cache_summary step/reflector/compaction counts must be non-negative")
	}
	if cs.CacheReadHitRate != nil {
		if math.IsNaN(*cs.CacheReadHitRate) || math.IsInf(*cs.CacheReadHitRate, 0) || *cs.CacheReadHitRate < 0 || *cs.CacheReadHitRate > 1 {
			return errors.New("cache_summary.cache_read_hit_rate must be finite and in [0, 1]")
		}
	}
	if cs.StepLatencyP50MS != nil {
		if math.IsNaN(*cs.StepLatencyP50MS) || math.IsInf(*cs.StepLatencyP50MS, 0) || *cs.StepLatencyP50MS < 0 {
			return errors.New("cache_summary.step_latency_p50_ms must be finite and non-negative")
		}
	}
	if cs.StepLatencyP95MS != nil {
		if math.IsNaN(*cs.StepLatencyP95MS) || math.IsInf(*cs.StepLatencyP95MS, 0) || *cs.StepLatencyP95MS < 0 {
			return errors.New("cache_summary.step_latency_p95_ms must be finite and non-negative")
		}
	}
	return nil
}

// LoadReportFile reads and strictly validates a previously exported AggregatedReport JSON.
func LoadReportFile(path string) (*AggregatedReport, error) {
	data, err := readFileBounded(path, MaxExportFileBytes)
	if err != nil {
		return nil, fmt.Errorf("read report %s: %w", filepath.Base(path), err)
	}
	var rep AggregatedReport
	if err := decodeSingleJSONObject(data, &rep); err != nil {
		return nil, fmt.Errorf("parse report %s: %w", filepath.Base(path), err)
	}
	if err := ValidateReport(&rep); err != nil {
		return nil, fmt.Errorf("validate report %s: %w", filepath.Base(path), err)
	}
	return &rep, nil
}

// MergeTaskTelemetry combines one or more validated per-task telemetry records
// for the same task ID by summing counters/tokens and computing step-weighted
// mean latencies.
func MergeTaskTelemetry(records []*TaskTelemetry) (*TaskTelemetry, error) {
	if len(records) == 0 {
		return nil, errors.New("no telemetry records to merge")
	}
	if len(records) == 1 {
		if records[0] == nil {
			return nil, errors.New("nil telemetry")
		}
		cp := *records[0]
		if err := validateTelemetry(&cp); err != nil {
			return nil, err
		}
		return &cp, nil
	}

	var merged TaskTelemetry
	first := true
	allKnown := true
	var p50Weighted, p95Weighted float64
	var latencyWeight int
	var notes []string
	seenNotes := make(map[string]struct{})

	for _, raw := range records {
		if raw == nil {
			continue
		}
		cp := *raw
		if err := validateTelemetry(&cp); err != nil {
			return nil, err
		}
		if first {
			merged.TaskID = cp.TaskID
			merged.TaskCode = cp.TaskCode
			first = false
		} else if cp.TaskID != merged.TaskID {
			return nil, fmt.Errorf("cannot merge telemetry for different tasks: %q vs %q", merged.TaskID, cp.TaskID)
		}
		if cp.CacheUsageKnown {
			merged.CacheReadInputTokens += cp.CacheReadInputTokens
			merged.CacheCreationInputTokens += cp.CacheCreationInputTokens
			merged.UncachedInputTokens += cp.UncachedInputTokens
		} else {
			allKnown = false
		}
		merged.StepsRun += cp.StepsRun
		merged.ReflectorCalls += cp.ReflectorCalls
		merged.ReflectorDoneRejections += cp.ReflectorDoneRejections
		merged.PrefixCompactions += cp.PrefixCompactions
		if cp.StepsRun > 0 {
			p50Weighted += cp.StepLatencyP50MS * float64(cp.StepsRun)
			p95Weighted += cp.StepLatencyP95MS * float64(cp.StepsRun)
			latencyWeight += cp.StepsRun
		}
		if cp.Notes != "" {
			if _, dup := seenNotes[cp.Notes]; !dup {
				seenNotes[cp.Notes] = struct{}{}
				notes = append(notes, cp.Notes)
			}
		}
	}
	if first {
		return nil, errors.New("all telemetry records were nil")
	}
	merged.CacheUsageKnown = allKnown
	if !allKnown {
		merged.CacheReadInputTokens = 0
		merged.CacheCreationInputTokens = 0
		merged.UncachedInputTokens = 0
	}
	if latencyWeight > 0 {
		merged.StepLatencyP50MS = round2(p50Weighted / float64(latencyWeight))
		merged.StepLatencyP95MS = round2(p95Weighted / float64(latencyWeight))
	}
	if len(notes) > 0 {
		merged.Notes = strings.Join(notes, "; ")
	}
	return &merged, nil
}

// AggregateDir loads all *.json Arena exports under resultsDir and optional
// per-task telemetry JSON files under telemetryDir using os.OpenRoot for safe
// directory reads.
func AggregateDir(resultsDir, telemetryDir string, meta RunMetadata) (*AggregatedReport, error) {
	exports, err := loadExportsFromDir(resultsDir)
	if err != nil {
		return nil, err
	}
	telemetry := make(map[string]*TaskTelemetry)
	if strings.TrimSpace(telemetryDir) != "" {
		telemetry, err = loadTelemetryFromDir(telemetryDir)
		if err != nil {
			return nil, err
		}
	}
	return Aggregate(exports, telemetry, meta)
}

func loadExportsFromDir(dir string) ([]*ParsedExport, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve results dir: %w", err)
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, fmt.Errorf("read results dir: %w", err)
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf("open results root: %w", err)
	}
	defer func() { _ = root.Close() }()

	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)

	exports := make([]*ParsedExport, 0, len(names))
	for _, name := range names {
		data, err := readRootFileBounded(root, name, MaxExportFileBytes)
		if err != nil {
			return nil, fmt.Errorf("read export %s: %w", name, err)
		}
		exp, err := ParseExportJSON(data, name)
		if err != nil {
			return nil, err
		}
		exports = append(exports, exp)
	}
	return exports, nil
}

func loadTelemetryFromDir(dir string) (map[string]*TaskTelemetry, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve telemetry dir: %w", err)
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, fmt.Errorf("read telemetry dir: %w", err)
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf("open telemetry root: %w", err)
	}
	defer func() { _ = root.Close() }()

	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)

	grouped := make(map[string][]*TaskTelemetry, len(names))
	for _, name := range names {
		data, err := readRootFileBounded(root, name, MaxExportFileBytes)
		if err != nil {
			return nil, fmt.Errorf("read telemetry %s: %w", name, err)
		}
		var t TaskTelemetry
		if err := decodeSingleJSONObject(data, &t); err != nil {
			return nil, fmt.Errorf("parse telemetry %s: %w", name, err)
		}
		if err := validateTelemetry(&t); err != nil {
			return nil, fmt.Errorf("validate telemetry %s: %w", name, err)
		}
		cp := t
		grouped[cp.TaskID] = append(grouped[cp.TaskID], &cp)
	}
	out := make(map[string]*TaskTelemetry, len(grouped))
	for taskID, recs := range grouped {
		merged, err := MergeTaskTelemetry(recs)
		if err != nil {
			return nil, fmt.Errorf("merge telemetry for %s: %w", taskID, err)
		}
		out[taskID] = merged
	}
	return out, nil
}

// Aggregate combines parsed Arena exports and optional per-task telemetry into
// a single redacted AggregatedReport. Multiple valid (non-voided) exports for
// the same task ID are grouped and averaged (recording SampleCount, PassedCount,
// Scores, MinScore, MaxScore, and LatestDate). Tasks with only voided exports
// have Voided=true, SampleCount=0, and are excluded from category/overall means.
// Unsupported tasks and missing runs are strictly excluded from all denominators.
func Aggregate(exports []*ParsedExport, telemetry map[string]*TaskTelemetry, meta RunMetadata) (*AggregatedReport, error) {
	// Group all exports per task ID instead of dropping duplicates.
	grouped := make(map[string][]*ParsedExport, len(exports))
	for _, exp := range exports {
		if exp == nil {
			continue
		}
		if !IsValidTaskID(exp.ID) {
			return nil, fmt.Errorf("unknown task id %q in export %s", exp.ID, exp.SourceFile)
		}
		if exp.HasScore {
			if err := ValidateScore(exp.Score, exp.ID+".score"); err != nil {
				return nil, err
			}
		}
		grouped[exp.ID] = append(grouped[exp.ID], exp)
	}

	tasks := make([]TaskResult, 0, len(canonicalTasks))
	var overallSum float64
	overallValid := 0
	var coreSum float64
	coreValid := 0

	catBuckets := make(map[Category]*CategorySummary, 5)
	catSums := make(map[Category]float64, 5)
	for _, cat := range AllCategories() {
		catBuckets[cat] = &CategorySummary{
			Category: cat,
			Name:     CategoryName(cat),
		}
	}

	var cacheSum CacheTelemetrySummary
	var p50Sum, p95Sum float64
	latencyCount := 0

	for _, spec := range canonicalTasks {
		cb := catBuckets[spec.Category]
		cb.TotalTasks++
		switch spec.Status {
		case StatusSupported:
			cb.SupportedTasks++
		case StatusPartial:
			cb.PartialTasks++
		case StatusUnsupported:
			cb.UnsupportedTasks++
		}

		tr := TaskResult{
			ID:         spec.ID,
			Code:       spec.Code,
			Category:   spec.Category,
			NameEN:     spec.NameEN,
			NameZH:     spec.NameZH,
			Status:     spec.Status,
			CoreSubset: spec.CoreSubset,
			Reason:     spec.Reason,
		}

		if exps := grouped[spec.ID]; len(exps) > 0 {
			tr.HasResult = true
			var validExps []*ParsedExport
			var rep *ParsedExport
			seenFiles := make(map[string]struct{}, len(exps))
			sourceFiles := make([]string, 0, len(exps))
			for _, exp := range exps {
				if rep == nil || shouldReplaceExport(rep, exp) {
					rep = exp
				}
				tr.TotalRounds += exp.TotalRounds
				if exp.SourceFile != "" {
					redacted := RedactSecrets(exp.SourceFile)
					if _, dup := seenFiles[redacted]; !dup {
						seenFiles[redacted] = struct{}{}
						sourceFiles = append(sourceFiles, redacted)
					}
				}
				if !exp.Voided && exp.HasScore {
					validExps = append(validExps, exp)
				}
			}
			sort.Strings(sourceFiles)
			tr.SourceFiles = sourceFiles
			if rep != nil {
				tr.Mode = rep.Mode
				tr.Version = rep.Version
				tr.Edition = rep.Edition
				tr.Lang = rep.Lang
				tr.SourceFile = RedactSecrets(rep.SourceFile)
			}

			if len(validExps) > 0 {
				sort.SliceStable(validExps, func(i, j int) bool {
					if validExps[i].Date != validExps[j].Date {
						return validExps[i].Date < validExps[j].Date
					}
					if validExps[i].SourceFile != validExps[j].SourceFile {
						return validExps[i].SourceFile < validExps[j].SourceFile
					}
					return validExps[i].Score < validExps[j].Score
				})
				scores := make([]float64, 0, len(validExps))
				var sum float64
				minScore := validExps[0].Score
				maxScore := validExps[0].Score
				passedCount := 0
				latestDate := ""
				for _, exp := range validExps {
					scores = append(scores, exp.Score)
					sum += exp.Score
					if exp.Score < minScore {
						minScore = exp.Score
					}
					if exp.Score > maxScore {
						maxScore = exp.Score
					}
					if exp.Pass {
						passedCount++
					}
					if exp.Date != "" && exp.Date > latestDate {
						latestDate = exp.Date
					}
					tr.ValidRounds += exp.ValidRounds
					tr.PassedRounds += exp.PassedRounds
				}
				mean := round2(sum / float64(len(validExps)))
				tr.Voided = false
				tr.SampleCount = len(validExps)
				tr.PassedCount = passedCount
				tr.Scores = scores
				tr.MinScore = &minScore
				tr.MaxScore = &maxScore
				tr.Score = &mean
				tr.LatestDate = latestDate
				tr.Pass = passedCount == len(validExps)
			} else {
				latestDate := ""
				for _, exp := range exps {
					if exp.Date != "" && exp.Date > latestDate {
						latestDate = exp.Date
					}
				}
				tr.Voided = true
				tr.SampleCount = 0
				tr.PassedCount = 0
				tr.LatestDate = latestDate
				tr.Pass = false
			}
		}

		if spec.Status != StatusUnsupported {
			if !tr.HasResult {
				cb.MissingCount++
			} else if tr.Voided || tr.Score == nil {
				cb.VoidedCount++
			} else {
				cb.ValidRunCount++
				catSums[spec.Category] += *tr.Score
				overallValid++
				overallSum += *tr.Score
				if spec.CoreSubset {
					coreValid++
					coreSum += *tr.Score
				}
			}
		}

		if telemetry != nil {
			if rawTel, ok := telemetry[spec.ID]; ok && rawTel != nil {
				tel := *rawTel
				if err := validateTelemetry(&tel); err != nil {
					return nil, fmt.Errorf("telemetry for %s: %w", spec.ID, err)
				}
				tr.Telemetry = &tel
				if tel.CacheUsageKnown {
					cacheSum.KnownTasks++
					cacheSum.CacheReadInputTokens += tel.CacheReadInputTokens
					cacheSum.CacheCreationInputTokens += tel.CacheCreationInputTokens
					cacheSum.UncachedInputTokens += tel.UncachedInputTokens
				} else {
					cacheSum.UnknownTasks++
				}
				cacheSum.TotalStepsRun += tel.StepsRun
				cacheSum.TotalReflectorCalls += tel.ReflectorCalls
				cacheSum.TotalReflectorDoneRejections += tel.ReflectorDoneRejections
				cacheSum.TotalPrefixCompactions += tel.PrefixCompactions
				if tel.StepsRun > 0 {
					p50Sum += tel.StepLatencyP50MS
					p95Sum += tel.StepLatencyP95MS
					latencyCount++
				}
			}
		}

		tasks = append(tasks, tr)
	}

	categories := make([]CategorySummary, 0, len(AllCategories()))
	for _, cat := range AllCategories() {
		cb := catBuckets[cat]
		if cb.ValidRunCount > 0 {
			m := round2(catSums[cat] / float64(cb.ValidRunCount))
			cb.MeanScore = &m
		}
		categories = append(categories, *cb)
	}

	var overallMean, coreMean *float64
	if overallValid > 0 {
		m := round2(overallSum / float64(overallValid))
		overallMean = &m
	}
	if coreValid > 0 {
		m := round2(coreSum / float64(coreValid))
		coreMean = &m
	}

	cacheSum.TotalPromptTokens = cacheSum.CacheReadInputTokens + cacheSum.CacheCreationInputTokens + cacheSum.UncachedInputTokens
	if cacheSum.KnownTasks > 0 && cacheSum.TotalPromptTokens > 0 {
		hr := round4(float64(cacheSum.CacheReadInputTokens) / float64(cacheSum.TotalPromptTokens))
		cacheSum.CacheReadHitRate = &hr
	}
	if latencyCount > 0 {
		p50 := round2(p50Sum / float64(latencyCount))
		p95 := round2(p95Sum / float64(latencyCount))
		cacheSum.StepLatencyP50MS = &p50
		cacheSum.StepLatencyP95MS = &p95
	}

	return &AggregatedReport{
		SchemaVersion:              ReportSchemaVersion,
		GeneratedAt:                time.Now().UTC().Format(time.RFC3339),
		UpstreamRepo:               UpstreamRepo,
		UpstreamCommit:             UpstreamCommit,
		Metadata:                   redactMetadata(meta),
		Tasks:                      tasks,
		Categories:                 categories,
		OverallSupportedValidCount: overallValid,
		OverallSupportedMean:       overallMean,
		CoreSubsetValidCount:       coreValid,
		CoreSubsetMean:             coreMean,
		CacheSummary:               cacheSum,
	}, nil
}

func shouldReplaceExport(prev, cand *ParsedExport) bool {
	if prev.Voided && !cand.Voided {
		return true
	}
	if !prev.Voided && cand.Voided {
		return false
	}
	if cand.Date != prev.Date {
		return cand.Date > prev.Date
	}
	return cand.SourceFile > prev.SourceFile
}

// CompareReports computes a structured A/B comparison between base and cand.
// Unsupported and missing tasks are never coerced to 0. When baseline and
// candidate evaluate different sets of scored tasks, TaskSetMismatch is set to
// true and common-task intersection metrics provide an apples-to-apples delta.
func CompareReports(base, cand *AggregatedReport) (*ComparisonReport, error) {
	if base == nil || cand == nil {
		return nil, errors.New("both base and candidate reports are required")
	}
	if err := ValidateReport(base); err != nil {
		return nil, fmt.Errorf("invalid base report: %w", err)
	}
	if err := ValidateReport(cand); err != nil {
		return nil, fmt.Errorf("invalid candidate report: %w", err)
	}

	baseTasks := make(map[string]TaskResult, len(base.Tasks))
	for _, t := range base.Tasks {
		baseTasks[t.ID] = t
	}
	candTasks := make(map[string]TaskResult, len(cand.Tasks))
	for _, t := range cand.Tasks {
		candTasks[t.ID] = t
	}

	taskDeltas := make([]TaskDelta, 0, len(canonicalTasks))
	var baseOverallN, candOverallN, baseCoreN, candCoreN int
	var commonCount int
	var commonBaseSum, commonCandSum float64
	taskSetMismatch := false

	for _, spec := range canonicalTasks {
		td := TaskDelta{
			ID:         spec.ID,
			Code:       spec.Code,
			Category:   spec.Category,
			Status:     spec.Status,
			CoreSubset: spec.CoreSubset,
		}
		bt, bOK := baseTasks[spec.ID]
		ct, cOK := candTasks[spec.ID]
		if spec.Status != StatusUnsupported {
			bScored := bOK && bt.HasResult && !bt.Voided && bt.Score != nil
			cScored := cOK && ct.HasResult && !ct.Voided && ct.Score != nil
			if bScored {
				v := *bt.Score
				td.BaseScore = &v
				td.BaseSampleCount = bt.SampleCount
				baseOverallN++
				if spec.CoreSubset {
					baseCoreN++
				}
			}
			if cScored {
				v := *ct.Score
				td.CandScore = &v
				td.CandSampleCount = ct.SampleCount
				candOverallN++
				if spec.CoreSubset {
					candCoreN++
				}
			}
			if bScored != cScored {
				taskSetMismatch = true
			}
			if bScored && cScored {
				d := round2(*td.CandScore - *td.BaseScore)
				td.Delta = &d
				commonCount++
				commonBaseSum += *td.BaseScore
				commonCandSum += *td.CandScore
			}
		}
		taskDeltas = append(taskDeltas, td)
	}

	var commonBaseAvg, commonCandAvg, commonAvgDelta *float64
	if commonCount > 0 {
		bm := round2(commonBaseSum / float64(commonCount))
		cm := round2(commonCandSum / float64(commonCount))
		cd := round2(cm - bm)
		commonBaseAvg = &bm
		commonCandAvg = &cm
		commonAvgDelta = &cd
	}

	baseCats := make(map[Category]CategorySummary, len(base.Categories))
	for _, c := range base.Categories {
		baseCats[c.Category] = c
	}
	candCats := make(map[Category]CategorySummary, len(cand.Categories))
	for _, c := range cand.Categories {
		candCats[c.Category] = c
	}

	catDeltas := make([]CategoryDelta, 0, len(AllCategories()))
	for _, cat := range AllCategories() {
		bc := baseCats[cat]
		cc := candCats[cat]
		cd := CategoryDelta{
			Category:      cat,
			Name:          CategoryName(cat),
			BaseValid:     bc.ValidRunCount,
			CandValid:     cc.ValidRunCount,
			BaseMean:      copyFloatPtr(bc.MeanScore),
			CandMean:      copyFloatPtr(cc.MeanScore),
			Delta:         diffFloatPtr(bc.MeanScore, cc.MeanScore, 2),
			UnsupportedCt: max(bc.UnsupportedTasks, cc.UnsupportedTasks),
		}
		catDeltas = append(catDeltas, cd)
	}

	return &ComparisonReport{
		SchemaVersion:          ReportSchemaVersion,
		GeneratedAt:            time.Now().UTC().Format(time.RFC3339),
		BaseMetadata:           redactMetadata(base.Metadata),
		CandMetadata:           redactMetadata(cand.Metadata),
		Tasks:                  taskDeltas,
		Categories:             catDeltas,
		BaselineOverallN:       baseOverallN,
		CandidateOverallN:      candOverallN,
		BaselineCoreN:          baseCoreN,
		CandidateCoreN:         candCoreN,
		CommonTaskCount:        commonCount,
		CommonBaselineAverage:  commonBaseAvg,
		CommonCandidateAverage: commonCandAvg,
		CommonAverageDelta:     commonAvgDelta,
		TaskSetMismatch:        taskSetMismatch,
		OverallMeanDelta:       diffFloatPtr(base.OverallSupportedMean, cand.OverallSupportedMean, 2),
		CoreSubsetMeanDelta:    diffFloatPtr(base.CoreSubsetMean, cand.CoreSubsetMean, 2),
		CacheHitRateDelta:      diffFloatPtr(base.CacheSummary.CacheReadHitRate, cand.CacheSummary.CacheReadHitRate, 4),
		LatencyP50DeltaMS:      diffFloatPtr(base.CacheSummary.StepLatencyP50MS, cand.CacheSummary.StepLatencyP50MS, 2),
		LatencyP95DeltaMS:      diffFloatPtr(base.CacheSummary.StepLatencyP95MS, cand.CacheSummary.StepLatencyP95MS, 2),
		BaseCacheSummary:       base.CacheSummary,
		CandCacheSummary:       cand.CacheSummary,
	}, nil
}

// RenderReportMarkdown renders a human-readable Markdown summary of an
// AggregatedReport.
func RenderReportMarkdown(r *AggregatedReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Skydive-Arena Evaluation Report\n\n")
	fmt.Fprintf(&b, "- Upstream: `%s` @ `%s`\n", r.UpstreamRepo, r.UpstreamCommit)
	fmt.Fprintf(&b, "- Generated: `%s`\n", r.GeneratedAt)
	fmt.Fprintf(&b, "- Git SHA: `%s` | Conversation: `%s` | Reflect: `%s` | Model: `%s`\n\n",
		nonEmptyOr(r.Metadata.GitSHA, "unspecified"),
		nonEmptyOr(r.Metadata.ConversationMode, "unspecified"),
		nonEmptyOr(r.Metadata.ReflectMode, "unspecified"),
		nonEmptyOr(r.Metadata.Model, "unspecified"))

	fmt.Fprintf(&b, "## Summary (Supported / Partial Valid Runs Only)\n\n")
	fmt.Fprintf(&b, "- Overall supported/partial valid mean: **%s** (n=%d)\n", fmtFloatPtr(r.OverallSupportedMean, "%.2f"), r.OverallSupportedValidCount)
	fmt.Fprintf(&b, "- Core subset (`A1`, `C2`, `D1`, `D2`, `E2`) valid mean: **%s** (n=%d)\n", fmtFloatPtr(r.CoreSubsetMean, "%.2f"), r.CoreSubsetValidCount)
	fmt.Fprintf(&b, "- KV-Cache read hit rate: **%s** (known=%d, unknown=%d, read=%d, create=%d, uncached=%d)\n",
		fmtPercentPtr(r.CacheSummary.CacheReadHitRate),
		r.CacheSummary.KnownTasks,
		r.CacheSummary.UnknownTasks,
		r.CacheSummary.CacheReadInputTokens,
		r.CacheSummary.CacheCreationInputTokens,
		r.CacheSummary.UncachedInputTokens)
	fmt.Fprintf(&b, "- Step latency (task mean): P50=%s ms, P95=%s ms | Steps=%d, ReflectorCalls=%d, DoneRejections=%d, Compactions=%d\n\n",
		fmtFloatPtr(r.CacheSummary.StepLatencyP50MS, "%.2f"),
		fmtFloatPtr(r.CacheSummary.StepLatencyP95MS, "%.2f"),
		r.CacheSummary.TotalStepsRun,
		r.CacheSummary.TotalReflectorCalls,
		r.CacheSummary.TotalReflectorDoneRejections,
		r.CacheSummary.TotalPrefixCompactions)

	fmt.Fprintf(&b, "## Categories\n\n")
	fmt.Fprintf(&b, "| Category | Name | Valid | Voided | Missing | Unsupported | Mean Score |\n")
	fmt.Fprintf(&b, "| :--- | :--- | :---: | :---: | :---: | :---: | :---: |\n")
	for _, c := range r.Categories {
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d | %s |\n",
			c.Category, c.Name, c.ValidRunCount, c.VoidedCount, c.MissingCount, c.UnsupportedTasks, fmtFloatPtr(c.MeanScore, "%.2f"))
	}

	fmt.Fprintf(&b, "\n## Tasks (13)\n\n")
	fmt.Fprintf(&b, "| Code | Slug | Status | Core | Score (n) | Pass | Cache Read / Create / Uncached | Reason |\n")
	fmt.Fprintf(&b, "| :---: | :--- | :---: | :---: | :---: | :---: | :--- | :--- |\n")
	for _, t := range r.Tasks {
		core := ""
		if t.CoreSubset {
			core = "yes"
		}
		scoreStr := "—"
		passStr := "—"
		if t.Status == StatusUnsupported {
			scoreStr = "n/a (unsupported)"
		} else if t.HasResult && t.Voided {
			scoreStr = fmt.Sprintf("voided (n=%d)", t.SampleCount)
		} else if t.Score != nil {
			scoreStr = fmt.Sprintf("%.2f (n=%d)", *t.Score, t.SampleCount)
			if t.Pass {
				passStr = "pass"
			} else {
				passStr = "fail"
			}
		}
		telStr := "—"
		if t.Telemetry != nil {
			if t.Telemetry.CacheUsageKnown {
				telStr = fmt.Sprintf("%d / %d / %d", t.Telemetry.CacheReadInputTokens, t.Telemetry.CacheCreationInputTokens, t.Telemetry.UncachedInputTokens)
			} else {
				telStr = "unknown"
			}
		}
		fmt.Fprintf(&b, "| %s | `%s` | `%s` | %s | %s | %s | %s | %s |\n",
			t.Code, t.ID, t.Status, core, scoreStr, passStr, telStr, RedactSecrets(t.Reason))
	}
	return b.String()
}

// RenderComparisonMarkdown renders a human-readable Markdown A/B comparison.
func RenderComparisonMarkdown(c *ComparisonReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Skydive-Arena A/B Comparison\n\n")
	fmt.Fprintf(&b, "- Base: git=`%s`, conv=`%s`, reflect=`%s`, model=`%s`\n",
		nonEmptyOr(c.BaseMetadata.GitSHA, "unspecified"),
		nonEmptyOr(c.BaseMetadata.ConversationMode, "unspecified"),
		nonEmptyOr(c.BaseMetadata.ReflectMode, "unspecified"),
		nonEmptyOr(c.BaseMetadata.Model, "unspecified"))
	fmt.Fprintf(&b, "- Cand: git=`%s`, conv=`%s`, reflect=`%s`, model=`%s`\n\n",
		nonEmptyOr(c.CandMetadata.GitSHA, "unspecified"),
		nonEmptyOr(c.CandMetadata.ConversationMode, "unspecified"),
		nonEmptyOr(c.CandMetadata.ReflectMode, "unspecified"),
		nonEmptyOr(c.CandMetadata.Model, "unspecified"))

	if c.TaskSetMismatch {
		fmt.Fprintf(&b, "> **WARNING**: Task-set mismatch detected between baseline (base_n=%d) and candidate (cand_n=%d); use the common-task delta (common_n=%d) for apples-to-apples comparison.\n\n",
			c.BaselineOverallN, c.CandidateOverallN, c.CommonTaskCount)
	}

	fmt.Fprintf(&b, "## Overall Deltas\n\n")
	fmt.Fprintf(&b, "- Supported/partial mean delta: **%s** (base_n=%d, cand_n=%d)\n",
		fmtSignedPtr(c.OverallMeanDelta, "%.2f"), c.BaselineOverallN, c.CandidateOverallN)
	fmt.Fprintf(&b, "- Core subset mean delta: **%s** (base_n=%d, cand_n=%d)\n",
		fmtSignedPtr(c.CoreSubsetMeanDelta, "%.2f"), c.BaselineCoreN, c.CandidateCoreN)
	fmt.Fprintf(&b, "- Common scored tasks mean delta: **%s** (common_n=%d, base=%s, cand=%s)\n",
		fmtSignedPtr(c.CommonAverageDelta, "%.2f"), c.CommonTaskCount,
		fmtFloatPtr(c.CommonBaselineAverage, "%.2f"),
		fmtFloatPtr(c.CommonCandidateAverage, "%.2f"))
	fmt.Fprintf(&b, "- KV-Cache read hit rate delta: **%s**\n", fmtSignedPercentPtr(c.CacheHitRateDelta))
	fmt.Fprintf(&b, "- Step latency P50 delta: **%s ms** | P95 delta: **%s ms**\n\n",
		fmtSignedPtr(c.LatencyP50DeltaMS, "%.2f"),
		fmtSignedPtr(c.LatencyP95DeltaMS, "%.2f"))

	fmt.Fprintf(&b, "## Category Deltas\n\n")
	fmt.Fprintf(&b, "| Category | Name | Base (n) | Cand (n) | Delta | Unsupported |\n")
	fmt.Fprintf(&b, "| :--- | :--- | :---: | :---: | :---: | :---: |\n")
	for _, cat := range c.Categories {
		fmt.Fprintf(&b, "| %s | %s | %s (%d) | %s (%d) | %s | %d |\n",
			cat.Category, cat.Name,
			fmtFloatPtr(cat.BaseMean, "%.2f"), cat.BaseValid,
			fmtFloatPtr(cat.CandMean, "%.2f"), cat.CandValid,
			fmtSignedPtr(cat.Delta, "%.2f"), cat.UnsupportedCt)
	}

	fmt.Fprintf(&b, "\n## Per-Task Deltas\n\n")
	fmt.Fprintf(&b, "| Code | Slug | Status | Base (n) | Cand (n) | Delta |\n")
	fmt.Fprintf(&b, "| :---: | :--- | :---: | :---: | :---: | :---: |\n")
	for _, t := range c.Tasks {
		baseStr := "—"
		if t.BaseScore != nil {
			baseStr = fmt.Sprintf("%.2f (n=%d)", *t.BaseScore, t.BaseSampleCount)
		}
		candStr := "—"
		if t.CandScore != nil {
			candStr = fmt.Sprintf("%.2f (n=%d)", *t.CandScore, t.CandSampleCount)
		}
		fmt.Fprintf(&b, "| %s | `%s` | `%s` | %s | %s | %s |\n",
			t.Code, t.ID, t.Status, baseStr, candStr,
			fmtSignedPtr(t.Delta, "%.2f"))
	}
	return b.String()
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func copyFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func diffFloatPtr(base, cand *float64, decimals int) *float64 {
	if base == nil || cand == nil {
		return nil
	}
	d := *cand - *base
	scale := math.Pow10(decimals)
	d = math.Round(d*scale) / scale
	return &d
}

func fmtFloatPtr(p *float64, layout string) string {
	if p == nil {
		return "—"
	}
	return fmt.Sprintf(layout, *p)
}

func fmtSignedPtr(p *float64, layout string) string {
	if p == nil {
		return "—"
	}
	if *p > 0 {
		return "+" + fmt.Sprintf(layout, *p)
	}
	return fmt.Sprintf(layout, *p)
}

func fmtPercentPtr(p *float64) string {
	if p == nil {
		return "—"
	}
	return fmt.Sprintf("%.2f%%", *p*100)
}

func fmtSignedPercentPtr(p *float64) string {
	if p == nil {
		return "—"
	}
	v := *p * 100
	if v > 0 {
		return fmt.Sprintf("+%.2f%%", v)
	}
	return fmt.Sprintf("%.2f%%", v)
}
