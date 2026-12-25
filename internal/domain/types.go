package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ShareMode explicitly declares what screen scope is authorized for outbound capture.
// The zero value (ShareDisabled) MUST ALWAYS fail closed so uninitialized or cleared
// requests can never implicitly capture any screen.
type ShareMode uint8

const (
	ShareDisabled ShareMode = iota
	SharePinnedDisplay
	ShareFollowActive
	ShareExplicitDisplays
	ShareSingleWindow
)

func (m ShareMode) String() string {
	switch m {
	case ShareDisabled:
		return "disabled"
	case SharePinnedDisplay:
		return "pinned_display"
	case ShareFollowActive:
		return "follow_active"
	case ShareExplicitDisplays:
		return "explicit_displays"
	case ShareSingleWindow:
		return "single_window"
	default:
		return "invalid"
	}
}

// PrincipalRole identifies the verified caller role assigned by the Safety Broker.
// Clients must never self-declare trusted roles.
type PrincipalRole string

const (
	RoleUI         PrincipalRole = "ui"
	RoleRuntime    PrincipalRole = "runtime"
	RoleMCP        PrincipalRole = "mcp"
	RoleApproval   PrincipalRole = "approval"
	RoleSupervisor PrincipalRole = "supervisor"
	RoleLauncher   PrincipalRole = "launcher"
)

// Outcome represents the six-state execution result semantics.
type Outcome uint8

const (
	OutcomeNotStarted Outcome = iota
	OutcomeRejected
	OutcomeSubmitted
	OutcomeVerified
	OutcomeFailed
	OutcomeUnknown
)

func (o Outcome) String() string {
	switch o {
	case OutcomeNotStarted:
		return "not_started"
	case OutcomeRejected:
		return "rejected"
	case OutcomeSubmitted:
		return "submitted"
	case OutcomeVerified:
		return "verified"
	case OutcomeFailed:
		return "failed"
	case OutcomeUnknown:
		return "unknown"
	default:
		return "invalid"
	}
}

// CanAutoRetry reports whether an action with this outcome may ever be retried automatically.
// Irreversible actions in OutcomeUnknown MUST NEVER be auto-retried.
func (o Outcome) CanAutoRetry(irreversible bool) bool {
	if irreversible && (o == OutcomeUnknown || o == OutcomeSubmitted) {
		return false
	}
	return o == OutcomeNotStarted || o == OutcomeFailed
}

// ActionRisk classifies the baseline deterministic risk level of a desktop action.
type ActionRisk uint8

const (
	RiskL0ReadOnly ActionRisk = iota
	RiskL1LowImpact
	RiskL2Interactive
	RiskL3HighRisk
)

func (r ActionRisk) String() string {
	switch r {
	case RiskL0ReadOnly:
		return "L0_read_only"
	case RiskL1LowImpact:
		return "L1_low_impact"
	case RiskL2Interactive:
		return "L2_interactive"
	case RiskL3HighRisk:
		return "L3_high_risk"
	default:
		return "unknown"
	}
}

// IntegrityLevel represents OS privilege elevation tier (Windows UIPI / macOS elevated targets).
type IntegrityLevel uint8

const (
	IntegrityUnknown IntegrityLevel = iota
	IntegrityLow
	IntegrityMedium
	IntegrityHigh
	IntegritySystem
)

// WindowIdentity uniquely identifies a live OS window instance to prevent PID/HWND reuse bugs.
type WindowIdentity struct {
	WindowID             string
	PID                  int
	ProcessStartUnixNano int64
	AppID                string
	BundleID             string // Optional trusted-root bundle identifier or executable basename (immune to display-name localization and X11 WM_CLASS spoofing; "untrusted:<name>" outside trusted install roots).
	Title                string
	Bounds               Rect
	Integrity            IntegrityLevel
	IsModal              bool
	IsSecureInput        bool
	SensitiveApp         bool
}

// IsOSLockscreenWindow reports whether w represents a locked OS session or secure desktop
// (macOS lockscreen, Windows winlogon/secure-desktop, Linux screen-locked or locked Wayland session).
func IsOSLockscreenWindow(w WindowIdentity) bool {
	id := strings.ToLower(strings.TrimSpace(w.WindowID))
	if id == "lockscreen" || id == "winlogon" || id == "secure-desktop" || strings.HasPrefix(id, "screen-locked:") {
		return true
	}
	return id == "wayland-desktop" && w.IsSecureInput
}

