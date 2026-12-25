// Command dive-eval is the standalone, Zero-MyGo evaluation CLI for
// Skydive-Arena. It lives under tools/ rather than cmd/ so the 7-binary
// release contract (Gate 4 EXPECTED_CMDS) stays untouched.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/web-casa/divemakeup/internal/eval/arena"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "capabilities":
		return runCapabilities(args[1:], stdout, stderr)
	case "serve":
		return runServe(args[1:], stdout, stderr)
	case "aggregate":
		return runAggregate(args[1:], stdout, stderr)
	case "compare":
		return runCompare(args[1:], stdout, stderr)
	case "run-task":
		return runTaskSubcommand(args[1:], stdout, stderr)
	case "self-check":
		return runSelfCheck(stdout, stderr)
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "dive-eval: unknown subcommand %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: dive-eval <subcommand> [flags]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Subcommands:")
	fmt.Fprintln(w, "  capabilities [--json]                         Print 13-task Skydive-Arena support matrix")
	fmt.Fprintln(w, "  serve --arena-dir <path> [--coop-coep]        Start read-only 127.0.0.1 sandbox HTTP server")
	fmt.Fprintln(w, "  aggregate --results-dir <dir> [--telemetry-dir <dir>] --out-json <path> [--out-md <path>]")
	fmt.Fprintln(w, "            [--git-sha <sha>] [--conversation-mode <m>] [--reflect-mode <r>] [--model <m>]")
	fmt.Fprintln(w, "  compare --base <base.json> --cand <cand.json> [--out-md <path>] [--out-json <path>]")
	fmt.Fprintln(w, "  run-task --task-id <slug> --prompt-file <path> [--runtime-bin <path>] [--config <path>]")
	fmt.Fprintln(w, "           [--telemetry-out <path>] [--raw-result-out <path>]")
	fmt.Fprintln(w, "  self-check                                    Run built-in parse/redaction/compare self-checks")
}

func runCapabilities(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("capabilities", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "Output JSON format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	tasks := arena.AllTasks()
	if *asJSON {
		payload := struct {
			UpstreamRepo            string                   `json:"upstream_repo"`
			UpstreamCommit          string                   `json:"upstream_commit"`
			SupportedExportVersions []string                 `json:"supported_export_versions"`
			CoreSubsetIDs           []string                 `json:"core_subset_ids"`
			ThirdPartyNotices       []arena.ThirdPartyNotice `json:"third_party_notices"`
			Tasks                   []arena.TaskSpec         `json:"tasks"`
		}{
			UpstreamRepo:            arena.UpstreamRepo,
			UpstreamCommit:          arena.UpstreamCommit,
			SupportedExportVersions: arena.SupportedExportVersions,
			CoreSubsetIDs:           arena.SupportedCoreTaskIDs(),
			ThirdPartyNotices:       arena.ThirdPartyNotices(),
			Tasks:                   tasks,
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(payload); err != nil {
			fmt.Fprintf(stderr, "dive-eval capabilities: %v\n", err)
			return 1
		}
		return 0
	}

	fmt.Fprintf(stdout, "Skydive-Arena Capability Matrix (Upstream: %s @ %s)\n", arena.UpstreamRepo, arena.UpstreamCommit)
	fmt.Fprintf(stdout, "Supported export versions: %s (plus A1-cups v1.1)\n", strings.Join(arena.SupportedExportVersions, ", "))
	fmt.Fprintf(stdout, "Core evaluable subset: %s\n\n", strings.Join(arena.SupportedCoreTaskIDs(), ", "))
	fmt.Fprintf(stdout, "%-4s %-10s %-3s %-12s %-5s %s\n", "Code", "Slug", "Cat", "Status", "Core", "Reason")
	fmt.Fprintf(stdout, "%-4s %-10s %-3s %-12s %-5s %s\n", "----", "----", "---", "------", "----", "------")
	for _, tk := range tasks {
		core := ""
		if tk.CoreSubset {
			core = "yes"
		}
		fmt.Fprintf(stdout, "%-4s %-10s %-3s %-12s %-5s %s\n", tk.Code, tk.ID, tk.Category, tk.Status, core, tk.Reason)
	}
	return 0
}

func runServe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	arenaDir := fs.String("arena-dir", "", "Path to local skydive-arena directory containing index.html")
	coopCOEP := fs.Bool("coop-coep", false, "Enable COOP/COEP headers for WASM/SharedArrayBuffer")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*arenaDir) == "" {
		fmt.Fprintln(stderr, "dive-eval serve: --arena-dir is required")
		return 2
	}

	srv, err := arena.NewArenaServer(*arenaDir, arena.WithCOOPCOEP(*coopCOEP))
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval serve: %v\n", err)
		return 1
	}
	if err := srv.Start(); err != nil {
		_ = srv.Close(context.Background())
		fmt.Fprintf(stderr, "dive-eval serve: start: %v\n", err)
		return 1
	}

	fmt.Fprintf(stdout, "ARENA_URL=%s\n", srv.URL())
	fmt.Fprintf(stdout, "Serving %s read-only at %s (127.0.0.1 only, press Ctrl+C to stop)\n", *arenaDir, srv.URL())

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Close(ctx); err != nil {
		fmt.Fprintf(stderr, "dive-eval serve: shutdown error: %v\n", err)
		return 1
	}
	return 0
}

