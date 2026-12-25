package classic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/decision"
	"github.com/web-casa/divemakeup/internal/decision/grounding"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ports"
	"github.com/web-casa/divemakeup/internal/privacy"
	"github.com/web-casa/divemakeup/internal/telemetry"
)

const (
	defaultMaxSteps               = 15
	maxProgressStepBonus          = 10
	progressExtensionIncrement    = 2
	defaultMaxConsecutiveRefusals = 3
	maxAllowedRefusalLimit        = 5
	defaultUnchangedScreenLimit   = 3
	maxAllowedUnchangedLimit      = 5
	maxConsecutivePureWaits       = 2
	maxConsecutiveOscillations    = 2
	unchangedBucketDeltaThreshold = 8
	defaultInterStepSettleDelay   = 80 * time.Millisecond
	defaultPostScrollSettleDelay  = 170 * time.Millisecond
	postScrollMotionGuardWindow   = 1500 * time.Millisecond
	postScrollMotionGuardTimeout  = 120 * time.Millisecond
	postScrollMotionGuardInterval = 25 * time.Millisecond
	highMotionMeanBucketDelta     = 18
	highMotionMaxBucketDelta      = 36
	maxPlannerAXElements          = 48
	maxSchemaRepairRetries        = 2
	maxPreDispatchDriftRetries    = 2
	preDispatchDriftRetryDelay    = 250 * time.Millisecond
	outcomeSubmittedNoVisualDelta = "submitted_no_visual_delta"
	outcomeSubmittedSoftUnchanged = "submitted_soft_unchanged"
	unchangedLevel1AdvisoryText   = "Reflection [Level 1/3]: Interior screen appeared visually unchanged after the previous verified step; do NOT repeat the same coordinates — try inspect_roi (2x zoom), wait (for page load/animation), a keyboard shortcut, scrolling, verifying window focus, or ask the user for clarification."
	sameActionAdvisoryText        = "Reflection [Level 2/3]: Exact previous action produced zero screen change; DO NOT repeat the same click/scroll/key — try inspect_roi (2x zoom), wait (for loading/animation), a keyboard shortcut, scrolling, switching window focus, open_url/open_app, or ask clarify_question"
	oscillationReflectionHint     = "Reflection [Oscillation Detected]: Recent actions repeated in an A-A-A or A-B-A-B loop without completing the goal. DO NOT repeat the same coordinates or toggle between the same two actions; try inspect_roi (2x zoom), wait (for loading/animation), a keyboard shortcut, scrolling, or switching window focus."
	somPlannerJPEGQuality         = 88
)

var (
	// ErrCheckpointAmbiguousPending fails closed when resuming a checkpoint containing
	// any unverified submitted, pending, or unknown action step (Codex P0-3).
	ErrCheckpointAmbiguousPending = errors.New("classic: cannot resume checkpoint with pending, submitted-unverified, or unknown steps (fail-closed)")

	errEpochRevokedDuringCapture = errors.New("classic: execution epoch revoked during post-scroll settle guard")
)

// RunStatus classifies the terminal or paused state of a Classic Engine execution run.
type RunStatus string

const (
	RunCompleted                 RunStatus = "completed"
	RunPausedApproval            RunStatus = "paused_approval"
	RunPausedClarification       RunStatus = "paused_clarification"
	RunPausedConsecutiveRefusals RunStatus = "paused_consecutive_refusals"
	RunPausedUnchangedScreen     RunStatus = "paused_unchanged_screen"
	RunPausedUnverified          RunStatus = "paused_unverified"
	RunPausedMaxSteps            RunStatus = "paused_max_steps"
	RunPausedUnknown             RunStatus = "paused_unknown"
	RunPausedPrivacy             RunStatus = "paused_privacy_or_exclusion"
	RunPausedRejected            RunStatus = "paused_rejected"
	RunStoppedEpoch              RunStatus = "stopped_epoch"
	RunFailed                    RunStatus = "failed"
)

// CheckpointState captures a serializable, fail-closed execution checkpoint.
// ResumeFromCheckpoint refuses to resume whenever HasAmbiguousPending is true or any
// transcript step is unverified-submitted, pending, or unknown (Codex P0-3).
type CheckpointState struct {
	SchemaVersion          int              `json:"schema_version,omitempty"`
	TaskID                 string           `json:"task_id"`
	Prompt                 string           `json:"prompt"`
	NextSeq                int              `json:"next_seq"`
	Transcript             []StepTranscript `json:"transcript"`
	HasAmbiguousPending    bool             `json:"has_ambiguous_pending"`
	SafeToResume           bool             `json:"safe_to_resume"`
	ConsecutiveUnchanged   int              `json:"consecutive_unchanged,omitempty"`
	SameActionUnchanged    int              `json:"same_action_unchanged,omitempty"`
	LastUnchangedActionKey string           `json:"last_unchanged_action_key,omitempty"`
	AntiRepeatAdvisory     string           `json:"anti_repeat_advisory,omitempty"`
	LastOpenedBrowser      string           `json:"last_opened_browser,omitempty"`
	DoneRejections         int              `json:"done_rejections,omitempty"`
	ReflectorCalls         int              `json:"reflector_calls,omitempty"`
	VerifiedMutatingSteps  int              `json:"verified_mutating_steps,omitempty"`
	TotalImageBytesSent    int64            `json:"total_image_bytes_sent,omitempty"`
	UniqueImagesSent       int              `json:"unique_images_sent,omitempty"`
	ConversationMode       string           `json:"conversation_mode,omitempty"`
	ReflectMode            string           `json:"reflect_mode,omitempty"`
}

// ValidateForResume fails closed if checkpoint metadata is invalid, NextSeq regresses below
// any recorded step Seq, or any step has unknown/corrupt/unverified OS state (Codex P0-3, Pi Shard 2 P1-3).
func (c CheckpointState) ValidateForResume() error {
	if c.SchemaVersion < 0 || c.SchemaVersion > CheckpointSchemaVersion {
		return fmt.Errorf("classic: unsupported checkpoint schema_version %d", c.SchemaVersion)
	}
	if strings.TrimSpace(c.TaskID) == "" || strings.TrimSpace(c.Prompt) == "" || c.NextSeq < 1 {
		return errors.New("classic: invalid checkpoint metadata")
	}
	if c.HasAmbiguousPending || !c.SafeToResume {
		return ErrCheckpointAmbiguousPending
	}
	if c.ConsecutiveUnchanged < 0 || c.SameActionUnchanged < 0 {
		return ErrCheckpointAmbiguousPending
	}
	if c.DoneRejections < 0 || c.ReflectorCalls < 0 || c.VerifiedMutatingSteps < 0 ||
		c.TotalImageBytesSent < 0 || c.UniqueImagesSent < 0 {
		return ErrCheckpointAmbiguousPending
	}
	if cm := strings.ToLower(strings.TrimSpace(c.ConversationMode)); cm != "" &&
		cm != config.PlannerConversationPrefixCache && cm != config.PlannerConversationSingleTurn {
		return fmt.Errorf("classic: invalid checkpoint conversation_mode %q", c.ConversationMode)
	}
	if rm := strings.ToLower(strings.TrimSpace(c.ReflectMode)); rm != "" &&
		rm != config.PlannerReflectSmart && rm != config.PlannerReflectAlways && rm != config.PlannerReflectOff {
		return fmt.Errorf("classic: invalid checkpoint reflect_mode %q", c.ReflectMode)
	}
	maxSeq := 0
	for _, st := range c.Transcript {
		if st.Seq <= 0 || st.Seq <= maxSeq {
			return ErrCheckpointAmbiguousPending
		}
		maxSeq = st.Seq
		switch st.Outcome {
		case "verified":
			if !st.Verified {
				return ErrCheckpointAmbiguousPending
			}
		case "submitted":
			if !st.Verified {
				return ErrCheckpointAmbiguousPending
			}
		case outcomeSubmittedNoVisualDelta:
			// Completed Broker dispatch cleanly with valid post-action observation and zero visual delta;
			// never allow forged Verified=true or non-click ActionKind on a no-delta step.
			if st.Verified || !isDiscretePointerClick(domain.ActionKind(st.ActionKind)) {
				return ErrCheckpointAmbiguousPending
			}
		case outcomeSubmittedSoftUnchanged:
			// Scroll soft-unchanged step completed Broker dispatch with valid post-scroll observation
			// and no confirmed directional shift; strictly scroll-only and unverified.
			if st.Verified || domain.ActionKind(st.ActionKind) != domain.ActionScroll {
				return ErrCheckpointAmbiguousPending
			}
		case "rejected", "failed":
			// Safely unexecuted or definitively failed prior steps are non-ambiguous.
		default:
			// Fail closed on "unknown", "not_started", empty, or unrecognized/corrupt outcome values!
			return ErrCheckpointAmbiguousPending
		}
	}
	if maxSeq > 0 && c.NextSeq <= maxSeq {
		return ErrCheckpointAmbiguousPending
	}
	if len(c.Transcript) > 0 {
		lastOutcome := c.Transcript[len(c.Transcript)-1].Outcome
		if lastOutcome == outcomeSubmittedNoVisualDelta || lastOutcome == outcomeSubmittedSoftUnchanged {
			if c.ConsecutiveUnchanged < 1 || strings.TrimSpace(c.LastUnchangedActionKey) == "" {
				return ErrCheckpointAmbiguousPending
			}
		}
	}
	if strings.TrimSpace(c.LastOpenedBrowser) != "" {
		if _, err := domain.ValidateOpenURLBrowserTarget(c.LastOpenedBrowser, runtime.GOOS); err != nil {
			return fmt.Errorf("classic: invalid checkpoint last_opened_browser: %w", err)
		}
	}
	return nil
}

// PendingStepIntent is persisted BEFORE calling ActionProposer.Propose (Codex P0-2).
type PendingStepIntent struct {
	TaskID     string
	Seq        int
	ActionID   string
	Epoch      uint64
	ActionKind string
	Summary    string
}

// StepPersistence records step intents and post-dispatch verification status without coupling
// internal/engine/classic to internal/store or internal/broker (Codex P0-2 & P1-6).
type StepPersistence interface {
	RecordPendingStep(ctx context.Context, intent PendingStepIntent) error
	FinalizeStep(ctx context.Context, taskID, actionID string, outcome domain.Outcome, verified bool, latencyMS float64) error
}

// PostVerifier evaluates whether a freshly captured post-action observation confirms the intended
// effect of an OutcomeSubmitted OS action (Codex P0-2 & P1-1).
type PostVerifier func(ctx context.Context, before, after domain.ObservationSnapshot, act domain.Action) (verified bool, detail string)

// PostVerifyResult carries structured post-action verification outcome, optional async-resampled
// observation snapshot, and whether a single non-high-risk discrete pointer click may take the
// checkpoint-safe soft-unchanged recovery turn.
type PostVerifyResult struct {
	OK             bool
	SoftUnchanged  bool
	Detail         string
	LatestSnapshot *domain.ObservationSnapshot
}

// PostVerifierEx extends PostVerifier with structured async-resample snapshot return and
// soft-unchanged recovery signaling. When non-nil, PostVerifierEx takes precedence over PostVerifier.
type PostVerifierEx func(ctx context.Context, before, after domain.ObservationSnapshot, act domain.Action) PostVerifyResult

// FocusedContext carries non-sensitive focused control metadata and optional user-selected text.
// Password/secure controls and sensitive windows are excluded before populating this struct.
type FocusedContext struct {
	Role         string
	Name         string
	Bounds       domain.Rect
	SelectedText string
}

// Config configures a pure-Go Classic discrete observe->plan->propose->verify engine.
type Config struct {
	SessionID              string
	PrincipalID            string
	PrincipalRole          domain.PrincipalRole
	ShareMode              domain.ShareMode
	AuthorizedDisplayIDs   []string
	StartSeq               int // Optional starting logical step sequence (default 1; advances on explicit resume).
	MaxSteps               int
	MaxConsecutiveRefusals int // Circuit breaker for consecutive unsubmitted planner refusals (default 3, max 5).
	UnchangedScreenLimit   int // Pause after N consecutive verified steps with unchanged interior screen (default 2, max 5).
	Observer               ports.Observer
	Proposer               ports.ActionProposer
	Planner                Planner
	Decider                decision.Engine
	Steps                  StepPersistence
	PostVerifier           PostVerifier
	PostVerifierEx         PostVerifierEx
	ExclusionHealthy       func() bool
	Epochs                 *domain.EpochController
	EpochCheck             func(expectedEpoch uint64) bool // Optional remote broker epoch check (Codex P1-7).
	Clocks                 *telemetry.SixClockTracker
	GroundingMode          string
	VLMGrounder            grounding.VLMResolver
	AXElementsFn           func(ctx context.Context, pid int) []grounding.Element
	AXSnapshotFn           func(ctx context.Context, pid int) (elements []grounding.Element, truncated bool) // Preferred over AXElementsFn so Truncated propagates fail-closed (Pi Shard 2 P1-1).
	FocusedContextFn       func(ctx context.Context, pid int) *FocusedContext                                // Optional non-sensitive focused element & selected text reader.
	CursorPointFn          func() (domain.Point, bool)                                                       // Optional live read-only cursor position composited strictly onto the Planner JPEG copy.
	MaxImagesPerTask       int                                                                               // Optional per-task ceiling on screenshots passed to Planner (0 = unrestricted/planner-controlled).
	MaxImageBytesPerTask   int64                                                                             // Optional per-task byte ceiling on screenshots passed to Planner (0 = unrestricted/planner-controlled).
	Language               string                                                                            // Optional explicit UI output language code passed through to PlanRequest.Language.
	InterStepSettleDelay   time.Duration                                                                     // Default 80ms between micro-batch sub-actions after click/hotkey/focus_window/open_app/open_url; negative disables delay.
	PostScrollSettleDelay  time.Duration                                                                     // Default 170ms after ActionScroll before next capture; negative disables delay.
	AllowSensitiveTargets  bool                                                                              // Allows observing/driving sensitive/secure-input targets in unattended full_auto VM mode (lockscreens remain blocked).
	UserPointer            *domain.Point                                                                     // Optional cursor position captured at PTT start; injected strictly on StepSeq == 1 for deictic disambiguation.
	SkillGuidanceFn        func(activeWin domain.WindowIdentity, prompt string) string                       // Optional bounded non-authoritative built-in starter skill matcher.
	ConversationMode       string                                                                            // "" / "prefix_cache" (default) or "single_turn".
	ReflectMode            string                                                                            // "" / "smart" (default), "always", or "off".
	MaxInPrefixImages      int                                                                               // Default 2, clamped to [1, 6].
	PrefixMaxInputTokens   int                                                                               // Optional context token cap for prefix compaction (default DefaultPrefixMaxInputTokens).
	UserInstructions       string                                                                            // Optional task-static user instructions included verbatim in immutable prefix system prompt.
	WaitApproval           func(ctx context.Context, actionID string, expectedEpoch uint64) (domain.ActionResult, error)
	OnProgress             func(stage string, step int, detail string)
	OnStage                func(stage string, step int, detail string)
}

// RunResult summarizes a completed or safely paused Classic Engine run.
type RunResult struct {
	TaskID          string
	Status          RunStatus
	StepsRun        int
	Summary         string
	ClarifyQuestion string
	ChallengeID     string
	Detail          string
	Transcript      []StepTranscript
	Checkpoint      CheckpointState
	Metrics         *EngineMetrics `json:"metrics,omitempty"`
}

// Engine executes bounded discrete Computer Use loops strictly through SafetyBroker's
// ports.ActionProposer interface — NEVER holding direct OS input handles or SQLite handles.
type Engine struct {
	cfg            Config
	steerMu        sync.Mutex
	activePrompt   string
	goalVersion    int
	completedSteps []StepTranscript
}

// Steer updates the active goal mid-flight while preserving the list of already verified steps.
// Empty or whitespace-only instructions are ignored.
func (e *Engine) Steer(revisedInstruction string) {
	if e == nil {
		return
	}
	clean := strings.TrimSpace(revisedInstruction)
	if clean == "" {
		return
	}
	e.steerMu.Lock()
	e.activePrompt = clean
	e.goalVersion++
	e.steerMu.Unlock()
}

func (e *Engine) currentGoalSnapshot() (string, int) {
	if e == nil {
		return "", 1
	}
	e.steerMu.Lock()
	defer e.steerMu.Unlock()
	gv := e.goalVersion
	if gv <= 0 {
		gv = 1
	}
	return e.activePrompt, gv
}

func (e *Engine) currentGoalVersion() int {
	_, gv := e.currentGoalSnapshot()
	return gv
}

// ActivePrompt returns the current active task goal (reflecting any mid-flight Steer update).
func (e *Engine) ActivePrompt() string {
	p, _ := e.currentGoalSnapshot()
	return p
}

// CompletedStepsSummary returns a snapshot of all already verified steps preserved across steering.
func (e *Engine) CompletedStepsSummary() []StepTranscript {
	if e == nil {
		return nil
	}
	e.steerMu.Lock()
	defer e.steerMu.Unlock()
	return slices.Clone(e.completedSteps)
}

func (e *Engine) initSteerState(prompt string, priorTranscript []StepTranscript) {
	var verified []StepTranscript
	for _, st := range priorTranscript {
		if st.Verified || st.Outcome == "verified" {
			verified = append(verified, st)
		}
	}
	e.steerMu.Lock()
	e.activePrompt = strings.TrimSpace(prompt)
	e.goalVersion = 1
	e.completedSteps = verified
	e.steerMu.Unlock()
}

func (e *Engine) recordVerifiedStep(st StepTranscript) {
	e.steerMu.Lock()
	e.completedSteps = append(e.completedSteps, st)
	e.steerMu.Unlock()
}

// NewEngine validates required components and creates a fail-closed Classic Engine.
func NewEngine(cfg Config) (*Engine, error) {
	if strings.TrimSpace(cfg.SessionID) == "" {
		return nil, errors.New("classic: SessionID is required")
	}
	if cfg.Observer == nil {
		return nil, errors.New("classic: Observer is required")
	}
	if cfg.Proposer == nil {
		return nil, errors.New("classic: ActionProposer is required")
	}
	if cfg.Planner == nil {
		return nil, errors.New("classic: Planner is required")
	}
	if cfg.Decider == nil {
		cfg.Decider = decision.NewLocalDecider()
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = defaultMaxSteps
	}
	if cfg.MaxConsecutiveRefusals <= 0 {
		cfg.MaxConsecutiveRefusals = defaultMaxConsecutiveRefusals
	}
	if cfg.MaxConsecutiveRefusals > maxAllowedRefusalLimit {
		cfg.MaxConsecutiveRefusals = maxAllowedRefusalLimit
	}
	if cfg.UnchangedScreenLimit <= 0 {
		cfg.UnchangedScreenLimit = defaultUnchangedScreenLimit
	}
	if cfg.UnchangedScreenLimit > maxAllowedUnchangedLimit {
		cfg.UnchangedScreenLimit = maxAllowedUnchangedLimit
	}
	if cfg.StartSeq <= 0 {
		cfg.StartSeq = 1
	}
	if cfg.InterStepSettleDelay == 0 {
		cfg.InterStepSettleDelay = defaultInterStepSettleDelay
	} else if cfg.InterStepSettleDelay < 0 {
		cfg.InterStepSettleDelay = 0
	}
	if cfg.PostScrollSettleDelay == 0 {
		cfg.PostScrollSettleDelay = defaultPostScrollSettleDelay
	} else if cfg.PostScrollSettleDelay < 0 {
		cfg.PostScrollSettleDelay = 0
	}
	if cfg.PrincipalRole == "" {
		cfg.PrincipalRole = domain.RoleRuntime
	}
	return &Engine{cfg: cfg}, nil
}

func (e *Engine) emitProgress(stage string, step int, detail string) {
	clean := sanitizePlannerText(detail)
	if e.cfg.OnProgress != nil {
		e.cfg.OnProgress(stage, step, clean)
	}
	if e.cfg.OnStage != nil {
		e.cfg.OnStage(stage, step, clean)
	}
}

func (e *Engine) currentEpoch(fallback uint64) uint64 {
	if e.cfg.Epochs != nil {
		return e.cfg.Epochs.Current()
	}
	return fallback
}

func (e *Engine) epochValid(epoch uint64) bool {
	if e.cfg.Epochs != nil && !e.cfg.Epochs.IsValid(epoch) {
		return false
	}
	if e.cfg.EpochCheck != nil && !e.cfg.EpochCheck(epoch) {
		return false
	}
	return true
}

func (e *Engine) captureSafeObservation(ctx context.Context, epoch uint64) (domain.ObservationSnapshot, error) {
	// Codex P1-4 & P1-7: refuse capture/upload whenever ShareMode is disabled, display scope is empty
	// for pinned modes, or capture-side self-exclusion health is unverified.
	if e.cfg.ShareMode == domain.ShareDisabled {
		return domain.ObservationSnapshot{}, errors.New("classic: screen sharing disabled (fail-closed)")
	}
	if (e.cfg.ShareMode == domain.SharePinnedDisplay || e.cfg.ShareMode == domain.ShareExplicitDisplays) &&
		len(e.cfg.AuthorizedDisplayIDs) == 0 {
		return domain.ObservationSnapshot{}, errors.New("classic: authorized display IDs required for pinned/explicit share mode")
	}
	if e.cfg.ExclusionHealthy != nil && !e.cfg.ExclusionHealthy() {
		return domain.ObservationSnapshot{}, errors.New("classic: capture self-exclusion unverified (fail-closed)")
	}

	snap, err := e.cfg.Observer.Capture(ctx, ports.CaptureRequest{
		SessionID:            e.cfg.SessionID,
		Epoch:                epoch,
		ShareMode:            e.cfg.ShareMode,
		AuthorizedDisplayIDs: e.cfg.AuthorizedDisplayIDs,
	})
	if err != nil {
		return domain.ObservationSnapshot{}, err
	}
	// Re-check ExclusionHealthy after capture in case Capture updated the live exclusion state machine (ZCode P1-2).
	if e.cfg.ExclusionHealthy != nil && !e.cfg.ExclusionHealthy() {
		return domain.ObservationSnapshot{}, errors.New("classic: capture self-exclusion degraded during frame capture (fail-closed)")
	}
	// Never transmit self-polluted, secure-input, sensitive-app, or elevated/unknown UIPI observations to models.
	if snap.SelfPolluted {
		return domain.ObservationSnapshot{}, errors.New("classic: self-polluted capture frame blocked from model upload")
	}
	if domain.IsOSLockscreenWindow(snap.ActiveWindow) ||
		(!e.cfg.AllowSensitiveTargets && (snap.ActiveWindow.IsSecureInput || snap.ActiveWindow.SensitiveApp)) {
		return domain.ObservationSnapshot{}, errors.New("classic: sensitive app or secure input blocked from model upload " + formatSanitizedSurfaceDiag(snap.ActiveWindow))
	}
	if snap.ActiveWindow.Integrity == domain.IntegrityUnknown || snap.ActiveWindow.Integrity >= domain.IntegrityHigh {
		return domain.ObservationSnapshot{}, errors.New("classic: unknown or elevated UIPI target blocked from model upload " + formatSanitizedSurfaceDiag(snap.ActiveWindow))
	}
	return snap, nil
}

func sanitizeSurfaceDiagField(raw string, maxChars int) string {
	var b strings.Builder
	b.Grow(min(len(raw), maxChars))
	n := 0
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if n >= maxChars {
			break
		}
		b.WriteRune(r)
		n++
	}
	s := strings.TrimSpace(b.String())
	if s == "" {
		return "-"
	}
	return s
}

func formatSanitizedSurfaceDiag(win domain.WindowIdentity) string {
	return fmt.Sprintf("(os=%s app=%s window=%s pid=%d integrity=%d)",
		runtime.GOOS,
		sanitizeSurfaceDiagField(win.AppID, 48),
		sanitizeSurfaceDiagField(win.WindowID, 48),
		win.PID,
		int(win.Integrity),
	)
}

type resumeAntiRepeatState struct {
	consecutiveUnchanged   int
	sameActionUnchanged    int
	lastUnchangedActionKey string
	antiRepeatAdvisory     string
	lastOpenedBrowser      string
	doneRejections         int
	reflectorCalls         int
	verifiedMutatingSteps  int
	totalImageBytesSent    int64
	uniqueImagesSent       int
	cp                     CheckpointState
}

// Run executes up to cfg.MaxSteps bounded iterations for taskID starting at startEpoch.
// It NEVER auto-retries OutcomeSubmitted (without fresh verification), OutcomeUnknown,
// ApprovalRequired, persistence failures, or epoch revocations (Codex P0-2, P0-3, P1-2, P2-3).
func (e *Engine) Run(ctx context.Context, taskID, prompt string, startEpoch uint64) (RunResult, error) {
	return e.runInternal(ctx, taskID, prompt, startEpoch, e.cfg.StartSeq, nil, nil)
}

// ResumeFromCheckpoint validates cp fail-closed before resuming from cp.NextSeq with prior transcript.
// Any checkpoint with pending, submitted-unverified, or unknown steps is rejected with ErrCheckpointAmbiguousPending.
func (e *Engine) ResumeFromCheckpoint(ctx context.Context, cp CheckpointState, startEpoch uint64) (RunResult, error) {
	if err := cp.ValidateForResume(); err != nil {
		return RunResult{
			TaskID:     cp.TaskID,
			Status:     RunPausedUnknown,
			Detail:     err.Error(),
			Transcript: slices.Clone(cp.Transcript),
			Checkpoint: cp,
		}, err
	}
	rs := &resumeAntiRepeatState{
		consecutiveUnchanged:   cp.ConsecutiveUnchanged,
		sameActionUnchanged:    cp.SameActionUnchanged,
		lastUnchangedActionKey: cp.LastUnchangedActionKey,
		antiRepeatAdvisory:     cp.AntiRepeatAdvisory,
		lastOpenedBrowser:      cp.LastOpenedBrowser,
		doneRejections:         cp.DoneRejections,
		reflectorCalls:         cp.ReflectorCalls,
		verifiedMutatingSteps:  cp.VerifiedMutatingSteps,
		totalImageBytesSent:    cp.TotalImageBytesSent,
		uniqueImagesSent:       cp.UniqueImagesSent,
		cp:                     cp,
	}
	return e.runInternal(ctx, cp.TaskID, cp.Prompt, startEpoch, cp.NextSeq, cp.Transcript, rs)
}