// SameInstance reports whether other refers to the exact same process and window instance,
// rejecting zero/invalid PID or missing process start timestamps.
func (w WindowIdentity) SameInstance(other WindowIdentity) bool {
	return w.WindowID != "" &&
		w.PID > 0 &&
		w.ProcessStartUnixNano > 0 &&
		w.WindowID == other.WindowID &&
		w.PID == other.PID &&
		w.ProcessStartUnixNano == other.ProcessStartUnixNano
}

// DisplayInfo describes a connected physical display.
type DisplayInfo struct {
	ID              string
	Name            string
	PhysicalBounds  Rect
	LogicalBounds   Rect
	ScaleFactor     float64
	RotationDegrees int
	IsPrimary       bool
	// CompositeMemberCSV holds comma-separated underlying display IDs (e.g. "0,1")
	// for composite multi-monitor streams such as KDE Wayland "Entire Workspace".
	// Kept as a string (not a slice) so DisplayInfo remains comparable.
	CompositeMemberCSV string
}

// ObservationSnapshot is a versioned, privacy-filtered desktop observation.
type ObservationSnapshot struct {
	ObservationID      string
	SessionID          string
	Epoch              uint64
	DisplayRevision    uint64
	TargetRevision     uint64
	CapturedAt         time.Time
	Layout             CompositionLayout
	ActiveWindow       WindowIdentity
	FocusTargetWindow  *WindowIdentity // Optional broker-verified non-foreground target for ActionFocusWindow (v0.5.1 Batch 3.2).
	TopModalWindow     *WindowIdentity
	TargetRegionDigest string // visual hash around target point for pre-dispatch verification
	EncodedJPEG        []byte
	SelfPolluted       bool
	SensitiveRects     []Rect // Optional OverlayLocal DIP bounds of password/sensitive input controls (Pi Shard 2 P1-2)
}

// ActionKind enumerates controlled desktop write actions.
type ActionKind string

const (
	ActionMove        ActionKind = "move"
	ActionClick       ActionKind = "click"
	ActionDoubleClick ActionKind = "double_click"
	ActionRightClick  ActionKind = "right_click"
	ActionDrag        ActionKind = "drag"
	ActionScroll      ActionKind = "scroll"
	ActionPress       ActionKind = "press"
	ActionHotkey      ActionKind = "hotkey"
	ActionText        ActionKind = "text"
	ActionRelease     ActionKind = "release"
	ActionFocusWindow ActionKind = "focus_window"
	ActionOpenURL     ActionKind = "open_url"
	ActionOpenApp     ActionKind = "open_app"
	ActionWait        ActionKind = "wait"
)

const (
	// DefaultActionWaitMS is the default read-only wait duration when Action.WaitMS is omitted (0).
	DefaultActionWaitMS = 1000
	// MaxActionWaitMS bounds read-only wait steps so planners cannot stall a run indefinitely.
	MaxActionWaitMS = 5000
	// MaxActionWaypoints bounds intermediate polyline points for ActionDrag.
	MaxActionWaypoints = 8
)

// SpeedPreset controls logarithmic pointer movement pacing.
type SpeedPreset string

const (
	SpeedDeliberate SpeedPreset = "deliberate"
	SpeedBalanced   SpeedPreset = "balanced"
	SpeedFast       SpeedPreset = "fast"
)

// Action describes a concrete requested desktop action.
type Action struct {
	Kind        ActionKind
	DisplayID   string
	TileRect    Rect
	TargetPoint Point
	EndPoint    Point   // used by drag
	Waypoints   []Point `json:"waypoints,omitempty"` // optional intermediate points for drag (max MaxActionWaypoints)
	// CoordinateLess explicitly requests broker-resolved center targeting for ActionScroll when
	// TargetPoint is (0,0). SafetyBroker resolves it ONCE into a concrete TargetPoint before
	// verification, approval digest minting, and execution (preserving S32 out-of-bounds fail-closed).
	CoordinateLess bool
	DeltaX         float64
	DeltaY         float64
	Speed          SpeedPreset
	Text           string
	// App optionally specifies a validated allowlisted target browser for ActionOpenURL.
	// Must be empty for all non-ActionOpenURL actions (enforced fail-closed by SafetyBroker).
	App string
	// DisableBrowserInheritance instructs SafetyBroker NOT to inherit the active foreground browser
	// when ActionOpenURL has App == "" (used when the user prompt contains browser negation or
	// multi-browser ambiguity). Must be false on non-ActionOpenURL or when App != "".
	DisableBrowserInheritance bool
	Keys                      []string
	MouseButton               string
	Hold                      bool
	TargetWindowID            string
	// TargetPID is strictly broker-authoritative (stamped by SafetyBroker after target verification
	// and before approval digest minting); proposers MUST leave it 0 (validateActionSyntax rejects non-zero).
	TargetPID    int
	WaitMS       int `json:"wait_ms,omitempty"`
	WaitUntilMS  int `json:"wait_until_ms,omitempty"`
	Summary      string
	Irreversible bool
	BaseRisk     ActionRisk
}

