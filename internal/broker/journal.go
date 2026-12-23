package broker

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/privacy"
)

const defaultMaxJournalEntries = 128

var (
	// ErrJournalEmpty indicates there are no reversible actions recorded in the journal.
	ErrJournalEmpty = errors.New("broker: action journal is empty")
	// ErrUndoIrreversible fails closed when the top journal entry is marked irreversible or lacks an inverse action.
	ErrUndoIrreversible = errors.New("broker: action is irreversible and cannot be undone automatically")
	// ErrUndoEpochMismatch prevents undoing actions belonging to a superseded/revoked epoch.
	ErrUndoEpochMismatch = errors.New("broker: journal entry belongs to a revoked epoch")
)

// JournalEntry records one executed desktop action and its optional deterministic inverse action.
type JournalEntry struct {
	ActionID      string
	Epoch         uint64
	Kind          domain.ActionKind
	Summary       string
	Reversible    bool
	InverseAction *domain.Action
	RecordedAt    time.Time
}

// ActionJournal maintains a bounded thread-safe LIFO stack of executed actions for safe reverse-order Undo.
// Epoch revocations invalidate prior entries so stale actions can never be undone across sessions.
type ActionJournal struct {
	mu      sync.Mutex
	maxSize int
	entries []JournalEntry
}

// NewActionJournal constructs a bounded reversible action journal.
func NewActionJournal(maxSize int) *ActionJournal {
	if maxSize <= 0 {
		maxSize = defaultMaxJournalEntries
	}
	return &ActionJournal{maxSize: maxSize}
}

// Record appends a completed action entry onto the journal stack.
func (j *ActionJournal) Record(entry JournalEntry) {
	if entry.RecordedAt.IsZero() {
		entry.RecordedAt = time.Now()
	}
	if entry.InverseAction != nil {
		cp := *entry.InverseAction
		cp.Keys = append([]string(nil), cp.Keys...)
		entry.InverseAction = &cp
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.entries) >= j.maxSize {
		copy(j.entries, j.entries[1:])
		j.entries[len(j.entries)-1] = entry
		return
	}
	j.entries = append(j.entries, entry)
}

func cloneJournalEntry(entry JournalEntry) JournalEntry {
	if entry.InverseAction != nil {
		cp := *entry.InverseAction
		cp.Keys = append([]string(nil), cp.Keys...)
		entry.InverseAction = &cp
	}
	return entry
}

// PeekUndo inspects the top LIFO entry without popping it, returning an independent copy
// if and only if it belongs to activeEpoch and is strictly reversible.
func (j *ActionJournal) PeekUndo(activeEpoch uint64) (JournalEntry, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.entries) == 0 {
		return JournalEntry{}, ErrJournalEmpty
	}
	top := j.entries[len(j.entries)-1]
	if top.Epoch != activeEpoch {
		return JournalEntry{}, ErrUndoEpochMismatch
	}
	if !top.Reversible || top.InverseAction == nil {
		return JournalEntry{}, ErrUndoIrreversible
	}
	return cloneJournalEntry(top), nil
}

// PopUndo pops the most recent entry if and only if it belongs to activeEpoch and is strictly reversible.
// Fails closed without popping when irreversible or epoch-mismatched.
func (j *ActionJournal) PopUndo(activeEpoch uint64) (JournalEntry, error) {
	return j.PopUndoIfMatch(activeEpoch, "")
}

// PopUndoIfMatch pops the top entry only when it matches activeEpoch, is reversible, and
// (when expectedActionID != "") still has ActionID == expectedActionID.
func (j *ActionJournal) PopUndoIfMatch(activeEpoch uint64, expectedActionID string) (JournalEntry, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.entries) == 0 {
		return JournalEntry{}, ErrJournalEmpty
	}
	top := j.entries[len(j.entries)-1]
	if top.Epoch != activeEpoch {
		return JournalEntry{}, ErrUndoEpochMismatch
	}
	if !top.Reversible || top.InverseAction == nil {
		return JournalEntry{}, ErrUndoIrreversible
	}
	if expectedActionID != "" && top.ActionID != expectedActionID {
		return JournalEntry{}, errors.New("broker: top journal entry changed concurrently")
	}
	j.entries[len(j.entries)-1] = JournalEntry{}
	j.entries = j.entries[:len(j.entries)-1]
	return cloneJournalEntry(top), nil
}