func runAggregate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("aggregate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	resultsDir := fs.String("results-dir", "", "Directory containing exported Arena JSON files")
	telemetryDir := fs.String("telemetry-dir", "", "Optional directory containing per-task telemetry JSON files")
	outJSON := fs.String("out-json", "", "Output path for aggregated JSON report")
	outMD := fs.String("out-md", "", "Optional output path for Markdown report")
	gitSHA := fs.String("git-sha", "", "Exact Dive Makeup git commit SHA")
	convMode := fs.String("conversation-mode", "", "Conversation mode (e.g. prefix_cache | single_turn)")
	reflectMode := fs.String("reflect-mode", "", "Reflector mode (smart | always | off)")
	model := fs.String("model", "", "Planner model identifier")
	lang := fs.String("lang", "", "Arena language track (en | zh)")
	edition := fs.String("edition", "", "Arena edition (classic | advanced)")
	seed := fs.String("seed", "", "Arena task seed")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*resultsDir) == "" || strings.TrimSpace(*outJSON) == "" {
		fmt.Fprintln(stderr, "dive-eval aggregate: --results-dir and --out-json are required")
		return 2
	}

	meta := arena.RunMetadata{
		GitSHA:           *gitSHA,
		ConversationMode: *convMode,
		ReflectMode:      *reflectMode,
		Model:            *model,
		Lang:             *lang,
		Edition:          *edition,
		Seed:             *seed,
	}
	rep, err := arena.AggregateDir(*resultsDir, *telemetryDir, meta)
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval aggregate: %v\n", err)
		return 1
	}

	if err := writeJSONFile(*outJSON, rep); err != nil {
		fmt.Fprintf(stderr, "dive-eval aggregate: %v\n", err)
		return 1
	}
	if strings.TrimSpace(*outMD) != "" {
		md := arena.RenderReportMarkdown(rep)
		if err := writeTextFile(*outMD, md); err != nil {
			fmt.Fprintf(stderr, "dive-eval aggregate: %v\n", err)
			return 1
		}
	}
	fmt.Fprintf(stdout, "Wrote aggregated report to %s (valid supported/partial=%d, core=%d)\n",
		*outJSON, rep.OverallSupportedValidCount, rep.CoreSubsetValidCount)
	return 0
}

