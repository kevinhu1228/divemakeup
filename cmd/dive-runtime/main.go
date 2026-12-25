package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/decision"
	"github.com/web-casa/divemakeup/internal/decision/grounding"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/dsl"
	"github.com/web-casa/divemakeup/internal/engine/classic"
	"github.com/web-casa/divemakeup/internal/ipc"
	"github.com/web-casa/divemakeup/internal/platform"
	"github.com/web-casa/divemakeup/internal/platform/keychain"
	"github.com/web-casa/divemakeup/internal/platform/observe"
	"github.com/web-casa/divemakeup/internal/ports"
	"github.com/web-casa/divemakeup/internal/privacy"
	"github.com/web-casa/divemakeup/internal/skills"
	"github.com/web-casa/divemakeup/internal/telemetry"
)

// ipcActionProposer implements ports.ActionProposer strictly over authenticated local IPC.
// cmd/dive-runtime NEVER imports internal/broker, internal/executor, or internal/store (Codex P1-6).
type ipcActionProposer struct {
	client *ipc.Client
}

var _ ports.ActionProposer = (*ipcActionProposer)(nil)

func (p *ipcActionProposer) Propose(ctx context.Context, prop domain.ActionProposal) (domain.ActionResult, error) {
	var resp ipc.ProposalResponse
	if err := p.client.Call(ctx, ipc.MsgActionProposal, ipc.ProposalRequest{Proposal: prop}, &resp); err != nil {
		out := domain.ActionResult{ActionID: prop.ActionID, Epoch: prop.Epoch, Outcome: domain.OutcomeUnknown, Reason: err.Error()}
		if ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			// Reconcile broker-authoritative definite non-executed outcomes (OutcomeRejected / OutcomeFailed)
			// while never downgrading Submitted/Verified to an unverified error branch (Pi P2-1 & P2-2).
			qCtx, qCancel := context.WithTimeout(ctx, 500*time.Millisecond)
			var ar ipc.ActionResultResponse
			qErr := p.client.Call(qCtx, ipc.MsgActionResult, ipc.ActionResultRequest{ActionID: prop.ActionID}, &ar)
			qCancel()
			if qErr == nil &&
				ar.State == "finished" &&
				(ar.ActionID == "" || ar.ActionID == prop.ActionID) &&
				(ar.Epoch == 0 || prop.Epoch == 0 || ar.Epoch == prop.Epoch) &&
				(ar.Outcome == domain.OutcomeRejected || ar.Outcome == domain.OutcomeFailed) {
				out.Outcome = ar.Outcome
				if ar.Epoch != 0 {
					out.Epoch = ar.Epoch
				}
				if strings.TrimSpace(ar.Reason) != "" {
					out.Reason = ar.Reason
				}
			}
		}
		return out, err
	}
	return resp.Result, nil
}

// ipcStepPersistence routes fenced durable step intent recording through SafetyBroker's SQLite WAL.
type ipcStepPersistence struct {
	client   *ipc.Client
	claimGen int64
}

var _ classic.StepPersistence = (*ipcStepPersistence)(nil)

func (s *ipcStepPersistence) RecordPendingStep(ctx context.Context, intent classic.PendingStepIntent) error {
	return s.client.Call(ctx, ipc.MsgStepRecordPending, ipc.StepPendingRequest{
		TaskID:     intent.TaskID,
		ClaimGen:   s.claimGen,
		Seq:        intent.Seq,
		ActionID:   intent.ActionID,
		Epoch:      intent.Epoch,
		ActionKind: intent.ActionKind,
		Summary:    intent.Summary,
	}, nil)
}

func (s *ipcStepPersistence) FinalizeStep(ctx context.Context, taskID, actionID string, outcome domain.Outcome, verified bool, latencyMS float64) error {
	return s.client.Call(ctx, ipc.MsgStepFinalize, ipc.StepFinalizeRequest{
		TaskID:    taskID,
		ClaimGen:  s.claimGen,
		ActionID:  actionID,
		Outcome:   outcome,
		Verified:  verified,
		LatencyMS: latencyMS,
	}, nil)
}

// exclusionAwareObserver wraps observe.Observer so every Classic capture feeds privacy.ExclusionHealthMachine
// and fails closed if OS capture-side exclusion degrades or self-pollution occurs (Codex P1-7, ZCode P1-2).
type exclusionAwareObserver struct {
	inner           *observe.Observer
	captureFn       func(context.Context, ports.CaptureRequest) (observe.CaptureOutcome, error)
	onBeforeCapture func()
	mu              sync.Mutex
	excl            *privacy.ExclusionHealthMachine
	seen            bool
}

var _ ports.Observer = (*exclusionAwareObserver)(nil)

func (o *exclusionAwareObserver) Displays(ctx context.Context) ([]domain.DisplayInfo, error) {
	if o.inner == nil {
		return nil, nil
	}
	return o.inner.Displays(ctx)
}

func (o *exclusionAwareObserver) ActiveWindow(ctx context.Context, excludePID int) (domain.WindowIdentity, error) {
	if o.inner == nil {
		return domain.WindowIdentity{}, nil
	}
	return o.inner.ActiveWindow(ctx, excludePID)
}

func (o *exclusionAwareObserver) Capture(ctx context.Context, req ports.CaptureRequest) (domain.ObservationSnapshot, error) {
	if o.onBeforeCapture != nil {
		o.onBeforeCapture()
	}
	o.mu.Lock()
	if o.excl.Snapshot().State == privacy.HealthBlocked {
		o.mu.Unlock()
		return domain.ObservationSnapshot{}, errors.New("classic observer: capture self-exclusion blocked (fail-closed)")
	}
	wasHealthy := o.excl.CanUpload()
	prevRev := o.excl.Snapshot().DisplayRevision
	var gen uint64
	if o.excl.NeedsVerification() {
		gen, _ = o.excl.BeginVerifying()
	} else {
		gen = o.excl.Generation()
	}
	capFn := o.captureFn
	inner := o.inner
	o.mu.Unlock()

	var (
		out observe.CaptureOutcome
		err error
	)
	if capFn != nil {
		out, err = capFn(ctx, req)
	} else {
		out, err = inner.CaptureDetailed(ctx, req)
	}

	o.mu.Lock()
	o.seen = true
	// Transient poll cancellations, deadlines, or mid-capture topology-backoff errors without
	// self-pollution or exclusion failure must not downgrade an already-verified exclusion state
	// when DisplayRevision has not advanced. Even when state IS HealthUnknown (e.g. after
	// OnTopologyOrOverlayChanged or a non-transient capture error), Healthy() allows the next
	// Capture() call to run BeginVerifying() while Capture() strictly gates returned snapshots
	// on o.excl.CanUpload() fail-closed.
	isTransientNonLeakErr := err != nil &&
		!out.SelfPollution.Polluted &&
		out.Exclusion != privacy.ExclusionFailed &&
		(out.DisplayRevision == 0 || out.DisplayRevision == prevRev) &&
		(errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, observe.ErrObservationChanged))
	if !(wasHealthy && isTransientNonLeakErr) {
		o.excl.RecordObservation(gen, out.DisplayRevision, out.Exclusion, out.SelfPollution, err)
	}
	healthy := o.excl.CanUpload()
	o.mu.Unlock()
	if err != nil {
		return domain.ObservationSnapshot{}, err
	}
	if !healthy {
		return domain.ObservationSnapshot{}, fmt.Errorf("classic observer: capture self-exclusion unhealthy (%s)", out.Exclusion)
	}
	return out.Snapshot, nil
}

func (o *exclusionAwareObserver) Healthy() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	// Sticky HealthBlocked (self_pollution_detected / exclusion_failed) immediately fails
	// pre-capture and post-capture checks. HealthUnknown / HealthConfiguring must permit
	// Capture() to run BeginVerifying(), where Capture() enforces o.excl.CanUpload() before
	// returning any snapshot.
	return o.excl.Snapshot().State != privacy.HealthBlocked
}

func parseShareMode(raw string) (domain.ShareMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "follow_active":
		return domain.ShareFollowActive, nil
	case "pinned_display":
		return domain.SharePinnedDisplay, nil
	case "explicit_displays":
		return domain.ShareExplicitDisplays, nil
	default:
		return domain.ShareDisabled, fmt.Errorf("invalid -classic-share-mode %q (allowed: follow_active, pinned_display, explicit_displays)", raw)
	}
}