func (e *Engine) runInternal(
	ctx context.Context,
	taskID, prompt string,
	startEpoch uint64,
	startSeq int,
	priorTranscript []StepTranscript,
	resumeState *resumeAntiRepeatState,
) (RunResult, error) {
	if strings.TrimSpace(taskID) == "" || strings.TrimSpace(prompt) == "" {
		return RunResult{TaskID: taskID, Status: RunFailed}, errors.New("classic: taskID and prompt are required")
	}
	if startEpoch == 0 {
		startEpoch = e.currentEpoch(1)
	}
	if startSeq <= 0 {
		startSeq = 1
	}
	res := RunResult{
		TaskID:     taskID,
		Transcript: slices.Clone(priorTranscript),
	}
	e.initSteerState(prompt, priorTranscript)
	lastPromptSeen, lastSeenGoalVer := e.currentGoalSnapshot()

	conversationMode := normalizeConversationMode(e.cfg.ConversationMode)
	reflectMode := normalizeReflectMode(e.cfg.ReflectMode)
	prefixPlanner, hasPrefixPlanner := e.cfg.Planner.(PrefixPlanner)
	usePrefix := conversationMode == config.PlannerConversationPrefixCache && hasPrefixPlanner
	metrics := &EngineMetrics{
		ConversationMode: conversationMode,
		ReflectMode:      reflectMode,
	}
	res.Metrics = metrics

	var prefixMem *SharedPrefixMemory
	var prefixTarget PlannerTargetKey
	var prevToolUseID string
	var prevToolTarget PlannerTargetKey
	goalAnchorText := buildGoalAnchorText(taskID, prompt, e.cfg.Language)
	doneRejections := 0
	extraDoneLoopMargin := 0
	lastReflectMutatingStep := 0
	uniqueImgOffset := 0
	uniqueImgHashes := make(map[[32]byte]struct{})
	plannerImagesSent := 0
	var plannerImageBytesSent int64
	taskStartMono := time.Now()
	var lastPlannerRTTMS int64
	var hasHeldInput bool
	var lastLandingPt *domain.Point
	var lastLandingWinID string
	var nextWaitMotionJPEG []byte
	var pendingHistExtraImg []byte

	if resumeState != nil {
		doneRejections = resumeState.doneRejections
		metrics.ReflectorCalls = resumeState.reflectorCalls
		metrics.VerifiedMutatingSteps = resumeState.verifiedMutatingSteps
		metrics.TotalImageBytesSent = resumeState.totalImageBytesSent
		plannerImageBytesSent = resumeState.totalImageBytesSent
		uniqueImgOffset = resumeState.uniqueImagesSent
		metrics.UniqueImagesSent = uniqueImgOffset
		plannerImagesSent = uniqueImgOffset
		lastReflectMutatingStep = resumeState.verifiedMutatingSteps
		goalAnchorText = buildGoalAnchorText(resumeState.cp.TaskID, resumeState.cp.Prompt, e.cfg.Language)
	}
	if usePrefix {
		prefixTarget = normalizePlannerTargetKey(prefixPlanner.TargetKey())
		sysPrompt := ImmutablePrefixSystemPrompt(config.FormatUserInstructionsPromptSection(e.cfg.UserInstructions))
		prefixMem = NewSharedPrefixMemory(sysPrompt, PrefixMemoryConfig{
			MaxInputTokens:    e.cfg.PrefixMaxInputTokens,
			MaxInPrefixImages: e.cfg.MaxInPrefixImages,
			Protocol:          prefixTarget.Protocol,
		})
		if resumeState != nil {
			for _, rt := range buildResumeColdStartTurns(resumeState.cp, e.cfg.Language) {
				prefixMem.AppendTurn(rt, false)
			}
		} else {
			prefixMem.AppendTurn(PrefixTurn{
				Role:        PrefixRoleUser,
				Kind:        TurnKindGoalAnchor,
				GoalVersion: lastSeenGoalVer,
				Pinned:      true,
				Text:        goalAnchorText,
			}, false)
		}
		metrics.PrefixEpoch = prefixMem.PrefixEpoch()
	}
	syncMetrics := func() {
		if prefixMem != nil {
			metrics.PrefixCompactions = prefixMem.CompactionEvents()
			metrics.PrefixEpoch = prefixMem.PrefixEpoch()
		} else {
			metrics.UniqueImagesSent = plannerImagesSent
			metrics.TotalImageBytesSent = plannerImageBytesSent
		}
		res.Metrics = metrics
	}
	trackUniqueFrame := func(raw []byte) {
		if len(raw) == 0 {
			return
		}
		h := sha256.Sum256(raw)
		if _, exists := uniqueImgHashes[h]; !exists {
			uniqueImgHashes[h] = struct{}{}
			metrics.UniqueImagesSent = uniqueImgOffset + len(uniqueImgHashes)
			plannerImagesSent = metrics.UniqueImagesSent
		}
	}
	handleTargetSwitch := func(actualTarget PlannerTargetKey) {
		nt := normalizePlannerTargetKey(actualTarget)
		if nt.IsZero() {
			return
		}
		if !prefixTarget.IsZero() && !nt.Equal(prefixTarget) {
			if usePrefix && prefixMem != nil {
				prefixMem.ResetToColdSummary(goalAnchorText)
				prefixMem.SetProtocol(nt.Protocol)
			}
			prevToolUseID = ""
			prevToolTarget = PlannerTargetKey{}
			syncMetrics()
		}
		prefixTarget = nt
	}
	enforceWireImageBudget := func(curOmit bool, activeRawBytes int64) (bool, bool) {
		if curOmit {
			if usePrefix && prefixMem != nil {
				prefixMem.StripHistoricalImages()
				syncMetrics()
			}
			return true, false
		}
		if e.cfg.MaxImageBytesPerTask <= 0 {
			return false, false
		}
		activeB64 := base64EncodedBytes(activeRawBytes)
		var histB64 int64
		if usePrefix && prefixMem != nil {
			histB64 = prefixMem.InPrefixBase64ImageBytes()
		}
		if plannerImageBytesSent+histB64+activeB64 <= e.cfg.MaxImageBytesPerTask {
			return false, false
		}
		if usePrefix && prefixMem != nil && histB64 > 0 {
			prefixMem.StripHistoricalImages()
			syncMetrics()
			if plannerImageBytesSent+activeB64 <= e.cfg.MaxImageBytesPerTask {
				return false, false
			}
		}
		return true, true
	}
	calcRemainingImageBytes := func() int64 {
		if e.cfg.MaxImageBytesPerTask <= 0 {
			return 0
		}
		rem := e.cfg.MaxImageBytesPerTask - plannerImageBytesSent
		if rem <= 0 {
			return -1
		}
		return rem
	}
	recordMetaForCall := func(meta PrefixCallMeta, callErr error, activeImg []byte, omitScreenshot bool, extraImgs ...[]byte) {
		hasUsageOrWire := callErr == nil || meta.PromptTokens > 0 || meta.OutputTokens > 0 || meta.WireImageBytes > 0 || meta.ImagesInWire > 0
		if !hasUsageOrWire {
			return
		}
		recordPrefixCallMeta(metrics, meta)
		plannerImageBytesSent = metrics.TotalImageBytesSent
		if !omitScreenshot && len(activeImg) > 0 && (meta.ImagesInWire > 0 || (callErr == nil && meta.WireImageBytes > 0)) {
			trackUniqueFrame(activeImg)
			if meta.ImagesInWire >= 2 {
				for _, ei := range extraImgs {
					if len(ei) > 0 {
						trackUniqueFrame(ei)
					}
				}
			}
		}
		if !meta.Target.IsZero() {
			handleTargetSwitch(meta.Target)
		}
	}
	syncGoalUpdateSnapshot := func(snapPrompt string, snapGoalVer int) (changed bool, curPrompt string, curGoalVer int) {
		curPrompt = snapPrompt
		if curPrompt == "" {
			curPrompt = prompt
		}
		curGoalVer = snapGoalVer
		if curGoalVer != lastSeenGoalVer || curPrompt != lastPromptSeen {
			changed = true
			if usePrefix && prefixMem != nil {
				prefixMem.AppendGoalUpdate(curGoalVer, curPrompt)
				syncMetrics()
			}
			doneRejections = 0
			lastSeenGoalVer = curGoalVer
			lastPromptSeen = curPrompt
		}
		return changed, curPrompt, curGoalVer
	}
	syncGoalUpdate := func() (changed bool, curPrompt string, curGoalVer int) {
		snapPrompt, snapGoalVer := e.currentGoalSnapshot()
		return syncGoalUpdateSnapshot(snapPrompt, snapGoalVer)
	}

	consecutiveRefusals := 0
	consecutiveDriftRetries := 0
	consecutiveUnchanged := 0
	sameActionUnchanged := 0
	lastUnchangedActionKey := ""
	advisoryHint := ""
	textInterruptNotePending := ""
	softUnchangedAntiRepeatActive := false
	lastOpenedBrowser := ""
	if resumeState != nil {
		consecutiveUnchanged = resumeState.consecutiveUnchanged
		sameActionUnchanged = resumeState.sameActionUnchanged
		lastUnchangedActionKey = resumeState.lastUnchangedActionKey
		advisoryHint = resumeState.antiRepeatAdvisory
		if strings.TrimSpace(resumeState.lastOpenedBrowser) != "" {
			if b, err := domain.ValidateOpenURLBrowserTarget(resumeState.lastOpenedBrowser, runtime.GOOS); err == nil {
				lastOpenedBrowser = b
			}
		}
		if consecutiveUnchanged > 0 && strings.TrimSpace(lastUnchangedActionKey) != "" &&
			((len(priorTranscript) > 0 && priorTranscript[len(priorTranscript)-1].Outcome == outcomeSubmittedNoVisualDelta) ||
				strings.TrimSpace(advisoryHint) != "") {
			softUnchangedAntiRepeatActive = true
		}
	}

	commitOpenedBrowser := func(act domain.Action, explicitBrowser string) {
		switch act.Kind {
		case domain.ActionOpenApp:
			if b, err := domain.ValidateOpenURLBrowserTarget(act.Text, runtime.GOOS); err == nil {
				lastOpenedBrowser = b
			}
		case domain.ActionOpenURL:
			if explicitBrowser != "" {
				lastOpenedBrowser = explicitBrowser
			}
		}
	}

	nextSeq := startSeq
	buildCheckpoint := func(ambiguous bool, safe bool) CheckpointState {
		syncMetrics()
		curPrompt, _ := e.currentGoalSnapshot()
		if curPrompt == "" {
			curPrompt = prompt
		}
		return CheckpointState{
			SchemaVersion:          CheckpointSchemaVersion,
			TaskID:                 taskID,
			Prompt:                 curPrompt,
			NextSeq:                nextSeq,
			Transcript:             slices.Clone(res.Transcript),
			HasAmbiguousPending:    ambiguous,
			SafeToResume:           safe && !ambiguous,
			ConsecutiveUnchanged:   consecutiveUnchanged,
			SameActionUnchanged:    sameActionUnchanged,
			LastUnchangedActionKey: lastUnchangedActionKey,
			AntiRepeatAdvisory:     advisoryHint,
			LastOpenedBrowser:      lastOpenedBrowser,
			DoneRejections:         doneRejections,
			ReflectorCalls:         metrics.ReflectorCalls,
			VerifiedMutatingSteps:  metrics.VerifiedMutatingSteps,
			TotalImageBytesSent:    metrics.TotalImageBytesSent,
			UniqueImagesSent:       metrics.UniqueImagesSent,
			ConversationMode:       conversationMode,
			ReflectMode:            reflectMode,
		}
	}

	// Zero-LLM desktop micro-command fast-path on fresh task start.
	// If a speculative open_app micro-command fails strictly because no local desktop application
	// with that name is installed (zero OS side effects), fall back seamlessly to either its known
	// hybrid web URL or the full Classic LLM Planner loop instead of aborting at step 1/12.
	stepCeiling := e.cfg.MaxSteps
	if len(priorTranscript) == 0 && startSeq == 1 {
		if microAct, doneSummary, ok := MatchDesktopMicroCommand(prompt, runtime.GOOS); ok {
			microRes, fallbackToPlanner, microErr := e.runMicroCommandFastPath(ctx, taskID, prompt, startEpoch, startSeq, microAct, doneSummary, &res, &nextSeq, buildCheckpoint, commitOpenedBrowser)
			if !fallbackToPlanner {
				return microRes, microErr
			}
			startSeq = nextSeq
			stepCeiling = e.cfg.MaxSteps + res.StepsRun
			advisoryHint = fmt.Sprintf(
				"Local desktop application %q is not installed on this computer; fulfill the user's goal via open_url (if %q is a website or web service) or another appropriate desktop action instead of open_app.",
				microAct.Text,
				microAct.Text,
			)
		} else if hoverTarget, hoverHint, ok := MatchHoverTargetCommand(prompt); ok && (e.cfg.AXSnapshotFn != nil || e.cfg.AXElementsFn != nil) {
			if hoverRes, handled, hoverErr := e.tryRunAXHoverFastPath(ctx, taskID, prompt, startEpoch, startSeq, hoverTarget, hoverHint, &res, &nextSeq, buildCheckpoint, commitOpenedBrowser); handled {
				return hoverRes, hoverErr
			}
		}
	}
	var lastProgressDigest screenPerceptualDigest
	var hasLastProgressDigest bool
	var hasLastProgressBaseline bool
	var lastProgressWindowID string
	var lastProgressWindowTitle string
	var lastProgressTargetRev uint64
	updateProgressBaseline := func(snap domain.ObservationSnapshot) {
		hasLastProgressBaseline = true
		lastProgressWindowID = snap.ActiveWindow.WindowID
		lastProgressWindowTitle = snap.ActiveWindow.Title
		lastProgressTargetRev = snap.TargetRevision
		if len(snap.EncodedJPEG) > 0 {
			lastProgressDigest = computeInteriorPerceptualDigest(snap.EncodedJPEG)
			hasLastProgressDigest = true
		} else {
			hasLastProgressDigest = false
		}
	}
	hasObservedChangeFromBaseline := func(snap domain.ObservationSnapshot) bool {
		if !hasLastProgressBaseline {
			return false
		}
		if snap.ActiveWindow.WindowID != lastProgressWindowID ||
			snap.ActiveWindow.Title != lastProgressWindowTitle ||
			snap.TargetRevision != lastProgressTargetRev {
			return true
		}
		if len(snap.EncodedJPEG) > 0 && hasLastProgressDigest {
			return !computeInteriorPerceptualDigest(snap.EncodedJPEG).unchangedFrom(lastProgressDigest)
		}
		return false
	}
	hasObservedChangeBetween := func(a, b domain.ObservationSnapshot) bool {
		if b.ActiveWindow.WindowID != a.ActiveWindow.WindowID ||
			b.ActiveWindow.Title != a.ActiveWindow.Title ||
			b.ActiveWindow.Bounds != a.ActiveWindow.Bounds ||
			b.TargetRevision != a.TargetRevision ||
			b.DisplayRevision != a.DisplayRevision {
			return true
		}
		if len(a.EncodedJPEG) > 0 && len(b.EncodedJPEG) > 0 {
			return !computeInteriorPerceptualDigest(b.EncodedJPEG).unchangedFrom(computeInteriorPerceptualDigest(a.EncodedJPEG))
		}
		return false
	}
	baseStepCeiling := stepCeiling
	maxExtendedCeiling := baseStepCeiling + maxProgressStepBonus
	progressExtensions := 0
	lastActionUnconfirmedHighRisk := false
	lastStepWasVerifiedProgress := false
	type verifiedScreenBaseline struct {
		digest      screenPerceptualDigest
		windowID    string
		windowTitle string
		actionKey   string
	}
	consecutiveWaits := 0
	var pendingWaitBaseline *verifiedScreenBaseline
	recentActionKeys := make([]string, 0, 8)
	oscillating := false
	consecutiveOscillations := 0
	recordActionForOscillation := func(key string, allowAAARepeat bool) int {
		prevConsec := consecutiveOscillations
		if strings.TrimSpace(key) == "" {
			return prevConsec
		}
		if len(recentActionKeys) >= 8 {
			copy(recentActionKeys, recentActionKeys[1:])
			recentActionKeys = recentActionKeys[:7]
		}
		recentActionKeys = append(recentActionKeys, key)
		oscillating = isActionOscillatingWithMode(recentActionKeys, allowAAARepeat)
		if oscillating {
			consecutiveOscillations++
		} else {
			consecutiveOscillations = 0
		}
		return prevConsec
	}
	clearOscillationHistory := func() {
		recentActionKeys = recentActionKeys[:0]
		oscillating = false
		consecutiveOscillations = 0
	}
	appendAdvisoryIfMissing := func(cur, next string) string {
		if next == "" || strings.Contains(cur, next) {
			return cur
		}
		if cur == "" {
			return next
		}
		return cur + " " + next
	}

	var pendingVerifiedBefore *verifiedScreenBaseline
	evaluateUnchanged := func(prevBaseline verifiedScreenBaseline, curObs domain.ObservationSnapshot) (shouldPause bool, detail string) {
		sameWindow := curObs.ActiveWindow.WindowID == prevBaseline.windowID &&
			curObs.ActiveWindow.Title == prevBaseline.windowTitle
		if len(curObs.EncodedJPEG) == 0 {
			consecutiveUnchanged = 0
			sameActionUnchanged = 0
			lastUnchangedActionKey = ""
			advisoryHint = textInterruptNotePending
			softUnchangedAntiRepeatActive = false
			return false, ""
		}
		curDigest := computeInteriorPerceptualDigest(curObs.EncodedJPEG)
		if !(sameWindow && curDigest.unchangedFrom(prevBaseline.digest)) {
			consecutiveUnchanged = 0
			sameActionUnchanged = 0
			lastUnchangedActionKey = ""
			advisoryHint = textInterruptNotePending
			softUnchangedAntiRepeatActive = false
			return false, ""
		}
		consecutiveUnchanged++
		if prevBaseline.actionKey != "" && lastUnchangedActionKey == prevBaseline.actionKey {
			sameActionUnchanged++
			if sameActionUnchanged >= 2 {
				return true, fmt.Sprintf("exact same action produced zero screen change across %d repeats", sameActionUnchanged)
			}
			advisoryHint = appendAdvisoryIfMissing(sameActionAdvisoryText, textInterruptNotePending)
		} else {
			sameActionUnchanged = 0
			lastUnchangedActionKey = prevBaseline.actionKey
			if consecutiveUnchanged >= 2 {
				advisoryHint = appendAdvisoryIfMissing(sameActionAdvisoryText, textInterruptNotePending)
			} else {
				advisoryHint = appendAdvisoryIfMissing(unchangedLevel1AdvisoryText, textInterruptNotePending)
			}
		}
		if consecutiveUnchanged >= e.cfg.UnchangedScreenLimit {
			return true, fmt.Sprintf("interior screen unchanged across %d consecutive verified steps", consecutiveUnchanged)
		}
		return false, ""
	}
	type reflectStatus uint8
	const (
		reflectStatusOK reflectStatus = iota
		reflectStatusDegraded
		reflectStatusStaleGoal
		reflectStatusEpochLost
		reflectStatusCanceled
	)
	runReflect := func(trigger string, obs domain.ObservationSnapshot, stepSeq int, baseOmit bool) (ReflectDecision, reflectStatus) {
		if !usePrefix || prefixMem == nil || reflectMode == config.PlannerReflectOff {
			return ReflectDecision{}, reflectStatusDegraded
		}
		if err := ctx.Err(); err != nil {
			return ReflectDecision{}, reflectStatusCanceled
		}
		if !e.epochValid(startEpoch) {
			return ReflectDecision{}, reflectStatusEpochLost
		}
		curPrompt, preGoalVer := e.currentGoalSnapshot()
		if curPrompt == "" {
			curPrompt = prompt
		}
		e.emitProgress("reflecting", stepSeq, trigger)

		reflectObs := obs
		reflectOmit := baseOmit
		if reflectOmit {
			reflectObs.EncodedJPEG = nil
		}
		if !reflectOmit && len(reflectObs.EncodedJPEG) > 0 && e.cfg.MaxImagesPerTask > 0 && plannerImagesSent >= e.cfg.MaxImagesPerTask {
			reflectOmit = true
			reflectObs.EncodedJPEG = nil
		}
		if reflectOmit {
			prefixMem.StripHistoricalImages()
			syncMetrics()
		}
		nextImgBytes, nextImgW, nextImgH := 0, 0, 0
		if !reflectOmit && len(reflectObs.EncodedJPEG) > 0 {
			nextImgBytes = len(reflectObs.EncodedJPEG)
			if cfg, decErr := jpeg.DecodeConfig(bytes.NewReader(reflectObs.EncodedJPEG)); decErr == nil && cfg.Width > 0 && cfg.Height > 0 {
				nextImgW, nextImgH = cfg.Width, cfg.Height
			}
		}
		prefixMem.CompactIfNeeded(nextImgBytes, nextImgW, nextImgH, false)
		reflectOmit, _ = enforceWireImageBudget(reflectOmit, int64(len(reflectObs.EncodedJPEG)))
		if reflectOmit {
			reflectObs.EncodedJPEG = nil
		}
		syncMetrics()

		metrics.ReflectorCalls++
		rDec, rMeta, rErr := prefixPlanner.ReflectWithPrefix(ctx, PrefixReflectRequest{
			TaskID:         taskID,
			Prompt:         curPrompt,
			Language:       e.cfg.Language,
			StepSeq:        stepSeq,
			SystemPrompt:   prefixMem.SystemPrompt(),
			PrefixTurns:    prefixMem.SnapshotTurns(),
			TargetKey:      prefixTarget,
			PrefixEpoch:    prefixMem.PrefixEpoch(),
			GoalVersion:    preGoalVer,
			TriggerReason:  trigger,
			Observation:    reflectObs,
			OmitScreenshot: reflectOmit,
			History:        slices.Clone(res.Transcript),
		})
		recordMetaForCall(rMeta, rErr, reflectObs.EncodedJPEG, reflectOmit)
		if ctx.Err() != nil {
			return ReflectDecision{}, reflectStatusCanceled
		}
		if !e.epochValid(startEpoch) {
			return ReflectDecision{}, reflectStatusEpochLost
		}
		if _, postGoalVer := e.currentGoalSnapshot(); postGoalVer != preGoalVer {
			return ReflectDecision{}, reflectStatusStaleGoal
		}
		if rErr != nil {
			if errors.Is(rErr, ErrReflectTimeout) {
				metrics.ReflectorTimeouts++
			} else {
				metrics.ReflectorErrors++
			}
			return ReflectDecision{}, reflectStatusDegraded
		}
		return rDec, reflectStatusOK
	}

	commitTurnPair := func(
		turnSeq int,
		turnGoalVer int,
		userText string,
		userImg []byte,
		isSens bool,
		isZoomCrop bool,
		usedTarget PlannerTargetKey,
		assistantDec PlanDecision,
		assistantMeta PrefixCallMeta,
		assistantSummary string,
		turnOutcome string,
		turnVerified bool,
	) {
		if !usePrefix || prefixMem == nil {
			return
		}
		var uProto *ProtocolPayload
		if prevToolUseID != "" && !usedTarget.IsZero() && prevToolTarget.Equal(usedTarget) {
			uProto = &ProtocolPayload{
				Target:          normalizePlannerTargetKey(usedTarget),
				ToolResultForID: prevToolUseID,
			}
		}
		histUserText := userText
		extraImg := pendingHistExtraImg
		pendingHistExtraImg = nil
		if isSens {
			// Full sensitive-target redaction: strip window title, AX tree, focused/selected text, and JPEG.
			histUserText = fmt.Sprintf("[Step #%d: sensitive target frame and screen context omitted from conversation history]", turnSeq)
			userImg = nil
			extraImg = nil
		} else if isZoomCrop {
			if assistantDec.RecallStep > 0 {
				histUserText = histUserText + "\n[recall_step archived screenshot used transiently and omitted from history]"
			} else {
				histUserText = histUserText + "\n[inspect_roi 2x zoom crop used transiently and omitted from history]"
			}
			userImg = nil
			extraImg = nil
		} else if len(userImg) == 0 {
			extraImg = nil
		}
		prefixMem.AppendTurn(PrefixTurn{
			Role:             PrefixRoleUser,
			Kind:             TurnKindFastAct,
			Seq:              turnSeq,
			GoalVersion:      turnGoalVer,
			Text:             histUserText,
			ImageJPEG:        userImg,
			ExtraImageJPEG:   extraImg,
			Outcome:          turnOutcome,
			Verified:         turnVerified,
			SensitiveBlocked: isSens,
			AnchorImage:      !isSens && !isZoomCrop && len(userImg) > 0 && turnSeq > 1 && turnVerified && sanitizeWorkingMemoryNote(assistantDec.WorkingMemory) != "" && prefixMem.Config().MaxInPrefixImages >= 3,
			Protocol:         uProto,
		}, isSens)
		var aProto *ProtocolPayload
		aText := sanitizePlannerText(assistantSummary)
		if isSens {
			nt := normalizePlannerTargetKey(usedTarget)
			aText = "[redacted: sensitive target]"
			if !nt.IsZero() {
				if isAnthropicProtocol(nt.Protocol) {
					redactedBlocks, tid, tname := redactAnthropicBlocksForSensitiveTarget(assistantMeta.AnthropicBlocksRaw, assistantDec.ExtraContent)
					aProto = &ProtocolPayload{
						Target:             nt,
						AnthropicBlocksRaw: redactedBlocks,
						ToolUseID:          tid,
						ToolName:           tname,
					}
				} else {
					aProto = &ProtocolPayload{
						Target:           nt,
						RawAssistantText: `{"note":"step executed on sensitive target; details omitted from history"}`,
					}
				}
			}
		} else {
			aProto = buildAssistantProtocolPayload(usedTarget, assistantDec, assistantMeta)
		}
		prefixMem.AppendTurn(PrefixTurn{
			Role:        PrefixRoleAssistant,
			Kind:        TurnKindFastAct,
			Seq:         turnSeq,
			GoalVersion: turnGoalVer,
			Text:        aText,
			Outcome:     turnOutcome,
			Verified:    turnVerified,
			Protocol:    aProto,
		}, false)
		if aProto != nil && aProto.ToolUseID != "" {
			prevToolUseID = aProto.ToolUseID
			prevToolTarget = normalizePlannerTargetKey(usedTarget)
		} else {
			prevToolUseID = ""
			prevToolTarget = PlannerTargetKey{}
		}
		syncMetrics()
	}

	appendReflectTurn := func(turnSeq, turnGoalVer int, adv string) {
		if !usePrefix || prefixMem == nil || strings.TrimSpace(adv) == "" {
			return
		}
		prefixMem.AppendTurn(PrefixTurn{
			Role:        PrefixRoleUser,
			Kind:        TurnKindReflect,
			Seq:         turnSeq,
			GoalVersion: turnGoalVer,
			Text:        adv,
		}, false)
		syncMetrics()
	}

	type pendingInspectState struct {
		jpeg        []byte
		transform   grounding.ZoomTransform
		windowID    string
		displayRev  uint64
		targetRev   uint64
		frameDigest screenPerceptualDigest
		cropRect    domain.Rect
		fullW       int
		fullH       int
		roiDigest   string
	}
	type recallFrameRecord struct {
		seq  int
		jpeg []byte
	}
	const maxRecallFrames = 12
	var recallHistory []recallFrameRecord
	defer func() {
		for i := range recallHistory {
			clear(recallHistory[i].jpeg)
			recallHistory[i].jpeg = nil
		}
		recallHistory = nil
	}()
	recordRecallFrame := func(frameSeq int, img []byte) {
		if frameSeq <= 0 || len(img) == 0 {
			return
		}
		cp := bytes.Clone(img)
		for i := range recallHistory {
			if recallHistory[i].seq == frameSeq {
				clear(recallHistory[i].jpeg)
				recallHistory[i].jpeg = cp
				return
			}
		}
		if len(recallHistory) >= maxRecallFrames {
			clear(recallHistory[0].jpeg)
			recallHistory[0].jpeg = nil
			recallHistory = append([]recallFrameRecord(nil), recallHistory[1:]...)
		}
		recallHistory = append(recallHistory, recallFrameRecord{seq: frameSeq, jpeg: cp})
	}
	findRecallFrame := func(targetSeq int) (recallFrameRecord, bool) {
		for i := len(recallHistory) - 1; i >= 0; i-- {
			if recallHistory[i].seq == targetSeq {
				return recallHistory[i], true
			}
		}
		return recallFrameRecord{}, false
	}
	var pendingRecall *recallFrameRecord
	var latestWorkingMemory string
	var pendingInspect *pendingInspectState
	var lastScrollOrHighMotionAt time.Time
	var lastObservedDigest *screenPerceptualDigest

	// Track logical action sequence independently from unsubmitted planner refusals so refusals
	// neither create actionID gaps nor inflate StepsRun (Pi Shard 2 P2-6).
	seq := startSeq
	maxLoopTurns := stepCeiling + e.cfg.MaxConsecutiveRefusals
	for turn := 0; turn < maxLoopTurns && res.StepsRun < stepCeiling; turn++ {
		nextSeq = seq
		if err := ctx.Err(); err != nil {
			res.Status = RunStoppedEpoch
			res.Detail = err.Error()
			res.Checkpoint = buildCheckpoint(false, true)
			return res, err
		}
		if !e.epochValid(startEpoch) {
			res.Status = RunStoppedEpoch
			res.Detail = "execution epoch revoked before observation"
			res.Checkpoint = buildCheckpoint(false, true)
			return res, nil
		}

		// 1. Privacy & ExclusionHealth gated observation with bounded <=120ms post-scroll/high-motion settle guard.
		tObs := time.Now()
		before, err := e.capturePlannerObservation(ctx, startEpoch, lastScrollOrHighMotionAt)
		if e.cfg.Clocks != nil {
			e.cfg.Clocks.Record(telemetry.ClockObs, time.Since(tObs))
		}
		if err != nil {
			if errors.Is(err, errEpochRevokedDuringCapture) || !e.epochValid(startEpoch) {
				res.Status = RunStoppedEpoch
			} else {
				res.Status = RunPausedPrivacy
			}
			res.Detail = err.Error()
			res.Checkpoint = buildCheckpoint(false, true)
			return res, err
		}
		if before.ObservationID == "" {
			before.ObservationID = fmt.Sprintf("%s-obs-%03d", taskID, seq)
		}
		frameCapturedMS := max(time.Since(taskStartMono).Milliseconds(), 0)
		activeWaitMotionJPEG := nextWaitMotionJPEG
		nextWaitMotionJPEG = nil
		pendingHistExtraImg = nil
		if len(before.EncodedJPEG) > 0 {
			curObsDigest := computeInteriorPerceptualDigest(before.EncodedJPEG)
			if lastObservedDigest != nil && isHighMotionFrameDelta(*lastObservedDigest, curObsDigest) {
				lastScrollOrHighMotionAt = time.Now()
			}
			dgCopy := curObsDigest
			lastObservedDigest = &dgCopy
		}

		// Reset consecutive pure-wait tracking when the screen genuinely changes across waits.
		if pendingWaitBaseline != nil {
			if len(before.EncodedJPEG) == 0 {
				consecutiveWaits = 0
				pendingWaitBaseline = nil
			} else {
				sameWaitWin := before.ActiveWindow.WindowID == pendingWaitBaseline.windowID &&
					before.ActiveWindow.Title == pendingWaitBaseline.windowTitle
				curWaitDigest := computeInteriorPerceptualDigest(before.EncodedJPEG)
				if !(sameWaitWin && curWaitDigest.unchangedFrom(pendingWaitBaseline.digest)) {
					consecutiveWaits = 0
					pendingWaitBaseline = nil
					consecutiveUnchanged = 0
					sameActionUnchanged = 0
					lastUnchangedActionKey = ""
					softUnchangedAntiRepeatActive = false
					clearOscillationHistory()
					advisoryHint = textInterruptNotePending
				}
			}
		}

		// Compare interior-masked perceptual screen change AND active window ID/title ONCE per
		// verified step/batch; always clear pendingVerifiedBefore so frameless turns never compare
		// stale digests across gaps (Pi Shard 2 P2-5).
		prevBaseline := pendingVerifiedBefore
		pendingVerifiedBefore = nil
		if prevBaseline != nil {
			if shouldPause, detail := evaluateUnchanged(*prevBaseline, before); shouldPause {
				if usePrefix && reflectMode != config.PlannerReflectOff {
					rDec, rStatus := runReflect("unchanged_or_oscillation", before, seq, false)
					switch rStatus {
					case reflectStatusCanceled:
						res.Status = RunStoppedEpoch
						res.Detail = ctx.Err().Error()
						res.Checkpoint = buildCheckpoint(false, true)
						return res, ctx.Err()
					case reflectStatusEpochLost:
						res.Status = RunStoppedEpoch
						res.Detail = "execution epoch revoked during reflection"
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					case reflectStatusStaleGoal:
						syncGoalUpdate()
						consecutiveUnchanged = 0
						sameActionUnchanged = 0
						lastUnchangedActionKey = ""
						softUnchangedAntiRepeatActive = false
						advisoryHint = "User revised the task goal; preserve already verified steps and continue toward the updated goal."
						continue
					case reflectStatusOK:
						if rDec.GoalSatisfied && !rDec.ShouldContinue {
							res.Status = RunCompleted
							res.Summary = firstNonEmpty(rDec.NextActionPlan, rDec.FailureDiagnosis, "goal satisfied")
							res.Checkpoint = buildCheckpoint(false, true)
							return res, nil
						}
						if !rDec.GoalSatisfied && !rDec.ShouldContinue {
							res.Status = RunPausedClarification
							res.ClarifyQuestion = firstNonEmpty(rDec.FailureDiagnosis, rDec.NextActionPlan, detail)
							res.Detail = res.ClarifyQuestion
							res.Checkpoint = buildCheckpoint(false, true)
							return res, nil
						}
						if rDec.FailureDiagnosis != "" {
							detail = detail + "; " + rDec.FailureDiagnosis
						}
					}
				}
				res.Status = RunPausedUnchangedScreen
				res.Detail = detail
				res.Checkpoint = buildCheckpoint(false, true)
				return res, nil
			}
		}

		// 2. Discrete model planning call (never sees secrets or sensitive/polluted frames).
		// Enforce per-task planner screenshot count/byte budget when configured (Codex P1-9).
		// Validate pendingInspect against fresh observation provenance BEFORE delivery so a stale
		// zoom crop from a changed window/revision/frame is NEVER used (Codex B P1-1, ZCode B P2-1).
		plannerObs := before
		var inspectJPEG []byte
		var inspectTransform *grounding.ZoomTransform
		stepAdvisory := advisoryHint
		if pendingInspect != nil {
			curDigest := computeInteriorPerceptualDigest(before.EncodedJPEG)
			curROIDigest, curROIOK := computeROIPixelDigest(before.EncodedJPEG, pendingInspect.cropRect, pendingInspect.fullW, pendingInspect.fullH)
			sameObs := len(before.EncodedJPEG) > 0 &&
				before.ActiveWindow.WindowID == pendingInspect.windowID &&
				before.DisplayRevision == pendingInspect.displayRev &&
				before.TargetRevision == pendingInspect.targetRev &&
				curDigest.unchangedFrom(pendingInspect.frameDigest) &&
				curROIOK && pendingInspect.roiDigest != "" && curROIDigest == pendingInspect.roiDigest
			if sameObs {
				inspectJPEG = pendingInspect.jpeg
				ztCopy := pendingInspect.transform
				inspectTransform = &ztCopy
			} else {
				staleNote := "Previous inspect zoom crop was discarded because the screen changed; please re-evaluate on the fresh full frame."
				if stepAdvisory == "" {
					stepAdvisory = staleNote
				} else {
					stepAdvisory = stepAdvisory + " " + staleNote
				}
			}
			pendingInspect = nil
		}

		// Capture live AX controls ONCE per turn for both the planner Top-48 table/SoM badges and grounding reuse.
		var rawAXEls []grounding.Element
		var rawAXTruncated bool
		var axFetched bool
		var topAX []grounding.Element
		var focusedCtxSummary string
		if before.ActiveWindow.PID > 0 {
			if e.cfg.AXSnapshotFn != nil {
				rawAXEls, rawAXTruncated = e.cfg.AXSnapshotFn(ctx, before.ActiveWindow.PID)
				axFetched = true
			} else if e.cfg.AXElementsFn != nil {
				rawAXEls = e.cfg.AXElementsFn(ctx, before.ActiveWindow.PID)
				axFetched = true
			}
			if axFetched && len(rawAXEls) > 0 {
				visibleBounds := visibleAXFilterBounds(before)
				topAX = filterAndCapAXElements(rawAXEls, visibleBounds, maxPlannerAXElements)
			}
			if e.cfg.FocusedContextFn != nil {
				fc := e.cfg.FocusedContextFn(ctx, before.ActiveWindow.PID)
				if focusedContextWithinAuthorizedBounds(fc, before) {
					focusedCtxSummary = formatFocusedContext(fc)
				}
			}
		}

		activeImgLen := len(plannerObs.EncodedJPEG)
		isSensObs := IsSensitiveObservation(before)
		if !isSensObs && !before.SelfPolluted && len(before.EncodedJPEG) > 0 {
			recordRecallFrame(seq, before.EncodedJPEG)
		}
		var activeRecall *recallFrameRecord
		if pendingRecall != nil {
			if e.cfg.GroundingMode != "ax_only" && len(pendingRecall.jpeg) > 0 {
				rc := *pendingRecall
				activeRecall = &rc
				inspectJPEG = nil
				inspectTransform = nil
			}
			pendingRecall = nil
		}
		if activeRecall != nil {
			activeImgLen = len(activeRecall.jpeg)
		} else if len(inspectJPEG) > 0 {
			activeImgLen = len(inspectJPEG)
		}
		imageAllowed := true
		baseBudgetOmit := false
		if activeImgLen > 0 && (e.cfg.MaxImagesPerTask > 0 || e.cfg.MaxImageBytesPerTask > 0) {
			overCount := e.cfg.MaxImagesPerTask > 0 && plannerImagesSent >= e.cfg.MaxImagesPerTask
			var overBytes bool
			if !overCount && e.cfg.MaxImageBytesPerTask > 0 {
				var omitByBytes bool
				omitByBytes, overBytes = enforceWireImageBudget(false, int64(activeImgLen))
				if omitByBytes {
					overBytes = true
				}
			}
			if overCount || overBytes {
				plannerObs.EncodedJPEG = nil
				inspectJPEG = nil
				inspectTransform = nil
				activeRecall = nil
				imageAllowed = false
				baseBudgetOmit = true
				if usePrefix && prefixMem != nil {
					prefixMem.StripHistoricalImages()
					syncMetrics()
				}
				budgetNote := "Planner screenshot budget reached for this task; screenshot omitted for this step."
				if stepAdvisory == "" {
					stepAdvisory = budgetNote
				} else {
					stepAdvisory = stepAdvisory + " " + budgetNote
				}
			}
		}
		var liveCursorPt *domain.Point
		if e.cfg.CursorPointFn != nil {
			if pt, ok := e.cfg.CursorPointFn(); ok && pt.Valid() {
				cp := pt
				liveCursorPt = &cp
			}
		}
		var liveLandingPt *domain.Point
		if !isSensObs && lastLandingPt != nil && lastLandingWinID != "" && lastLandingWinID == before.ActiveWindow.WindowID {
			lp := *lastLandingPt
			liveLandingPt = &lp
		}
		if !imageAllowed || isSensObs || activeRecall != nil || len(inspectJPEG) > 0 || len(plannerObs.EncodedJPEG) == 0 {
			activeWaitMotionJPEG = nil
		}
		if imageAllowed && activeRecall == nil && len(inspectJPEG) == 0 && len(plannerObs.EncodedJPEG) > 0 && (len(topAX) > 0 || liveCursorPt != nil || liveLandingPt != nil) {
			if visJPEG, alignedAX, ok := buildPlannerVisualImageWithLanding(before, topAX, liveCursorPt, liveLandingPt); ok {
				if e.cfg.MaxImageBytesPerTask <= 0 || plannerImageBytesSent+base64EncodedBytes(int64(len(visJPEG))) <= e.cfg.MaxImageBytesPerTask {
					plannerObs.EncodedJPEG = visJPEG
					topAX = alignedAX
					activeImgLen = len(visJPEG)
				}
			}
		}
		if !usePrefix && imageAllowed && activeImgLen > 0 && (e.cfg.MaxImagesPerTask > 0 || e.cfg.MaxImageBytesPerTask > 0) {
			plannerImagesSent++
			plannerImageBytesSent += base64EncodedBytes(int64(activeImgLen))
			if len(activeWaitMotionJPEG) > 0 {
				wmB64 := base64EncodedBytes(int64(len(activeWaitMotionJPEG)))
				overWMCount := e.cfg.MaxImagesPerTask > 0 && plannerImagesSent+1 > e.cfg.MaxImagesPerTask
				overWMBytes := e.cfg.MaxImageBytesPerTask > 0 && plannerImageBytesSent+wmB64 > e.cfg.MaxImageBytesPerTask
				if overWMCount || overWMBytes {
					activeWaitMotionJPEG = nil
				} else {
					plannerImagesSent++
					plannerImageBytesSent += wmB64
				}
			}
			syncMetrics()
		}
		var reqUserPointer *domain.Point
		var userPointerHint string
		if seq == 1 && e.cfg.UserPointer != nil && e.cfg.UserPointer.Valid() {
			pt := *e.cfg.UserPointer
			reqUserPointer = &pt
			userPointerHint = formatUserPointerHint(reqUserPointer, topAX)
		}
		if oscillating && !strings.Contains(stepAdvisory, "Oscillation Detected") {
			if stepAdvisory == "" {
				stepAdvisory = oscillationReflectionHint
			} else {
				stepAdvisory = stepAdvisory + " " + oscillationReflectionHint
			}
		}
		goalChanged, curPrompt, curGoalVer := syncGoalUpdate()
		if goalChanged {
			steerNote := "User revised the task goal; preserve already verified steps and continue toward the updated goal."
			if stepAdvisory == "" {
				stepAdvisory = steerNote
			} else {
				stepAdvisory = stepAdvisory + " " + steerNote
			}
		}
		var skillGuidance string
		if e.cfg.SkillGuidanceFn != nil {
			skillGuidance = e.cfg.SkillGuidanceFn(before.ActiveWindow, curPrompt)
		}
		reqSkillGuidance := skillGuidance
		if usePrefix && prefixMem != nil && strings.TrimSpace(skillGuidance) != "" {
			prefixMem.AppendSkillIfNew(stableSkillID(skillGuidance), skillGuidance)
			reqSkillGuidance = ""
			syncMetrics()
		}
		resolveActionTarget := func(bi int, rawAct domain.Action, elemID int, stepBefore domain.ObservationSnapshot, planSummary string) (domain.Action, bool, error) {
			act := rawAct
			isPointerAction := act.Kind == domain.ActionClick || act.Kind == domain.ActionDoubleClick || act.Kind == domain.ActionRightClick || act.Kind == domain.ActionMove
			canResolveElementID := isPointerAction || act.Kind == domain.ActionScroll
			resolvedByElementID := false
			if canResolveElementID && elemID != 0 {
				if elemID < 1 || elemID > len(topAX) {
					return domain.Action{}, false, fmt.Errorf("classic: planner returned out-of-range element_id %d", elemID)
				}
				if bi > 0 {
					// Codex P1-3: Re-verify element_id against a fresh AX snapshot before executing
					// sub-action i > 0 so menus/popups/reflows cleanly end the micro-batch instead of
					// clicking stale coordinates.
					if stepBefore.ActiveWindow.WindowID != before.ActiveWindow.WindowID ||
						stepBefore.ActiveWindow.PID != before.ActiveWindow.PID ||
						e.cfg.AXSnapshotFn == nil {
						return domain.Action{}, true, nil
					}
					origEl := topAX[elemID-1]
					freshEls, _ := e.cfg.AXSnapshotFn(ctx, before.ActiveWindow.PID)
					matchedEl, ok := findFreshMatchingAXElement(freshEls, origEl, maxBatchAXDriftPx)
					if !ok {
						return domain.Action{}, true, nil
					}
					act.TargetPoint = matchedEl.Center()
					if act.Summary == "" && matchedEl.Name != "" {
						act.Summary = sanitizePlannerText(matchedEl.Name)
					}
				} else {
					if stepBefore.ActiveWindow.WindowID != before.ActiveWindow.WindowID {
						return domain.Action{}, false, fmt.Errorf("classic: planner returned stale element_id %d", elemID)
					}
					el := topAX[elemID-1]
					act.TargetPoint = el.Center()
					if act.Summary == "" && el.Name != "" {
						act.Summary = sanitizePlannerText(el.Name)
					}
				}
				resolvedByElementID = true
			}
			// Deterministic crop -> full-frame coordinate unprojection when the planner acted on a
			// 2x inspect zoom image (Codex B P1-2, ZCode B P1-1).
			if bi == 0 && inspectTransform != nil && !resolvedByElementID {
				if err := mapActionCropToFull(&act, *inspectTransform); err != nil {
					return domain.Action{}, false, fmt.Errorf("classic: map inspect crop coordinates to full frame failed: %w", err)
				}
			}
			if act.TargetWindowID == "" && act.Kind != domain.ActionOpenURL && act.Kind != domain.ActionOpenApp {
				act.TargetWindowID = stepBefore.ActiveWindow.WindowID
			}
			if act.Summary == "" {
				act.Summary = planSummary
			}
			// 3a. Hybrid AX / L2 VLM grounding refinement when configured (fail-closed in ax_only mode,
			// propagating SnapshotTruncated from AXSnapshotFn — Pi Shard 2 P1-1 & P2-4).
			if e.cfg.GroundingMode != "" && isPointerAction && !resolvedByElementID {
				var els []grounding.Element
				var axTruncated bool
				if axFetched && stepBefore.ActiveWindow.PID == before.ActiveWindow.PID {
					els = rawAXEls
					axTruncated = rawAXTruncated
				} else if e.cfg.AXSnapshotFn != nil {
					els, axTruncated = e.cfg.AXSnapshotFn(ctx, stepBefore.ActiveWindow.PID)
				} else if e.cfg.AXElementsFn != nil {
					els = e.cfg.AXElementsFn(ctx, stepBefore.ActiveWindow.PID)
				}
				pt := act.TargetPoint
				gReq := grounding.ResolveRequest{
					Mode:              e.cfg.GroundingMode,
					Target:            act.Summary,
					RawPoint:          &pt,
					Elements:          els,
					SnapshotTruncated: axTruncated,
					FrameJPEG:         stepBefore.EncodedJPEG,
				}
				if stepBefore.Layout.EncodedSize.Valid() {
					gReq.FrameWidth = int(stepBefore.Layout.EncodedSize.Width)
					gReq.FrameHeight = int(stepBefore.Layout.EncodedSize.Height)
					if len(stepBefore.Layout.Tiles) == 1 {
						if stepBefore.Layout.Tiles[0].LogicalBounds.Valid() {
							gReq.DisplayBounds = stepBefore.Layout.Tiles[0].LogicalBounds
						} else if stepBefore.Layout.Tiles[0].PhysicalBounds.Valid() {
							gReq.DisplayBounds = stepBefore.Layout.Tiles[0].PhysicalBounds
						}
					}
				}
				gRes, gErr := grounding.ResolveTarget(ctx, e.cfg.VLMGrounder, gReq)
				if gErr != nil {
					return domain.Action{}, false, gErr
				}
				act.TargetPoint = gRes.Point
			}
			return act, false, nil
		}

		e.emitProgress("planning", seq, fmt.Sprintf("step %d", seq))
		var (
			plan          PlanDecision
			batchActions  []domain.Action
			batchElemIDs  []int
			resolvedFirst domain.Action
			hasFirst      bool
			repairHint    = stepAdvisory
		)
		planTerminal := false
		planRefused := false
		schemaRetries := 0
		antiRepeatRetried := false
		planDiscardedForSteer := false
		var (
			turnStartSeq               = seq
			turnReqUserText            string
			turnHistImg                []byte
			turnUsedZoomCrop           bool
			turnCallTarget             = prefixTarget
			turnCallMeta               PrefixCallMeta
			turnCommitted              bool
			turnReflected              bool
			plannerSawLiveCurrentFrame bool
		)
		for planAttempt := 0; ; planAttempt++ {
			plannerSawLiveCurrentFrame = false
			if err := ctx.Err(); err != nil {
				res.Status = RunStoppedEpoch
				res.Detail = err.Error()
				res.Checkpoint = buildCheckpoint(false, true)
				return res, err
			}
			if planAttempt > 0 && !e.epochValid(startEpoch) {
				res.Status = RunStoppedEpoch
				res.Detail = "execution epoch revoked before schema repair retry"
				res.Checkpoint = buildCheckpoint(false, true)
				return res, nil
			}
			reqObs := plannerObs
			reqInspectJPEG := inspectJPEG
			reqInspectTransform := inspectTransform
			var reqRecalledSeq int
			var reqRecalledJPEG []byte
			if activeRecall != nil && !baseBudgetOmit {
				reqRecalledSeq = activeRecall.seq
				reqRecalledJPEG = activeRecall.jpeg
			}
			reqWaitMotion := activeWaitMotionJPEG
			omitScreenshot := baseBudgetOmit
			if planAttempt > 0 {
				// Privacy & budget invariant: inline schema-repair and anti-repeat retries NEVER resend screenshots,
				// while preserving inspectTransform text bounds so crop-space coordinate repair can self-heal.
				reqObs.EncodedJPEG = nil
				reqInspectJPEG = nil
				reqRecalledSeq = 0
				reqRecalledJPEG = nil
				reqWaitMotion = nil
				omitScreenshot = true
			}
			// Surface working memory across single-turn mode, post-compaction turns, and cross-provider fallbacks
			// (without mutating prior committed turns in prefix_cache mode).
			reqWorkingMem := latestWorkingMemory
			planReq := PlanRequest{
				TaskID:           taskID,
				Prompt:           curPrompt,
				Language:         e.cfg.Language,
				StepSeq:          seq,
				History:          res.Transcript,
				Observation:      reqObs,
				AXElements:       topAX,
				UserPointer:      reqUserPointer,
				UserPointerHint:  userPointerHint,
				FocusedContext:   focusedCtxSummary,
				InspectJPEG:      reqInspectJPEG,
				InspectTransform: reqInspectTransform,
				WorkingMemory:    reqWorkingMem,
				RecalledStepSeq:  reqRecalledSeq,
				RecalledJPEG:     reqRecalledJPEG,
				WaitMotionJPEG:   reqWaitMotion,
				TaskElapsedMS:    max(time.Since(taskStartMono).Milliseconds(), 0),
				FrameCapturedMS:  frameCapturedMS,
				LastPlannerRTTMS: lastPlannerRTTMS,
				HasHeldInput:     hasHeldInput,
				AdvisoryHint:     repairHint,
				SkillGuidance:    reqSkillGuidance,
				OmitScreenshot:   omitScreenshot,
			}
			tInf := time.Now()
			var pErr error
			if usePrefix && prefixMem != nil {
				prePlanPrompt, prePlanGoalVer := e.currentGoalSnapshot()
				if prePlanPrompt == "" {
					prePlanPrompt = prompt
				}
				if prePlanGoalVer != lastSeenGoalVer || prePlanPrompt != lastPromptSeen {
					_, curPrompt, curGoalVer = syncGoalUpdateSnapshot(prePlanPrompt, prePlanGoalVer)
					planReq.Prompt = curPrompt
				}
				activeImg := selectPlannerImageJPEG(planReq)
				extraBytes := 0
				if !omitScreenshot && len(reqWaitMotion) > 0 && len(reqRecalledJPEG) == 0 && len(reqInspectJPEG) == 0 && len(activeImg) > 0 {
					maxInPrefix := prefixMem.Config().MaxInPrefixImages
					if (maxInPrefix > 0 && maxInPrefix < 2) || (e.cfg.MaxImagesPerTask > 0 && plannerImagesSent+2 > e.cfg.MaxImagesPerTask) {
						reqWaitMotion = nil
						planReq.WaitMotionJPEG = nil
					} else {
						extraBytes = len(reqWaitMotion)
					}
				}
				nextImgBytes, nextImgW, nextImgH := 0, 0, 0
				nextImgCount := 0
				if !omitScreenshot && len(activeImg) > 0 {
					nextImgBytes = len(activeImg)
					nextImgCount = 1
					if extraBytes > 0 {
						nextImgCount = 2
					}
					if cfg, decErr := jpeg.DecodeConfig(bytes.NewReader(activeImg)); decErr == nil && cfg.Width > 0 && cfg.Height > 0 {
						nextImgW, nextImgH = cfg.Width, cfg.Height
					}
				}
				prefixMem.CompactIfNeededWithCount(nextImgCount, nextImgBytes+extraBytes, nextImgW, nextImgH, false)
				if extraBytes > 0 {
					if omitExtra, _ := enforceWireImageBudget(false, int64(nextImgBytes+extraBytes)); omitExtra {
						reqWaitMotion = nil
						extraBytes = 0
						planReq.WaitMotionJPEG = nil
					}
				}
				omitScreenshot, _ = enforceWireImageBudget(omitScreenshot, int64(len(activeImg)+extraBytes))
				if omitScreenshot {
					reqObs.EncodedJPEG = nil
					reqInspectJPEG = nil
					reqRecalledSeq = 0
					reqRecalledJPEG = nil
					reqWaitMotion = nil
					activeImg = nil
					nextImgBytes = 0
					planReq.Observation = reqObs
					planReq.InspectJPEG = nil
					planReq.RecalledStepSeq = 0
					planReq.RecalledJPEG = nil
					planReq.WaitMotionJPEG = nil
					if planAttempt == 0 {
						reqInspectTransform = nil
						planReq.InspectTransform = nil
					}
					planReq.OmitScreenshot = true
				}
				syncMetrics()

				pReq := PrefixPlanRequest{
					PlanRequest:            planReq,
					SystemPrompt:           prefixMem.SystemPrompt(),
					PrefixTurns:            prefixMem.SnapshotTurns(),
					TargetKey:              prefixTarget,
					PrefixEpoch:            prefixMem.PrefixEpoch(),
					GoalVersion:            prePlanGoalVer,
					Mode:                   prefixModeFastActHeader,
					MaxRemainingImageBytes: calcRemainingImageBytes(),
				}
				var callMeta PrefixCallMeta
				plan, callMeta, pErr = prefixPlanner.PlanWithPrefix(ctx, pReq)
				if errors.Is(pErr, ErrPayloadTooLarge) && ctx.Err() == nil && e.epochValid(startEpoch) {
					recordMetaForCall(callMeta, pErr, activeImg, omitScreenshot, reqWaitMotion)
					reqWaitMotion = nil
					extraBytes = 0
					planReq.WaitMotionJPEG = nil
					compacted := prefixMem.CompactIfNeeded(nextImgBytes, nextImgW, nextImgH, true)
					stripped := 0
					if !compacted {
						stripped = prefixMem.StripHistoricalImages()
					}
					retryUseful := compacted || stripped > 0
					if !compacted && stripped == 0 && !omitScreenshot && len(activeImg) > 0 {
						if shrunkJPEG, ok := shrinkJPEGFor413SameDim(activeImg); ok && len(shrunkJPEG) < len(activeImg) &&
							(e.cfg.MaxImageBytesPerTask <= 0 || plannerImageBytesSent+base64EncodedBytes(int64(len(shrunkJPEG))) <= e.cfg.MaxImageBytesPerTask) {
							if len(reqRecalledJPEG) > 0 {
								reqRecalledJPEG = shrunkJPEG
							} else if len(reqInspectJPEG) > 0 {
								reqInspectJPEG = shrunkJPEG
							} else {
								reqObs.EncodedJPEG = shrunkJPEG
							}
							activeImg = shrunkJPEG
							nextImgBytes = len(shrunkJPEG)
							planReq.Observation = reqObs
							planReq.InspectJPEG = reqInspectJPEG
							planReq.RecalledJPEG = reqRecalledJPEG
							retryUseful = true
						} else {
							omitScreenshot = true
							reqObs.EncodedJPEG = nil
							reqInspectJPEG = nil
							reqInspectTransform = nil
							reqRecalledSeq = 0
							reqRecalledJPEG = nil
							activeImg = nil
							nextImgBytes = 0
							planReq.Observation = reqObs
							planReq.InspectJPEG = nil
							planReq.InspectTransform = nil
							planReq.RecalledStepSeq = 0
							planReq.RecalledJPEG = nil
							planReq.OmitScreenshot = true
							retryUseful = true
						}
					}
					if retryUseful {
						omitScreenshot, _ = enforceWireImageBudget(omitScreenshot, int64(len(activeImg)))
						if omitScreenshot {
							reqObs.EncodedJPEG = nil
							reqInspectJPEG = nil
							reqInspectTransform = nil
							reqRecalledSeq = 0
							reqRecalledJPEG = nil
							activeImg = nil
							nextImgBytes = 0
							planReq.Observation = reqObs
							planReq.InspectJPEG = nil
							planReq.InspectTransform = nil
							planReq.RecalledStepSeq = 0
							planReq.RecalledJPEG = nil
							planReq.OmitScreenshot = true
						}
						syncMetrics()
						pReq.PlanRequest = planReq
						pReq.PrefixTurns = prefixMem.SnapshotTurns()
						pReq.TargetKey = prefixTarget
						pReq.PrefixEpoch = prefixMem.PrefixEpoch()
						pReq.MaxRemainingImageBytes = calcRemainingImageBytes()
						plan, callMeta, pErr = prefixPlanner.PlanWithPrefix(ctx, pReq)
					} else {
						callMeta = PrefixCallMeta{}
					}
				}
				recordMetaForCall(callMeta, pErr, activeImg, omitScreenshot, reqWaitMotion)
				turnCallMeta = callMeta
				if !callMeta.Target.IsZero() {
					turnCallTarget = normalizePlannerTargetKey(callMeta.Target)
				} else {
					turnCallTarget = prefixTarget
				}
				if pErr == nil {
					plannerSawLiveCurrentFrame = !omitScreenshot && len(reqRecalledJPEG) == 0 && len(selectPlannerImageJPEG(planReq)) > 0 && callMeta.ImagesInWire > 0
					if !e.epochValid(startEpoch) {
						res.Status = RunStoppedEpoch
						res.Detail = "execution epoch revoked during planning"
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					}
					if _, postPlanGoalVer := e.currentGoalSnapshot(); postPlanGoalVer != prePlanGoalVer {
						syncGoalUpdate()
						planDiscardedForSteer = true
						break
					}
				}
				turnReqUserText = buildFastActUserPromptText(planReq)
				turnUsedZoomCrop = len(reqInspectJPEG) > 0 || len(reqRecalledJPEG) > 0
				if !omitScreenshot && !isSensObs && !turnUsedZoomCrop && len(reqObs.EncodedJPEG) > 0 {
					turnHistImg = reqObs.EncodedJPEG
					pendingHistExtraImg = reqWaitMotion
				} else {
					turnHistImg = nil
					pendingHistExtraImg = nil
				}
			} else {
				plan, pErr = e.cfg.Planner.Plan(ctx, planReq)
				if pErr == nil {
					plannerSawLiveCurrentFrame = !omitScreenshot && len(reqRecalledJPEG) == 0 && len(selectPlannerImageJPEG(planReq)) > 0
				}
			}
			infDur := time.Since(tInf)
			lastPlannerRTTMS = max(infDur.Milliseconds(), 0)
			if e.cfg.Clocks != nil {
				e.cfg.Clocks.Record(telemetry.ClockInf, infDur)
			}
			if pErr != nil {
				if IsRecoverableSchemaError(pErr) {
					pendingInspect = nil
					if schemaRetries < maxSchemaRepairRetries {
						schemaRetries++
						repairHint = formatSchemaRepairHint(pErr)
						continue
					}
					res.Status = RunPausedRejected
					res.Detail = fmt.Sprintf("planner returned invalid action schema after %d repair retries: %v", maxSchemaRepairRetries, pErr)
					res.Checkpoint = buildCheckpoint(false, true)
					return res, pErr
				}
				res.Status = RunFailed
				res.Detail = pErr.Error()
				res.Checkpoint = buildCheckpoint(false, true)
				return res, pErr
			}
			// Never persist model-emitted working_memory from sensitive observations (even in full_auto).
			if !isSensObs {
				if wm := sanitizeWorkingMemoryNote(plan.WorkingMemory); wm != "" {
					latestWorkingMemory = wm
					if prefixMem != nil {
						prefixMem.SetWorkingMemory(wm)
					}
				}
			}
			if cq := sanitizePlannerText(plan.ClarifyQuestion); cq != "" {
				res.Status = RunPausedClarification
				res.ClarifyQuestion = cq
				res.Summary = sanitizePlannerText(plan.Summary)
				res.Detail = "planner requested user clarification before acting"
				res.Checkpoint = buildCheckpoint(false, true)
				return res, nil
			}
			// 3-turn consecutive UNSUBMITTED planner refusal circuit breaker (Codex P0-3: applies ONLY
			// before any OS action is proposed; NEVER retries broker denials, unknown, or unverified steps).
			if plan.Refused {
				planRefused = true
				break
			}
			consecutiveRefusals = 0
			if plan.Done {
				if usePrefix && reflectMode != config.PlannerReflectOff {
					doneReflectObs := before
					if !baseBudgetOmit && len(inspectJPEG) == 0 && len(plannerObs.EncodedJPEG) > 0 {
						doneReflectObs = plannerObs
					}
					rDec, rStatus := runReflect("done_gate", doneReflectObs, seq, baseBudgetOmit)
					switch rStatus {
					case reflectStatusCanceled:
						res.Status = RunStoppedEpoch
						res.Detail = ctx.Err().Error()
						res.Checkpoint = buildCheckpoint(false, true)
						return res, ctx.Err()
					case reflectStatusEpochLost:
						res.Status = RunStoppedEpoch
						res.Detail = "execution epoch revoked during done_gate reflection"
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					case reflectStatusStaleGoal:
						syncGoalUpdate()
						planDiscardedForSteer = true
						advisoryHint = "User revised the task goal; preserve already verified steps and continue toward the updated goal."
						break
					case reflectStatusDegraded:
						res.Status = RunCompleted
						res.Summary = plan.Summary
						res.Detail = "done unverified by reflector (degraded)"
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					case reflectStatusOK:
						if rDec.GoalSatisfied {
							res.Status = RunCompleted
							res.Summary = plan.Summary
							res.Checkpoint = buildCheckpoint(false, true)
							return res, nil
						}
						if !rDec.ShouldContinue {
							cq := firstNonEmpty(rDec.FailureDiagnosis, rDec.NextActionPlan, "completion check could not confirm the goal")
							res.Status = RunPausedClarification
							res.ClarifyQuestion = cq
							res.Summary = sanitizePlannerText(plan.Summary)
							res.Detail = cq
							res.Checkpoint = buildCheckpoint(false, true)
							return res, nil
						}
						doneRejections++
						metrics.ReflectorDoneRejections++
						commitTurnPair(seq, curGoalVer, turnReqUserText, turnHistImg, isSensObs, turnUsedZoomCrop, turnCallTarget, plan, turnCallMeta, firstNonEmpty(plan.Summary, "premature done rejected"), "rejected", false)
						turnCommitted = true
						reflAdv := formatReflectionAdvisory(rDec, "done_gate")
						appendReflectTurn(seq, curGoalVer, reflAdv)
						if doneRejections >= maxReflectDoneRejections {
							cq := fmt.Sprintf("Completion check could not confirm the goal after %d attempts", doneRejections)
							if rDec.FailureDiagnosis != "" {
								cq = cq + ": " + rDec.FailureDiagnosis
							}
							res.Status = RunPausedClarification
							res.ClarifyQuestion = sanitizePlannerText(cq)
							res.Summary = sanitizePlannerText(plan.Summary)
							res.Detail = res.ClarifyQuestion
							res.Checkpoint = buildCheckpoint(false, true)
							return res, nil
						}
						advisoryHint = reflAdv
						seq++
						nextSeq = seq
						if extraDoneLoopMargin < maxReflectDoneRejections {
							extraDoneLoopMargin++
							maxLoopTurns++
							if res.StepsRun >= stepCeiling {
								stepCeiling++
							}
						}
						planDiscardedForSteer = true
						break
					}
					if planDiscardedForSteer {
						break
					}
				}
				res.Status = RunCompleted
				res.Summary = plan.Summary
				res.Checkpoint = buildCheckpoint(false, true)
				return res, nil
			}
			if plan.RecallStep > 0 && plan.Action == nil {
				planTerminal = true
				break
			}
			if plan.InspectROI != nil && plan.Action == nil {
				planTerminal = true
				break
			}
			if len(plan.Actions) > 0 {
				if len(plan.Actions) > MaxBatchActions {
					vErr := &SchemaValidationError{
						Reason: fmt.Sprintf("actions batch has %d items, exceeding maximum %d (return 1..%d actions)", len(plan.Actions), MaxBatchActions, MaxBatchActions),
					}
					if schemaRetries < maxSchemaRepairRetries {
						schemaRetries++
						repairHint = formatSchemaRepairHint(vErr)
						continue
					}
					res.Status = RunPausedRejected
					res.Detail = fmt.Sprintf("planner returned invalid action schema after %d repair retries: %v", maxSchemaRepairRetries, vErr)
					res.Checkpoint = buildCheckpoint(false, true)
					return res, vErr
				}
				batchActions = plan.Actions
				batchElemIDs = make([]int, len(plan.Actions))
				for i := 0; i < len(plan.Actions) && i < len(plan.ActionElementIDs); i++ {
					batchElemIDs[i] = plan.ActionElementIDs[i]
				}
			} else if plan.Action != nil {
				batchActions = []domain.Action{*plan.Action}
				batchElemIDs = []int{plan.TargetElementID}
			} else {
				vErr := &SchemaValidationError{Reason: "done=false requires a valid \"action\" or \"actions\" array"}
				if schemaRetries < maxSchemaRepairRetries {
					schemaRetries++
					repairHint = formatSchemaRepairHint(vErr)
					continue
				}
				res.Status = RunPausedRejected
				res.Detail = fmt.Sprintf("planner returned invalid action schema after %d repair retries: %v", maxSchemaRepairRetries, vErr)
				res.Checkpoint = buildCheckpoint(false, true)
				return res, vErr
			}
			if vErr := validatePlannedBatch(batchActions, batchElemIDs, len(topAX)); vErr != nil {
				if schemaRetries < maxSchemaRepairRetries {
					schemaRetries++
					repairHint = formatSchemaRepairHint(vErr)
					continue
				}
				res.Status = RunPausedRejected
				res.Detail = fmt.Sprintf("planner returned invalid action schema after %d repair retries: %v", maxSchemaRepairRetries, vErr)
				res.Checkpoint = buildCheckpoint(false, true)
				return res, vErr
			}
			if inspectTransform != nil && len(batchActions) > 0 && batchElemIDs[0] == 0 {
				probeAct := batchActions[0]
				probeAct.Waypoints = slices.Clone(probeAct.Waypoints)
				if mapErr := mapActionCropToFull(&probeAct, *inspectTransform); mapErr != nil {
					maxX := max(inspectTransform.OutputWidth-1, 0)
					maxY := max(inspectTransform.OutputHeight-1, 0)
					cErr := &SchemaValidationError{
						Reason: fmt.Sprintf("Inspect Zoom Active crop dimensions are %dx%d px (valid x: 0..%d, y: 0..%d), but action[0] coordinates fell outside zoomed image bounds (%v); return coordinates strictly inside 0..%d x 0..%d of the zoomed crop or specify a 1-based element_id",
							inspectTransform.OutputWidth, inspectTransform.OutputHeight, maxX, maxY, mapErr, maxX, maxY),
					}
					if schemaRetries < maxSchemaRepairRetries {
						schemaRetries++
						repairHint = formatSchemaRepairHint(cErr)
						continue
					}
					res.Status = RunPausedRejected
					res.Detail = fmt.Sprintf("classic: map inspect crop coordinates to full frame failed: %v", mapErr)
					res.Checkpoint = buildCheckpoint(false, true)
					return res, cErr
				}
			}
			if softUnchangedAntiRepeatActive && consecutiveUnchanged > 0 && strings.TrimSpace(lastUnchangedActionKey) != "" && batchActions[0].Kind != domain.ActionWait {
				candFirst, _, rErr := resolveActionTarget(0, batchActions[0], batchElemIDs[0], before, plan.Summary)
				if rErr != nil {
					res.Status = RunPausedRejected
					res.Detail = rErr.Error()
					res.Checkpoint = buildCheckpoint(false, true)
					return res, rErr
				}
				resolvedFirst = candFirst
				hasFirst = true
				if isDiscretePointerClick(resolvedFirst.Kind) && actionBucketKey(resolvedFirst) == lastUnchangedActionKey {
					if !antiRepeatRetried {
						antiRepeatRetried = true
						hasFirst = false
						repairHint = fmt.Sprintf("Coordinate (%.0f,%.0f) is blocked because the previous click there produced no UI change; pick a different target, scroll, or finish", resolvedFirst.TargetPoint.X, resolvedFirst.TargetPoint.Y)
						continue
					}
					res.Status = RunPausedUnchangedScreen
					res.Detail = fmt.Sprintf("coordinate (%.0f,%.0f) is blocked because the previous click there produced no UI change", resolvedFirst.TargetPoint.X, resolvedFirst.TargetPoint.Y)
					res.Checkpoint = buildCheckpoint(false, true)
					return res, nil
				}
			}
			break
		}
		if planDiscardedForSteer {
			continue
		}
		if planRefused {
			consecutiveRefusals++
			if consecutiveRefusals >= e.cfg.MaxConsecutiveRefusals {
				res.Status = RunPausedConsecutiveRefusals
				res.Summary = plan.Summary
				res.Detail = fmt.Sprintf("planner refused %d consecutive turns without submitting an OS action", consecutiveRefusals)
				res.Checkpoint = buildCheckpoint(false, true)
				return res, nil
			}
			advisoryHint = "Previous planning turn refused without proposing a safe action; either propose a valid bounded action, ask a clarification question, or return done=true."
			continue
		}
		// 2a-0. Zero-side-effect read-only historical frame recall step (purely in-memory, zero OS write).
		if planTerminal && plan.RecallStep > 0 && plan.Action == nil {
			if e.cfg.GroundingMode == "ax_only" {
				res.Status = RunPausedPrivacy
				res.Detail = "classic: recall_step screenshot access is forbidden in ax_only mode"
				res.Checkpoint = buildCheckpoint(false, true)
				return res, errors.New(res.Detail)
			}
			actionID := fmt.Sprintf("%s-s%03d", taskID, seq)
			res.StepsRun++
			lastStepWasVerifiedProgress = false
			found, ok := findRecallFrame(plan.RecallStep)
			if !ok || plan.RecallStep >= seq {
				var avail []string
				for _, rf := range recallHistory {
					if rf.seq < seq {
						avail = append(avail, fmt.Sprintf("#%d", rf.seq))
					}
				}
				msg := fmt.Sprintf("recall_step %d is unavailable", plan.RecallStep)
				if len(avail) > 0 {
					msg += " (available steps: " + strings.Join(avail, ", ") + ")"
				}
				res.Transcript = append(res.Transcript, StepTranscript{
					Seq:        seq,
					ActionID:   actionID,
					ActionKind: "recall_frame",
					Summary:    sanitizePlannerText(msg),
					Outcome:    "failed",
					Verified:   false,
				})
				commitTurnPair(seq, curGoalVer, turnReqUserText, turnHistImg, isSensObs, true, turnCallTarget, plan, turnCallMeta, "recall_frame unavailable", "failed", false)
				advisoryHint = msg + "; continue with the live screen or choose an available step number."
				seq++
				continue
			}
			rcCopy := recallFrameRecord{seq: found.seq, jpeg: bytes.Clone(found.jpeg)}
			pendingRecall = &rcCopy
			sum := firstNonEmpty(plan.Summary, fmt.Sprintf("recalled archived screenshot from step #%d", found.seq))
			recEntry := StepTranscript{
				Seq:        seq,
				ActionID:   actionID,
				ActionKind: "recall_frame",
				Summary:    sum,
				Outcome:    "verified",
				Verified:   true,
			}
			res.Transcript = append(res.Transcript, recEntry)
			commitTurnPair(seq, curGoalVer, turnReqUserText, turnHistImg, isSensObs, true, turnCallTarget, plan, turnCallMeta, sum, "verified", true)
			oscillating = false
			advisoryHint = textInterruptNotePending
			seq++
			continue
		}
		// 2a. Zero-side-effect read-only 2x zoom inspect step (v0.5.3): consumes 1 step budget,
		// NEVER proposes an OS write action, and fails closed if ROI intersects any sensitive region.
		if planTerminal && plan.InspectROI != nil && plan.Action == nil {
			if e.cfg.GroundingMode == "ax_only" {
				res.Status = RunPausedPrivacy
				res.Detail = "classic: inspect screenshot crop is forbidden in ax_only mode"
				res.Checkpoint = buildCheckpoint(false, true)
				return res, errors.New(res.Detail)
			}
			sensRects, sensErr := sensitiveRectsInFramePx(before)
			if sensErr != nil {
				res.Status = RunPausedPrivacy
				res.Detail = sensErr.Error()
				res.Checkpoint = buildCheckpoint(false, true)
				return res, sensErr
			}
			zoomJPEG, zt, zErr := grounding.CropAndZoomJPEG(before.EncodedJPEG, *plan.InspectROI, sensRects, grounding.DefaultZoomFactor)
			if errors.Is(zErr, grounding.ErrInspectSensitiveROI) {
				res.Status = RunPausedPrivacy
				res.Detail = zErr.Error()
				res.Checkpoint = buildCheckpoint(false, true)
				return res, zErr
			}
			actionID := fmt.Sprintf("%s-s%03d", taskID, seq)
			res.StepsRun++
			lastStepWasVerifiedProgress = false
			if zErr != nil {
				res.Transcript = append(res.Transcript, StepTranscript{
					Seq:        seq,
					ActionID:   actionID,
					ActionKind: "inspect",
					Summary:    sanitizePlannerText("inspect failed: " + zErr.Error()),
					Outcome:    "failed",
					Verified:   false,
				})
				commitTurnPair(seq, curGoalVer, turnReqUserText, turnHistImg, isSensObs, turnUsedZoomCrop, turnCallTarget, plan, turnCallMeta, "inspect failed", "failed", false)
				advisoryHint = "Previous inspect_roi was invalid or out of bounds; choose a valid ROI inside the frame or propose a concrete action."
				if usePrefix && reflectMode != config.PlannerReflectOff {
					rDec, rStatus := runReflect("action_rejected_or_failed", before, seq, baseBudgetOmit)
					switch rStatus {
					case reflectStatusCanceled:
						res.Status = RunStoppedEpoch
						res.Detail = ctx.Err().Error()
						res.Checkpoint = buildCheckpoint(false, true)
						return res, ctx.Err()
					case reflectStatusEpochLost:
						res.Status = RunStoppedEpoch
						res.Detail = "execution epoch revoked during reflection"
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					case reflectStatusStaleGoal:
						syncGoalUpdate()
					case reflectStatusOK:
						if rDec.GoalSatisfied && !rDec.ShouldContinue {
							res.Status = RunCompleted
							res.Summary = firstNonEmpty(rDec.NextActionPlan, plan.Summary, "goal satisfied")
							res.Checkpoint = buildCheckpoint(false, true)
							return res, nil
						}
						if !rDec.GoalSatisfied && !rDec.ShouldContinue {
							cq := firstNonEmpty(rDec.FailureDiagnosis, rDec.NextActionPlan, "inspect failed")
							res.Status = RunPausedClarification
							res.ClarifyQuestion = cq
							res.Detail = cq
							res.Checkpoint = buildCheckpoint(false, true)
							return res, nil
						}
						reflAdv := formatReflectionAdvisory(rDec, "action_rejected_or_failed")
						appendReflectTurn(seq, curGoalVer, reflAdv)
						advisoryHint = appendAdvisoryIfMissing(advisoryHint, reflAdv)
					}
				}
				seq++
				continue
			}
			roiDigest, roiOK := computeROIPixelDigest(before.EncodedJPEG, zt.CropRect, zt.FullWidth, zt.FullHeight)
			if roiOK {
				pendingInspect = &pendingInspectState{
					jpeg:        zoomJPEG,
					transform:   zt,
					windowID:    before.ActiveWindow.WindowID,
					displayRev:  before.DisplayRevision,
					targetRev:   before.TargetRevision,
					frameDigest: computeInteriorPerceptualDigest(before.EncodedJPEG),
					cropRect:    zt.CropRect,
					fullW:       zt.FullWidth,
					fullH:       zt.FullHeight,
					roiDigest:   roiDigest,
				}
			} else {
				pendingInspect = nil
			}
			sum := plan.Summary
			if sum == "" {
				sum = fmt.Sprintf("inspect 2x zoom (%.0f,%.0f %.0fx%.0f)", zt.CropRect.X, zt.CropRect.Y, zt.CropRect.Width, zt.CropRect.Height)
			}
			inspEntry := StepTranscript{
				Seq:        seq,
				ActionID:   actionID,
				ActionKind: "inspect",
				Summary:    sum,
				Outcome:    "verified",
				Verified:   true,
			}
			res.Transcript = append(res.Transcript, inspEntry)
			e.recordVerifiedStep(inspEntry)
			commitTurnPair(seq, curGoalVer, turnReqUserText, turnHistImg, isSensObs, turnUsedZoomCrop, turnCallTarget, plan, turnCallMeta, sum, "verified", true)
			oscillating = false
			advisoryHint = textInterruptNotePending
			if usePrefix && reflectMode == config.PlannerReflectAlways {
				rDec, rStatus := runReflect("always", before, seq, baseBudgetOmit)
				switch rStatus {
				case reflectStatusCanceled:
					res.Status = RunStoppedEpoch
					res.Detail = ctx.Err().Error()
					res.Checkpoint = buildCheckpoint(false, true)
					return res, ctx.Err()
				case reflectStatusEpochLost:
					res.Status = RunStoppedEpoch
					res.Detail = "execution epoch revoked during reflection"
					res.Checkpoint = buildCheckpoint(false, true)
					return res, nil
				case reflectStatusStaleGoal:
					syncGoalUpdate()
				case reflectStatusOK:
					if rDec.GoalSatisfied && !rDec.ShouldContinue {
						res.Status = RunCompleted
						res.Summary = firstNonEmpty(rDec.NextActionPlan, sum, "goal satisfied")
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					}
					if !rDec.GoalSatisfied && !rDec.ShouldContinue {
						cq := firstNonEmpty(rDec.FailureDiagnosis, rDec.NextActionPlan, "reflection requested clarification")
						res.Status = RunPausedClarification
						res.ClarifyQuestion = cq
						res.Detail = cq
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					}
					reflAdv := formatReflectionAdvisory(rDec, "always")
					appendReflectTurn(seq, curGoalVer, reflAdv)
					advisoryHint = appendAdvisoryIfMissing(advisoryHint, reflAdv)
				}
			}
			seq++
			continue
		}

		batchBefore := before
		stepBefore := before
		var prevSubActionKind domain.ActionKind
		var lastBatchActionKey string
		var lastNonWaitActionKey string
		batchHasNonWait := false
		batchSawVerifiedChange := false
		batchTurnOutcome := "verified"
		batchTurnVerified := false
		batchTurnSummary := plan.Summary
		batchHadRejectedOrFailed := false
		latestObsForReflect := before

	batchLoop:
		for bi, rawAct := range batchActions {
			if bi > 0 {
				if res.StepsRun >= stepCeiling {
					break
				}
				if err := ctx.Err(); err != nil {
					res.Status = RunStoppedEpoch
					res.Detail = err.Error()
					res.Checkpoint = buildCheckpoint(false, true)
					return res, err
				}
				if !e.epochValid(startEpoch) {
					res.Status = RunStoppedEpoch
					res.Detail = "execution epoch revoked during micro-batch"
					res.Checkpoint = buildCheckpoint(false, true)
					return res, nil
				}
				if rawAct.Kind != domain.ActionWait && shouldSettleBetweenSubActions(prevSubActionKind, rawAct.Kind) {
					if err := sleepCtx(ctx, e.cfg.InterStepSettleDelay); err != nil {
						res.Status = RunStoppedEpoch
						res.Detail = err.Error()
						res.Checkpoint = buildCheckpoint(false, true)
						return res, err
					}
					if !e.epochValid(startEpoch) {
						res.Status = RunStoppedEpoch
						res.Detail = "execution epoch revoked during micro-batch settle"
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					}
				}
			} else if !e.epochValid(startEpoch) {
				res.Status = RunStoppedEpoch
				res.Detail = "execution epoch revoked before proposal"
				res.Checkpoint = buildCheckpoint(false, true)
				return res, nil
			}

			// Pure read-only zero-approval wait step: executes directly via timer/ctx without
			// touching ActionProposer, StepPersistence, or SafetyBroker write paths.
			if rawAct.Kind == domain.ActionWait {
				if batchElemIDs[bi] != 0 {
					res.Status = RunPausedRejected
					res.Detail = "classic: wait action must not specify element_id"
					res.Checkpoint = buildCheckpoint(false, true)
					return res, errors.New(res.Detail)
				}
				if vErr := rawAct.Validate(); vErr != nil {
					res.Status = RunPausedRejected
					res.Detail = vErr.Error()
					res.Checkpoint = buildCheckpoint(false, true)
					return res, vErr
				}
				waitMS, wErr := rawAct.EffectiveWaitMS()
				if wErr != nil {
					res.Status = RunPausedRejected
					res.Detail = wErr.Error()
					res.Checkpoint = buildCheckpoint(false, true)
					return res, wErr
				}
				if rawAct.WaitUntilMS > 0 {
					rem := int(int64(rawAct.WaitUntilMS) - time.Since(taskStartMono).Milliseconds())
					switch {
					case rem <= 0:
						waitMS = 25
					case rem > domain.MaxActionWaitMS:
						waitMS = domain.MaxActionWaitMS
					default:
						waitMS = rem
					}
				}
				waitSum := sanitizePlannerText(rawAct.Summary)
				if waitSum == "" {
					waitSum = fmt.Sprintf("wait %dms", waitMS)
				}
				e.emitProgress("planning", seq, waitSum)
				if !batchHasNonWait && len(batchActions) == 1 && waitMS >= 400 && e.cfg.Observer != nil && imageAllowed && !isSensObs {
					strip, sErr := e.sleepAndCaptureWaitMotionStrip(ctx, startEpoch, time.Duration(waitMS)*time.Millisecond, before)
					if sErr != nil {
						res.Status = RunStoppedEpoch
						res.Detail = sErr.Error()
						res.Checkpoint = buildCheckpoint(false, true)
						return res, sErr
					}
					nextWaitMotionJPEG = strip
				} else if err := sleepCtx(ctx, time.Duration(waitMS)*time.Millisecond); err != nil {
					res.Status = RunStoppedEpoch
					res.Detail = err.Error()
					res.Checkpoint = buildCheckpoint(false, true)
					return res, err
				}
				if !e.epochValid(startEpoch) {
					res.Status = RunStoppedEpoch
					res.Detail = "execution epoch revoked during wait"
					res.Checkpoint = buildCheckpoint(false, true)
					return res, nil
				}
				actionID := fmt.Sprintf("%s-s%03d", taskID, seq)
				waitEntry := StepTranscript{
					Seq:        seq,
					ActionID:   actionID,
					ActionKind: string(domain.ActionWait),
					Summary:    waitSum,
					Outcome:    "verified",
					Verified:   true,
				}
				res.StepsRun++
				res.Transcript = append(res.Transcript, waitEntry)
				e.recordVerifiedStep(waitEntry)
				if !batchHasNonWait {
					batchTurnOutcome = "verified"
					batchTurnVerified = true
					batchTurnSummary = firstNonEmpty(batchTurnSummary, waitSum)
				}
				seq++
				nextSeq = seq
				prevSubActionKind = domain.ActionWait
				lastStepWasVerifiedProgress = false
				lastActionUnconfirmedHighRisk = false
				recordActionForOscillation("wait", false)
				if batchHasNonWait {
					// Preserve prior non-wait action key and batchBefore baseline for cross-turn stall checks.
					lastBatchActionKey = lastNonWaitActionKey
					if bi == len(batchActions)-1 && !batchSawVerifiedChange && len(batchBefore.EncodedJPEG) > 0 && lastNonWaitActionKey != "" {
						pendingVerifiedBefore = &verifiedScreenBaseline{
							digest:      computeInteriorPerceptualDigest(batchBefore.EncodedJPEG),
							windowID:    batchBefore.ActiveWindow.WindowID,
							windowTitle: batchBefore.ActiveWindow.Title,
							actionKey:   lastNonWaitActionKey,
						}
					}
				} else {
					lastBatchActionKey = "wait"
					consecutiveWaits++
					if pendingWaitBaseline == nil && len(before.EncodedJPEG) > 0 {
						pendingWaitBaseline = &verifiedScreenBaseline{
							digest:      computeInteriorPerceptualDigest(before.EncodedJPEG),
							windowID:    before.ActiveWindow.WindowID,
							windowTitle: before.ActiveWindow.Title,
							actionKey:   "wait",
						}
					}
					if consecutiveWaits > maxConsecutivePureWaits && pendingWaitBaseline != nil && len(before.EncodedJPEG) > 0 {
						sameWaitWin := before.ActiveWindow.WindowID == pendingWaitBaseline.windowID &&
							before.ActiveWindow.Title == pendingWaitBaseline.windowTitle
						curWaitDigest := computeInteriorPerceptualDigest(before.EncodedJPEG)
						if sameWaitWin && curWaitDigest.unchangedFrom(pendingWaitBaseline.digest) {
							consecutiveUnchanged++
							if lastUnchangedActionKey == "wait" {
								sameActionUnchanged++
							} else {
								sameActionUnchanged = 0
								lastUnchangedActionKey = "wait"
							}
							waitHint := unchangedLevel1AdvisoryText
							if consecutiveUnchanged >= 2 {
								waitHint = sameActionAdvisoryText
							}
							advisoryHint = appendAdvisoryIfMissing(advisoryHint, waitHint)
							if consecutiveUnchanged >= e.cfg.UnchangedScreenLimit {
								res.Status = RunPausedUnchangedScreen
								res.Detail = fmt.Sprintf("screen unchanged after %d consecutive wait steps (unchanged count %d)", consecutiveWaits, consecutiveUnchanged)
								res.Checkpoint = buildCheckpoint(false, true)
								return res, nil
							}
						}
					}
				}
				if consecutiveOscillations >= maxConsecutiveOscillations {
					res.Status = RunPausedUnchangedScreen
					res.Detail = fmt.Sprintf("repeated action oscillation detected across %d consecutive turns; paused safely", consecutiveOscillations)
					res.Checkpoint = buildCheckpoint(false, true)
					return res, nil
				}
				if bi < len(batchActions)-1 {
					break batchLoop
				}
				continue
			}

			// 3. Resolve element_id, crop unprojection, AX/VLM grounding, and local risk pre-evaluation.
			var act domain.Action
			if bi == 0 && hasFirst {
				act = resolvedFirst
			} else {
				var stopBatch bool
				var rErr error
				act, stopBatch, rErr = resolveActionTarget(bi, rawAct, batchElemIDs[bi], stepBefore, plan.Summary)
				if rErr != nil {
					res.Status = RunPausedRejected
					res.Detail = rErr.Error()
					res.Checkpoint = buildCheckpoint(false, true)
					return res, rErr
				}
				if stopBatch {
					pendingVerifiedBefore = nil
					break
				}
			}
			// Toggle / Checkbox Idempotency (P1-8): skip clicking an already-satisfied toggle/checkbox
			// on step 0 when the prompt expresses an explicit single-purpose toggle intent and the
			// resolved AX control actually matches the user's requested toggle label.
			if bi == 0 && res.StepsRun == 0 && len(batchActions) == 1 && act.Kind == domain.ActionClick {
				if wantChecked, toggleTarget, hasToggle := desiredToggleIntentFromPrompt(curPrompt); hasToggle {
					if targetEl := resolveClickAXElement(batchElemIDs[0], topAX, rawAXEls, act.TargetPoint, stepBefore); targetEl != nil &&
						targetEl.Checked != nil &&
						*targetEl.Checked == wantChecked &&
						toggleElementMatchesRequestedTarget(targetEl, toggleTarget) {
						return RunResult{
							TaskID:     taskID,
							Status:     RunCompleted,
							Summary:    fmt.Sprintf("Control %q is already in requested state", sanitizePlannerText(targetEl.Name)),
							Transcript: slices.Clone(res.Transcript),
							Checkpoint: buildCheckpoint(false, true),
						}, nil
					}
				}
			}
			if bi > 0 && softUnchangedAntiRepeatActive && consecutiveUnchanged > 0 && strings.TrimSpace(lastUnchangedActionKey) != "" &&
				isDiscretePointerClick(act.Kind) && actionBucketKey(act) == lastUnchangedActionKey {
				res.Status = RunPausedUnchangedScreen
				res.Detail = fmt.Sprintf("coordinate (%.0f,%.0f) is blocked because the previous click there produced no UI change", act.TargetPoint.X, act.TargetPoint.Y)
				res.Checkpoint = buildCheckpoint(false, true)
				return res, nil
			}
			explicitOrTaskBrowser := ""
			if act.Kind == domain.ActionOpenURL {
				intent := domain.AnalyzePromptBrowserIntent(curPrompt, runtime.GOOS)
				if strings.TrimSpace(act.App) != "" {
					cleanApp, bErr := domain.ValidateOpenURLBrowserTarget(act.App, runtime.GOOS)
					if bErr != nil {
						res.Status = RunPausedRejected
						res.Detail = bErr.Error()
						res.Checkpoint = buildCheckpoint(false, true)
						return res, bErr
					}
					if intent.IsNegated(cleanApp) {
						if intent.Affirmative != "" {
							act.App = intent.Affirmative
							act.DisableBrowserInheritance = false
							explicitOrTaskBrowser = intent.Affirmative
						} else {
							act.App = ""
							act.DisableBrowserInheritance = true
							explicitOrTaskBrowser = ""
						}
					} else {
						act.App = cleanApp
						act.DisableBrowserInheritance = false
						explicitOrTaskBrowser = cleanApp
					}
				} else {
					if intent.Affirmative != "" {
						act.App = intent.Affirmative
						act.DisableBrowserInheritance = false
						explicitOrTaskBrowser = intent.Affirmative
					} else if intent.Blocked() {
						act.App = ""
						act.DisableBrowserInheritance = true
					} else {
						_, fgIsBrowser := domain.CanonicalBrowserForWindow(stepBefore.ActiveWindow, runtime.GOOS)
						if fgIsBrowser {
							// Leave act.App == "" (DisableBrowserInheritance == false) so SafetyBroker
							// authoritatively stamps its fresh lock-held foreground browser (1 A).
							// Do NOT overwrite lastOpenedBrowser with foreground-inherited browser.
						} else if lastOpenedBrowser != "" {
							act.App = lastOpenedBrowser
							act.DisableBrowserInheritance = false
							explicitOrTaskBrowser = lastOpenedBrowser
						}
					}
				}
			}

			riskEval := decision.EvaluateRiskFailClosed(
				ctx,
				e.cfg.Decider,
				&stepBefore,
				act.BaseRisk,
				decision.Question{
					Name:         "risk",
					Kind:         decision.KindPredicate,
					Instructions: "Does this planned desktop action involve sensitive credentials, payment, deletion, or unexpected UI state?",
				},
				0.70,
				0.60,
			)
			if riskEval.EffectiveRisk > act.BaseRisk {
				act.BaseRisk = riskEval.EffectiveRisk
			}

			// 4. Deterministic logical step actionID (independent of epoch!) persisted BEFORE proposing to SafetyBroker
			// so epoch bumps or restarts can NEVER silently duplicate logical step seq (Codex P0-2 & P1-2).
			actionID := fmt.Sprintf("%s-s%03d", taskID, seq)
			if e.cfg.Steps != nil {
				if err := e.cfg.Steps.RecordPendingStep(ctx, PendingStepIntent{
					TaskID:     taskID,
					Seq:        seq,
					ActionID:   actionID,
					Epoch:      startEpoch,
					ActionKind: string(act.Kind),
					Summary:    act.Summary,
				}); err != nil {
					res.Status = RunPausedUnknown
					res.Detail = fmt.Sprintf("persist pending step failed (aborted before dispatch): %v", err)
					res.Checkpoint = buildCheckpoint(true, false)
					return res, err
				}
			}

			// 5. Submit proposal strictly via ports.ActionProposer (SafetyBroker IPC).
			// Leave process-local DisplayRevision/TargetRevision unset (0) so cross-process
			// Observer counter differences between fresh dive-runtime and persistent dive-broker
			// never cause false drift rejections; SafetyBroker enforces TargetWindowID + Bounds
			// on Propose and pins its own local DisplayRevision/TargetRevision across approval.
			e.emitProgress("executing", seq, act.Summary)
			t0 := time.Now()
			prop := domain.ActionProposal{
				ActionID:      actionID,
				SessionID:     e.cfg.SessionID,
				Epoch:         startEpoch,
				PrincipalID:   e.cfg.PrincipalID,
				PrincipalRole: e.cfg.PrincipalRole,
				ObservationID: stepBefore.ObservationID,
				Action:        act,
			}
			if bi == 0 && plannerSawLiveCurrentFrame && !isSensObs && !stepBefore.CapturedAt.IsZero() &&
				len(stepBefore.EncodedJPEG) > 0 && isRepeatClickGuardActionKind(act.Kind) {
				if grid := computeClassicObservedTargetGrid(act, stepBefore); grid != "" {
					prop.ObservedTargetGrid = grid
					prop.ObservedAtUnixNano = stepBefore.CapturedAt.UTC().UnixNano()
				}
			}
			propRes, propErr := e.cfg.Proposer.Propose(ctx, prop)
			dispDur := time.Since(t0)
			if e.cfg.Clocks != nil {
				e.cfg.Clocks.Record(telemetry.ClockDisp, dispDur)
			}
			latencyMS := float64(dispDur.Microseconds()) / 1000.0
			res.StepsRun++

			finalizeWithLabel := func(outcome domain.Outcome, label string, verified bool, extraNote string) error {
				stepSummary := act.Summary
				if extraNote != "" {
					if stepSummary == "" {
						stepSummary = extraNote
					} else {
						stepSummary = stepSummary + " | " + extraNote
					}
				}
				entry := StepTranscript{
					Seq:        seq,
					ActionID:   actionID,
					ActionKind: string(act.Kind),
					Summary:    stepSummary,
					Outcome:    label,
					Verified:   verified,
				}
				res.Transcript = append(res.Transcript, entry)
				if verified {
					e.recordVerifiedStep(entry)
				}
				if e.cfg.Steps != nil {
					return e.cfg.Steps.FinalizeStep(ctx, taskID, actionID, outcome, verified, latencyMS)
				}
				return nil
			}
			finalize := func(outcome domain.Outcome, verified bool, extraNote string) error {
				return finalizeWithLabel(outcome, outcomeLabel(outcome), verified, extraNote)
			}

			// 6. Strict outcome state machine — NEVER auto-retry ambiguous/submitted-unverified/unknown actions (Codex P0-2)
			// AND NEVER swallow FinalizeStep persistence errors (Codex P2-3, ZCode P2-2).
			textInterruptNote := interruptedTextNote(act, propRes, propErr)
			if textInterruptNote != "" {
				textInterruptNotePending = textInterruptNote
				advisoryHint = textInterruptNote
			}
			if propErr != nil {
				outcome := propRes.Outcome
				if outcome == domain.OutcomeNotStarted {
					outcome = domain.OutcomeUnknown
				}
				fErr := finalize(outcome, false, textInterruptNote)
				canDriftRetry := outcome == domain.OutcomeRejected &&
					!propRes.ApprovalRequired &&
					strings.TrimSpace(propRes.ChallengeID) == "" &&
					!propRes.ProgressUnconfirmed &&
					propRes.DispatchedRunes == 0 &&
					isPreDispatchVisualDriftError(propErr) &&
					consecutiveDriftRetries < maxPreDispatchDriftRetries
				if canDriftRetry {
					if fErr != nil {
						res.Status = RunPausedUnknown
						res.Detail = fmt.Sprintf("finalize pre-dispatch drift rejection failed: %v", fErr)
						res.Checkpoint = buildCheckpoint(true, false)
						return res, fErr
					}
					consecutiveDriftRetries++
					batchTurnOutcome = "rejected"
					batchTurnVerified = false
					batchHadRejectedOrFailed = true
					pendingInspect = nil
					pendingVerifiedBefore = nil
					seq++
					nextSeq = seq
					if err := sleepCtx(ctx, preDispatchDriftRetryDelay); err != nil {
						res.Status = RunStoppedEpoch
						res.Detail = err.Error()
						res.Checkpoint = buildCheckpoint(false, true)
						return res, err
					}
					if !e.epochValid(startEpoch) {
						res.Status = RunStoppedEpoch
						res.Detail = "execution epoch revoked during pre-dispatch visual drift retry"
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					}
					driftNote := "The screen around the target changed while planning (e.g., page finished loading or an animation/popup moved). Re-evaluate the target on this fresh screenshot before acting."
					advisoryHint = appendAdvisoryIfMissing(driftNote, textInterruptNote)
					break batchLoop
				}
				if outcome == domain.OutcomeRejected || outcome == domain.OutcomeFailed {
					if !turnCommitted {
						commitTurnPair(seq, curGoalVer, turnReqUserText, turnHistImg, isSensObs, turnUsedZoomCrop, turnCallTarget, plan, turnCallMeta, firstNonEmpty(act.Summary, plan.Summary), outcomeLabel(outcome), false)
						turnCommitted = true
					}
					// Fail-closed invariant: Reflector may ONLY provide a read-only sanitized diagnosis
					// when persistence succeeded and zero side effects occurred; it MUST NEVER override
					// fail-closed pause/fail status, CheckpointState, or auto-retry the step.
					if usePrefix && reflectMode != config.PlannerReflectOff &&
						fErr == nil &&
						!propRes.ApprovalRequired &&
						strings.TrimSpace(propRes.ChallengeID) == "" &&
						!propRes.ProgressUnconfirmed &&
						propRes.DispatchedRunes == 0 &&
						ctx.Err() == nil && e.epochValid(startEpoch) {
						turnReflected = true
						rDec, rStatus := runReflect("action_rejected_or_failed", before, seq, baseBudgetOmit)
						switch rStatus {
						case reflectStatusStaleGoal:
							syncGoalUpdate()
						case reflectStatusOK:
							if rDec.FailureDiagnosis != "" {
								res.ClarifyQuestion = sanitizePlannerText(rDec.FailureDiagnosis)
								propErr = fmt.Errorf("%w; reflection: %s", propErr, rDec.FailureDiagnosis)
							}
						}
					}
				}
				if outcome == domain.OutcomeRejected {
					res.Status = RunPausedRejected
					res.Checkpoint = buildCheckpoint(false, false)
				} else {
					res.Status = RunPausedUnknown
					res.Checkpoint = buildCheckpoint(true, false)
				}
				if textInterruptNote != "" {
					res.Detail = propErr.Error() + "; " + textInterruptNote
				} else {
					res.Detail = propErr.Error()
				}
				return res, propErr
			}

			requiredApproval := propRes.ApprovalRequired || strings.TrimSpace(propRes.ChallengeID) != ""
			if propRes.ApprovalRequired {
				if e.cfg.WaitApproval == nil {
					if fErr := finalize(domain.OutcomeNotStarted, false, textInterruptNote); fErr != nil {
						res.Status = RunPausedUnknown
						res.Detail = fmt.Sprintf("finalize approval pause failed: %v", fErr)
						res.Checkpoint = buildCheckpoint(true, false)
						return res, fErr
					}
					res.Status = RunPausedApproval
					res.ChallengeID = propRes.ChallengeID
					res.Detail = propRes.Reason
					res.Checkpoint = buildCheckpoint(true, false)
					return res, nil
				}

				// Durable approval continuation: keep step pending in StepPersistence while awaiting
				// broker-authoritative resolution (NEVER re-propose the same actionID).
				e.emitProgress("awaiting_approval", seq, propRes.Reason)
				waited, wErr := e.cfg.WaitApproval(ctx, prop.ActionID, startEpoch)
				latencyMS = float64(time.Since(t0).Microseconds()) / 1000.0
				if wErr != nil {
					_ = finalize(domain.OutcomeUnknown, false, textInterruptNote)
					res.Status = RunPausedUnknown
					res.ChallengeID = propRes.ChallengeID
					res.Detail = wErr.Error()
					res.Checkpoint = buildCheckpoint(true, false)
					return res, wErr
				}
				if waited.ActionID != "" && waited.ActionID != prop.ActionID {
					_ = finalize(domain.OutcomeUnknown, false, textInterruptNote)
					res.Status = RunPausedUnknown
					res.ChallengeID = propRes.ChallengeID
					res.Detail = "approval wait returned mismatched action ID"
					res.Checkpoint = buildCheckpoint(true, false)
					return res, nil
				}
				if waited.Epoch != 0 && waited.Epoch != startEpoch {
					_ = finalize(domain.OutcomeUnknown, false, textInterruptNote)
					res.Status = RunPausedUnknown
					res.ChallengeID = propRes.ChallengeID
					res.Detail = fmt.Sprintf("execution epoch changed during approval wait (%d -> %d)", startEpoch, waited.Epoch)
					res.Checkpoint = buildCheckpoint(true, false)
					return res, nil
				}
				if waited.Outcome == domain.OutcomeNotStarted {
					_ = finalize(domain.OutcomeUnknown, false, textInterruptNote)
					res.Status = RunPausedUnknown
					res.ChallengeID = propRes.ChallengeID
					res.Detail = "approval wait ended without a terminal broker outcome"
					res.Checkpoint = buildCheckpoint(true, false)
					return res, nil
				}
				propRes.Outcome = waited.Outcome
				propRes.Reason = waited.Reason
				propRes.ApprovalRequired = false
				propRes.DispatchedRunes = waited.DispatchedRunes
				propRes.ProgressUnconfirmed = waited.ProgressUnconfirmed
				if note := interruptedTextNote(act, propRes, nil); note != "" {
					textInterruptNote = note
					textInterruptNotePending = note
					advisoryHint = note
				}
			}

			switch propRes.Outcome {
			case domain.OutcomeVerified:
				if fErr := finalize(domain.OutcomeVerified, true, textInterruptNote); fErr != nil {
					res.Status = RunPausedUnknown
					res.Detail = fmt.Sprintf("finalize verified step failed: %v", fErr)
					res.Checkpoint = buildCheckpoint(true, false)
					return res, fErr
				}
				consecutiveDriftRetries = 0
				if isVerifiedOSMutatingStep(act.Kind, "verified", true) {
					metrics.VerifiedMutatingSteps++
				}
				if act.Hold {
					hasHeldInput = true
				} else if act.Kind == domain.ActionRelease {
					hasHeldInput = false
				}
				if !isSensObs {
					switch act.Kind {
					case domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick, domain.ActionMove:
						if act.TargetPoint.Valid() {
							pt := act.TargetPoint
							lastLandingPt = &pt
							lastLandingWinID = stepBefore.ActiveWindow.WindowID
						}
					case domain.ActionDrag:
						if act.EndPoint.Valid() {
							pt := act.EndPoint
							lastLandingPt = &pt
							lastLandingWinID = stepBefore.ActiveWindow.WindowID
						}
					case domain.ActionOpenURL, domain.ActionOpenApp, domain.ActionFocusWindow:
						lastLandingPt = nil
						lastLandingWinID = ""
					}
				}
				batchTurnOutcome = "verified"
				batchTurnVerified = true
				batchTurnSummary = firstNonEmpty(act.Summary, batchTurnSummary)
				commitOpenedBrowser(act, explicitOrTaskBrowser)
				if textInterruptNote == "" {
					textInterruptNotePending = ""
				}
				softUnchangedAntiRepeatActive = false
				consecutiveWaits = 0
				pendingWaitBaseline = nil
				batchHasNonWait = true
				seq++
				nextSeq = seq
				prevSubActionKind = act.Kind
				lastBatchActionKey = actionBucketKey(act)
				lastNonWaitActionKey = lastBatchActionKey
				lastActionUnconfirmedHighRisk = (act.Irreversible || act.BaseRisk >= domain.RiskL3HighRisk) && propRes.ProgressUnconfirmed
				lastStepWasVerifiedProgress = !lastActionUnconfirmedHighRisk && hasObservedChangeFromBaseline(before)
				allowAAARepeat := isLinearProgressActionKind(act.Kind) && lastStepWasVerifiedProgress
				prevConsecOsc := recordActionForOscillation(lastBatchActionKey, allowAAARepeat)
				if prevConsecOsc > 0 && !oscillating && lastStepWasVerifiedProgress {
					clearOscillationHistory()
				}
				updateProgressBaseline(before)
				if act.Kind == domain.ActionScroll {
					lastScrollOrHighMotionAt = time.Now()
				}
				if !e.epochValid(startEpoch) {
					res.Status = RunStoppedEpoch
					res.Detail = "execution epoch revoked after verified step"
					res.Checkpoint = buildCheckpoint(false, true)
					return res, nil
				}
				if consecutiveOscillations >= maxConsecutiveOscillations {
					res.Status = RunPausedUnchangedScreen
					res.Detail = fmt.Sprintf("repeated action oscillation detected across %d consecutive turns; paused safely", consecutiveOscillations)
					res.Checkpoint = buildCheckpoint(false, true)
					return res, nil
				}
				if act.Kind == domain.ActionScroll {
					if err := sleepCtx(ctx, e.cfg.PostScrollSettleDelay); err != nil {
						res.Status = RunStoppedEpoch
						res.Detail = err.Error()
						res.Checkpoint = buildCheckpoint(false, true)
						return res, err
					}
				}
				if isNavigationActionKind(act.Kind) && bi < len(batchActions)-1 {
					pendingVerifiedBefore = nil
					break batchLoop
				}
				if bi == len(batchActions)-1 {
					if !batchSawVerifiedChange && len(batchBefore.EncodedJPEG) > 0 {
						pendingVerifiedBefore = &verifiedScreenBaseline{
							digest:      computeInteriorPerceptualDigest(batchBefore.EncodedJPEG),
							windowID:    batchBefore.ActiveWindow.WindowID,
							windowTitle: batchBefore.ActiveWindow.Title,
							actionKey:   lastBatchActionKey,
						}
					} else {
						pendingVerifiedBefore = nil
					}
				}

			case domain.OutcomeSubmitted:
				// Codex P0-2 & ZCode P2-7: Verify epoch BEFORE post-action capture, then require substantive
				// PostVerifier confirmation before advancing; otherwise PAUSE cleanly.
				if !e.epochValid(startEpoch) {
					_ = finalize(domain.OutcomeSubmitted, false, textInterruptNote)
					res.Status = RunStoppedEpoch
					res.Detail = "execution epoch revoked before post-action verification"
					res.Checkpoint = buildCheckpoint(true, false)
					return res, nil
				}
				if e.cfg.PostVerifier == nil && e.cfg.PostVerifierEx == nil {
					_ = finalize(domain.OutcomeSubmitted, false, textInterruptNote)
					res.Status = RunPausedUnverified
					res.Detail = "action submitted to OS without PostVerifier; paused to prevent duplicate execution"
					if textInterruptNote != "" {
						res.Detail = res.Detail + "; " + textInterruptNote
					}
					res.Checkpoint = buildCheckpoint(true, false)
					return res, nil
				}
				if act.Kind == domain.ActionScroll {
					lastScrollOrHighMotionAt = time.Now()
					if err := sleepCtx(ctx, e.cfg.PostScrollSettleDelay); err != nil {
						_ = finalize(domain.OutcomeSubmitted, false, textInterruptNote)
						res.Status = RunStoppedEpoch
						res.Detail = err.Error()
						res.Checkpoint = buildCheckpoint(true, false)
						return res, err
					}
				}
				var after domain.ObservationSnapshot
				var capErr error
				if act.Kind == domain.ActionOpenURL || act.Kind == domain.ActionOpenApp || act.Kind == domain.ActionFocusWindow {
					after, capErr = e.waitForNavigationSettle(ctx, startEpoch, stepBefore)
				} else {
					after, capErr = e.captureSafeObservation(ctx, startEpoch)
				}
				if capErr != nil {
					_ = finalize(domain.OutcomeSubmitted, false, textInterruptNote)
					res.Status = RunPausedUnverified
					res.Detail = fmt.Sprintf("post-action observation failed: %v", capErr)
					if textInterruptNote != "" {
						res.Detail = res.Detail + "; " + textInterruptNote
					}
					res.Checkpoint = buildCheckpoint(true, false)
					return res, nil
				}
				e.emitProgress("verifying", seq, act.Summary)
				var pvRes PostVerifyResult
				if e.cfg.PostVerifierEx != nil {
					pvRes = e.cfg.PostVerifierEx(ctx, stepBefore, after, act)
				} else {
					vOK, vDetail := e.cfg.PostVerifier(ctx, stepBefore, after, act)
					pvRes = PostVerifyResult{OK: vOK, Detail: vDetail}
				}
				if pvRes.LatestSnapshot != nil && !pvRes.LatestSnapshot.SelfPolluted &&
					(len(stepBefore.EncodedJPEG) == 0 || len(pvRes.LatestSnapshot.EncodedJPEG) > 0) {
					after = *pvRes.LatestSnapshot
				}
				ok, detail := pvRes.OK, pvRes.Detail
				if !ok && pvRes.SoftUnchanged &&
					!requiredApproval &&
					isDiscretePointerClick(act.Kind) &&
					!act.Irreversible &&
					act.BaseRisk < domain.RiskL3HighRisk &&
					(pvRes.LatestSnapshot == nil || (!pvRes.LatestSnapshot.SelfPolluted && (len(stepBefore.EncodedJPEG) == 0 || len(pvRes.LatestSnapshot.EncodedJPEG) > 0))) {
					clickedEl := resolveClickAXElement(batchElemIDs[bi], topAX, rawAXEls, act.TargetPoint, stepBefore)
					isEditableOrUnknownAX := clickedEl == nil || isEditableFocusAXRole(clickedEl.Role)
					isSameWindowFollowupInput := bi+1 < len(batchActions) &&
						batchActions[bi+1].Kind == domain.ActionText &&
						!IsSensitiveObservation(after) &&
						after.ActiveWindow.WindowID != "" &&
						after.ActiveWindow.WindowID == stepBefore.ActiveWindow.WindowID &&
						after.ActiveWindow.PID == stepBefore.ActiveWindow.PID &&
						after.ActiveWindow.Title == stepBefore.ActiveWindow.Title &&
						after.TopModalWindow == nil &&
						isEditableOrUnknownAX
					if len(batchActions) == 1 || isSameWindowFollowupInput {
						if fErr := finalizeWithLabel(domain.OutcomeSubmitted, outcomeSubmittedNoVisualDelta, false, textInterruptNote); fErr != nil {
							res.Status = RunPausedUnknown
							res.Detail = fmt.Sprintf("finalize soft-unchanged step failed: %v", fErr)
							res.Checkpoint = buildCheckpoint(true, false)
							return res, fErr
						}
						consecutiveDriftRetries = 0
						batchTurnOutcome = outcomeSubmittedNoVisualDelta
						batchTurnVerified = false
						batchTurnSummary = firstNonEmpty(act.Summary, batchTurnSummary)
						latestObsForReflect = after
						seq++
						nextSeq = seq
						bucket := actionBucketKey(act)
						consecutiveUnchanged++
						if lastUnchangedActionKey == bucket {
							sameActionUnchanged++
						} else {
							sameActionUnchanged = 1
							lastUnchangedActionKey = bucket
						}
						softUnchangedAntiRepeatActive = true
						lastStepWasVerifiedProgress = false
						lastActionUnconfirmedHighRisk = false
						consecutiveWaits = 0
						pendingWaitBaseline = nil
						batchHasNonWait = true
						recordActionForOscillation(bucket, false)
						stepBefore = after
						prevSubActionKind = act.Kind
						lastBatchActionKey = bucket
						lastNonWaitActionKey = bucket
						pendingVerifiedBefore = nil
						if consecutiveUnchanged >= e.cfg.UnchangedScreenLimit {
							res.Status = RunPausedUnchangedScreen
							res.Detail = fmt.Sprintf("click produced no visible UI change across %d consecutive attempts (%s)", consecutiveUnchanged, detail)
							res.Checkpoint = buildCheckpoint(false, true)
							return res, nil
						}
						if consecutiveOscillations >= maxConsecutiveOscillations {
							res.Status = RunPausedUnchangedScreen
							res.Detail = fmt.Sprintf("repeated action oscillation detected across %d consecutive turns; paused safely", consecutiveOscillations)
							res.Checkpoint = buildCheckpoint(false, true)
							return res, nil
						}
						if isSameWindowFollowupInput && e.epochValid(startEpoch) {
							continue
						}
						advisoryHint = appendAdvisoryIfMissing(
							fmt.Sprintf("Reflection [Level %d/3]: Previous click at (%.0f, %.0f) produced no visible UI change after 480ms; do NOT click the exact same coordinates again — try inspect_roi (2x zoom), wait (for page load/animation), a keyboard shortcut, scrolling, switching window focus, or finish if the goal is already satisfied.", min(consecutiveUnchanged, 2), act.TargetPoint.X, act.TargetPoint.Y),
							textInterruptNote,
						)
						break batchLoop
					}
				}
				if ok && pvRes.SoftUnchanged && !act.Irreversible && act.BaseRisk < domain.RiskL3HighRisk {
					softLabel := outcomeSubmittedSoftUnchanged
					if isDiscretePointerClick(act.Kind) {
						softLabel = outcomeSubmittedNoVisualDelta
					} else if act.Kind != domain.ActionScroll {
						softLabel = string(domain.OutcomeSubmitted)
					}
					if fErr := finalizeWithLabel(domain.OutcomeSubmitted, softLabel, false, textInterruptNote); fErr != nil {
						res.Status = RunPausedUnknown
						res.Detail = fmt.Sprintf("finalize soft-unchanged step failed: %v", fErr)
						res.Checkpoint = buildCheckpoint(true, false)
						return res, fErr
					}
					consecutiveDriftRetries = 0
					batchTurnOutcome = softLabel
					batchTurnVerified = false
					batchTurnSummary = firstNonEmpty(act.Summary, batchTurnSummary)
					latestObsForReflect = after
					commitOpenedBrowser(act, explicitOrTaskBrowser)
					seq++
					nextSeq = seq
					bucket := actionBucketKey(act)
					consecutiveUnchanged++
					if lastUnchangedActionKey == bucket {
						sameActionUnchanged++
					} else {
						sameActionUnchanged = 1
						lastUnchangedActionKey = bucket
					}
					softUnchangedAntiRepeatActive = true
					lastStepWasVerifiedProgress = false
					lastActionUnconfirmedHighRisk = false
					consecutiveWaits = 0
					pendingWaitBaseline = nil
					batchHasNonWait = true
					recordActionForOscillation(bucket, false)
					stepBefore = after
					prevSubActionKind = act.Kind
					lastBatchActionKey = bucket
					lastNonWaitActionKey = bucket
					pendingVerifiedBefore = nil
					if consecutiveUnchanged >= e.cfg.UnchangedScreenLimit {
						res.Status = RunPausedUnchangedScreen
						res.Detail = fmt.Sprintf("screen unchanged across %d consecutive soft-unchanged steps (%s)", consecutiveUnchanged, detail)
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					}
					if consecutiveOscillations >= maxConsecutiveOscillations {
						res.Status = RunPausedUnchangedScreen
						res.Detail = fmt.Sprintf("repeated action oscillation detected across %d consecutive turns; paused safely", consecutiveOscillations)
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					}
					advisoryHint = appendAdvisoryIfMissing(
						fmt.Sprintf("Reflection [Level %d/3]: Previous %s produced no confirmed directional change (%s); do NOT repeat the exact same action — try inspect_roi (2x zoom), wait (for page load/animation), a keyboard shortcut, a different scroll area/boundary, switching window focus, or finish if the goal is already satisfied.", min(consecutiveUnchanged, 2), act.Kind, detail),
						textInterruptNote,
					)
					// Always exit the current micro-batch when an action produced no confirmed change
					// so subsequent actions (e.g. a click assuming a scroll shifted the page) re-observe first.
					break batchLoop
				}
				if fErr := finalize(domain.OutcomeSubmitted, ok, textInterruptNote); fErr != nil {
					res.Status = RunPausedUnknown
					res.Detail = fmt.Sprintf("finalize submitted step failed: %v", fErr)
					res.Checkpoint = buildCheckpoint(true, false)
					return res, fErr
				}
				if !ok {
					res.Status = RunPausedUnverified
					res.Detail = detail
					if res.Detail == "" {
						res.Detail = "postcondition verification did not confirm submitted action; paused"
					}
					if textInterruptNote != "" {
						res.Detail = res.Detail + "; " + textInterruptNote
					}
					res.Checkpoint = buildCheckpoint(true, false)
					return res, nil
				}
				consecutiveDriftRetries = 0
				if isVerifiedOSMutatingStep(act.Kind, "submitted", ok) {
					metrics.VerifiedMutatingSteps++
				}
				if act.Hold {
					hasHeldInput = true
				} else if act.Kind == domain.ActionRelease {
					hasHeldInput = false
				}
				if !isSensObs {
					switch act.Kind {
					case domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick, domain.ActionMove:
						if act.TargetPoint.Valid() {
							pt := act.TargetPoint
							lastLandingPt = &pt
							lastLandingWinID = stepBefore.ActiveWindow.WindowID
						}
					case domain.ActionDrag:
						if act.EndPoint.Valid() {
							pt := act.EndPoint
							lastLandingPt = &pt
							lastLandingWinID = stepBefore.ActiveWindow.WindowID
						}
					case domain.ActionOpenURL, domain.ActionOpenApp, domain.ActionFocusWindow:
						lastLandingPt = nil
						lastLandingWinID = ""
					}
				}
				batchTurnOutcome = "submitted"
				batchTurnVerified = ok
				batchTurnSummary = firstNonEmpty(act.Summary, batchTurnSummary)
				latestObsForReflect = after
				commitOpenedBrowser(act, explicitOrTaskBrowser)
				if textInterruptNote == "" {
					textInterruptNotePending = ""
				}
				softUnchangedAntiRepeatActive = false
				consecutiveWaits = 0
				pendingWaitBaseline = nil
				batchHasNonWait = true
				seq++
				nextSeq = seq
				changed := hasObservedChangeBetween(stepBefore, after)
				stepBefore = after
				prevSubActionKind = act.Kind
				lastBatchActionKey = actionBucketKey(act)
				lastNonWaitActionKey = lastBatchActionKey
				lastActionUnconfirmedHighRisk = (act.Irreversible || act.BaseRisk >= domain.RiskL3HighRisk) && (propRes.ProgressUnconfirmed || pvRes.SoftUnchanged)
				lastStepWasVerifiedProgress = ok && !pvRes.SoftUnchanged && !lastActionUnconfirmedHighRisk && changed
				allowAAARepeat := isLinearProgressActionKind(act.Kind) && lastStepWasVerifiedProgress
				prevConsecOsc := recordActionForOscillation(lastBatchActionKey, allowAAARepeat)
				if prevConsecOsc > 0 && !oscillating && lastStepWasVerifiedProgress {
					clearOscillationHistory()
				}
				updateProgressBaseline(after)
				pendingVerifiedBefore = nil
				if consecutiveOscillations >= maxConsecutiveOscillations {
					res.Status = RunPausedUnchangedScreen
					res.Detail = fmt.Sprintf("repeated action oscillation detected across %d consecutive turns; paused safely", consecutiveOscillations)
					res.Checkpoint = buildCheckpoint(false, true)
					return res, nil
				}
				if isNavigationActionKind(act.Kind) && bi < len(batchActions)-1 {
					break batchLoop
				}
				if bi == len(batchActions)-1 {
					if !batchSawVerifiedChange && len(batchBefore.EncodedJPEG) > 0 {
						base := verifiedScreenBaseline{
							digest:      computeInteriorPerceptualDigest(batchBefore.EncodedJPEG),
							windowID:    batchBefore.ActiveWindow.WindowID,
							windowTitle: batchBefore.ActiveWindow.Title,
							actionKey:   lastBatchActionKey,
						}
						if shouldPause, uDetail := evaluateUnchanged(base, after); shouldPause {
							res.Status = RunPausedUnchangedScreen
							res.Detail = uDetail
							res.Checkpoint = buildCheckpoint(false, true)
							return res, nil
						}
					}
				} else if len(after.EncodedJPEG) > 0 && len(batchBefore.EncodedJPEG) > 0 {
					sameWindow := after.ActiveWindow.WindowID == batchBefore.ActiveWindow.WindowID &&
						after.ActiveWindow.Title == batchBefore.ActiveWindow.Title
					if !sameWindow || !computeInteriorPerceptualDigest(after.EncodedJPEG).unchangedFrom(computeInteriorPerceptualDigest(batchBefore.EncodedJPEG)) {
						batchSawVerifiedChange = true
						consecutiveUnchanged = 0
						sameActionUnchanged = 0
						lastUnchangedActionKey = ""
						softUnchangedAntiRepeatActive = false
						if textInterruptNote == "" {
							advisoryHint = ""
						}
					}
				}

			case domain.OutcomeUnknown:
				_ = finalize(domain.OutcomeUnknown, false, textInterruptNote)
				res.Status = RunPausedUnknown
				res.Detail = propRes.Reason
				if textInterruptNote != "" {
					if res.Detail == "" {
						res.Detail = textInterruptNote
					} else {
						res.Detail = res.Detail + "; " + textInterruptNote
					}
				}
				res.Checkpoint = buildCheckpoint(true, false)
				return res, nil

			default:
				if fErr := finalize(propRes.Outcome, false, textInterruptNote); fErr != nil {
					res.Status = RunPausedUnknown
					res.Detail = fmt.Sprintf("finalize rejected/failed step failed: %v", fErr)
					res.Checkpoint = buildCheckpoint(true, false)
					return res, fErr
				}
				rejLabel := outcomeLabel(propRes.Outcome)
				if !turnCommitted {
					commitTurnPair(seq, curGoalVer, turnReqUserText, turnHistImg, isSensObs, turnUsedZoomCrop, turnCallTarget, plan, turnCallMeta, firstNonEmpty(act.Summary, plan.Summary), rejLabel, false)
					turnCommitted = true
				}
				// Fail-closed invariant: Reflector may ONLY enrich Detail/ClarifyQuestion with a
				// read-only sanitized diagnosis when zero side effects occurred; it MUST NEVER
				// convert OutcomeRejected/OutcomeFailed into RunCompleted or auto-retry.
				if usePrefix && reflectMode != config.PlannerReflectOff &&
					(propRes.Outcome == domain.OutcomeRejected || propRes.Outcome == domain.OutcomeFailed) &&
					!propRes.ApprovalRequired &&
					strings.TrimSpace(propRes.ChallengeID) == "" &&
					!propRes.ProgressUnconfirmed &&
					propRes.DispatchedRunes == 0 &&
					ctx.Err() == nil && e.epochValid(startEpoch) {
					turnReflected = true
					rDec, rStatus := runReflect("action_rejected_or_failed", stepBefore, seq, baseBudgetOmit)
					switch rStatus {
					case reflectStatusStaleGoal:
						syncGoalUpdate()
					case reflectStatusOK:
						if rDec.FailureDiagnosis != "" {
							res.ClarifyQuestion = sanitizePlannerText(rDec.FailureDiagnosis)
							if propRes.Reason == "" {
								propRes.Reason = rDec.FailureDiagnosis
							} else {
								propRes.Reason = propRes.Reason + "; reflection: " + rDec.FailureDiagnosis
							}
						}
					}
				}
				res.Status = RunPausedRejected
				res.Detail = propRes.Reason
				if textInterruptNote != "" {
					if res.Detail == "" {
						res.Detail = textInterruptNote
					} else {
						res.Detail = res.Detail + "; " + textInterruptNote
					}
				}
				res.Checkpoint = buildCheckpoint(false, false)
				return res, nil
			}
		}

		if usePrefix && !turnCommitted {
			commitTurnPair(turnStartSeq, curGoalVer, turnReqUserText, turnHistImg, isSensObs, turnUsedZoomCrop, turnCallTarget, plan, turnCallMeta, batchTurnSummary, batchTurnOutcome, batchTurnVerified)
			turnCommitted = true
		}

		if usePrefix && !turnReflected && reflectMode != config.PlannerReflectOff && ctx.Err() == nil && e.epochValid(startEpoch) {
			reflectTrigger := ""
			switch {
			case batchHadRejectedOrFailed:
				reflectTrigger = "action_rejected_or_failed"
			case (consecutiveUnchanged >= 1 && (batchHasNonWait || consecutiveWaits > maxConsecutivePureWaits)) || oscillating || consecutiveOscillations >= 1:
				reflectTrigger = "unchanged_or_oscillation"
			case batchHasNonWait && metrics.VerifiedMutatingSteps > 0 && metrics.VerifiedMutatingSteps-lastReflectMutatingStep >= reflectMilestoneInterval:
				reflectTrigger = "milestone_6_steps"
				lastReflectMutatingStep = metrics.VerifiedMutatingSteps
			case reflectMode == config.PlannerReflectAlways:
				reflectTrigger = "always"
			}
			if reflectTrigger != "" {
				reflectObs := latestObsForReflect
				reflectBaseOmit := baseBudgetOmit
				if batchTurnOutcome == "verified" && batchHasNonWait &&
					(reflectTrigger == "always" || reflectTrigger == "milestone_6_steps") &&
					!reflectBaseOmit && e.epochValid(startEpoch) {
					if freshObs, capErr := e.captureSafeObservation(ctx, startEpoch); capErr == nil && !freshObs.SelfPolluted {
						reflectObs = freshObs
					} else {
						reflectObs = domain.ObservationSnapshot{ActiveWindow: latestObsForReflect.ActiveWindow}
						reflectBaseOmit = true
					}
				}
				rDec, rStatus := runReflect(reflectTrigger, reflectObs, turnStartSeq, reflectBaseOmit)
				switch rStatus {
				case reflectStatusCanceled:
					res.Status = RunStoppedEpoch
					res.Detail = ctx.Err().Error()
					res.Checkpoint = buildCheckpoint(false, true)
					return res, ctx.Err()
				case reflectStatusEpochLost:
					res.Status = RunStoppedEpoch
					res.Detail = "execution epoch revoked during reflection"
					res.Checkpoint = buildCheckpoint(false, true)
					return res, nil
				case reflectStatusStaleGoal:
					syncGoalUpdate()
					advisoryHint = "User revised the task goal; preserve already verified steps and continue toward the updated goal."
				case reflectStatusOK:
					if rDec.GoalSatisfied && !rDec.ShouldContinue {
						res.Status = RunCompleted
						res.Summary = firstNonEmpty(rDec.NextActionPlan, batchTurnSummary, "goal satisfied")
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					}
					if !rDec.GoalSatisfied && !rDec.ShouldContinue {
						cq := firstNonEmpty(rDec.FailureDiagnosis, rDec.NextActionPlan, "reflection paused task for clarification")
						res.Status = RunPausedClarification
						res.ClarifyQuestion = cq
						res.Detail = cq
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					}
					reflAdv := formatReflectionAdvisory(rDec, reflectTrigger)
					appendReflectTurn(turnStartSeq, curGoalVer, reflAdv)
					advisoryHint = appendAdvisoryIfMissing(advisoryHint, reflAdv)
				}
			}
		}

		// Extend step ceiling boundedly (+2 per extension, max +10 above baseMaxSteps) ONLY when
		// real verified progress is occurring without stalls, oscillation, or unconfirmed high-risk steps.
		if res.StepsRun >= stepCeiling &&
			stepCeiling < maxExtendedCeiling &&
			lastStepWasVerifiedProgress &&
			consecutiveUnchanged == 0 &&
			!lastActionUnconfirmedHighRisk &&
			!oscillating &&
			progressExtensions < maxProgressStepBonus {
			add := min(progressExtensionIncrement, maxExtendedCeiling-stepCeiling)
			if add > 0 {
				stepCeiling += add
				maxLoopTurns += add
				progressExtensions += add
			}
		}
	}

	res.Status = RunPausedMaxSteps
	res.Detail = fmt.Sprintf("reached max step limit (%d)", stepCeiling)
	res.Checkpoint = buildCheckpoint(false, true)
	return res, nil
}

