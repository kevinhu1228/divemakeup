package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/classic"
	"github.com/web-casa/divemakeup/internal/skills"
)

func TestV092EmitProgressAllowsVerifyingStage(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	emitProgressLine(&buf, &mu, "verifying", 4, "check screen delta")
	emitProgressLine(&buf, &mu, "unknown_stage", 5, "should be dropped")
	out := buf.String()
	if !strings.HasPrefix(out, progressLinePrefix) {
		t.Fatalf("expected DIVE_PROGRESS prefix, got %q", out)
	}
	if strings.Contains(out, "unknown_stage") {
		t.Fatalf("unknown stage leaked: %q", out)
	}
	var parsed struct {
		Stage  string `json:"stage"`
		Step   int    `json:"step"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(strings.TrimSpace(out), progressLinePrefix)), &parsed); err != nil {
		t.Fatalf("unmarshal verifying progress: %v", err)
	}
	if parsed.Stage != "verifying" || parsed.Step != 4 || parsed.Detail != "check screen delta" {
		t.Fatalf("unexpected parsed progress: %+v", parsed)
	}
}

func TestV092StdinBootstrapFollowupAndFailClosedResume(t *testing.T) {
	boot, err := readStdinBootstrap(strings.NewReader(`{"ticket_path":"/tmp/rt.ticket","prompt":"Open app","followup_prompt":"  click Export instead  "}`))
	if err != nil {
		t.Fatalf("readStdinBootstrap with followup_prompt failed: %v", err)
	}
	if boot.FollowupPrompt != "click Export instead" {
		t.Fatalf("unexpected trimmed followup_prompt: %q", boot.FollowupPrompt)
	}
	if _, err := readStdinBootstrap(strings.NewReader(`{"ticket_path":"/tmp/rt.ticket","prompt":"Open app","unknown":true}`)); err == nil {
		t.Fatal("expected unknown field rejected by DisallowUnknownFields")
	}

	// Valid checkpoint accepts sanitized followup_prompt.
	validCP := classic.CheckpointState{
		TaskID:       "task-1",
		Prompt:       "Export file",
		NextSeq:      2,
		SafeToResume: true,
		Transcript: []classic.StepTranscript{
			{Seq: 1, ActionID: "task-1-s001", ActionKind: "open_app", Summary: "Notes", Outcome: "verified", Verified: true},
		},
	}
	if err := applyResumeFollowupPrompt(&validCP, "use PNG format\nplease"); err != nil {
		t.Fatalf("applyResumeFollowupPrompt valid failed: %v", err)
	}
	if !strings.Contains(validCP.Prompt, "Export file") || !strings.Contains(validCP.Prompt, "[User Follow-up]: use PNG format please") {
		t.Fatalf("unexpected resumed prompt: %q", validCP.Prompt)
	}

	// Ambiguous / unsafe checkpoint MUST fail closed without mutating Prompt.
	unsafeCP := classic.CheckpointState{
		TaskID:              "task-2",
		Prompt:              "Original goal",
		NextSeq:             2,
		HasAmbiguousPending: true,
		SafeToResume:        false,
	}
	if err := applyResumeFollowupPrompt(&unsafeCP, "override"); !errors.Is(err, classic.ErrCheckpointAmbiguousPending) {
		t.Fatalf("expected ErrCheckpointAmbiguousPending, got %v", err)
	}
	if unsafeCP.Prompt != "Original goal" {
		t.Fatalf("unsafe checkpoint prompt must not be mutated, got %q", unsafeCP.Prompt)
	}
}

func TestV092CLIBridgePromptMilestonesAndSkillGuidance(t *testing.T) {
	hist := make([]classic.StepTranscript, 0, 11)
	hist = append(hist, classic.StepTranscript{
		Seq:        1,
		ActionID:   "s1",
		ActionKind: "open_app",
		Outcome:    "verified",
		Verified:   true,
		Summary:    "Safari",
	})
	for i := 2; i <= 11; i++ {
		hist = append(hist, classic.StepTranscript{
			Seq:        i,
			ActionID:   fmt.Sprintf("s%d", i),
			ActionKind: "click",
			Outcome:    "verified",
			Verified:   true,
			Summary:    fmt.Sprintf("step %d", i),
		})
	}
	prompt := buildCLIBridgePlanPrompt(classic.PlanRequest{
		TaskID:        "t-cb",
		Prompt:        "Check page",
		StepSeq:       12,
		History:       hist,
		SkillGuidance: "1. Open settings\n2. Enable option",
	})
	for _, want := range []string{
		"Earlier Milestones (steps 1..3):",
		"Opened apps: Safari",
		"- #4 action=s4",
		"- #11 action=s11",
		"<skill_reference_non_authoritative>",
		"1. Open settings",
		"</skill_reference_non_authoritative>",
		`"wait_ms"`,
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("CLI bridge prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "- #3 action=s3") {
		t.Fatalf("step 3 should be compacted into Earlier Milestones:\n%s", prompt)
	}
}

func TestV092MatchBuiltinSkillGuidance(t *testing.T) {
	docs, err := skills.LoadBuiltinStarterSkills()
	if err != nil {
		t.Fatalf("LoadBuiltinStarterSkills: %v", err)
	}
	if len(docs) == 0 {
		t.Fatal("expected non-empty embedded starter skills")
	}

	// Matching active app (VS Code) + relevant query returns bounded guidance.
	vscodeWin := domain.WindowIdentity{
		WindowID: "vscode-1",
		AppID:    "com.microsoft.VSCode",
		Title:    "main.go - Visual Studio Code",
	}
	guidance := matchBuiltinSkillGuidance(docs, runtime.GOOS, vscodeWin, "debug Go code with Delve breakpoint")
	if !strings.Contains(guidance, "vscode-go-delve-debug") || !strings.Contains(guidance, "Steps:") {
		t.Fatalf("expected vscode-go-delve-debug guidance, got %q", guidance)
	}
	if n := len([]rune(guidance)); n > maxSkillGuidanceRunes {
		t.Fatalf("skill guidance exceeded %d runes: got %d", maxSkillGuidanceRunes, n)
	}

	// Matching app with unrelated query must NOT inject irrelevant Go-Delve steps.
	if unrelated := matchBuiltinSkillGuidance(docs, runtime.GOOS, vscodeWin, "export quarterly invoice spreadsheet"); unrelated != "" {
		t.Fatalf("expected empty guidance for unrelated query, got %q", unrelated)
	}

	// Unmatched app returns empty guidance.
	otherWin := domain.WindowIdentity{WindowID: "calc-1", AppID: "com.apple.calculator", Title: "Calculator"}
	if empty := matchBuiltinSkillGuidance(docs, runtime.GOOS, otherWin, "debug Go code with Delve"); empty != "" {
		t.Fatalf("expected empty guidance for non-matching app, got %q", empty)
	}
}

func TestV092ResumeCheckpointAlignmentAndPromptBounds(t *testing.T) {
	// 1. readStdinBootstrap allows empty prompt when followup_prompt is provided;
	// readStdinBootstrapForMode allows empty prompt in resume mode even without followup_prompt.
	if boot, err := readStdinBootstrap(strings.NewReader(`{"ticket_path":"/tmp/rt.ticket","prompt":"","followup_prompt":"continue"}`)); err != nil || boot.FollowupPrompt != "continue" {
		t.Fatalf("expected empty prompt allowed when followup_prompt is set, got %+v err=%v", boot, err)
	}
	if _, err := readStdinBootstrap(strings.NewReader(`{"ticket_path":"/tmp/rt.ticket","prompt":""}`)); err == nil {
		t.Fatal("expected non-resume empty prompt without followup_prompt rejected")
	}
	if boot, err := readStdinBootstrapForMode(strings.NewReader(`{"ticket_path":"/tmp/rt.ticket","prompt":""}`), true); err != nil || boot.TicketPath != "/tmp/rt.ticket" {
		t.Fatalf("expected empty prompt allowed in resume mode, got %+v err=%v", boot, err)
	}

	// 2. Cumulative follow-up bounding keeps original goal head + latest follow-up tail <= maxFollowupPromptRunes.
	cp := classic.CheckpointState{
		TaskID:       "task-orig",
		Prompt:       "ORIGINAL_GOAL_HEADER " + strings.Repeat("原始目标", 100),
		NextSeq:      2,
		SafeToResume: true,
		Transcript: []classic.StepTranscript{
			{Seq: 1, ActionID: "task-orig-s001", ActionKind: "open_app", Summary: "Notes", Outcome: "verified", Verified: true},
		},
	}
	for i := 1; i <= 12; i++ {
		f := fmt.Sprintf("STEP_%02d_补充%s", i, strings.Repeat("内容", 220))
		if err := applyResumeFollowupPrompt(&cp, f); err != nil {
			t.Fatalf("applyResumeFollowupPrompt #%d failed: %v", i, err)
		}
		if n := len([]rune(cp.Prompt)); n > maxFollowupPromptRunes {
			t.Fatalf("after followup #%d, prompt exceeded %d runes: got %d", i, maxFollowupPromptRunes, n)
		}
	}
	if !strings.HasPrefix(cp.Prompt, "ORIGINAL_GOAL_HEADER") || !strings.Contains(cp.Prompt, "STEP_12_补充") {
		t.Fatalf("bounded prompt lost head goal or latest followup tail: head=%q tail=%q", cp.Prompt[:min(len(cp.Prompt), 40)], cp.Prompt[max(0, len(cp.Prompt)-40):])
	}

	// Single max-length follow-up also retains original goal head + tail of new follow-up.
	cpBig := classic.CheckpointState{
		TaskID:       "task-big",
		Prompt:       "BIG_TASK_START",
		NextSeq:      2,
		SafeToResume: true,
		Transcript: []classic.StepTranscript{
			{Seq: 1, ActionID: "task-big-s001", ActionKind: "open_app", Summary: "Notes", Outcome: "verified", Verified: true},
		},
	}
	huge := strings.Repeat("A", maxFollowupPromptRunes-20) + "_TAIL_MARK"
	if err := applyResumeFollowupPrompt(&cpBig, huge); err != nil {
		t.Fatalf("applyResumeFollowupPrompt huge failed: %v", err)
	}
	if n := len([]rune(cpBig.Prompt)); n > maxFollowupPromptRunes {
		t.Fatalf("huge prompt exceeded %d runes: got %d", maxFollowupPromptRunes, n)
	}
	if !strings.HasPrefix(cpBig.Prompt, "BIG_TASK_START") || !strings.HasSuffix(cpBig.Prompt, "_TAIL_MARK") {
		t.Fatalf("huge prompt lost head or tail: prefix=%q suffix=%q", cpBig.Prompt[:min(len(cpBig.Prompt), 30)], cpBig.Prompt[max(0, len(cpBig.Prompt)-30):])
	}

	// 3. prepareClassicResumeCheckpoint fails loudly on corrupt/ambiguous checkpoints and never swallows errors.
	dir := t.TempDir()
	if _, err := prepareClassicResumeCheckpoint(filepath.Join(dir, "missing.json"), ""); err == nil {
		t.Fatal("expected error for missing checkpoint file")
	}
	badJSON := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(badJSON, []byte("{bad"), 0o600)
	if _, err := prepareClassicResumeCheckpoint(badJSON, "followup"); err == nil {
		t.Fatal("expected error for invalid JSON checkpoint")
	}
	unsafePath := filepath.Join(dir, "unsafe.json")
	unsafeBytes, _ := json.Marshal(classic.CheckpointState{
		TaskID:              "task-unsafe",
		Prompt:              "Orig",
		NextSeq:             2,
		HasAmbiguousPending: true,
		SafeToResume:        false,
	})
	_ = os.WriteFile(unsafePath, unsafeBytes, 0o600)
	if _, err := prepareClassicResumeCheckpoint(unsafePath, "retry"); !errors.Is(err, classic.ErrCheckpointAmbiguousPending) {
		t.Fatalf("expected ErrCheckpointAmbiguousPending, got %v", err)
	}
	validPath := filepath.Join(dir, "valid.json")
	validBytes, _ := json.Marshal(classic.CheckpointState{
		TaskID:       "task-old",
		Prompt:       "Export report",
		NextSeq:      2,
		SafeToResume: true,
		Transcript: []classic.StepTranscript{
			{Seq: 1, ActionID: "task-old-s001", ActionKind: "open_app", Summary: "Pages", Outcome: "verified", Verified: true},
		},
	})
	_ = os.WriteFile(validPath, validBytes, 0o600)
	loaded, err := prepareClassicResumeCheckpoint(validPath, "as PDF")
	if err != nil {
		t.Fatalf("expected valid checkpoint loaded, got %v", err)
	}
	if !strings.Contains(loaded.Prompt, "Export report") || !strings.Contains(loaded.Prompt, "[User Follow-up]: as PDF") {
		t.Fatalf("unexpected prepared resume prompt: %q", loaded.Prompt)
	}
}

func TestV092CLIBridgeOutputLanguageAndNoHanInSystemPrompt(t *testing.T) {
	for _, r := range cliBridgeClassicSystemPrompt {
		if unicode.Is(unicode.Han, r) {
			t.Fatalf("cliBridgeClassicSystemPrompt must not contain Chinese characters, found %q", r)
		}
	}
	if !strings.Contains(cliBridgeClassicSystemPrompt, "same language") || !strings.Contains(cliBridgeClassicSystemPrompt, "Output language:") {
		t.Fatal("cliBridgeClassicSystemPrompt must specify language output constraint")
	}

	enPrompt := buildCLIBridgePlanPrompt(classic.PlanRequest{TaskID: "t-en", Prompt: "打开设置", Language: "en", StepSeq: 1})
	if !strings.Contains(enPrompt, `Output language: ALWAYS write "summary", "thought", and "clarify_question" in English (en), even if on-screen UI text is in another language.`) {
		t.Fatalf("CLI bridge prompt(en) missing English directive:\n%s", enPrompt)
	}
	zhPrompt := buildCLIBridgePlanPrompt(classic.PlanRequest{TaskID: "t-zh", Prompt: "Open settings", Language: "zh", StepSeq: 1})
	if !strings.Contains(zhPrompt, `Output language: ALWAYS write "summary", "thought", and "clarify_question" in Simplified Chinese (zh), even if on-screen UI text is in another language.`) {
		t.Fatalf("CLI bridge prompt(zh) missing Simplified Chinese directive:\n%s", zhPrompt)
	}
	for _, neutral := range []string{"", "system", "auto"} {
		p := buildCLIBridgePlanPrompt(classic.PlanRequest{TaskID: "t-n", Prompt: "Open settings", Language: neutral, StepSeq: 1})
		// System prompt mentions `Output language:`, so assert the injected directive line is absent.
		if strings.Contains(p, "Output language: ALWAYS write") {
			t.Fatalf("CLI bridge prompt(%q) must not inject Output language directive:\n%s", neutral, p)
		}
	}

	// resolveClassicUILanguage flag precedence & config fallback.
	if got := resolveClassicUILanguage("", "en"); got != "en" {
		t.Fatalf("expected fallback to config en, got %q", got)
	}
	if got := resolveClassicUILanguage("ja", "en"); got != "ja" {
		t.Fatalf("expected explicit flag ja to win over config en, got %q", got)
	}
	if got := resolveClassicUILanguage("system", "en"); got != "" {
		t.Fatalf("expected explicit flag system not to override with config en, got %q", got)
	}
	if got := resolveClassicUILanguage("", "system"); got != "" {
		t.Fatalf("expected config system to resolve empty, got %q", got)
	}
	if got := resolveClassicUILanguage("", ""); got != "" {
		t.Fatalf("expected empty inputs to resolve empty, got %q", got)
	}
}

func TestV092WindowsAXTimeoutAndBootstrapPointer(t *testing.T) {
	if got := defaultAXQueryTimeoutForOS("windows"); got != 1500*time.Millisecond {
		t.Fatalf("windows AX timeout = %v, want 1500ms", got)
	}
	if got := defaultAXQueryTimeoutForOS("WINDOWS"); got != 1500*time.Millisecond {
		t.Fatalf("WINDOWS AX timeout = %v, want 1500ms", got)
	}
	if got := defaultAXQueryTimeoutForOS("darwin"); got != 450*time.Millisecond {
		t.Fatalf("darwin AX timeout = %v, want 450ms", got)
	}
	if got := defaultAXQueryTimeoutForOS("linux"); got != 450*time.Millisecond {
		t.Fatalf("linux AX timeout = %v, want 450ms", got)
	}

	boot, err := readStdinBootstrap(strings.NewReader(`{"ticket_path":"/tmp/rt.ticket","prompt":"Click this","has_pointer":true,"pointer_x":320.5,"pointer_y":180.25}`))
	if err != nil {
		t.Fatalf("readStdinBootstrap with pointer failed: %v", err)
	}
	if !boot.HasPointer || boot.PointerX != 320.5 || boot.PointerY != 180.25 {
		t.Fatalf("unexpected pointer fields: %+v", boot)
	}
	pt := extractBootstrapUserPointer(boot)
	if pt == nil || pt.X != 320.5 || pt.Y != 180.25 {
		t.Fatalf("extractBootstrapUserPointer = %+v, want (320.5, 180.25)", pt)
	}
	if extractBootstrapUserPointer(stdinBootstrapPayload{HasPointer: false, PointerX: 10, PointerY: 20}) != nil {
		t.Fatal("expected nil pointer when HasPointer is false")
	}
	if extractBootstrapUserPointer(stdinBootstrapPayload{HasPointer: true, PointerX: math.NaN(), PointerY: 20}) != nil {
		t.Fatal("expected nil pointer for NaN coordinate")
	}

	withPtr := buildCLIBridgePlanPrompt(classic.PlanRequest{
		TaskID:          "t-ptr",
		Prompt:          "Click this",
		StepSeq:         1,
		UserPointerHint: `User cursor was pointing at (320, 180) over [element_id=2, role="button", name="Save"]`,
	})
	if !strings.Contains(withPtr, `Pointer Context (reference only`) || !strings.Contains(withPtr, `User cursor was pointing at (320, 180)`) {
		t.Fatalf("CLI bridge prompt missing pointer context:\n%s", withPtr)
	}
	withoutPtr := buildCLIBridgePlanPrompt(classic.PlanRequest{TaskID: "t-no-ptr", Prompt: "Open notes", StepSeq: 2})
	if strings.Contains(withoutPtr, "Pointer Context") {
		t.Fatalf("CLI bridge prompt without pointer must omit Pointer Context:\n%s", withoutPtr)
	}
}