const (
	maxStdinBootstrapBytes  = 128 * 1024
	approvalPollInterval    = 200 * time.Millisecond
	defaultApprovalWait     = 60 * time.Second
	maxRunTimeout           = 30 * time.Minute
	progressLinePrefix      = "DIVE_PROGRESS:"
	maxSkillGuidanceRunes   = 800
	maxFollowupPromptRunes  = 4096
	minSkillAppMatchScore   = 2.2
	minSkillQueryOnlyScore  = 1.5
	classicProviderFlagHelp = "Classic planner protocol: openai, openai_responses, or anthropic"
)

type stdinBootstrapPayload struct {
	TicketPath     string  `json:"ticket_path"`
	Prompt         string  `json:"prompt"`
	FollowupPrompt string  `json:"followup_prompt,omitempty"`
	MaxSteps       int     `json:"max_steps,omitempty"`
	HasPointer     bool    `json:"has_pointer,omitempty"`
	PointerX       float64 `json:"pointer_x,omitempty"`
	PointerY       float64 `json:"pointer_y,omitempty"`
}

func extractBootstrapUserPointer(boot stdinBootstrapPayload) *domain.Point {
	if !boot.HasPointer {
		return nil
	}
	pt := domain.Point{X: boot.PointerX, Y: boot.PointerY}
	if !pt.Valid() {
		return nil
	}
	return &pt
}

func defaultAXQueryTimeoutForOS(goos string) time.Duration {
	if strings.EqualFold(strings.TrimSpace(goos), "windows") {
		return 1500 * time.Millisecond
	}
	return 450 * time.Millisecond
}

func readStdinBootstrap(r io.Reader) (stdinBootstrapPayload, error) {
	return readStdinBootstrapForMode(r, false)
}

func readStdinBootstrapForMode(r io.Reader, allowEmptyPrompt bool) (stdinBootstrapPayload, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxStdinBootstrapBytes+1))
	if err != nil {
		return stdinBootstrapPayload{}, fmt.Errorf("read stdin bootstrap: %w", err)
	}
	defer clear(raw)
	if len(raw) == 0 || len(raw) > maxStdinBootstrapBytes {
		return stdinBootstrapPayload{}, fmt.Errorf("stdin bootstrap payload must be 1..%d bytes", maxStdinBootstrapBytes)
	}
	var payload stdinBootstrapPayload
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		return stdinBootstrapPayload{}, fmt.Errorf("decode stdin bootstrap JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return stdinBootstrapPayload{}, errors.New("unexpected trailing data in stdin bootstrap")
	}
	payload.TicketPath = strings.TrimSpace(payload.TicketPath)
	payload.Prompt = strings.TrimSpace(payload.Prompt)
	payload.FollowupPrompt = strings.TrimSpace(payload.FollowupPrompt)
	if payload.TicketPath == "" || (payload.Prompt == "" && !allowEmptyPrompt && payload.FollowupPrompt == "") {
		return stdinBootstrapPayload{}, errors.New("stdin bootstrap requires non-empty ticket_path and prompt")
	}
	return payload, nil
}