func runCompare(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	basePath := fs.String("base", "", "Baseline aggregated report JSON path")
	candPath := fs.String("cand", "", "Candidate aggregated report JSON path")
	outJSON := fs.String("out-json", "", "Optional output path for comparison JSON")
	outMD := fs.String("out-md", "", "Optional output path for comparison Markdown")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*basePath) == "" || strings.TrimSpace(*candPath) == "" {
		fmt.Fprintln(stderr, "dive-eval compare: --base and --cand are required")
		return 2
	}

	base, err := arena.LoadReportFile(*basePath)
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval compare: %v\n", err)
		return 1
	}
	cand, err := arena.LoadReportFile(*candPath)
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval compare: %v\n", err)
		return 1
	}
	cmp, err := arena.CompareReports(base, cand)
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval compare: %v\n", err)
		return 1
	}

	if strings.TrimSpace(*outJSON) != "" {
		if err := writeJSONFile(*outJSON, cmp); err != nil {
			fmt.Fprintf(stderr, "dive-eval compare: %v\n", err)
			return 1
		}
	}
	md := arena.RenderComparisonMarkdown(cmp)
	if strings.TrimSpace(*outMD) != "" {
		if err := writeTextFile(*outMD, md); err != nil {
			fmt.Fprintf(stderr, "dive-eval compare: %v\n", err)
			return 1
		}
	}
	if strings.TrimSpace(*outJSON) == "" && strings.TrimSpace(*outMD) == "" {
		fmt.Fprint(stdout, md)
	} else {
		fmt.Fprintf(stdout, "Comparison complete.\n")
	}
	return 0
}

func runSelfCheck(stdout, stderr io.Writer) int {
	if err := performSelfCheck(); err != nil {
		fmt.Fprintf(stderr, "dive-eval self-check FAIL: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "dive-eval self-check PASS (tasks=%d, core=%d, commit=%s)\n",
		len(arena.AllTasks()), len(arena.SupportedCoreTaskIDs()), arena.UpstreamCommit)
	return 0
}

func performSelfCheck() error {
	if len(arena.AllTasks()) != 13 {
		return errors.New("expected 13 Arena tasks")
	}
	sampleSeries := []byte(`{
		"version": "0.5",
		"edition": "classic",
		"id": "courier",
		"lang": "en",
		"role": "agent",
		"nickname": "Bearer sk-selftest-1234567890",
		"mode": "ladder",
		"seed": "live-01",
		"initialLevel": 1,
		"complete": true,
		"passed": 1,
		"valid": 1,
		"average": 800,
		"rounds": [{"version": "0.5", "id": "courier", "level": 1, "score": 800, "pass": true, "voided": false}]
	}`)
	exp, err := arena.ParseExportJSON(sampleSeries, "self-check-series.json")
	if err != nil {
		return fmt.Errorf("parse sample series: %w", err)
	}
	if strings.Contains(exp.Nickname, "sk-selftest") {
		return errors.New("secret redaction failed on nickname")
	}
	if _, err := arena.ParseExportJSON([]byte(`{"version":"0.5","id":"bad_id","score":100}`), "bad.json"); err == nil {
		return errors.New("expected invalid task id to fail")
	}
	base, err := arena.Aggregate([]*arena.ParsedExport{
		{ID: "courier", HasScore: true, Score: 600, Pass: false},
	}, map[string]*arena.TaskTelemetry{
		"courier": {TaskID: "courier", CacheUsageKnown: true, CacheReadInputTokens: 100, UncachedInputTokens: 900, StepsRun: 5, StepLatencyP50MS: 1000, StepLatencyP95MS: 2000},
	}, arena.RunMetadata{GitSHA: "base", ConversationMode: "single_turn", ReflectMode: "off"})
	if err != nil {
		return err
	}
	cand, err := arena.Aggregate([]*arena.ParsedExport{exp}, map[string]*arena.TaskTelemetry{
		"courier": {TaskID: "courier", CacheUsageKnown: true, CacheReadInputTokens: 700, UncachedInputTokens: 300, StepsRun: 5, StepLatencyP50MS: 800, StepLatencyP95MS: 1500},
	}, arena.RunMetadata{GitSHA: "cand", ConversationMode: "prefix_cache", ReflectMode: "smart"})
	if err != nil {
		return err
	}
	cmp, err := arena.CompareReports(base, cand)
	if err != nil {
		return err
	}
	if cmp.OverallMeanDelta == nil || *cmp.OverallMeanDelta != 200 {
		return fmt.Errorf("unexpected self-check delta: %v", cmp.OverallMeanDelta)
	}
	return nil
}

func writeJSONFile(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal JSON: %w", err)
	}
	raw = append(raw, '\n')
	return writeTextFile(path, string(raw))
}

func writeTextFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