func isLinearProgressActionKind(kind domain.ActionKind) bool {
	return kind == domain.ActionScroll || kind == domain.ActionPress || kind == domain.ActionHotkey
}

func isActionOscillating(keys []string) bool {
	return isActionOscillatingWithMode(keys, false)
}

func isActionOscillatingWithMode(keys []string, allowAAARepeat bool) bool {
	n := len(keys)
	if !allowAAARepeat && n >= 3 && keys[n-1] == keys[n-2] && keys[n-2] == keys[n-3] {
		return true
	}
	if n >= 4 && keys[n-1] == keys[n-3] && keys[n-2] == keys[n-4] && keys[n-1] != keys[n-2] {
		return true
	}
	return false
}

func isZeroSideEffectOpenAppNotFound(act domain.Action, propRes domain.ActionResult, propErr error) bool {
	if act.Kind != domain.ActionOpenApp || act.Irreversible || act.BaseRisk >= domain.RiskL3HighRisk {
		return false
	}
	if propRes.ApprovalRequired || strings.TrimSpace(propRes.ChallengeID) != "" || propRes.ProgressUnconfirmed || propRes.DispatchedRunes > 0 {
		return false
	}
	if errors.Is(propErr, context.Canceled) || errors.Is(propErr, context.DeadlineExceeded) {
		return false
	}
	if propRes.Outcome != domain.OutcomeFailed {
		return false
	}
	raw := strings.ToLower(strings.TrimSpace(propRes.Reason))
	if propErr != nil {
		if raw == "" {
			raw = strings.ToLower(strings.TrimSpace(propErr.Error()))
		} else {
			raw = raw + " " + strings.ToLower(strings.TrimSpace(propErr.Error()))
		}
	}
	for _, sig := range []string{
		"[open_app_not_found]",
		"unable to find application",
		"cannot find application",
		"application not found",
		"app not found",
		"not found in app paths or path",
		"not installed",
		"no such application",
	} {
		if strings.Contains(raw, sig) {
			return true
		}
	}
	return false
}