// MarkTopIrreversible converts the top LIFO entry into an irreversible barrier if it matches
// activeEpoch and (when expectedActionID != "") expectedActionID, preventing subsequent Undo calls
// from skipping over an inverse whose outcome was uncertain or partially applied.
func (j *ActionJournal) MarkTopIrreversible(activeEpoch uint64, expectedActionID string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.entries) == 0 {
		return
	}
	idx := len(j.entries) - 1
	top := j.entries[idx]
	if top.Epoch != activeEpoch {
		return
	}
	if expectedActionID != "" && top.ActionID != expectedActionID {
		return
	}
	j.entries[idx].Reversible = false
	j.entries[idx].InverseAction = nil
}

// InvalidateAction marks any journal entry with actionID as irreversible (used when post-action
// verification proves a scroll hit a boundary with zero actual displacement).
func (j *ActionJournal) InvalidateAction(actionID string) {
	id := strings.TrimSpace(actionID)
	if id == "" {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	for i := len(j.entries) - 1; i >= 0; i-- {
		if j.entries[i].ActionID == id {
			j.entries[i].Reversible = false
			j.entries[i].InverseAction = nil
			return
		}
	}
}

// ClearOnEpochChange wipes journal entries from superseded epochs and zeroes backing-array slots (Pi P2-5).
func (j *ActionJournal) ClearOnEpochChange(newEpoch uint64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	kept := j.entries[:0]
	for _, e := range j.entries {
		if e.Epoch == newEpoch {
			kept = append(kept, e)
		}
	}
	clear(j.entries[len(kept):])
	j.entries = kept
}

// AdvanceEpochOnCleanLeaseRelease re-stamps completed journal entries from oldEpoch to newEpoch
// strictly when a short-lived writer subprocess (such as per-task dive-runtime) disconnects cleanly
// with zero in-flight dispatches or pending approval challenges, allowing "Undo that" to work
// across per-task subprocess boundaries while human takeovers, Esc, mode switches, and cancellations
// always wipe the journal via ClearOnEpochChange.
func (j *ActionJournal) AdvanceEpochOnCleanLeaseRelease(oldEpoch, newEpoch uint64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	kept := j.entries[:0]
	for _, e := range j.entries {
		if e.Epoch == oldEpoch || e.Epoch == newEpoch {
			e.Epoch = newEpoch
			kept = append(kept, e)
		}
	}
	clear(j.entries[len(kept):])
	j.entries = kept
}

// Len returns the current number of recorded journal entries.
func (j *ActionJournal) Len() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.entries)
}

func undoShortcutKeysForOS(goos string) []string {
	if goos == "darwin" {
		return []string{"cmd", "z"}
	}
	return []string{"ctrl", "z"}
}

func journalSummaryForAction(act domain.Action) string {
	switch act.Kind {
	case domain.ActionText:
		// Zero-secret invariant: never record raw typed text in ActionJournal.
		return "Type text"
	case domain.ActionOpenURL:
		// Zero-secret invariant: never record URL query params or tokens in ActionJournal.
		return "Open URL"
	default:
		if s := sanitizeActionReason(act.Summary); s != "" {
			return s
		}
		return string(act.Kind)
	}
}