// EffectiveWaitMS validates and resolves WaitMS for ActionWait (default 1000ms, max 5000ms).
func (a Action) EffectiveWaitMS() (int, error) {
	if a.WaitMS < 0 || a.WaitMS > MaxActionWaitMS {
		return 0, fmt.Errorf("domain: invalid wait_ms %d (must be 0..%d)", a.WaitMS, MaxActionWaitMS)
	}
	if a.WaitUntilMS < 0 {
		return 0, fmt.Errorf("domain: invalid wait_until_ms %d (must be >= 0)", a.WaitUntilMS)
	}
	if a.WaitMS == 0 {
		return DefaultActionWaitMS, nil
	}
	return a.WaitMS, nil
}

// Validate enforces kind-specific pure-Go action invariants, keeping ActionWait strictly read-only
// and side-effect free (no pointer coordinates, scroll deltas, keys, text, app, or target window).
func (a Action) Validate() error {
	if a.Kind == ActionWait {
		if _, err := a.EffectiveWaitMS(); err != nil {
			return err
		}
		if a.TargetPoint.X != 0 || a.TargetPoint.Y != 0 || a.EndPoint.X != 0 || a.EndPoint.Y != 0 || len(a.Waypoints) > 0 {
			return errors.New("domain: wait action must not carry pointer coordinates or waypoints")
		}
		if a.CoordinateLess || a.DeltaX != 0 || a.DeltaY != 0 {
			return errors.New("domain: wait action must not carry scroll deltas or coordinate_less")
		}
		if len(a.Keys) > 0 || a.Text != "" || a.App != "" || a.DisableBrowserInheritance ||
			a.MouseButton != "" || a.Hold || a.TargetWindowID != "" || a.TargetPID != 0 || a.Irreversible {
			return errors.New("domain: wait action must be side-effect free (no keys, text, app, mouse button, hold, target window, pid, or irreversible flag)")
		}
		if a.BaseRisk != RiskL0ReadOnly {
			return errors.New("domain: wait action must have RiskL0ReadOnly base risk")
		}
		return nil
	}
	if a.WaitMS != 0 {
		return fmt.Errorf("domain: wait_ms is only allowed for action kind %q", ActionWait)
	}
	if a.WaitUntilMS != 0 {
		return fmt.Errorf("domain: wait_until_ms is only allowed for action kind %q", ActionWait)
	}
	if a.Kind == ActionDrag && a.MouseButton != "" && a.MouseButton != "left" {
		return errors.New(`domain: drag action only supports mouse_button "left"`)
	}
	if len(a.Waypoints) > 0 {
		if a.Kind != ActionDrag {
			return fmt.Errorf("domain: waypoints are only allowed for action kind %q", ActionDrag)
		}
		if len(a.Waypoints) > MaxActionWaypoints {
			return fmt.Errorf("domain: too many waypoints (%d, max %d)", len(a.Waypoints), MaxActionWaypoints)
		}
		for i, wp := range a.Waypoints {
			if !wp.Valid() {
				return fmt.Errorf("domain: waypoint[%d] must have finite coordinates", i)
			}
		}
	}
	return nil
}

// ActionProposal wraps an Action with strict epoch, observation, and policy versioning.
type ActionProposal struct {
	SessionID          string
	Epoch              uint64
	TurnID             string
	ActionID           string
	PrincipalID        string
	PrincipalRole      PrincipalRole
	ObservationID      string
	DisplayRevision    uint64
	TargetRevision     uint64
	PolicyRevision     uint64
	ObservedTargetGrid string `json:"observed_target_grid,omitempty"`
	ObservedAtUnixNano int64  `json:"observed_at_unix_nano,omitempty"`
	Action             Action
	Deadline           time.Time
}

// ActionResult is the structured broker outcome returned after handling a proposal.
type ActionResult struct {
	ActionID            string
	Epoch               uint64
	Outcome             Outcome
	ApprovalRequired    bool
	ChallengeID         string
	Reason              string
	SubmittedAt         time.Time
	CompletedAt         time.Time
	DispatchedRunes     int  `json:"dispatched_runes,omitempty"`
	ProgressUnconfirmed bool `json:"progress_unconfirmed,omitempty"`
}