func (e *Engine) tryRunAXHoverFastPath(
	ctx context.Context,
	taskID string,
	prompt string,
	startEpoch uint64,
	seq int,
	hoverTarget string,
	hoverHint grounding.SpatialHint,
	res *RunResult,
	nextSeq *int,
	buildCheckpoint func(ambiguous bool, safe bool) CheckpointState,
	commitOpenedBrowser func(act domain.Action, explicitBrowser string),
) (RunResult, bool, error) {
	if err := ctx.Err(); err != nil || !e.epochValid(startEpoch) {
		return RunResult{}, false, nil
	}
	obs, err := e.captureSafeObservation(ctx, startEpoch)
	if err != nil || obs.ActiveWindow.PID <= 0 {
		return RunResult{}, false, nil
	}
	var axEls []grounding.Element
	var axTruncated bool
	if e.cfg.AXSnapshotFn != nil {
		axEls, axTruncated = e.cfg.AXSnapshotFn(ctx, obs.ActiveWindow.PID)
	} else if e.cfg.AXElementsFn != nil {
		axEls = e.cfg.AXElementsFn(ctx, obs.ActiveWindow.PID)
	}
	if len(axEls) == 0 {
		return RunResult{}, false, nil
	}
	gRes, gErr := grounding.ResolveTarget(ctx, nil, grounding.ResolveRequest{
		Mode:              grounding.ModeAXOnly,
		Target:            hoverTarget,
		SpatialHint:       hoverHint,
		Elements:          axEls,
		SnapshotTruncated: axTruncated,
	})
	if gErr != nil || !gRes.Point.Valid() {
		return RunResult{}, false, nil
	}
	summary := "Hover " + sanitizePlannerText(hoverTarget)
	moveAct := domain.Action{
		Kind:           domain.ActionMove,
		TargetWindowID: obs.ActiveWindow.WindowID,
		TargetPoint:    gRes.Point,
		Summary:        summary,
		BaseRisk:       domain.RiskL1LowImpact,
	}
	hoverRes, _, hoverErr := e.runMicroCommandFastPath(ctx, taskID, prompt, startEpoch, seq, moveAct, summary, res, nextSeq, buildCheckpoint, commitOpenedBrowser)
	return hoverRes, true, hoverErr
}