func sanitizeFollowupPrompt(raw string) string {
	trimmed := strings.ToValidUTF8(strings.TrimSpace(raw), "")
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range trimmed {
		if r == '\r' || r == '\n' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.Join(strings.Fields(b.String()), " ")
	runes := []rune(clean)
	if len(runes) > maxFollowupPromptRunes {
		return strings.TrimSpace(string(runes[:maxFollowupPromptRunes]))
	}
	return clean
}

func boundCombinedResumePrompt(existing, followup string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	const (
		marker        = "\n\n[User Follow-up]: "
		ellipsis      = "\n...\n"
		ellipsisRunes = 5
	)
	base := strings.TrimSpace(existing)
	clean := sanitizeFollowupPrompt(followup)
	if clean == "" {
		return base
	}
	if base == "" {
		return truncateRunesCompact(clean, maxRunes)
	}
	combined := base + marker + clean
	if len([]rune(combined)) <= maxRunes {
		return combined
	}
	tail := marker + clean
	tailRunes := []rune(tail)
	if maxRunes <= ellipsisRunes+16 {
		return truncateRunesCompact(combined, maxRunes)
	}
	maxTailBudget := (maxRunes * 3) / 4
	if len(tailRunes) > maxTailBudget {
		cleanRunes := []rune(clean)
		keepClean := maxTailBudget - len([]rune(marker))
		if keepClean < 1 {
			keepClean = 1
		}
		tail = marker + string(cleanRunes[len(cleanRunes)-keepClean:])
		tailRunes = []rune(tail)
	}
	headBudget := maxRunes - len(tailRunes) - ellipsisRunes
	if headBudget < 1 {
		start := len(tailRunes) - maxRunes
		if start < 0 {
			start = 0
		}
		return string(tailRunes[start:])
	}
	baseRunes := []rune(base)
	if headBudget > len(baseRunes) {
		headBudget = len(baseRunes)
	}
	head := strings.TrimSpace(string(baseRunes[:headBudget]))
	return head + ellipsis + strings.TrimPrefix(tail, "\n\n")
}

// applyResumeFollowupPrompt validates cp fail-closed FIRST before appending an optional
// user follow-up / correction phrase to the resumed task prompt context, bounding the
// cumulative prompt length to maxFollowupPromptRunes.
func applyResumeFollowupPrompt(cp *classic.CheckpointState, followup string) error {
	if cp == nil {
		return errors.New("classic: nil checkpoint")
	}
	if err := cp.ValidateForResume(); err != nil {
		return err
	}
	clean := sanitizeFollowupPrompt(followup)
	if clean == "" {
		return nil
	}
	cp.Prompt = boundCombinedResumePrompt(cp.Prompt, clean, maxFollowupPromptRunes)
	return nil
}

func prepareClassicResumeCheckpoint(resumeCheckpointFile, followupPrompt string) (classic.CheckpointState, error) {
	rawCP, rErr := os.ReadFile(resumeCheckpointFile)
	if rErr != nil {
		return classic.CheckpointState{}, fmt.Errorf("read classic checkpoint file failed: %w", rErr)
	}
	var cp classic.CheckpointState
	if uErr := json.Unmarshal(rawCP, &cp); uErr != nil {
		return classic.CheckpointState{}, fmt.Errorf("invalid classic checkpoint JSON: %w", uErr)
	}
	if vErr := cp.ValidateForResume(); vErr != nil {
		return classic.CheckpointState{}, fmt.Errorf("checkpoint validation failed before resume: %w", vErr)
	}
	if strings.TrimSpace(followupPrompt) != "" {
		if fErr := applyResumeFollowupPrompt(&cp, followupPrompt); fErr != nil {
			return classic.CheckpointState{}, fmt.Errorf("apply followup_prompt to checkpoint failed: %w", fErr)
		}
	}
	return cp, nil
}

func truncateRunesCompact(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return strings.TrimSpace(string(runes[:maxRunes-3])) + "..."
}

func sanitizeSkillLine(raw string) string {
	clean := telemetry.RedactString(strings.ToValidUTF8(strings.TrimSpace(raw), ""))
	var b strings.Builder
	for _, r := range clean {
		if r == '\r' || r == '\n' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// matchBuiltinSkillGuidance matches ONLY embedded verified starter skills against OS, active
// window, and prompt, returning a concise bounded (<=800 rune) reference string or "".
func matchBuiltinSkillGuidance(docs []*skills.SkillDocument, goos string, activeWin domain.WindowIdentity, prompt string) string {
	if len(docs) == 0 || strings.TrimSpace(prompt) == "" {
		return ""
	}
	hasWin := strings.TrimSpace(activeWin.AppID) != "" || strings.TrimSpace(activeWin.Title) != ""
	cands := skills.MatchSkills(docs, skills.MatchContext{
		OS:               goos,
		ActiveWindow:     activeWin,
		Query:            prompt,
		IncludeOtherApps: false,
		MaxResults:       3,
	})
	var chosen *skills.MatchCandidate
	for i := range cands {
		c := &cands[i]
		if c.Document == nil || !c.AutoEligible || c.Trust != skills.TrustBuiltinVerified {
			continue
		}
		if hasWin {
			if !c.AppMatched || c.Score <= minSkillAppMatchScore {
				continue
			}
		} else if c.Score < minSkillQueryOnlyScore {
			continue
		}
		chosen = c
		break
	}
	if chosen == nil {
		return ""
	}
	doc := chosen.Document
	header := fmt.Sprintf("Skill: %s — %s", sanitizeSkillLine(doc.Name), truncateRunesCompact(sanitizeSkillLine(doc.Description), 140))
	var b strings.Builder
	b.WriteString(header)
	if len(doc.Desktop.Steps) > 0 {
		b.WriteString("\nSteps:")
		for idx, st := range doc.Desktop.Steps {
			title := sanitizeSkillLine(st.Title)
			instr := sanitizeSkillLine(st.Instruction)
			if title == "" && instr == "" {
				continue
			}
			line := fmt.Sprintf("\n%d. %s: %s", idx+1, title, instr)
			if title == "" {
				line = fmt.Sprintf("\n%d. %s", idx+1, instr)
			} else if instr == "" {
				line = fmt.Sprintf("\n%d. %s", idx+1, title)
			}
			if len([]rune(b.String()))+len([]rune(line)) > maxSkillGuidanceRunes {
				break
			}
			b.WriteString(line)
		}
	}
	return truncateRunesCompact(b.String(), maxSkillGuidanceRunes)
}

func parseExcludePIDs(single int, csv string) ([]int, error) {
	seen := make(map[int]struct{})
	var out []int
	add := func(pid int) {
		if pid <= 0 {
			return
		}
		if _, dup := seen[pid]; dup {
			return
		}
		seen[pid] = struct{}{}
		out = append(out, pid)
	}
	if single < 0 {
		return nil, fmt.Errorf("invalid -classic-exclude-pid %d", single)
	}
	add(single)
	if strings.TrimSpace(csv) != "" {
		for _, part := range strings.Split(csv, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			pid, err := strconv.Atoi(trimmed)
			if err != nil || pid <= 0 {
				return nil, fmt.Errorf("invalid PID in -classic-exclude-pids: %q", trimmed)
			}
			add(pid)
		}
	}
	return out, nil
}

func sanitizeProgressDetail(raw string) string {
	redacted := telemetry.RedactString(strings.ToValidUTF8(strings.TrimSpace(raw), ""))
	var b strings.Builder
	for _, r := range redacted {
		if r == '\r' || r == '\n' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.Join(strings.Fields(b.String()), " ")
	runes := []rune(clean)
	if len(runes) > 160 {
		return string(runes[:160])
	}
	return clean
}

func emitProgressLine(w io.Writer, mu *sync.Mutex, stage string, step int, detail string) {
	if w == nil {
		return
	}
	switch stage {
	case "planning", "awaiting_approval", "executing", "verifying":
	default:
		return
	}
	snap := telemetry.DefaultSessionCostTracker().Snapshot()
	msg := struct {
		Stage            string `json:"stage"`
		Step             int    `json:"step"`
		Detail           string `json:"detail"`
		CostNanoUSD      int64  `json:"cost_nano_usd"`
		CostTokens       int64  `json:"cost_tokens"`
		CostPricedReqs   int64  `json:"cost_priced_reqs"`
		CostUnpricedReqs int64  `json:"cost_unpriced_reqs"`
	}{
		Stage:            stage,
		Step:             step,
		Detail:           sanitizeProgressDetail(detail),
		CostNanoUSD:      snap.TotalNanoUSD,
		CostTokens:       snap.TotalTokens(),
		CostPricedReqs:   snap.PricedRequests,
		CostUnpricedReqs: snap.UnpricedRequests,
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	mu.Lock()
	_, _ = fmt.Fprintf(w, "%s%s\n", progressLinePrefix, raw)
	mu.Unlock()
}

func waitApprovalActionResult(ctx context.Context, client *ipc.Client, actionID string, expectedEpoch uint64, approvalWait time.Duration) (domain.ActionResult, error) {
	if approvalWait <= 0 {
		approvalWait = defaultApprovalWait
	}
	waitCtx, waitCancel := context.WithTimeout(ctx, approvalWait)
	defer waitCancel()

	pollOnce := func() (domain.ActionResult, bool, error) {
		pollCtx, pollCancel := context.WithTimeout(waitCtx, 3*time.Second)
		defer pollCancel()
		var resp ipc.ActionResultResponse
		if err := client.Call(pollCtx, ipc.MsgActionResult, ipc.ActionResultRequest{ActionID: actionID}, &resp); err != nil {
			return domain.ActionResult{ActionID: actionID, Epoch: expectedEpoch, Outcome: domain.OutcomeUnknown, Reason: err.Error()}, true, err
		}
		if resp.Epoch != 0 && resp.Epoch != expectedEpoch {
			err := fmt.Errorf("classic wait approval: execution epoch changed (%d -> %d)", expectedEpoch, resp.Epoch)
			return domain.ActionResult{ActionID: actionID, Epoch: resp.Epoch, Outcome: domain.OutcomeUnknown, Reason: err.Error()}, true, err
		}
		switch resp.State {
		case "finished":
			return domain.ActionResult{
				ActionID: actionID,
				Epoch:    resp.Epoch,
				Outcome:  resp.Outcome,
				Reason:   resp.Reason,
			}, true, nil
		case "pending", "dispatching":
			return domain.ActionResult{}, false, nil
		case "unknown":
			err := errors.New("classic wait approval: broker reported unknown action state")
			return domain.ActionResult{ActionID: actionID, Epoch: resp.Epoch, Outcome: domain.OutcomeUnknown, Reason: err.Error()}, true, err
		default:
			err := fmt.Errorf("classic wait approval: unrecognized action state %q", resp.State)
			return domain.ActionResult{ActionID: actionID, Epoch: resp.Epoch, Outcome: domain.OutcomeUnknown, Reason: err.Error()}, true, err
		}
	}

	if res, done, err := pollOnce(); done {
		return res, err
	}
	tick := time.NewTicker(approvalPollInterval)
	defer tick.Stop()
	for {
		select {
		case <-waitCtx.Done():
			err := fmt.Errorf("classic wait approval: %w", waitCtx.Err())
			return domain.ActionResult{ActionID: actionID, Epoch: expectedEpoch, Outcome: domain.OutcomeUnknown, Reason: err.Error()}, err
		case <-tick.C:
			if res, done, err := pollOnce(); done {
				return res, err
			}
		}
	}
}

func resolveClassicUILanguage(flagLang, cfgLang string) string {
	raw := strings.TrimSpace(flagLang)
	if raw == "" {
		raw = strings.TrimSpace(cfgLang)
	}
	norm := config.NormalizeLanguageCode(raw)
	if norm == "" || norm == "system" || norm == "auto" {
		return ""
	}
	return norm
}

type classicPrefixCLIOpts struct {
	ConversationMode string
	ReflectMode      string
	MaxPrefixImages  int
}

func resolveClassicPrefixOptions(opts classicPrefixCLIOpts, plannerCfg config.PlannerConfig) (convMode, reflectMode string, maxPrefixImages int, err error) {
	if raw := strings.ToLower(strings.TrimSpace(opts.ConversationMode)); raw != "" {
		switch raw {
		case config.PlannerConversationPrefixCache, config.PlannerConversationSingleTurn:
			convMode = raw
		default:
			return "", "", 0, fmt.Errorf("invalid -classic-conversation-mode %q (allowed: %s, %s)", opts.ConversationMode, config.PlannerConversationPrefixCache, config.PlannerConversationSingleTurn)
		}
	} else {
		convMode = plannerCfg.EffectiveConversationMode()
	}
	if raw := strings.ToLower(strings.TrimSpace(opts.ReflectMode)); raw != "" {
		switch raw {
		case config.PlannerReflectSmart, config.PlannerReflectAlways, config.PlannerReflectOff:
			reflectMode = raw
		default:
			return "", "", 0, fmt.Errorf("invalid -classic-reflect-mode %q (allowed: %s, %s, %s)", opts.ReflectMode, config.PlannerReflectSmart, config.PlannerReflectAlways, config.PlannerReflectOff)
		}
	} else {
		reflectMode = plannerCfg.EffectiveReflectMode()
	}
	if opts.MaxPrefixImages < 0 || opts.MaxPrefixImages > config.MaxPlannerInPrefixImagesCeiling {
		return "", "", 0, fmt.Errorf("invalid -classic-max-prefix-images %d (allowed: 0 for config default, or 1..%d)", opts.MaxPrefixImages, config.MaxPlannerInPrefixImagesCeiling)
	}
	if opts.MaxPrefixImages == 0 {
		maxPrefixImages = plannerCfg.EffectiveMaxInPrefixImages()
	} else {
		maxPrefixImages = opts.MaxPrefixImages
	}
	return convMode, reflectMode, maxPrefixImages, nil
}

func resolveClassicThinkingOptions(cfg config.Config) (disableThinkingPtr *bool, reasoningEffort string) {
	var effDisableThinking bool
	var effReasoningEffort string
	if cfg.Planner.Enabled {
		effDisableThinking = cfg.Planner.DisableThinking
		effReasoningEffort = cfg.Planner.ReasoningEffort
	} else {
		effDisableThinking = cfg.Provider.DisableThinking
		effReasoningEffort = cfg.Provider.ReasoningEffort
	}
	effReasoningEffort = strings.ToLower(strings.TrimSpace(effReasoningEffort))
	if effDisableThinking {
		v := true
		return &v, ""
	}
	if effReasoningEffort != "" {
		v := false
		return &v, effReasoningEffort
	}
	return nil, ""
}

func runClassicTask(
	logger *slog.Logger,
	configPath, ticketFile, taskID, prompt, followupPrompt, provider, endpoint, model, apiKeyEnv, shareModeStr, displayIDsCSV string,
	excludePIDs []int,
	maxSteps int,
	approvalWait time.Duration,
	resumeCheckpointFile, uiLang string,
	userPointer *domain.Point,
	prefixOpts classicPrefixCLIOpts,
) int {
	shareMode, err := parseShareMode(shareModeStr)
	if err != nil {
		logger.Error("fail-closed share mode validation failed", "err", err)
		return 1
	}
	var authDisplays []string
	for _, part := range strings.Split(displayIDsCSV, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			authDisplays = append(authDisplays, trimmed)
		}
	}
	if (shareMode == domain.SharePinnedDisplay || shareMode == domain.ShareExplicitDisplays) && len(authDisplays) == 0 {
		logger.Error("fail-closed: -classic-display-ids is required for pinned_display/explicit_displays")
		return 1
	}

	var (
		resumeCP        classic.CheckpointState
		hasResumeCP     bool
		effectivePrompt = prompt
	)
	if strings.TrimSpace(resumeCheckpointFile) != "" {
		loadedCP, cpErr := prepareClassicResumeCheckpoint(resumeCheckpointFile, followupPrompt)
		if cpErr != nil {
			logger.Error("fail-closed: classic resume checkpoint rejected", "err", cpErr)
			return 1
		}
		if strings.TrimSpace(followupPrompt) != "" {
			logger.Info("applied sanitized followup_prompt to validated checkpoint resume context")
		}
		resumeCP = loadedCP
		effectivePrompt = resumeCP.Prompt
		hasResumeCP = true
	} else if strings.TrimSpace(effectivePrompt) == "" {
		logger.Error("fail-closed: classic prompt is required when not resuming a checkpoint")
		return 1
	}

	ticket, secret, err := ipc.ConsumeTicketFile(ticketFile)
	if err != nil {
		logger.Error("consume runtime IPC ticket failed", "err", err)
		return 1
	}
	if ticket.Role != domain.RoleRuntime {
		clear(secret)
		logger.Error("fail-closed: classic runtime requires RoleRuntime ticket", "role", ticket.Role)
		return 1
	}

	runTimeout := 3 * time.Minute
	if approvalWait > 0 {
		if maxSteps <= 0 {
			runTimeout += approvalWait
		} else if approvalWait >= maxRunTimeout {
			runTimeout = maxRunTimeout
		} else if rem := maxRunTimeout - runTimeout; int64(maxSteps) >= int64(rem/approvalWait) {
			runTimeout = maxRunTimeout
		} else {
			runTimeout += time.Duration(maxSteps) * approvalWait
		}
		if runTimeout > maxRunTimeout {
			runTimeout = maxRunTimeout
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()

	client, err := ipc.Dial(ctx, ticket.SocketPath, ticket.PrincipalID, secret)
	clear(secret)
	if err != nil {
		logger.Error("dial broker IPC failed", "err", err)
		return 1
	}
	defer func() { _ = client.Close() }()
	client.StartHeartbeat(ctx, 5*time.Second)

	var lease ipc.LeaseResponse
	if err := client.Call(ctx, ipc.MsgLeaseAcquire, ipc.LeaseRequest{}, &lease); err != nil {
		logger.Error("acquire write lease failed", "err", err)
		return 1
	}

	if strings.TrimSpace(taskID) == "" {
		taskID = fmt.Sprintf("task_rt_%d", time.Now().UnixNano())
	}
	// Fail-closed task creation & fenced ClaimTask (Codex P1-3, ZCode P2-3).
	if err := client.Call(ctx, ipc.MsgTaskCreate, ipc.TaskCreateRequest{
		ID:     taskID,
		Title:  taskID,
		Prompt: effectivePrompt,
	}, nil); err != nil {
		logger.Error("fail-closed: durable task creation failed", "task_id", taskID, "err", err)
		return 1
	}
	var claim ipc.TaskClaimResponse
	if err := client.Call(ctx, ipc.MsgTaskClaim, ipc.TaskClaimRequest{TaskID: taskID}, &claim); err != nil {
		logger.Error("fail-closed: fenced task claim failed", "task_id", taskID, "err", err)
		return 1
	}

	secReader := keychain.NewReader(config.DefaultServiceID)
	resolved, persistedCfg, rErr := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath:   configPath,
		FlagProvider: provider,
		FlagEndpoint: endpoint,
		FlagModel:    model,
		FlagKeyEnv:   apiKeyEnv,
		Secrets:      secReader,
	})
	if rErr != nil {
		logger.Error("resolve classic planner configuration failed", "err", rErr)
		return 1
	}
	defer config.ZeroBytes(resolved.APIKey)
	effConvMode, effReflectMode, effMaxPrefixImgs, pOptErr := resolveClassicPrefixOptions(prefixOpts, persistedCfg.Planner)
	if pOptErr != nil {
		logger.Error("fail-closed: classic prefix/reflect option validation failed", "err", pOptErr)
		return 1
	}
	disableThinkingPtr, effReasoningEffort := resolveClassicThinkingOptions(persistedCfg)
	if resolved.RemappedFromModel != "" {
		logger.Warn("remapped realtime-only WebSocket model to HTTP planner model", "from_model", resolved.RemappedFromModel, "to_model", resolved.Model)
	}
	logger.Info("resolved classic planner", "source", resolved.Source, "protocol", resolved.Protocol, "model", resolved.Model, "cli_bridge", resolved.CLIBridge)

	// Load optional user-level instructions.md without ever logging raw content.
	var userInstructions string
	if instPath := config.DefaultInstructionsPath(configPath); instPath != "" {
		loadedInst, instErr := config.LoadUserInstructions(instPath)
		if instErr != nil {
			logger.Warn("failed to load user instructions.md; ignoring")
		} else {
			userInstructions = loadedInst
		}
	}

	// Fail-closed CLI subscription bridge path (v0.7.0 / ADR-0006): ZERO HTTP/TLS requests, never falls back to HTTPS!
	// Routes through the REAL classic.Engine loop (observer, checkpoint, SafetyBroker, cmd/dive-approval).
	var planner classic.Planner
	var plannerSendImage bool
	var plannerMaxImages int
	var plannerMaxImageBytes int64
	groundingMode := ""
	if persistedCfg.Grounding.Enabled {
		groundingMode = string(persistedCfg.Grounding.EffectiveMode())
	} else if persistedCfg.Grounding.Mode == config.GroundingModeAXOnly {
		groundingMode = string(config.GroundingModeAXOnly)
	}
	if resolved.CLIBridge != "" {
		if !CLIBridgeSupportedOnBuild() {
			logger.Error("classic CLI bridge unsupported on this build", "cli_bridge", resolved.CLIBridge, "err", ErrCLIBridgeUnsupportedOnStore)
			_ = client.Call(ctx, ipc.MsgTaskUpdateStatus, ipc.TaskStatusUpdateRequest{
				TaskID:        taskID,
				ClaimGen:      claim.ClaimGen,
				Status:        "failed",
				SpokenSummary: "cli_bridge unsupported",
				ResumeNote:    ErrCLIBridgeUnsupportedOnStore.Error(),
			}, nil)
			return 1
		}
		plannerSendImage = persistedCfg.Planner.SendImage && groundingMode != string(config.GroundingModeAXOnly) && cliBridgeMaySupportVision(resolved.CLIBridge)
		if plannerSendImage {
			plannerMaxImages = persistedCfg.Planner.EffectiveMaxImagesPerTask()
			plannerMaxImageBytes = persistedCfg.Planner.EffectiveMaxImageBytesPerTask()
		}
		cp := newCLIBridgeClassicPlanner(resolved.CLIBridge, resolved.Model, resolved.CLIBridgeTier2OptIn)
		cp.sendImage = plannerSendImage
		cp.userInstructions = userInstructions
		planner = cp
	} else {
		plannerSendImage = shouldSendPlannerImages(persistedCfg, resolved, groundingMode)
		if plannerSendImage {
			plannerMaxImages = persistedCfg.Planner.EffectiveMaxImagesPerTask()
			plannerMaxImageBytes = persistedCfg.Planner.EffectiveMaxImageBytesPerTask()
		}
		buildHTTPPlanner := func(target resolvedClassicPlanner, sendImg bool) (classic.Planner, func(), error) {
			switch target.Protocol {
			case config.CustomProtocolAnthropic:
				ap, pErr := classic.NewAnthropicCompatPlanner(classic.AnthropicCompatConfig{
					Endpoint:              target.Endpoint,
					AllowLANPlaintextHTTP: persistedCfg.Privacy.AllowLANPlaintextHTTP,
					Model:                 target.Model,
					APIKeyBytes:           target.APIKey,
					SendImage:             sendImg,
					DisableThinking:       disableThinkingPtr,
					UserInstructions:      userInstructions,
				})
				if pErr != nil {
					return nil, nil, pErr
				}
				return ap, ap.Close, nil
			case config.CustomProtocolOpenAIResponses:
				rp, pErr := classic.NewOpenAIResponsesPlanner(classic.OpenAICompatConfig{
					Endpoint:              target.Endpoint,
					AllowLANPlaintextHTTP: persistedCfg.Privacy.AllowLANPlaintextHTTP,
					Model:                 target.Model,
					APIKeyBytes:           target.APIKey,
					SendImage:             sendImg,
					DisableThinking:       disableThinkingPtr,
					ReasoningEffort:       effReasoningEffort,
					UserInstructions:      userInstructions,
					ServiceTier:           target.ServiceTier,
				})
				if pErr != nil {
					return nil, nil, pErr
				}
				return rp, rp.Close, nil
			default:
				op, pErr := classic.NewOpenAICompatPlanner(classic.OpenAICompatConfig{
					Endpoint:              target.Endpoint,
					AllowLANPlaintextHTTP: persistedCfg.Privacy.AllowLANPlaintextHTTP,
					Model:                 target.Model,
					APIKeyBytes:           target.APIKey,
					SendImage:             sendImg,
					DisableThinking:       disableThinkingPtr,
					ReasoningEffort:       effReasoningEffort,
					UserInstructions:      userInstructions,
					ServiceTier:           target.ServiceTier,
				})
				if pErr != nil {
					return nil, nil, pErr
				}
				return op, op.Close, nil
			}
		}

		primaryPlanner, closePrimary, pErr := buildHTTPPlanner(resolved, plannerSendImage)
		if pErr != nil {
			logger.Error("init classic planner failed", "protocol", resolved.Protocol, "err", pErr)
			return 1
		}
		defer closePrimary()
		planner = primaryPlanner

		cooldown := time.Duration(persistedCfg.Fallback.CooldownSeconds) * time.Second
		if fbResolved, ok := resolveClassicFallbackPlanner(persistedCfg, resolved, secReader); ok {
			defer config.ZeroBytes(fbResolved.APIKey)
			if fbResolved.RemappedFromModel != "" {
				logger.Warn("remapped realtime-only WebSocket fallback model to HTTP planner model", "from_model", fbResolved.RemappedFromModel, "to_model", fbResolved.Model)
			}
			fbSendImage := shouldSendPlannerImages(persistedCfg, fbResolved, groundingMode)
			fbPlanner, closeFB, fbErr := buildHTTPPlanner(fbResolved, fbSendImage)
			if fbErr != nil {
				logger.Warn("init classic fallback planner failed; continuing with primary only", "err", fbErr)
			} else {
				defer closeFB()
				router, rErr := classic.NewCooldownRouter(classic.CooldownRouterConfig{
					Primary: classic.PlannerRoute{
						Key:     classic.PlannerTargetKey{Protocol: string(resolved.Protocol), Endpoint: resolved.Endpoint, Model: resolved.Model},
						Planner: primaryPlanner,
					},
					Fallbacks: []classic.PlannerRoute{
						{
							Key:     classic.PlannerTargetKey{Protocol: string(fbResolved.Protocol), Endpoint: fbResolved.Endpoint, Model: fbResolved.Model},
							Planner: fbPlanner,
						},
					},
					Cooldown:   cooldown,
					MaxRetries: persistedCfg.Fallback.MaxRetries,
				})
				if rErr == nil {
					planner = router
					if fbSendImage {
						plannerMaxImages = persistedCfg.Planner.EffectiveMaxImagesPerTask()
						plannerMaxImageBytes = persistedCfg.Planner.EffectiveMaxImageBytesPerTask()
					}
				}
			}
		} else if persistedCfg.Fallback.MaxRetries > 0 {
			if router, rErr := classic.NewCooldownRouter(classic.CooldownRouterConfig{
				Primary: classic.PlannerRoute{
					Key:     classic.PlannerTargetKey{Protocol: string(resolved.Protocol), Endpoint: resolved.Endpoint, Model: resolved.Model},
					Planner: primaryPlanner,
				},
				Cooldown:   cooldown,
				MaxRetries: persistedCfg.Fallback.MaxRetries,
			}); rErr == nil {
				planner = router
			}
		}
	}
	decider := buildRuntimeDecisionRouterWithPolicy(persistedCfg.Decision, persistedCfg.LocalLLM, secReader, persistedCfg.Privacy.AllowLANPlaintextHTTP, logger)
	vlmGrounder := buildRuntimeVLMGrounderWithPolicy(persistedCfg.Grounding, persistedCfg.LocalLLM, secReader, persistedCfg.Privacy.AllowLANPlaintextHTTP, logger)

	fullAutoVM := persistedCfg.Execution.EffectiveStartupMode() == config.ExecutionModeAuto &&
		persistedCfg.Execution.EffectiveApprovalTier() == config.ApprovalPolicyFullAuto
	var portalTokenStore *observe.PortalTokenStore
	if runtime.GOOS == "linux" {
		if tokPath, tokErr := config.DefaultPortalRestoreTokenPath(); tokErr == nil && tokPath != "" {
			portalTokenStore = &observe.PortalTokenStore{
				Load: func() (string, error) {
					return config.LoadPortalRestoreToken(tokPath)
				},
				Save: func(token string) error {
					return config.SavePortalRestoreToken(tokPath, token)
				},
				Clear: func() error {
					return config.RemovePortalRestoreToken(tokPath)
				},
			}
		}
	}
	rawObs := observe.New(observe.Options{
		ExcludePIDs:      excludePIDs,
		PortalTokenStore: portalTokenStore,
	})
	rawObs.SetAllowSensitiveCapture(fullAutoVM)
	defer rawObs.Close()
	var onBeforeCapture func()
	if fullAutoVM {
		if cfgStore, csErr := config.NewStore(configPath); csErr == nil {
			var cfgModMu sync.Mutex
			var lastMod time.Time
			if fi, stErr := os.Stat(cfgStore.Path()); stErr == nil {
				lastMod = fi.ModTime()
			}
			onBeforeCapture = func() {
				fi, stErr := os.Stat(cfgStore.Path())
				if stErr != nil {
					rawObs.SetAllowSensitiveCapture(false)
					return
				}
				cfgModMu.Lock()
				if fi.ModTime().Equal(lastMod) {
					cfgModMu.Unlock()
					return
				}
				lastMod = fi.ModTime()
				cfgModMu.Unlock()
				loadRes, loadErr := cfgStore.Load()
				if loadErr != nil ||
					loadRes.Config.Execution.EffectiveStartupMode() != config.ExecutionModeAuto ||
					loadRes.Config.Execution.EffectiveApprovalTier() != config.ApprovalPolicyFullAuto {
					rawObs.SetAllowSensitiveCapture(false)
				}
			}
		}
	}
	obsAdapter := &exclusionAwareObserver{
		inner:           rawObs,
		onBeforeCapture: onBeforeCapture,
		excl:            privacy.NewExclusionHealthMachine(time.Now),
	}

	// Authoritative broker epoch validation before capture, propose, and post-verification (Codex P1-7).
	epochCheck := func(expected uint64) bool {
		checkCtx, checkCancel := context.WithTimeout(ctx, 3*time.Second)
		defer checkCancel()
		var st ipc.BrokerStatusResponse
		if err := client.Call(checkCtx, ipc.MsgBrokerStatus, nil, &st); err != nil {
			return false
		}
		return st.MonitorHealthy && st.Epoch == expected
	}

	// Wire read-only AXSnapshotFn (including ParentTitle + Truncated propagation — Pi Shard 2 P1-1 & P2-9).
	// Cache the non-sensitive FocusedElement/SelectedText from the exact same AX snapshot call so
	// FocusedContextFn reuses it without performing a duplicate cross-process AX IPC query per turn.
	axRunner := observe.NewBoundedAXRunner(2, defaultAXQueryTimeoutForOS(runtime.GOOS))
	var (
		focusedCacheMu  sync.Mutex
		focusedCachePID int
		focusedCacheAt  time.Time
		focusedCacheVal *classic.FocusedContext
	)
	axSnapshotFn := func(callCtx context.Context, pid int) ([]grounding.Element, bool) {
		focusedCacheMu.Lock()
		focusedCachePID = 0
		focusedCacheAt = time.Time{}
		focusedCacheVal = nil
		focusedCacheMu.Unlock()

		snap, axErr := observe.SnapshotUIElements(callCtx, axRunner, pid)
		if axErr != nil {
			return nil, false
		}
		if snap.FocusedElement != nil && !snap.FocusedElement.Sensitive {
			fc := &classic.FocusedContext{
				Role:         snap.FocusedElement.Role,
				Name:         snap.FocusedElement.Name,
				Bounds:       snap.FocusedElement.Bounds,
				SelectedText: snap.SelectedText,
			}
			focusedCacheMu.Lock()
			focusedCachePID = pid
			focusedCacheAt = time.Now()
			focusedCacheVal = fc
			focusedCacheMu.Unlock()
		} else if snap.FocusedElement == nil && snap.SelectedText != "" {
			fc := &classic.FocusedContext{SelectedText: snap.SelectedText}
			focusedCacheMu.Lock()
			focusedCachePID = pid
			focusedCacheAt = time.Now()
			focusedCacheVal = fc
			focusedCacheMu.Unlock()
		}
		out := make([]grounding.Element, 0, len(snap.Elements))
		for _, el := range snap.Elements {
			out = append(out, grounding.Element{
				ID:          el.ID,
				Role:        el.Role,
				Name:        el.Name,
				ParentTitle: el.ParentTitle,
				Bounds:      el.Bounds,
				Enabled:     el.Enabled,
				Focused:     el.Focused,
				Sensitive:   el.Sensitive,
				Checked:     el.Checked,
			})
		}
		return out, snap.Truncated
	}
	focusedContextFn := func(_ context.Context, pid int) *classic.FocusedContext {
		focusedCacheMu.Lock()
		defer focusedCacheMu.Unlock()
		fc := focusedCacheVal
		match := fc != nil && focusedCachePID == pid && time.Since(focusedCacheAt) <= 2*time.Second
		focusedCachePID = 0
		focusedCacheAt = time.Time{}
		focusedCacheVal = nil
		if !match {
			return nil
		}
		return fc
	}

	// Load ONLY embedded verified starter skills (never scans untrusted workspace directories).
	var builtinSkills []*skills.SkillDocument
	if loadedSkills, skErr := skills.LoadBuiltinStarterSkills(); skErr != nil {
		logger.Warn("failed to load builtin starter skills; continuing without skill guidance", "err", skErr)
	} else {
		builtinSkills = loadedSkills
	}

	effectiveUILang := resolveClassicUILanguage(uiLang, persistedCfg.UI.Language)

	var progressMu sync.Mutex
	eng, err := classic.NewEngine(classic.Config{
		SessionID:             lease.SessionID,
		PrincipalID:           ticket.PrincipalID,
		PrincipalRole:         ticket.Role,
		ShareMode:             shareMode,
		AuthorizedDisplayIDs:  authDisplays,
		MaxSteps:              maxSteps,
		Observer:              obsAdapter,
		Proposer:              &ipcActionProposer{client: client},
		Planner:               planner,
		Decider:               decider,
		Steps:                 &ipcStepPersistence{client: client, claimGen: claim.ClaimGen},
		ExclusionHealthy:      obsAdapter.Healthy,
		EpochCheck:            epochCheck,
		GroundingMode:         groundingMode,
		VLMGrounder:           vlmGrounder,
		AXSnapshotFn:          axSnapshotFn,
		FocusedContextFn:      focusedContextFn,
		CursorPointFn:         observe.CurrentCursorPoint,
		MaxImagesPerTask:      plannerMaxImages,
		MaxImageBytesPerTask:  plannerMaxImageBytes,
		Language:              effectiveUILang,
		AllowSensitiveTargets: fullAutoVM,
		UserPointer:           userPointer,
		ConversationMode:      effConvMode,
		ReflectMode:           effReflectMode,
		MaxInPrefixImages:     effMaxPrefixImgs,
		UserInstructions:      userInstructions,
		SkillGuidanceFn: func(activeWin domain.WindowIdentity, curPrompt string) string {
			return matchBuiltinSkillGuidance(builtinSkills, runtime.GOOS, activeWin, curPrompt)
		},
		WaitApproval: func(wctx context.Context, actionID string, expectedEpoch uint64) (domain.ActionResult, error) {
			return waitApprovalActionResult(wctx, client, actionID, expectedEpoch, approvalWait)
		},
		OnStage: func(stage string, step int, detail string) {
			emitProgressLine(os.Stderr, &progressMu, stage, step, detail)
		},
		// Multi-signal PostVerifierEx: rejects self-polluted frames and missing post-action screenshots,
		// checks window/revision/digest/local-patch/global-frame changes, polls boundedly (<=2 x 180ms)
		// for async open_app / open_url transitions, and runs a single 220ms async re-sample +
		// checkpoint-safe soft-unchanged recovery for non-L3 discrete pointer clicks.
		PostVerifierEx: func(pctx context.Context, before, after domain.ObservationSnapshot, act domain.Action) classic.PostVerifyResult {
			return runClassicPostVerifierEx(
				pctx,
				before,
				after,
				act,
				func() bool { return epochCheck(lease.Epoch) },
				obsAdapter.Healthy,
				func(cctx context.Context) (domain.ObservationSnapshot, error) {
					return obsAdapter.Capture(cctx, ports.CaptureRequest{
						SessionID:            lease.SessionID,
						Epoch:                lease.Epoch,
						ShareMode:            shareMode,
						AuthorizedDisplayIDs: authDisplays,
					})
				},
				postVerifyLaunchPollDur,
				postVerifyClickResampleDur,
			)
		},
	})
	if err != nil {
		logger.Error("init classic engine failed", "err", err)
		return 1
	}

	var res classic.RunResult
	var runErr error
	if hasResumeCP {
		// Align checkpoint TaskID with the newly allocated durable taskID so new steps and
		// emitted checkpoints stay bound to the current task record.
		resumeCP.TaskID = taskID
		res, runErr = eng.ResumeFromCheckpoint(ctx, resumeCP, lease.Epoch)
	} else {
		res, runErr = eng.Run(ctx, taskID, effectivePrompt, lease.Epoch)
	}

	// Codex P1-4: On RunPausedApproval, keep the authenticated IPC connection + write lease + heartbeat
	// ALIVE until the approval window finishes or times out so pending challenges are NOT deleted by EOF!
	if res.Status == classic.RunPausedApproval && approvalWait > 0 {
		logger.Info("awaiting user decision in isolated approval window", "challenge_id", res.ChallengeID, "timeout", approvalWait)
		waitCtx, waitCancel := context.WithTimeout(ctx, approvalWait)
		tick := time.NewTicker(500 * time.Millisecond)
		for {
			select {
			case <-waitCtx.Done():
				goto doneApprovalWait
			case <-tick.C:
				var st ipc.BrokerStatusResponse
				if err := client.Call(waitCtx, ipc.MsgBrokerStatus, nil, &st); err != nil || st.Epoch != lease.Epoch {
					goto doneApprovalWait
				}
			}
		}
	doneApprovalWait:
		tick.Stop()
		waitCancel()
	}

	// Persist terminal or paused task status using fenced claim_gen (Codex P1-3).
	finalStatus := "paused"
	if res.Status == classic.RunCompleted {
		finalStatus = "completed"
	} else if res.Status == classic.RunFailed {
		finalStatus = "failed"
	}
	_ = client.Call(ctx, ipc.MsgTaskUpdateStatus, ipc.TaskStatusUpdateRequest{
		TaskID:        taskID,
		ClaimGen:      claim.ClaimGen,
		Status:        finalStatus,
		SpokenSummary: res.Summary,
		ResumeNote:    res.Detail,
	}, nil)

	// Synchronously release the write lease BEFORE emitting RunResult JSON on stdout so
	// SafetyBroker clears writeOwnerID (HasActiveWork()==false) and re-stamps ActionJournal
	// entries before the UI displays task completion or accepts immediate follow-up/Undo clicks.
	if res.Status != classic.RunPausedApproval {
		relCtx, relCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = client.Call(relCtx, ipc.MsgLeaseRelease, ipc.LeaseRequest{}, nil)
		relCancel()
	}

	costSnap := telemetry.DefaultSessionCostTracker().Snapshot()
	stdoutPayload := struct {
		classic.RunResult
		CostNanoUSD      int64 `json:"cost_nano_usd"`
		CostTokens       int64 `json:"cost_tokens"`
		CostPricedReqs   int64 `json:"cost_priced_reqs"`
		CostUnpricedReqs int64 `json:"cost_unpriced_reqs"`
	}{
		RunResult:        res,
		CostNanoUSD:      costSnap.TotalNanoUSD,
		CostTokens:       costSnap.TotalTokens(),
		CostPricedReqs:   costSnap.PricedRequests,
		CostUnpricedReqs: costSnap.UnpricedRequests,
	}
	_ = json.NewEncoder(os.Stdout).Encode(stdoutPayload)
	if runErr != nil {
		logger.Error("classic run ended with error", "status", res.Status, "err", runErr)
		return 1
	}
	return 0
}

func main() {
	ignoreSIGPIPE()
	configPath := flag.String("config", "", "Optional path to Dive Makeup config.json (defaults to OS user config path; supplies L3 Planner & L1 Decision)")
	ticketFile := flag.String("ticket-file", "", "Optional one-shot 0600 IPC ticket file to submit a proposal or run Classic task")
	proposalFile := flag.String("proposal-file", "", "Path to JSON proposal file (or '-' for stdin; avoids argv exposure)")
	proposalJSON := flag.String("proposal-json", "", "Removed (fail-closed): inline JSON proposal is rejected; use -proposal-file or stdin")
	classicPrompt := flag.String("classic-prompt", "", "Removed (fail-closed): inline prompt is rejected; use -classic-prompt-file or -classic-prompt-stdin")
	classicPromptFile := flag.String("classic-prompt-file", "", "Preferred safe path to Classic Engine task goal text file (avoids argv exposure)")
	classicPromptStdin := flag.Bool("classic-prompt-stdin", false, "Preferred safe path: read Classic Engine task goal from stdin")
	readonlyBridge := flag.Bool("readonly-bridge", false, "Run strictly isolated read-only CLI bridge IPC server (MsgCLIBridge only)")
	bridgeSocket := flag.String("bridge-socket", "", "AF_UNIX socket path for -readonly-bridge mode")
	bridgeTicket := flag.String("bridge-ticket", "", "One-shot 0600 RoleUI ticket path for -readonly-bridge mode")
	bridgePeerPID := flag.Int("bridge-peer-pid", 0, "Expected launcher peer PID for -readonly-bridge OS peer check (defaults to parent PID)")
	bridgePeerBin := flag.String("bridge-peer-bin", "", "Expected launcher peer binary path for -readonly-bridge OS peer check")
	classicTaskID := flag.String("classic-task-id", "", "Optional explicit task ID for Classic Engine mode")
	classicProvider := flag.String("classic-provider", "openai", classicProviderFlagHelp)
	classicEndpoint := flag.String("classic-endpoint", "", "HTTPS or loopback model endpoint for Classic Engine")
	classicModel := flag.String("classic-model", "", "Model ID for Classic Engine")
	classicKeyEnv := flag.String("classic-api-key-env", "", "Environment variable name holding API key (never pass secret on CLI)")
	classicShareMode := flag.String("classic-share-mode", "follow_active", "Share mode: follow_active, pinned_display, or explicit_displays")
	classicDisplayIDs := flag.String("classic-display-ids", "", "Comma-separated authorized display IDs for pinned/explicit share modes")
	classicExcludePID := flag.Int("classic-exclude-pid", 0, "Optional companion GUI PID to exclude from Classic capture")
	classicExcludePIDs := flag.String("classic-exclude-pids", "", "Optional comma-separated companion PIDs to exclude from Classic capture")
	stdinBootstrap := flag.Bool("stdin-bootstrap", false, "Read bounded JSON {\"ticket_path\":\"...\",\"prompt\":\"...\"} once from stdin (mutually exclusive with -ticket-file, -classic-prompt-stdin, -proposal-file -)")
	classicMaxSteps := flag.Int("classic-max-steps", 15, "Maximum discrete Classic Engine iterations")
	classicApprovalWait := flag.Duration("classic-approval-wait", defaultApprovalWait, "Keep IPC lease alive while awaiting isolated approval decision")
	classicResumeCheckpoint := flag.String("classic-resume-checkpoint", "", "Optional CheckpointState JSON file for fail-closed Classic Engine resume")
	classicUILang := flag.String("classic-ui-lang", "", "Optional explicit UI output language code (e.g. en, zh, zh-TW, ja, de, ko, es, fr); falls back to config ui.language when empty")
	classicConversationMode := flag.String("classic-conversation-mode", "", "Classic planner conversation mode: prefix_cache or single_turn (empty uses config planner.conversation_mode)")
	classicReflectMode := flag.String("classic-reflect-mode", "", "Classic planner reflection mode: smart, always, or off (empty uses config planner.reflect_mode)")
	classicMaxPrefixImages := flag.Int("classic-max-prefix-images", 0, "Max screenshots retained in multi-turn prefix (1..6; 0 uses config planner.max_in_prefix_images)")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(platform.NewSafeStderrWriter(os.Stderr), nil))

	if *proposalJSON != "" {
		logger.Error("fail-closed: -proposal-json is deprecated and rejected because inline argv exposes payloads; migrate to -proposal-file <path> or -proposal-file - (stdin)")
		os.Exit(1)
	}
	if *classicPrompt != "" {
		logger.Error("fail-closed: -classic-prompt is rejected because inline argv exposes task goals in process listings; migrate to -classic-prompt-file <path> or -classic-prompt-stdin")
		os.Exit(1)
	}
	if *stdinBootstrap {
		if *ticketFile != "" || *classicPromptStdin || strings.TrimSpace(*proposalFile) != "" || strings.TrimSpace(*classicPromptFile) != "" {
			logger.Error("fail-closed: -stdin-bootstrap is mutually exclusive with -ticket-file, -classic-prompt-stdin, -classic-prompt-file, and -proposal-file")
			os.Exit(1)
		}
		excludePIDs, pErr := parseExcludePIDs(*classicExcludePID, *classicExcludePIDs)
		if pErr != nil {
			logger.Error("parse exclude PIDs failed", "err", pErr)
			os.Exit(1)
		}
		boot, bErr := readStdinBootstrapForMode(os.Stdin, strings.TrimSpace(*classicResumeCheckpoint) != "")
		if bErr != nil {
			logger.Error("read stdin bootstrap failed", "err", bErr)
			os.Exit(1)
		}
		effectiveMaxSteps := *classicMaxSteps
		if boot.MaxSteps > 0 {
			effectiveMaxSteps = boot.MaxSteps
		}
		prefixOpts := classicPrefixCLIOpts{
			ConversationMode: *classicConversationMode,
			ReflectMode:      *classicReflectMode,
			MaxPrefixImages:  *classicMaxPrefixImages,
		}
		os.Exit(runClassicTask(logger, *configPath, boot.TicketPath, *classicTaskID, boot.Prompt, boot.FollowupPrompt, *classicProvider, *classicEndpoint, *classicModel, *classicKeyEnv, *classicShareMode, *classicDisplayIDs, excludePIDs, effectiveMaxSteps, *classicApprovalWait, *classicResumeCheckpoint, *classicUILang, extractBootstrapUserPointer(boot), prefixOpts))
	}

	if *readonlyBridge {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := RunReadOnlyBridgeServer(ctx, *bridgeSocket, *bridgeTicket, *bridgePeerPID, *bridgePeerBin, logger); err != nil {
			logger.Error("readonly CLI bridge server failed", "err", err)
			os.Exit(1)
		}
		return
	}

	if *ticketFile != "" && (strings.TrimSpace(*classicPromptFile) != "" || *classicPromptStdin || strings.TrimSpace(*classicResumeCheckpoint) != "") {
		excludePIDs, pErr := parseExcludePIDs(*classicExcludePID, *classicExcludePIDs)
		if pErr != nil {
			logger.Error("parse exclude PIDs failed", "err", pErr)
			os.Exit(1)
		}
		resolvedPrompt, promptErr := loadClassicPrompt(*classicPromptFile, *classicPromptStdin)
		if promptErr != nil {
			logger.Error("load classic prompt failed", "err", promptErr)
			os.Exit(1)
		}
		if strings.TrimSpace(resolvedPrompt) == "" && strings.TrimSpace(*classicResumeCheckpoint) == "" {
			logger.Error("load classic prompt failed: empty task goal")
			os.Exit(1)
		}
		prefixOpts := classicPrefixCLIOpts{
			ConversationMode: *classicConversationMode,
			ReflectMode:      *classicReflectMode,
			MaxPrefixImages:  *classicMaxPrefixImages,
		}
		os.Exit(runClassicTask(logger, *configPath, *ticketFile, *classicTaskID, resolvedPrompt, "", *classicProvider, *classicEndpoint, *classicModel, *classicKeyEnv, *classicShareMode, *classicDisplayIDs, excludePIDs, *classicMaxSteps, *classicApprovalWait, *classicResumeCheckpoint, *classicUILang, nil, prefixOpts))
	}

	if *ticketFile != "" {
		var rawProp []byte
		switch {
		case *proposalFile == "-":
			var err error
			rawProp, err = io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
			if err != nil {
				logger.Error("read proposal from stdin failed", "err", err)
				os.Exit(1)
			}
		case *proposalFile != "":
			var err error
			rawProp, err = os.ReadFile(*proposalFile)
			if err != nil {
				logger.Error("read proposal file failed", "err", err)
				os.Exit(1)
			}
		default:
			logger.Error("-proposal-file (or -classic-prompt-file/-classic-prompt-stdin) is required when -ticket-file is set")
			os.Exit(1)
		}
		var prop domain.ActionProposal
		if err := json.Unmarshal(rawProp, &prop); err != nil {
			logger.Error("invalid proposal JSON", "err", err)
			os.Exit(1)
		}
		ticket, secret, err := ipc.ConsumeTicketFile(*ticketFile)
		if err != nil {
			logger.Error("consume runtime IPC ticket failed", "err", err)
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		client, err := ipc.Dial(ctx, ticket.SocketPath, ticket.PrincipalID, secret)
		clear(secret)
		if err != nil {
			logger.Error("dial broker IPC failed", "err", err)
			os.Exit(1)
		}
		defer func() { _ = client.Close() }()

		var leaseResp ipc.LeaseResponse
		if err := client.Call(ctx, ipc.MsgLeaseAcquire, ipc.LeaseRequest{SessionID: prop.SessionID}, &leaseResp); err != nil {
			logger.Error("acquire write lease failed", "err", err)
			os.Exit(1)
		}
		if prop.Epoch == 0 {
			prop.Epoch = leaseResp.Epoch
		}
		var propResp ipc.ProposalResponse
		if err := client.Call(ctx, ipc.MsgActionProposal, ipc.ProposalRequest{Proposal: prop}, &propResp); err != nil {
			relCtx, relCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = client.Call(relCtx, ipc.MsgLeaseRelease, ipc.LeaseRequest{}, nil)
			relCancel()
			logger.Error("proposal rejected", "err", err)
			os.Exit(1)
		}
		if propResp.Result.ChallengeID == "" {
			relCtx, relCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = client.Call(relCtx, ipc.MsgLeaseRelease, ipc.LeaseRequest{}, nil)
			relCancel()
		}
		_ = json.NewEncoder(os.Stdout).Encode(propResp.Result)
		return
	}

	epochs := domain.NewEpochController()
	sm := control.NewStateMachine(epochs.Current())
	budget := control.NewSessionBudget(control.DefaultQwenLimits())
	decider := decision.NewLocalDecider()
	parser := dsl.NewStreamingCommandParser(dsl.ModeTutorOnly)
	rec := telemetry.NewRecorder(256)

	cmds, err := parser.Feed("circle 640,360,40 blue id demo_btn\n")
	if err != nil {
		logger.Error("dsl parse failed", "err", err)
		os.Exit(1)
	}
	if err := budget.AllowPaidRequest(); err != nil {
		logger.Error("session budget check failed", "err", err)
		os.Exit(1)
	}
	obs := &domain.ObservationSnapshot{
		ObservationID: "init",
		SessionID:     "runtime-smoke",
		Epoch:         epochs.Current(),
		CapturedAt:    time.Now(),
		ActiveWindow: domain.WindowIdentity{
			WindowID:             "smoke-win",
			PID:                  os.Getpid(),
			ProcessStartUnixNano: 1,
			Integrity:            domain.IntegrityMedium,
		},
	}
	answers, err := decider.Decide(context.Background(), obs, []decision.Question{
		{Name: "risk", Kind: decision.KindPredicate, Instructions: "baseline check"},
	})
	if err != nil {
		logger.Error("baseline decision failed", "err", err)
		os.Exit(1)
	}
	if ans, ok := answers["risk"]; !ok || ans.Refusal != "" || ans.Err != nil {
		logger.Error("baseline decision returned invalid answer", "ok", ok)
		os.Exit(1)
	}
	rec.Log(telemetry.TraceContext{SessionID: "runtime-smoke", Epoch: epochs.Current()}, "runtime_ready", map[string]string{
		"control": string(sm.Snapshot().Control),
	})
	fmt.Fprintf(os.Stderr, "dive-runtime ok: epoch=%d parsed_annotations=%d\n", epochs.Current(), len(cmds))
}

func loadClassicPrompt(filePath string, fromStdin bool) (string, error) {
	const maxPromptBytes = 1 << 20
	if fromStdin {
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, maxPromptBytes+1))
		if err != nil {
			return "", err
		}
		if len(raw) > maxPromptBytes {
			return "", fmt.Errorf("classic prompt from stdin exceeds %d bytes", maxPromptBytes)
		}
		return strings.TrimSpace(string(raw)), nil
	}
	if strings.TrimSpace(filePath) != "" {
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return "", err
		}
		if len(raw) > maxPromptBytes {
			return "", fmt.Errorf("classic prompt file exceeds %d bytes", maxPromptBytes)
		}
		return strings.TrimSpace(string(raw)), nil
	}
	return "", nil
}