func reversibleHotkeyInverse(keys []string, goos string) ([]string, string, bool) {
	if len(keys) == 0 {
		return nil, "", false
	}
	mods, primaries := domain.PolicyKeyParts(keys, goos)
	if len(primaries) != 1 {
		return nil, "", false
	}
	onlyMod := func(want ...string) bool {
		if len(mods) != len(want) {
			return false
		}
		for _, w := range want {
			if !mods[w] {
				return false
			}
		}
		return true
	}
	switch primaries[0] {
	case "t":
		if onlyMod("cmd") {
			return []string{"cmd", "w"}, "Undo new tab", true
		}
		if onlyMod("ctrl") {
			return []string{"ctrl", "w"}, "Undo new tab", true
		}
	case "tab":
		if onlyMod("ctrl") {
			return []string{"ctrl", "shift", "tab"}, "Undo next tab", true
		}
		if onlyMod("ctrl", "shift") {
			return []string{"ctrl", "tab"}, "Undo previous tab", true
		}
	case "[", "bracketleft":
		if onlyMod("cmd") {
			return []string{"cmd", "]"}, "Undo back navigation", true
		}
	case "]", "bracketright":
		if onlyMod("cmd") {
			return []string{"cmd", "["}, "Undo forward navigation", true
		}
	case "left":
		if onlyMod("alt") {
			return []string{"alt", "right"}, "Undo back navigation", true
		}
	case "right":
		if onlyMod("alt") {
			return []string{"alt", "left"}, "Undo forward navigation", true
		}
	}
	return nil, "", false
}

// buildJournalEntry constructs a LIFO ActionJournal entry for every executed action.
// Non-reversible actions MUST still be recorded with Reversible=false so Undo never skips
// over clicks, submits, or sensitive typing to undo an older action underneath.
func buildJournalEntry(
	proposal domain.ActionProposal,
	resolvedWin domain.WindowIdentity,
	targetControlSensitive bool,
	goos string,
	recordedAt time.Time,
) JournalEntry {
	act := proposal.Action
	entry := JournalEntry{
		ActionID:   proposal.ActionID,
		Epoch:      proposal.Epoch,
		Kind:       act.Kind,
		Summary:    journalSummaryForAction(act),
		RecordedAt: recordedAt,
	}
	if act.Irreversible || act.Hold {
		return entry
	}
	sensitiveTarget := targetControlSensitive ||
		resolvedWin.IsSecureInput ||
		resolvedWin.SensitiveApp ||
		privacy.DefaultPolicy().ClassifyWindow(resolvedWin).HardFloor
	scrollWinID := strings.TrimSpace(act.TargetWindowID)
	if scrollWinID == "" {
		scrollWinID = strings.TrimSpace(resolvedWin.WindowID)
	}
	switch act.Kind {
	case domain.ActionScroll:
		if act.DeltaX == 0 && act.DeltaY == 0 {
			return entry
		}
		entry.Reversible = true
		entry.InverseAction = &domain.Action{
			Kind:           domain.ActionScroll,
			DisplayID:      act.DisplayID,
			TileRect:       act.TileRect,
			TargetWindowID: scrollWinID,
			TargetPID:      act.TargetPID,
			TargetPoint:    act.TargetPoint,
			CoordinateLess: act.CoordinateLess,
			DeltaX:         -act.DeltaX,
			DeltaY:         -act.DeltaY,
			Summary:        "Undo scroll",
		}
	case domain.ActionText:
		if sensitiveTarget {
			return entry
		}
		entry.Reversible = true
		entry.InverseAction = &domain.Action{
			Kind:           domain.ActionHotkey,
			TargetWindowID: strings.TrimSpace(resolvedWin.WindowID),
			TargetPID:      resolvedWin.PID,
			Keys:           undoShortcutKeysForOS(goos),
			Summary:        "Undo text input",
		}
	case domain.ActionHotkey:
		if _, isBrowser := domain.CanonicalBrowserForWindow(resolvedWin, goos); isBrowser {
			if invKeys, invSummary, ok := reversibleHotkeyInverse(act.Keys, goos); ok {
				entry.Reversible = true
				entry.InverseAction = &domain.Action{
					Kind:           domain.ActionHotkey,
					TargetWindowID: strings.TrimSpace(resolvedWin.WindowID),
					TargetPID:      resolvedWin.PID,
					Keys:           invKeys,
					Summary:        invSummary,
				}
			}
		}
	}
	return entry
}