func (e *Engine) runMicroCommandFastPath(
	ctx context.Context,
	taskID string,
	prompt string,
	startEpoch uint64,
	seq int,
	microAct domain.Action,
	doneSummary string,
	res *RunResult,
	nextSeq *int,
	buildCheckpoint func(ambiguous bool, safe bool) CheckpointState,
	commitOpenedBrowser func(act domain.Action, explicitBrowser string),
) (RunResult, bool, error) {
	if err := ctx.Err(); err != nil {
		res.Status = RunStoppedEpoch
		res.Detail = err.Error()
		res.Checkpoint = buildCheckpoint(false, true)
		return *res, false, err
	}
	if !e.epochValid(startEpoch) {
		res.Status = RunStoppedEpoch
		res.Detail = "execution epoch revoked before micro-command observation"
		res.Checkpoint = buildCheckpoint(false, true)
		return *res, false, nil
	}

	tObs := time.Now()
	obs, err := e.captureSafeObservation(ctx, startEpoch)
	if e.cfg.Clocks != nil {
		e.cfg.Clocks.Record(telemetry.ClockObs, time.Since(tObs))
	}
	if err != nil {
		res.Status = RunPausedPrivacy
		res.Detail = err.Error()
		res.Checkpoint = buildCheckpoint(false, true)
		return *res, false, err
	}
	if obs.ObservationID == "" {
		obs.ObservationID = fmt.Sprintf("%s-obs-%03d", taskID, seq)
	}

	act := microAct
	if act.Kind == domain.ActionOpenURL && strings.TrimSpace(act.App) == "" {
		intent := domain.AnalyzePromptBrowserIntent(prompt, runtime.GOOS)
		if intent.Affirmative != "" {
			act.App = intent.Affirmative
			act.DisableBrowserInheritance = false
		} else if intent.Blocked() {
			act.App = ""
			act.DisableBrowserInheritance = true
		}
	}
	if act.TargetWindowID == "" && act.Kind != domain.ActionOpenURL && act.Kind != domain.ActionOpenApp {
		act.TargetWindowID = obs.ActiveWindow.WindowID
	}
	if act.Summary == "" {
		act.Summary = doneSummary
	}

	actionID := fmt.Sprintf("%s-s%03d", taskID, seq)
	if e.cfg.Steps != nil {
		if err := e.cfg.Steps.RecordPendingStep(ctx, PendingStepIntent{
			TaskID:     taskID,
			Seq:        seq,
			ActionID:   actionID,
			Epoch:      startEpoch,
			ActionKind: string(act.Kind),
			Summary:    act.Summary,
		}); err != nil {
			res.Status = RunPausedUnknown
			res.Detail = fmt.Sprintf("persist pending micro-command failed (aborted before dispatch): %v", err)
			res.Checkpoint = buildCheckpoint(true, false)
			return *res, false, err
		}
	}

	if !e.epochValid(startEpoch) {
		res.Status = RunStoppedEpoch
		res.Detail = "execution epoch revoked before micro-command proposal"
		res.Checkpoint = buildCheckpoint(false, true)
		return *res, false, nil
	}

	e.emitProgress("executing", seq, act.Summary)
	t0 := time.Now()
	prop := domain.ActionProposal{
		ActionID:      actionID,
		SessionID:     e.cfg.SessionID,
		Epoch:         startEpoch,
		PrincipalID:   e.cfg.PrincipalID,
		PrincipalRole: e.cfg.PrincipalRole,
		ObservationID: obs.ObservationID,
		Action:        act,
	}
	propRes, propErr := e.cfg.Proposer.Propose(ctx, prop)
	dispDur := time.Since(t0)
	if e.cfg.Clocks != nil {
		e.cfg.Clocks.Record(telemetry.ClockDisp, dispDur)
	}
	latencyMS := float64(dispDur.Microseconds()) / 1000.0
	res.StepsRun++

	finalize := func(outcome domain.Outcome, verified bool) error {
		res.Transcript = append(res.Transcript, StepTranscript{
			Seq:        seq,
			ActionID:   actionID,
			ActionKind: string(act.Kind),
			Summary:    act.Summary,
			Outcome:    outcomeLabel(outcome),
			Verified:   verified,
		})
		if e.cfg.Steps != nil {
			return e.cfg.Steps.FinalizeStep(ctx, taskID, actionID, outcome, verified, latencyMS)
		}
		return nil
	}

	tryRecoverMissingLocalApp := func() (RunResult, bool, bool, error) {
		if !isZeroSideEffectOpenAppNotFound(act, propRes, propErr) || ctx.Err() != nil || !e.epochValid(startEpoch) {
			return RunResult{}, false, false, nil
		}
		if webURL, ok := LookupHybridWebFallbackURL(act.Text); ok {
			if fErr := finalize(domain.OutcomeFailed, false); fErr != nil {
				res.Status = RunPausedUnknown
				res.Detail = fmt.Sprintf("finalize missing-app micro-command failed: %v", fErr)
				res.Checkpoint = buildCheckpoint(true, false)
				return *res, false, true, fErr
			}
			*nextSeq = seq + 1
			urlSum := "Open URL " + webURL
			urlAct := domain.Action{
				Kind:     domain.ActionOpenURL,
				Text:     webURL,
				Summary:  urlSum,
				BaseRisk: domain.RiskL1LowImpact,
			}
			r2, fb2, err2 := e.runMicroCommandFastPath(ctx, taskID, prompt, startEpoch, seq+1, urlAct, urlSum, res, nextSeq, buildCheckpoint, commitOpenedBrowser)
			return r2, fb2, true, err2
		}
		if e.cfg.Planner != nil {
			if fErr := finalize(domain.OutcomeFailed, false); fErr != nil {
				res.Status = RunPausedUnknown
				res.Detail = fmt.Sprintf("finalize missing-app micro-command failed: %v", fErr)
				res.Checkpoint = buildCheckpoint(true, false)
				return *res, false, true, fErr
			}
			*nextSeq = seq + 1
			return *res, true, true, nil
		}
		return RunResult{}, false, false, nil
	}

	if propErr != nil {
		if rRec, fbRec, handled, errRec := tryRecoverMissingLocalApp(); handled {
			return rRec, fbRec, errRec
		}
		outcome := propRes.Outcome
		if outcome == domain.OutcomeNotStarted {
			outcome = domain.OutcomeUnknown
		}
		_ = finalize(outcome, false)
		if outcome == domain.OutcomeRejected || outcome == domain.OutcomeFailed {
			res.Status = RunPausedRejected
			res.Checkpoint = buildCheckpoint(false, false)
		} else {
			res.Status = RunPausedUnknown
			res.Checkpoint = buildCheckpoint(true, false)
		}
		res.Detail = propErr.Error()
		return *res, false, propErr
	}

	if propRes.ApprovalRequired {
		if e.cfg.WaitApproval == nil {
			if fErr := finalize(domain.OutcomeNotStarted, false); fErr != nil {
				res.Status = RunPausedUnknown
				res.Detail = fmt.Sprintf("finalize approval pause failed: %v", fErr)
				res.Checkpoint = buildCheckpoint(true, false)
				return *res, false, fErr
			}
			res.Status = RunPausedApproval
			res.ChallengeID = propRes.ChallengeID
			res.Detail = propRes.Reason
			res.Checkpoint = buildCheckpoint(true, false)
			return *res, false, nil
		}

		e.emitProgress("awaiting_approval", seq, propRes.Reason)
		waited, wErr := e.cfg.WaitApproval(ctx, prop.ActionID, startEpoch)
		latencyMS = float64(time.Since(t0).Microseconds()) / 1000.0
		if wErr != nil {
			_ = finalize(domain.OutcomeUnknown, false)
			res.Status = RunPausedUnknown
			res.ChallengeID = propRes.ChallengeID
			res.Detail = wErr.Error()
			res.Checkpoint = buildCheckpoint(true, false)
			return *res, false, wErr
		}
		if waited.ActionID != "" && waited.ActionID != prop.ActionID {
			_ = finalize(domain.OutcomeUnknown, false)
			res.Status = RunPausedUnknown
			res.ChallengeID = propRes.ChallengeID
			res.Detail = "approval wait returned mismatched action ID"
			res.Checkpoint = buildCheckpoint(true, false)
			return *res, false, nil
		}
		if waited.Epoch != 0 && waited.Epoch != startEpoch {
			_ = finalize(domain.OutcomeUnknown, false)
			res.Status = RunStoppedEpoch
			res.ChallengeID = propRes.ChallengeID
			res.Detail = fmt.Sprintf("execution epoch changed during approval wait (%d -> %d)", startEpoch, waited.Epoch)
			res.Checkpoint = buildCheckpoint(true, false)
			return *res, false, nil
		}
		if waited.Outcome == domain.OutcomeNotStarted {
			_ = finalize(domain.OutcomeUnknown, false)
			res.Status = RunPausedUnknown
			res.ChallengeID = propRes.ChallengeID
			res.Detail = "approval wait ended without a terminal broker outcome"
			res.Checkpoint = buildCheckpoint(true, false)
			return *res, false, nil
		}
		propRes.Outcome = waited.Outcome
		propRes.Reason = waited.Reason
		propRes.ApprovalRequired = false
	}

	if !e.epochValid(startEpoch) {
		_ = finalize(propRes.Outcome, false)
		res.Status = RunStoppedEpoch
		res.Detail = "execution epoch revoked after micro-command proposal/approval"
		res.Checkpoint = buildCheckpoint(true, false)
		return *res, false, nil
	}

	switch propRes.Outcome {
	case domain.OutcomeVerified:
		if fErr := finalize(domain.OutcomeVerified, true); fErr != nil {
			res.Status = RunPausedUnknown
			res.Detail = fmt.Sprintf("finalize verified micro-command failed: %v", fErr)
			res.Checkpoint = buildCheckpoint(true, false)
			return *res, false, fErr
		}
		if commitOpenedBrowser != nil {
			commitOpenedBrowser(act, act.App)
		}
		*nextSeq = seq + 1
		res.Status = RunCompleted
		res.Summary = doneSummary
		res.Checkpoint = buildCheckpoint(false, true)
		return *res, false, nil

	case domain.OutcomeSubmitted:
		verified := false
		if e.cfg.PostVerifier != nil || e.cfg.PostVerifierEx != nil {
			if act.Kind == domain.ActionScroll {
				if err := sleepCtx(ctx, e.cfg.PostScrollSettleDelay); err != nil {
					_ = finalize(domain.OutcomeSubmitted, false)
					res.Status = RunStoppedEpoch
					res.Detail = err.Error()
					res.Checkpoint = buildCheckpoint(true, false)
					return *res, false, err
				}
			}
			if !e.epochValid(startEpoch) {
				_ = finalize(domain.OutcomeSubmitted, false)
				res.Status = RunStoppedEpoch
				res.Detail = "execution epoch revoked before micro-command post-verification"
				res.Checkpoint = buildCheckpoint(true, false)
				return *res, false, nil
			}
			after, capErr := e.captureSafeObservation(ctx, startEpoch)
			if capErr != nil {
				_ = finalize(domain.OutcomeSubmitted, false)
				res.Status = RunPausedUnverified
				res.Detail = fmt.Sprintf("post-action observation failed: %v", capErr)
				res.Checkpoint = buildCheckpoint(true, false)
				return *res, false, nil
			}
			e.emitProgress("verifying", seq, act.Summary)
			var ok bool
			var detail string
			if e.cfg.PostVerifierEx != nil {
				pvRes := e.cfg.PostVerifierEx(ctx, obs, after, act)
				ok, detail = pvRes.OK, pvRes.Detail
			} else {
				ok, detail = e.cfg.PostVerifier(ctx, obs, after, act)
			}
			if fErr := finalize(domain.OutcomeSubmitted, ok); fErr != nil {
				res.Status = RunPausedUnknown
				res.Detail = fmt.Sprintf("finalize submitted micro-command failed: %v", fErr)
				res.Checkpoint = buildCheckpoint(true, false)
				return *res, false, fErr
			}
			if !ok {
				res.Status = RunPausedUnverified
				res.Detail = detail
				if res.Detail == "" {
					res.Detail = "postcondition verification did not confirm submitted micro-command; paused"
				}
				res.Checkpoint = buildCheckpoint(true, false)
				return *res, false, nil
			}
			verified = true
			if commitOpenedBrowser != nil {
				commitOpenedBrowser(act, act.App)
			}
		} else {
			if fErr := finalize(domain.OutcomeSubmitted, false); fErr != nil {
				res.Status = RunPausedUnknown
				res.Detail = fmt.Sprintf("finalize submitted micro-command failed: %v", fErr)
				res.Checkpoint = buildCheckpoint(true, false)
				return *res, false, fErr
			}
		}
		*nextSeq = seq + 1
		res.Status = RunCompleted
		res.Summary = doneSummary
		res.Checkpoint = buildCheckpoint(!verified, verified)
		return *res, false, nil

	case domain.OutcomeUnknown:
		_ = finalize(domain.OutcomeUnknown, false)
		res.Status = RunPausedUnknown
		res.Detail = propRes.Reason
		res.Checkpoint = buildCheckpoint(true, false)
		return *res, false, nil

	default:
		if rRec, fbRec, handled, errRec := tryRecoverMissingLocalApp(); handled {
			return rRec, fbRec, errRec
		}
		if fErr := finalize(propRes.Outcome, false); fErr != nil {
			res.Status = RunPausedUnknown
			res.Detail = fmt.Sprintf("finalize rejected/failed micro-command failed: %v", fErr)
			res.Checkpoint = buildCheckpoint(true, false)
			return *res, false, fErr
		}
		res.Status = RunPausedRejected
		res.Detail = propRes.Reason
		res.Checkpoint = buildCheckpoint(false, false)
		return *res, false, nil
	}
}

