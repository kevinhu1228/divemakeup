package main

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestIssue28BIsTerminalApprovalErrorPostConsumptionReasons(t *testing.T) {
	terminal := []string{
		"broker: pre-dispatch target verification failed: patch drifted",
		"post-approval focus recovery failed: window changed",
		"stale or revoked execution epoch",
		"no active write lease",
		"broker is in read-only mode",
		"human quiet period active",
		"window lock active",
	}
	for _, msg := range terminal {
		if !isTerminalApprovalError(errors.New(msg)) {
			t.Errorf("isTerminalApprovalError(%q) = false, want true", msg)
		}
	}
}

func TestIssue28AApprovalWindowPointerEdgeCallbacks(t *testing.T) {
	useEnglishLocale(t)
	now := time.Now()
	m := NewApprovalModel(ApprovalPrompt{
		ChallengeID:   "ch-edge",
		Epoch:         1,
		Source:        "runtime",
		TargetApp:     "Terminal",
		ActionSummary: "Click button",
		ArmDelay:      350 * time.Millisecond,
		ExpiresAt:     now.Add(30 * time.Second),
	}, func() time.Time { return now })

	var edges []bool
	m.OnWindowPointerEdge = func(pressed bool) {
		edges = append(edges, pressed)
	}

	tt := ui.NewTester(func() { RenderApproval(m) }, 500, 316)
	defer tt.Close()
	m.MarkShown()
	m.MarkPaintedFrame()
	now = now.Add(400 * time.Millisecond)

	if err := tt.Click("Approve Action"); err != nil {
		t.Fatalf("Click Approve Action: %v", err)
	}
	want := []bool{true, false}
	if !slices.Equal(edges, want) {
		t.Fatalf("expected primary pointer edges %v on Approve Action, got %v", want, edges)
	}

	edges = nil
	if err := tt.Click("Reject"); err != nil {
		t.Fatalf("Click Reject: %v", err)
	}
	if !slices.Equal(edges, want) {
		t.Fatalf("expected primary pointer edges %v on Reject, got %v", want, edges)
	}

	edges = nil
	m.notifyWindowPointerEdge(ui.PointerEvent{Kind: ui.PointerPress, Button: 1})
	m.notifyWindowPointerEdge(ui.PointerEvent{Kind: ui.PointerRelease, Button: 1})
	if len(edges) != 0 {
		t.Fatalf("non-primary button must not emit pointer edges, got %v", edges)
	}
	m.notifyWindowPointerEdge(ui.PointerEvent{Kind: ui.PointerPress, Button: 0})
	m.notifyWindowPointerEdge(ui.PointerEvent{Kind: ui.PointerCancel, Button: 0})
	if !slices.Equal(edges, want) {
		t.Fatalf("expected primary pointer edges %v on Press/Cancel, got %v", want, edges)
	}
}