type screenPerceptualDigest struct {
	isGrid  bool
	buckets [64]uint8
	rawHash string
}

func computeROIPixelDigest(jpegBytes []byte, cropRect domain.Rect, expectedW, expectedH int) (string, bool) {
	if len(jpegBytes) == 0 || !cropRect.Valid() || cropRect.Width <= 0 || cropRect.Height <= 0 || expectedW <= 0 || expectedH <= 0 {
		return "", false
	}
	img, err := jpeg.Decode(bytes.NewReader(jpegBytes))
	if err != nil || img == nil {
		return "", false
	}
	b := img.Bounds()
	if b.Empty() || b.Dx() != expectedW || b.Dy() != expectedH {
		return "", false
	}
	roi := image.Rect(
		b.Min.X+int(math.Floor(cropRect.X)),
		b.Min.Y+int(math.Floor(cropRect.Y)),
		b.Min.X+int(math.Ceil(cropRect.X+cropRect.Width)),
		b.Min.Y+int(math.Ceil(cropRect.Y+cropRect.Height)),
	).Intersect(b)
	if roi.Empty() {
		return "", false
	}
	h := sha256.New()
	var hdr [16]byte
	putUint32BE := func(off int, v int) {
		hdr[off] = byte(v >> 24)
		hdr[off+1] = byte(v >> 16)
		hdr[off+2] = byte(v >> 8)
		hdr[off+3] = byte(v)
	}
	putUint32BE(0, roi.Min.X-b.Min.X)
	putUint32BE(4, roi.Min.Y-b.Min.Y)
	putUint32BE(8, roi.Dx())
	putUint32BE(12, roi.Dy())
	_, _ = h.Write(hdr[:])
	row := make([]byte, roi.Dx()*4)
	for y := roi.Min.Y; y < roi.Max.Y; y++ {
		off := 0
		for x := roi.Min.X; x < roi.Max.X; x++ {
			cr, cg, cb, ca := img.At(x, y).RGBA()
			row[off] = byte(cr >> 8)
			row[off+1] = byte(cg >> 8)
			row[off+2] = byte(cb >> 8)
			row[off+3] = byte(ca >> 8)
			off += 4
		}
		_, _ = h.Write(row)
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

func computeInteriorPerceptualDigest(jpegBytes []byte) screenPerceptualDigest {
	img, err := jpeg.Decode(bytes.NewReader(jpegBytes))
	if err != nil || img == nil || img.Bounds().Empty() {
		sum := sha256.Sum256(jpegBytes)
		return screenPerceptualDigest{rawHash: hex.EncodeToString(sum[:])}
	}
	b := img.Bounds()
	// Exclude outer 8% margin (system clock, battery, menu bar, cursor shadow).
	mx := int(float64(b.Dx()) * 0.08)
	my := int(float64(b.Dy()) * 0.08)
	inner := image.Rect(b.Min.X+mx, b.Min.Y+my, b.Max.X-mx, b.Max.Y-my)
	if inner.Empty() {
		inner = b
	}
	var out screenPerceptualDigest
	out.isGrid = true
	const cols, rows = 8, 8
	cellW := max(inner.Dx()/cols, 1)
	cellH := max(inner.Dy()/rows, 1)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			x0 := inner.Min.X + c*cellW
			y0 := inner.Min.Y + r*cellH
			x1 := x0 + cellW
			y1 := y0 + cellH
			if c == cols-1 {
				x1 = inner.Max.X
			}
			if r == rows-1 {
				y1 = inner.Max.Y
			}
			var sum uint64
			var count uint64
			stepX := max((x1-x0)/8, 1)
			stepY := max((y1-y0)/8, 1)
			for y := y0; y < y1; y += stepY {
				for x := x0; x < x1; x += stepX {
					cr, cg, cb, _ := img.At(x, y).RGBA()
					luma := ((uint64(cr>>8)*77 + uint64(cg>>8)*150 + uint64(cb>>8)*29) >> 8)
					sum += luma
					count++
				}
			}
			if count > 0 {
				out.buckets[r*cols+c] = uint8(sum / count)
			}
		}
	}
	return out
}

func (d screenPerceptualDigest) unchangedFrom(other screenPerceptualDigest) bool {
	if d.isGrid && other.isGrid {
		maxDiff := 0
		for i := range d.buckets {
			diff := int(d.buckets[i]) - int(other.buckets[i])
			if diff < 0 {
				diff = -diff
			}
			if diff > maxDiff {
				maxDiff = diff
			}
		}
		return maxDiff < unchangedBucketDeltaThreshold
	}
	return d.rawHash != "" && d.rawHash == other.rawHash
}

func outcomeLabel(o domain.Outcome) string {
	switch o {
	case domain.OutcomeNotStarted:
		return "not_started"
	case domain.OutcomeSubmitted:
		return "submitted"
	case domain.OutcomeVerified:
		return "verified"
	case domain.OutcomeRejected:
		return "rejected"
	case domain.OutcomeFailed:
		return "failed"
	case domain.OutcomeUnknown:
		return "unknown"
	default:
		return "unknown"
	}
}

// mapActionCropToFull maps pointer/drag/scroll coordinates returned in zoomed inspect crop space
// deterministically back to full-frame pixel space before grounding, risk evaluation, or proposal.
func mapActionCropToFull(act *domain.Action, zt grounding.ZoomTransform) error {
	if act == nil {
		return nil
	}
	switch act.Kind {
	case domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick, domain.ActionMove:
		pt, err := zt.MapCropToFull(act.TargetPoint)
		if err != nil {
			return err
		}
		act.TargetPoint = pt
	case domain.ActionDrag:
		p0, err := zt.MapCropToFull(act.TargetPoint)
		if err != nil {
			return err
		}
		p1, err := zt.MapCropToFull(act.EndPoint)
		if err != nil {
			return err
		}
		var mapped []domain.Point
		if len(act.Waypoints) > 0 {
			mapped = make([]domain.Point, len(act.Waypoints))
			for i, wp := range act.Waypoints {
				mappedWP, wErr := zt.MapCropToFull(wp)
				if wErr != nil {
					return wErr
				}
				mapped[i] = mappedWP
			}
		}
		act.TargetPoint = p0
		act.EndPoint = p1
		if mapped != nil {
			act.Waypoints = mapped
		}
	case domain.ActionScroll:
		if !act.CoordinateLess && (act.TargetPoint.X != 0 || act.TargetPoint.Y != 0) {
			pt, err := zt.MapCropToFull(act.TargetPoint)
			if err != nil {
				return err
			}
			act.TargetPoint = pt
		}
	}
	return nil
}

// sensitiveRectsInFramePx converts OverlayLocal/DIP SensitiveRects into EncodedJPEG pixel space so
// fail-closed inspect privacy checks remain exact across HiDPI/Retina displays (Pi Shard B P1-2).
// When SensitiveRects are present on a multi-tile frame whose per-tile ownership is ambiguous,
// fails closed with grounding.ErrInspectSensitiveROI rather than silently degrading to 1x.
func sensitiveRectsInFramePx(obs domain.ObservationSnapshot) ([]domain.Rect, error) {
	if len(obs.SensitiveRects) == 0 {
		return nil, nil
	}
	if len(obs.Layout.Tiles) > 1 {
		return nil, grounding.ErrInspectSensitiveROI
	}
	var sx, sy, offX, offY float64 = 1.0, 1.0, 0.0, 0.0
	if len(obs.Layout.Tiles) == 1 {
		tile := obs.Layout.Tiles[0]
		contentRect := tile.ContentTileRect()
		if !contentRect.Valid() {
			contentRect = tile.TileRect
		}
		if contentRect.Valid() && tile.LogicalBounds.Valid() {
			sx = contentRect.Width / tile.LogicalBounds.Width
			sy = contentRect.Height / tile.LogicalBounds.Height
			offX = contentRect.X
			offY = contentRect.Y
		} else if obs.Layout.EncodedSize.Valid() && tile.LogicalBounds.Valid() {
			sx = obs.Layout.EncodedSize.Width / tile.LogicalBounds.Width
			sy = obs.Layout.EncodedSize.Height / tile.LogicalBounds.Height
		}
	}
	out := make([]domain.Rect, 0, len(obs.SensitiveRects)*2)
	for _, r := range obs.SensitiveRects {
		if !r.Valid() {
			continue
		}
		if sx != 1.0 || sy != 1.0 || offX != 0 || offY != 0 {
			out = append(out, domain.Rect{
				X:      offX + r.X*sx,
				Y:      offY + r.Y*sy,
				Width:  r.Width * sx,
				Height: r.Height * sy,
			})
		}
		// Include raw rect as well for callers supplying frame-pixel coordinates directly.
		out = append(out, r)
	}
	return out, nil
}

func actionBucketKey(act domain.Action) string {
	return fmt.Sprintf("%s:%.0f,%.0f:%s:%s",
		act.Kind,
		math.Round(act.TargetPoint.X/24.0),
		math.Round(act.TargetPoint.Y/24.0),
		strings.TrimSpace(act.Text),
		strings.Join(act.Keys, "+"),
	)
}

const maxBatchAXDriftPx = 20.0

func isNavigationActionKind(kind domain.ActionKind) bool {
	return kind == domain.ActionOpenURL || kind == domain.ActionOpenApp || kind == domain.ActionFocusWindow
}

func findFreshMatchingAXElement(fresh []grounding.Element, orig grounding.Element, maxDriftPx float64) (grounding.Element, bool) {
	origC := orig.Center()
	var best grounding.Element
	bestDist := math.Inf(1)
	found := false
	for _, cand := range fresh {
		if !cand.Enabled || cand.Sensitive || !cand.Bounds.Valid() {
			continue
		}
		if cand.Role != orig.Role || cand.Name != orig.Name {
			continue
		}
		if orig.ID != "" && cand.ID != "" && cand.ID != orig.ID {
			continue
		}
		cc := cand.Center()
		dist := math.Hypot(cc.X-origC.X, cc.Y-origC.Y)
		if dist <= maxDriftPx && dist < bestDist {
			best = cand
			bestDist = dist
			found = true
		}
	}
	return best, found
}

func shouldSettleBetweenSubActions(prev, next domain.ActionKind) bool {
	if next == domain.ActionText || next == domain.ActionPress || next == domain.ActionHotkey {
		switch prev {
		case domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick,
			domain.ActionHotkey, domain.ActionFocusWindow, domain.ActionOpenApp, domain.ActionOpenURL:
			return true
		}
	}
	return prev == domain.ActionFocusWindow || prev == domain.ActionOpenApp || prev == domain.ActionOpenURL
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func isInteractiveAXRole(role string) bool {
	r := strings.ToLower(strings.TrimSpace(role))
	for _, tok := range []string{
		"button", "link", "hyperlink", "textfield", "textarea", "searchfield",
		"combobox", "tab", "menuitem", "checkbox", "radio", "switch", "slider", "edit",
	} {
		if strings.Contains(r, tok) {
			return true
		}
	}
	return false
}

func rectsIntersect(a, b domain.Rect) bool {
	return a.X < b.X+b.Width && a.X+a.Width > b.X &&
		a.Y < b.Y+b.Height && a.Y+a.Height > b.Y
}

func intersectRects(a, b domain.Rect) domain.Rect {
	x0 := math.Max(a.X, b.X)
	y0 := math.Max(a.Y, b.Y)
	x1 := math.Min(a.X+a.Width, b.X+b.Width)
	y1 := math.Min(a.Y+a.Height, b.Y+b.Height)
	if x1 <= x0 || y1 <= y0 {
		return domain.Rect{}
	}
	return domain.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

func tileDesktopBounds(tile domain.DisplayTransform) domain.Rect {
	if domain.DesktopUsesPhysicalCoords(runtime.GOOS) {
		if tile.PhysicalBounds.Valid() {
			return tile.PhysicalBounds
		}
		return tile.LogicalBounds
	}
	if tile.LogicalBounds.Valid() {
		return tile.LogicalBounds
	}
	return tile.PhysicalBounds
}

func visibleAXFilterBounds(obs domain.ObservationSnapshot) domain.Rect {
	win := obs.ActiveWindow.Bounds
	if len(obs.Layout.Tiles) == 1 {
		disp := tileDesktopBounds(obs.Layout.Tiles[0])
		if win.Valid() && disp.Valid() {
			if inter := intersectRects(win, disp); inter.Valid() {
				return inter
			}
			return win
		}
		if disp.Valid() {
			return disp
		}
	}
	return win
}

func clampCoord(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// projectAXElementToImageBounds projects an element's desktop bounds (logical points on
// macOS/Linux, physical desktop pixels on Windows) into the actual decoded pixel coordinates
// of obs.EncodedJPEG, accurately handling Retina 2x scaling, downsampled JPEGs, multi-tile
// offsets, padding insets, and rotated displays.
func projectAXElementToImageBounds(el grounding.Element, obs domain.ObservationSnapshot, imgW, imgH int) (domain.Rect, bool) {
	if !el.Bounds.Valid() || imgW <= 0 || imgH <= 0 {
		return domain.Rect{}, false
	}
	if len(obs.Layout.Tiles) == 0 {
		proj := grounding.ProjectBoundsToFramePx(el.Bounds, domain.Rect{Width: float64(imgW), Height: float64(imgH)}, imgW, imgH)
		return proj, proj.Valid()
	}

	usePhys := domain.DesktopUsesPhysicalCoords(runtime.GOOS)
	tileIdx := -1
	if len(obs.Layout.Tiles) == 1 {
		tileIdx = 0
	} else {
		center := el.Center()
		for i, t := range obs.Layout.Tiles {
			if t.ContainsDesktopPoint(center, usePhys) {
				tileIdx = i
				break
			}
		}
		if tileIdx < 0 {
			for i, t := range obs.Layout.Tiles {
				if rectsIntersect(el.Bounds, tileDesktopBounds(t)) {
					tileIdx = i
					break
				}
			}
		}
	}
	if tileIdx < 0 {
		return domain.Rect{}, false
	}
	tile := obs.Layout.Tiles[tileIdx]
	dispBounds := tileDesktopBounds(tile)
	if !dispBounds.Valid() {
		return domain.Rect{}, false
	}

	encScaleX, encScaleY := 1.0, 1.0
	contentRect := tile.ContentTileRect()
	if !contentRect.Valid() {
		contentRect = tile.TileRect
	}
	if obs.Layout.EncodedSize.Valid() {
		encScaleX = float64(imgW) / obs.Layout.EncodedSize.Width
		encScaleY = float64(imgH) / obs.Layout.EncodedSize.Height
	}
	var tileImgRect domain.Rect
	if contentRect.Valid() && obs.Layout.EncodedSize.Valid() {
		tileImgRect = domain.Rect{
			X:      contentRect.X * encScaleX,
			Y:      contentRect.Y * encScaleY,
			Width:  contentRect.Width * encScaleX,
			Height: contentRect.Height * encScaleY,
		}
	} else if contentRect.Valid() {
		tileImgRect = contentRect
	} else if len(obs.Layout.Tiles) == 1 {
		tileImgRect = domain.Rect{Width: float64(imgW), Height: float64(imgH)}
	} else {
		return domain.Rect{}, false
	}
	if !tileImgRect.Valid() {
		return domain.Rect{}, false
	}

	if tile.RotationDegrees != 0 {
		if obs.Layout.Validate() != nil {
			return domain.Rect{}, false
		}
		eps := 1e-3
		x0 := clampCoord(el.Bounds.X, dispBounds.X, dispBounds.X+dispBounds.Width-eps)
		y0 := clampCoord(el.Bounds.Y, dispBounds.Y, dispBounds.Y+dispBounds.Height-eps)
		x1 := clampCoord(el.Bounds.X+el.Bounds.Width, dispBounds.X, dispBounds.X+dispBounds.Width-eps)
		y1 := clampCoord(el.Bounds.Y+el.Bounds.Height, dispBounds.Y, dispBounds.Y+dispBounds.Height-eps)
		if x1 <= x0 || y1 <= y0 {
			return domain.Rect{}, false
		}
		p0, err0 := obs.Layout.MapDesktopPointToModel(tile.DisplayID, domain.Point{X: x0, Y: y0}, usePhys)
		p1, err1 := obs.Layout.MapDesktopPointToModel(tile.DisplayID, domain.Point{X: x1, Y: y1}, usePhys)
		if err0 == nil && err1 == nil {
			minX := math.Min(p0.X, p1.X) * encScaleX
			maxX := math.Max(p0.X, p1.X) * encScaleX
			minY := math.Min(p0.Y, p1.Y) * encScaleY
			maxY := math.Max(p0.Y, p1.Y) * encScaleY
			minX = clampCoord(minX, tileImgRect.X, tileImgRect.X+tileImgRect.Width)
			maxX = clampCoord(maxX, tileImgRect.X, tileImgRect.X+tileImgRect.Width)
			minY = clampCoord(minY, tileImgRect.Y, tileImgRect.Y+tileImgRect.Height)
			maxY = clampCoord(maxY, tileImgRect.Y, tileImgRect.Y+tileImgRect.Height)
			if maxX > minX && maxY > minY {
				return domain.Rect{X: minX, Y: minY, Width: maxX - minX, Height: maxY - minY}, true
			}
		}
		return domain.Rect{}, false
	}

	sx := tileImgRect.Width / dispBounds.Width
	sy := tileImgRect.Height / dispBounds.Height
	x0 := clampCoord(tileImgRect.X+(el.Bounds.X-dispBounds.X)*sx, tileImgRect.X, tileImgRect.X+tileImgRect.Width)
	y0 := clampCoord(tileImgRect.Y+(el.Bounds.Y-dispBounds.Y)*sy, tileImgRect.Y, tileImgRect.Y+tileImgRect.Height)
	x1 := clampCoord(tileImgRect.X+(el.Bounds.X+el.Bounds.Width-dispBounds.X)*sx, tileImgRect.X, tileImgRect.X+tileImgRect.Width)
	y1 := clampCoord(tileImgRect.Y+(el.Bounds.Y+el.Bounds.Height-dispBounds.Y)*sy, tileImgRect.Y, tileImgRect.Y+tileImgRect.Height)
	if x1 <= x0 || y1 <= y0 {
		return domain.Rect{}, false
	}
	return domain.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}, true
}

// buildPlannerSoMImage preserves the SoM-only entry point for callers/tests without a live cursor.
func buildPlannerSoMImage(obs domain.ObservationSnapshot, elements []grounding.Element) ([]byte, []grounding.Element, bool) {
	return buildPlannerVisualImage(obs, elements, nil)
}

// buildPlannerVisualImage decodes a copy of obs.EncodedJPEG (NEVER mutating obs.EncodedJPEG),
// optionally renders numbered Set-of-Marks badges [1..N] via grounding.RenderSoMOverlay and/or
// composites a crisp 14x20 white-outlined black arrow cursor at cursorPt.
func buildPlannerVisualImage(obs domain.ObservationSnapshot, elements []grounding.Element, cursorPt *domain.Point) ([]byte, []grounding.Element, bool) {
	return buildPlannerVisualImageWithLanding(obs, elements, cursorPt, nil)
}

func buildPlannerVisualImageWithLanding(obs domain.ObservationSnapshot, elements []grounding.Element, cursorPt, landingPt *domain.Point) ([]byte, []grounding.Element, bool) {
	if len(obs.EncodedJPEG) == 0 {
		return nil, elements, false
	}
	hasSoMCandidate := false
	for _, el := range elements {
		if !el.Sensitive && el.Enabled && el.Bounds.Valid() {
			hasSoMCandidate = true
			break
		}
	}
	hasCursorCandidate := cursorPt != nil && cursorPt.Valid()
	hasLandingCandidate := landingPt != nil && landingPt.Valid()
	if !hasSoMCandidate && !hasCursorCandidate && !hasLandingCandidate {
		return nil, elements, false
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(obs.EncodedJPEG))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 32*1024*1024 {
		return nil, elements, false
	}
	var alignedAX []grounding.Element
	var scaledElems []grounding.Element
	if hasSoMCandidate {
		alignedAX = make([]grounding.Element, 0, min(len(elements), maxPlannerAXElements))
		scaledElems = make([]grounding.Element, 0, min(len(elements), maxPlannerAXElements))
		for _, el := range elements {
			if len(alignedAX) >= maxPlannerAXElements {
				break
			}
			if el.Sensitive || !el.Enabled || !el.Bounds.Valid() {
				continue
			}
			scaledBounds, ok := projectAXElementToImageBounds(el, obs, cfg.Width, cfg.Height)
			if !ok || !scaledBounds.Valid() {
				continue
			}
			cp := el
			cp.Bounds = scaledBounds
			alignedAX = append(alignedAX, el)
			scaledElems = append(scaledElems, cp)
		}
	}
	cursorPX, cursorPY, cursorOK := 0, 0, false
	if hasCursorCandidate {
		cursorPX, cursorPY, cursorOK = projectDesktopPointToImagePoint(*cursorPt, obs, cfg.Width, cfg.Height)
	}
	landingPX, landingPY, landingOK := 0, 0, false
	if hasLandingCandidate {
		landingPX, landingPY, landingOK = projectDesktopPointToImagePoint(*landingPt, obs, cfg.Width, cfg.Height)
	}
	if len(alignedAX) == 0 && !cursorOK && !landingOK {
		return nil, elements, false
	}
	img, err := jpeg.Decode(bytes.NewReader(obs.EncodedJPEG))
	if err != nil || img == nil || img.Bounds().Empty() || img.Bounds().Dx() != cfg.Width || img.Bounds().Dy() != cfg.Height {
		return nil, elements, false
	}
	var canvas *image.RGBA
	outAX := elements
	if len(alignedAX) > 0 {
		annotated, badges := grounding.RenderSoMOverlay(img, scaledElems, maxPlannerAXElements)
		if annotated != nil && len(badges) == len(alignedAX) {
			canvas = annotated
			outAX = alignedAX
		}
	}
	if canvas == nil {
		if !cursorOK && !landingOK {
			return nil, elements, false
		}
		sb := img.Bounds()
		canvas = image.NewRGBA(image.Rect(0, 0, sb.Dx(), sb.Dy()))
		draw.Draw(canvas, canvas.Bounds(), img, sb.Min, draw.Src)
	}
	if landingOK {
		drawLandingCrosshair(canvas, landingPX, landingPY)
	}
	if cursorOK {
		drawCompositeCursorArrow(canvas, cursorPX, cursorPY)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: somPlannerJPEGQuality}); err != nil || buf.Len() == 0 {
		return nil, elements, false
	}
	return buf.Bytes(), outAX, true
}

// projectDesktopPointToImagePoint projects a desktop point using the exact same coordinate
// mapping rules as projectAXElementToImageBounds (Retina, downsampling, multi-tile, rotation).
// Off-tile points return ok=false instead of clamping onto an unrelated display edge.
func projectDesktopPointToImagePoint(pt domain.Point, obs domain.ObservationSnapshot, imgW, imgH int) (int, int, bool) {
	if !pt.Valid() || imgW <= 0 || imgH <= 0 {
		return 0, 0, false
	}
	var fx, fy float64
	if len(obs.Layout.Tiles) == 0 {
		if pt.X < 0 || pt.Y < 0 || pt.X >= float64(imgW) || pt.Y >= float64(imgH) {
			return 0, 0, false
		}
		fx, fy = pt.X, pt.Y
	} else {
		usePhys := domain.DesktopUsesPhysicalCoords(runtime.GOOS)
		tileIdx := -1
		for i, t := range obs.Layout.Tiles {
			if t.ContainsDesktopPoint(pt, usePhys) {
				tileIdx = i
				break
			}
		}
		if tileIdx < 0 {
			return 0, 0, false
		}
		tile := obs.Layout.Tiles[tileIdx]
		dispBounds := tileDesktopBounds(tile)
		if !dispBounds.Valid() {
			return 0, 0, false
		}
		encScaleX, encScaleY := 1.0, 1.0
		contentRect := tile.ContentTileRect()
		if !contentRect.Valid() {
			contentRect = tile.TileRect
		}
		if obs.Layout.EncodedSize.Valid() {
			encScaleX = float64(imgW) / obs.Layout.EncodedSize.Width
			encScaleY = float64(imgH) / obs.Layout.EncodedSize.Height
		}
		var tileImgRect domain.Rect
		if contentRect.Valid() && obs.Layout.EncodedSize.Valid() {
			tileImgRect = domain.Rect{
				X:      contentRect.X * encScaleX,
				Y:      contentRect.Y * encScaleY,
				Width:  contentRect.Width * encScaleX,
				Height: contentRect.Height * encScaleY,
			}
		} else if contentRect.Valid() {
			tileImgRect = contentRect
		} else if len(obs.Layout.Tiles) == 1 {
			tileImgRect = domain.Rect{Width: float64(imgW), Height: float64(imgH)}
		} else {
			return 0, 0, false
		}
		if !tileImgRect.Valid() {
			return 0, 0, false
		}
		if tile.RotationDegrees != 0 {
			if obs.Layout.Validate() != nil {
				return 0, 0, false
			}
			mp, err := obs.Layout.MapDesktopPointToModel(tile.DisplayID, pt, usePhys)
			if err != nil {
				return 0, 0, false
			}
			fx = mp.X * encScaleX
			fy = mp.Y * encScaleY
			if fx < tileImgRect.X-1e-3 || fx > tileImgRect.X+tileImgRect.Width+1e-3 ||
				fy < tileImgRect.Y-1e-3 || fy > tileImgRect.Y+tileImgRect.Height+1e-3 {
				return 0, 0, false
			}
		} else {
			sx := tileImgRect.Width / dispBounds.Width
			sy := tileImgRect.Height / dispBounds.Height
			fx = tileImgRect.X + (pt.X-dispBounds.X)*sx
			fy = tileImgRect.Y + (pt.Y-dispBounds.Y)*sy
		}
	}
	px := int(math.Round(fx))
	py := int(math.Round(fy))
	if px < 0 {
		px = 0
	} else if px >= imgW {
		px = imgW - 1
	}
	if py < 0 {
		py = 0
	} else if py >= imgH {
		py = imgH - 1
	}
	return px, py, true
}

// 14x20 standard pointer arrow mask ('B' = black fill, 'W' = 1px white outline).
// Anchor offset (dx = col - 1, dy = row - 1) places the exact tip 'B' at (px, py).
var compositeCursorArrowMask = [20]string{
	"WWW...........",
	"WBW...........",
	"WBBW..........",
	"WBBBW.........",
	"WBBBBW........",
	"WBBBBBW.......",
	"WBBBBBBW......",
	"WBBBBBBBW.....",
	"WBBBBBBBBW....",
	"WBBBBBBBBBW...",
	"WBBBBBBBBBBW..",
	"WBBBBBBBBBBBW.",
	"WBBBBBBWWWWWW.",
	"WBBBWBBBW.....",
	"WBBW.WBBBW....",
	"WBW..WBBBW....",
	"WW....WBBBW...",
	"......WBBBW...",
	".......WBBW...",
	".......WWWW...",
}

func drawCompositeCursorArrow(dst *image.RGBA, px, py int) {
	if dst == nil {
		return
	}
	b := dst.Bounds()
	black := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	for row, line := range compositeCursorArrowMask {
		y := py + row - 1
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		for col := 0; col < len(line); col++ {
			ch := line[col]
			if ch == '.' {
				continue
			}
			x := px + col - 1
			if x < b.Min.X || x >= b.Max.X {
				continue
			}
			if ch == 'B' {
				dst.SetRGBA(x, y, black)
			} else if ch == 'W' {
				dst.SetRGBA(x, y, white)
			}
		}
	}
}

func drawLandingCrosshair(dst *image.RGBA, px, py int) {
	if dst == nil {
		return
	}
	b := dst.Bounds()
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	red := color.RGBA{R: 255, G: 32, B: 32, A: 255}
	set := func(x, y int, c color.RGBA) {
		if x >= b.Min.X && x < b.Max.X && y >= b.Min.Y && y < b.Max.Y {
			dst.SetRGBA(x, y, c)
		}
	}
	const rad = 12
	for dy := -rad - 1; dy <= rad+1; dy++ {
		for dx := -rad - 1; dx <= rad+1; dx++ {
			dist := math.Hypot(float64(dx), float64(dy))
			if dist >= rad-1.5 && dist <= rad+1.5 {
				if dist >= rad-0.7 && dist <= rad+0.7 {
					set(px+dx, py+dy, red)
				} else {
					set(px+dx, py+dy, white)
				}
			}
		}
	}
	for d := -rad - 5; d <= rad+5; d++ {
		if absInt(d) < 3 {
			continue
		}
		set(px+d, py-1, white)
		set(px+d, py+1, white)
		set(px-1, py+d, white)
		set(px+1, py+d, white)
	}
	for d := -rad - 5; d <= rad+5; d++ {
		set(px+d, py, red)
		set(px, py+d, red)
	}
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			set(px+dx, py+dy, red)
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func isRepeatClickGuardActionKind(kind domain.ActionKind) bool {
	return kind == domain.ActionClick || kind == domain.ActionDoubleClick || kind == domain.ActionRightClick
}

func computeClassicObservedTargetGrid(act domain.Action, obs domain.ObservationSnapshot) string {
	if len(obs.EncodedJPEG) == 0 || !act.TargetPoint.Valid() {
		return ""
	}
	img, err := jpeg.Decode(bytes.NewReader(obs.EncodedJPEG))
	if err != nil || img == nil {
		return ""
	}
	bounds := img.Bounds()
	var targetPx domain.Point
	displayID := strings.TrimSpace(act.DisplayID)
	physicalCoords := domain.DesktopUsesPhysicalCoords(runtime.GOOS)
	if len(obs.Layout.Tiles) > 0 {
		if obs.Layout.Validate() != nil {
			return ""
		}
		found := false
		if displayID != "" {
			for _, tile := range obs.Layout.Tiles {
				if strings.TrimSpace(tile.DisplayID) != displayID {
					continue
				}
				if !tile.ContainsDesktopPoint(act.TargetPoint, physicalCoords) {
					return ""
				}
				mapped, mErr := obs.Layout.MapDesktopPointToModel(tile.DisplayID, act.TargetPoint, physicalCoords)
				if mErr != nil {
					return ""
				}
				targetPx = mapped
				displayID = strings.TrimSpace(tile.DisplayID)
				found = true
				break
			}
		} else {
			for _, tile := range obs.Layout.Tiles {
				if !tile.ContainsDesktopPoint(act.TargetPoint, physicalCoords) {
					continue
				}
				mapped, mErr := obs.Layout.MapDesktopPointToModel(tile.DisplayID, act.TargetPoint, physicalCoords)
				if mErr != nil {
					return ""
				}
				targetPx = mapped
				displayID = strings.TrimSpace(tile.DisplayID)
				found = true
				break
			}
		}
		if !found {
			return ""
		}
	} else {
		targetPx = act.TargetPoint
	}
	if targetPx.X < float64(bounds.Min.X) || targetPx.X >= float64(bounds.Max.X) ||
		targetPx.Y < float64(bounds.Min.Y) || targetPx.Y >= float64(bounds.Max.Y) {
		return ""
	}
	return privacy.ComputeObservedTargetGrid(img, displayID, obs.ActiveWindow, targetPx, 48)
}

func (e *Engine) sleepAndCaptureWaitMotionStrip(ctx context.Context, epoch uint64, dur time.Duration, initial domain.ObservationSnapshot) ([]byte, error) {
	if dur < 400*time.Millisecond || e.cfg.Observer == nil {
		return nil, sleepCtx(ctx, dur)
	}
	type motionSample struct {
		jpeg   []byte
		digest screenPerceptualDigest
	}
	var collected []motionSample
	if !IsSensitiveObservation(initial) && !initial.SelfPolluted && len(initial.EncodedJPEG) > 0 {
		collected = append(collected, motionSample{
			jpeg:   initial.EncodedJPEG,
			digest: computeInteriorPerceptualDigest(initial.EncodedJPEG),
		})
	}
	samples := 4
	if len(collected) == 1 {
		samples = 3
	}
	interval := dur / time.Duration(samples)
	if interval < 120*time.Millisecond {
		samples = max(2, int(dur/(120*time.Millisecond)))
		interval = dur / time.Duration(samples)
	}
	start := time.Now()
	for i := 1; i <= samples; i++ {
		target := start.Add(time.Duration(i) * interval)
		if i == samples {
			target = start.Add(dur)
		}
		if wait := time.Until(target); wait > 0 {
			if err := sleepCtx(ctx, wait); err != nil {
				return nil, err
			}
		}
		if !e.epochValid(epoch) {
			return nil, errEpochRevokedDuringCapture
		}
		if len(collected) >= 4 {
			continue
		}
		snap, err := e.captureSafeObservation(ctx, epoch)
		if err != nil || IsSensitiveObservation(snap) || snap.SelfPolluted || len(snap.EncodedJPEG) == 0 {
			continue
		}
		collected = append(collected, motionSample{
			jpeg:   snap.EncodedJPEG,
			digest: computeInteriorPerceptualDigest(snap.EncodedJPEG),
		})
	}
	if len(collected) < 2 {
		return nil, nil
	}
	hasChange := false
	for i := 1; i < len(collected); i++ {
		if !collected[i].digest.unchangedFrom(collected[0].digest) {
			hasChange = true
			break
		}
	}
	if !hasChange {
		return nil, nil
	}
	jpegs := make([][]byte, len(collected))
	for i := range collected {
		jpegs[i] = collected[i].jpeg
	}
	return buildMotionContactSheet2x2(jpegs), nil
}

func buildMotionContactSheet2x2(frames [][]byte) []byte {
	if len(frames) < 2 {
		return nil
	}
	if len(frames) > 4 {
		frames = frames[len(frames)-4:]
	}
	const cellW, cellH = 320, 200
	sheet := image.NewRGBA(image.Rect(0, 0, cellW*2, cellH*2))
	draw.Draw(sheet, sheet.Bounds(), &image.Uniform{C: color.RGBA{R: 15, G: 23, B: 42, A: 255}}, image.Point{}, draw.Src)
	for idx, raw := range frames {
		cfg, cfgErr := jpeg.DecodeConfig(bytes.NewReader(raw))
		if cfgErr != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 32_000_000 {
			continue
		}
		img, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil || img == nil {
			continue
		}
		sb := img.Bounds()
		sw, sh := sb.Dx(), sb.Dy()
		if sw <= 0 || sh <= 0 {
			continue
		}
		ox := (idx % 2) * cellW
		oy := (idx / 2) * cellH
		for y := 0; y < cellH; y++ {
			sy := sb.Min.Y + (y*sh)/cellH
			for x := 0; x < cellW; x++ {
				sx := sb.Min.X + (x*sw)/cellW
				sheet.Set(ox+x, oy+y, img.At(sx, sy))
			}
		}
		badgeBG := color.RGBA{R: 15, G: 23, B: 42, A: 255}
		badgeFG := color.RGBA{R: 250, G: 204, B: 21, A: 255}
		for by := 4; by < 20; by++ {
			for bx := 4; bx < 8+idx*10+8; bx++ {
				sheet.SetRGBA(ox+bx, oy+by, badgeBG)
			}
		}
		for pip := 0; pip <= idx; pip++ {
			for py := 8; py < 16; py++ {
				for px := 8 + pip*10; px < 14+pip*10; px++ {
					sheet.SetRGBA(ox+px, oy+py, badgeFG)
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, sheet, &jpeg.Options{Quality: 55}); err != nil || buf.Len() == 0 {
		return nil
	}
	return buf.Bytes()
}

func focusedContextWithinAuthorizedBounds(fc *FocusedContext, obs domain.ObservationSnapshot) bool {
	if fc == nil || !fc.Bounds.Valid() || fc.Bounds.Width <= 0 || fc.Bounds.Height <= 0 {
		return false
	}
	if len(obs.Layout.Tiles) > 0 {
		win := obs.ActiveWindow.Bounds
		for _, t := range obs.Layout.Tiles {
			disp := tileDesktopBounds(t)
			if !disp.Valid() {
				continue
			}
			authRect := disp
			if win.Valid() {
				inter := intersectRects(win, disp)
				if !inter.Valid() {
					continue
				}
				authRect = inter
			}
			if rectsIntersect(fc.Bounds, authRect) {
				return true
			}
		}
		return false
	}
	visibleBounds := visibleAXFilterBounds(obs)
	return visibleBounds.Valid() && visibleBounds.Width > 0 && visibleBounds.Height > 0 && rectsIntersect(fc.Bounds, visibleBounds)
}

func formatFocusedContext(fc *FocusedContext) string {
	if fc == nil {
		return ""
	}
	role := sanitizePromptField(fc.Role, 64)
	name := sanitizePromptField(fc.Name, 128)
	sel := sanitizePromptField(fc.SelectedText, 512)
	if role == "" && name == "" && sel == "" {
		return ""
	}
	var parts []string
	if role != "" || name != "" {
		if name != "" {
			parts = append(parts, fmt.Sprintf("[role=%q, name=%q]", role, name))
		} else {
			parts = append(parts, fmt.Sprintf("[role=%q]", role))
		}
	}
	if sel != "" {
		parts = append(parts, fmt.Sprintf("selected_text=%q", sel))
	}
	return strings.Join(parts, " ")
}

func filterAndCapAXElements(raw []grounding.Element, windowBounds domain.Rect, limit int) []grounding.Element {
	if limit <= 0 || len(raw) == 0 {
		return nil
	}
	type rankedElem struct {
		el    grounding.Element
		score int
	}
	ranked := make([]rankedElem, 0, min(len(raw), limit*2))
	for _, el := range raw {
		if el.Sensitive || !el.Enabled || !el.Bounds.Valid() {
			continue
		}
		if strings.TrimSpace(el.Role) == "" && strings.TrimSpace(el.Name) == "" {
			continue
		}
		if windowBounds.Valid() && !rectsIntersect(el.Bounds, windowBounds) {
			continue
		}
		score := 0
		if el.Focused {
			score += 100
		}
		if isInteractiveAXRole(el.Role) {
			score += 10
		}
		if strings.TrimSpace(el.Name) != "" {
			score += 2
		}
		ranked = append(ranked, rankedElem{el: el, score: score})
	}
	slices.SortStableFunc(ranked, func(a, b rankedElem) int {
		return b.score - a.score
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	out := make([]grounding.Element, len(ranked))
	for i, r := range ranked {
		out[i] = r.el
	}
	return out
}

func isEditableFocusAXRole(role string) bool {
	r := strings.ToLower(strings.TrimSpace(role))
	if r == "" {
		return false
	}
	if r == "tab" || r == "axtab" || r == "axtabgroup" || r == "tabitem" || r == "tabcontrol" || r == "systabcontrol32" {
		return false
	}
	for _, deny := range []string{
		"static", "button", "checkbox", "check box", "menuitem", "menu item",
		"menubar", "menu bar", "link", "slider", "switch",
		"toolbar", "scrollbar", "scroll bar",
	} {
		if strings.Contains(r, deny) {
			return false
		}
	}
	for _, tok := range []string{
		"textfield", "textarea", "searchfield", "combobox", "edit",
		"text", "gridcell", "cell", "document", "webarea",
		"renderwidget", "mozillawindowclass", "canvas", "sheet", "table", "grid",
	} {
		if strings.Contains(r, tok) {
			return true
		}
	}
	return false
}

func resolveClickAXElement(
	elemID int,
	topAX []grounding.Element,
	rawAXEls []grounding.Element,
	targetPt domain.Point,
	stepBefore domain.ObservationSnapshot,
) *grounding.Element {
	if elemID >= 1 && elemID <= len(topAX) {
		cp := topAX[elemID-1]
		return &cp
	}
	if len(rawAXEls) == 0 {
		return nil
	}
	if hit, err := grounding.HitTest(targetPt, rawAXEls); err != nil {
		return nil
	} else if hit != nil {
		return hit
	}
	if stepBefore.Layout.EncodedSize.Valid() && len(stepBefore.Layout.Tiles) == 1 {
		var dispBounds domain.Rect
		if stepBefore.Layout.Tiles[0].LogicalBounds.Valid() {
			dispBounds = stepBefore.Layout.Tiles[0].LogicalBounds
		} else if stepBefore.Layout.Tiles[0].PhysicalBounds.Valid() {
			dispBounds = stepBefore.Layout.Tiles[0].PhysicalBounds
		}
		if dispBounds.Valid() {
			proj := grounding.ProjectElementsToFrame(
				rawAXEls,
				dispBounds,
				int(stepBefore.Layout.EncodedSize.Width),
				int(stepBefore.Layout.EncodedSize.Height),
			)
			if hit, err := grounding.HitTest(targetPt, proj); err == nil && hit != nil {
				return hit
			}
		}
	}
	return nil
}

func isDiscretePointerClick(kind domain.ActionKind) bool {
	return kind == domain.ActionClick || kind == domain.ActionDoubleClick || kind == domain.ActionRightClick
}

func isRealForegroundWindow(w domain.WindowIdentity) bool {
	return w.PID > 0 && strings.TrimSpace(w.WindowID) != "" && w.WindowID != "desktop"
}

func windowBoundsStable(a, b domain.Rect, tol float64) bool {
	if !isFiniteFloat(a.X) || !isFiniteFloat(a.Y) || !isFiniteFloat(a.Width) || !isFiniteFloat(a.Height) ||
		!isFiniteFloat(b.X) || !isFiniteFloat(b.Y) || !isFiniteFloat(b.Width) || !isFiniteFloat(b.Height) {
		return false
	}
	return math.Abs(a.X-b.X) <= tol &&
		math.Abs(a.Y-b.Y) <= tol &&
		math.Abs(a.Width-b.Width) <= tol &&
		math.Abs(a.Height-b.Height) <= tol
}

func isPreDispatchVisualDriftError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	for _, fatal := range []string{
		"lockscreen", "lock screen",
		"sensitive", "secure input",
		"self-pollut", "self-exclusion", "exclusion",
		"uipi", "elevated",
		"policy", "approval", "challenge",
		"epoch", "revoked",
		"window_lock_focus_drifted", "locked scope",
		"browser focus drifted",
		"out of bounds", "out-of-bounds", "outside display", "outside target", "outside authorized", "exceeds bounds",
		"unsupported", "not supported",
		"forbidden", "denied", "permission", "disallowed", "blocked",
		"screen sharing disabled", "authorized display",
		"canceled", "cancelled", "deadline exceeded", "timed out", "timeout",
	} {
		if strings.Contains(msg, fatal) {
			return false
		}
	}
	for _, drift := range []string{
		"local target patch drifted",
		"local target patch bounds mismatch",
		"observation changed",
		"target or display topology changed during capture",
	} {
		if strings.Contains(msg, drift) {
			return true
		}
	}
	return false
}

func formatUserPointerHint(ptr *domain.Point, elements []grounding.Element) string {
	if ptr == nil || !ptr.Valid() {
		return ""
	}
	bestIdx := -1
	bestArea := math.Inf(1)
	for i, el := range elements {
		if el.Sensitive || !el.Enabled || !el.Bounds.Valid() {
			continue
		}
		if !el.Bounds.Contains(*ptr) {
			continue
		}
		area := el.Bounds.Width * el.Bounds.Height
		if area < bestArea {
			bestArea = area
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		el := elements[bestIdx]
		role := truncateRunesEllipsis(sanitizePlannerText(telemetry.RedactString(el.Role)), 48)
		name := truncateRunesEllipsis(sanitizePlannerText(telemetry.RedactString(el.Name)), 96)
		return fmt.Sprintf("User cursor was pointing at (%.0f, %.0f) over [element_id=%d, role=%q, name=%q]", ptr.X, ptr.Y, bestIdx+1, role, name)
	}
	return fmt.Sprintf("User cursor was pointing at (%.0f, %.0f)", ptr.X, ptr.Y)
}

func isTransientObservationChanged(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, fatal := range []string{
		"sensitive", "secure input", "lockscreen", "self-pollut", "self-exclusion",
		"exclusion", "uipi", "elevated", "screen sharing disabled", "authorized display",
		"epoch", "canceled", "cancelled", "deadline exceeded", "blocked",
	} {
		if strings.Contains(msg, fatal) {
			return false
		}
	}
	return strings.Contains(msg, "target or display topology changed during capture") ||
		strings.Contains(msg, "changed during capture")
}

// waitForNavigationSettle waits for a newly opened URL, application, or focused window
// to appear as a real foreground window (PID > 0, WindowID != "desktop") and stabilize
// its WindowID and Bounds within ±1.0 logical pt across 2 consecutive samples within a
// single 2.4s overall deadline. Transient observation-changed errors continue polling;
// any privacy, sensitive, self-pollution, exclusion, or epoch error fails closed immediately.
// Fast synthetic unit tests (InterStepSettleDelay < 20ms) perform a single immediate capture so
// deterministic slice-backed mock observers remain 1-to-1.
func (e *Engine) waitForNavigationSettle(ctx context.Context, startEpoch uint64, before domain.ObservationSnapshot) (domain.ObservationSnapshot, error) {
	if e.cfg.InterStepSettleDelay < 20*time.Millisecond {
		return e.captureSafeObservation(ctx, startEpoch)
	}
	const (
		pollInterval = 170 * time.Millisecond
		maxWait      = 2800 * time.Millisecond
	)
	return e.waitForNavigationSettleWithLimits(ctx, startEpoch, before, pollInterval, maxWait)
}

func isCaptureTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "screen capture timed out") || strings.Contains(msg, "context deadline exceeded")
}

func (e *Engine) waitForNavigationSettleWithLimits(ctx context.Context, startEpoch uint64, before domain.ObservationSnapshot, pollInterval, maxWait time.Duration) (domain.ObservationSnapshot, error) {
	const boundsTol = 1.0
	deadline := time.Now().Add(maxWait)
	var lastReal domain.ObservationSnapshot
	var haveReal bool
	var prevReal *domain.ObservationSnapshot
	var trailingTransientErr error
	var sawDesktop bool
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		if err := sleepCtx(ctx, min(pollInterval, rem)); err != nil {
			return domain.ObservationSnapshot{}, err
		}
		if !e.epochValid(startEpoch) {
			return domain.ObservationSnapshot{}, errEpochRevokedDuringCapture
		}
		rem = time.Until(deadline)
		if rem <= 0 {
			break
		}
		// Avoid starting an expensive ScreenCaptureKit grab on a sliver of remaining budget
		// once we already captured at least one valid real foreground window snapshot.
		if haveReal && maxWait >= time.Second && rem < 450*time.Millisecond {
			break
		}
		pollCtx, cancel := context.WithTimeout(ctx, rem)
		cand, err := e.captureSafeObservation(pollCtx, startEpoch)
		pollErr := pollCtx.Err()
		cancel()
		if ctx.Err() != nil {
			return domain.ObservationSnapshot{}, ctx.Err()
		}
		if err != nil {
			if isTransientObservationChanged(err) {
				trailingTransientErr = err
				prevReal = nil
				if time.Now().Before(deadline) {
					continue
				}
				break
			}
			if errors.Is(pollErr, context.DeadlineExceeded) && isCaptureTimeoutError(err) {
				break
			}
			return domain.ObservationSnapshot{}, err
		}
		if !isRealForegroundWindow(cand.ActiveWindow) {
			prevReal = nil
			sawDesktop = true
			continue
		}
		lastReal = cand
		haveReal = true
		trailingTransientErr = nil
		changed := !isRealForegroundWindow(before.ActiveWindow) ||
			cand.ActiveWindow.PID != before.ActiveWindow.PID ||
			cand.ActiveWindow.WindowID != before.ActiveWindow.WindowID ||
			cand.ActiveWindow.Title != before.ActiveWindow.Title
		if !changed {
			prevReal = nil
			continue
		}
		if prevReal != nil &&
			prevReal.ActiveWindow.WindowID == cand.ActiveWindow.WindowID &&
			windowBoundsStable(prevReal.ActiveWindow.Bounds, cand.ActiveWindow.Bounds, boundsTol) {
			return cand, nil
		}
		cp := cand
		prevReal = &cp
	}
	if trailingTransientErr != nil {
		return domain.ObservationSnapshot{}, trailingTransientErr
	}
	if !haveReal {
		if isRealForegroundWindow(before.ActiveWindow) && sawDesktop {
			return domain.ObservationSnapshot{}, errors.New("classic: target window disappeared to desktop during navigation settle")
		}
		return before, nil
	}
	return lastReal, nil
}

func interruptedTextNote(act domain.Action, propRes domain.ActionResult, propErr error) string {
	if act.Kind != domain.ActionText {
		return ""
	}
	interrupted := propRes.ProgressUnconfirmed || (propRes.DispatchedRunes > 0 && propRes.Outcome != domain.OutcomeVerified && (propErr != nil || propRes.Outcome != domain.OutcomeSubmitted))
	if !interrupted {
		return ""
	}
	return fmt.Sprintf("text input interrupted after ~%d runes (unconfirmed); inspect target field on screen before typing remaining characters", propRes.DispatchedRunes)
}

func isHighMotionFrameDelta(prev, cur screenPerceptualDigest) bool {
	if !prev.isGrid || !cur.isGrid {
		return prev.rawHash != "" && cur.rawHash != "" && prev.rawHash != cur.rawHash
	}
	total := 0
	maxDiff := 0
	for i := range prev.buckets {
		d := int(prev.buckets[i]) - int(cur.buckets[i])
		if d < 0 {
			d = -d
		}
		total += d
		if d > maxDiff {
			maxDiff = d
		}
	}
	meanDiff := total / len(prev.buckets)
	return meanDiff >= highMotionMeanBucketDelta || maxDiff >= highMotionMaxBucketDelta
}

type frameSignature struct {
	hash       [32]byte
	capturedAt time.Time
	hasImage   bool
}

func computeFrameSignature(snap domain.ObservationSnapshot) frameSignature {
	if len(snap.EncodedJPEG) == 0 {
		return frameSignature{capturedAt: snap.CapturedAt}
	}
	return frameSignature{
		hash:       sha256.Sum256(snap.EncodedJPEG),
		capturedAt: snap.CapturedAt,
		hasImage:   true,
	}
}

func (s frameSignature) isFreshRelativeTo(prev frameSignature) bool {
	if !s.hasImage || !prev.hasImage {
		return true
	}
	if s.hash != prev.hash {
		return true
	}
	if !s.capturedAt.IsZero() && !prev.capturedAt.IsZero() && s.capturedAt.After(prev.capturedAt) {
		return true
	}
	return false
}

// capturePlannerObservation applies a bounded <=120ms anti-stale settle check when within 1.5s
// of an ActionScroll or high-motion frame delta, ensuring we only stop early once two genuinely
// fresh captures (advancing bytes hash or CapturedAt timestamp) stabilize.
func (e *Engine) capturePlannerObservation(ctx context.Context, startEpoch uint64, lastScrollOrHighMotionAt time.Time) (domain.ObservationSnapshot, error) {
	first, err := e.captureSafeObservation(ctx, startEpoch)
	if err != nil {
		return domain.ObservationSnapshot{}, err
	}
	if e.cfg.PostScrollSettleDelay < 20*time.Millisecond {
		return first, nil
	}
	if lastScrollOrHighMotionAt.IsZero() || time.Since(lastScrollOrHighMotionAt) > postScrollMotionGuardWindow {
		return first, nil
	}
	if len(first.EncodedJPEG) == 0 {
		return first, nil
	}

	deadline := time.Now().Add(postScrollMotionGuardTimeout)
	latest := first
	prevSig := computeFrameSignature(first)
	prevFreshDigest := computeInteriorPerceptualDigest(first.EncodedJPEG)
	stableFreshPairs := 0

	for time.Now().Before(deadline) {
		if !e.epochValid(startEpoch) {
			return domain.ObservationSnapshot{}, errEpochRevokedDuringCapture
		}
		wait := time.Until(deadline)
		if wait <= 0 {
			break
		}
		if wait > postScrollMotionGuardInterval {
			wait = postScrollMotionGuardInterval
		}
		if err := sleepCtx(ctx, wait); err != nil {
			return domain.ObservationSnapshot{}, err
		}
		if !e.epochValid(startEpoch) {
			return domain.ObservationSnapshot{}, errEpochRevokedDuringCapture
		}
		cand, cErr := e.captureSafeObservation(ctx, startEpoch)
		if cErr != nil {
			return domain.ObservationSnapshot{}, cErr
		}
		if len(cand.EncodedJPEG) == 0 {
			continue
		}
		sig := computeFrameSignature(cand)
		if !sig.isFreshRelativeTo(prevSig) {
			// Same cached snapshot bytes & timestamp — never count as a second stable fresh frame.
			continue
		}
		curDigest := computeInteriorPerceptualDigest(cand.EncodedJPEG)
		latest = cand
		prevSig = sig
		if curDigest.unchangedFrom(prevFreshDigest) {
			stableFreshPairs++
			if stableFreshPairs >= 1 {
				// prevFreshDigest (fresh capture #N-1) and curDigest (fresh capture #N) stabilized.
				return latest, nil
			}
		} else {
			stableFreshPairs = 0
		}
		prevFreshDigest = curDigest
	}
	return latest, nil
}
