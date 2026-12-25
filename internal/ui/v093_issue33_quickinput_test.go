package ui

import (
	"testing"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/control"
)

func TestV093Issue33_QuickInputEnterSubmitInReplyMode(t *testing.T) {
	qi := NewQuickInputState(LangZH)
	qi.QuickSettings = NewQuickSettingsStateWithLang(qi.Lang)
	var submitted []string
	qi.OnSubmit = func(text string) {
		submitted = append(submitted, text)
	}

	tt := mygoui.NewTester(func() {
		RenderQuickInput(qi)
	}, 404, 240)
	defer tt.Close()
	tt.Frame()

	// 1. Plain Enter submits non-empty Draft in IslandModeReply.
	qi.Mode.Set(IslandModeReply)
	qi.ReplyParagraphs.Set([]string{"第一轮回答。"})
	qi.Draft.Set("追问测试1")
	tt.Frame()

	tt.KeyPress(0, mygoui.KeyEnter)
	tt.KeyRelease(0, mygoui.KeyEnter)
	tt.Frame()
	if len(submitted) != 1 || submitted[0] != "追问测试1" {
		t.Fatalf("expected Enter in IslandModeReply to submit draft, got %v", submitted)
	}
	if qi.Draft.Get() != "" {
		t.Fatalf("expected draft cleared after Enter submit, got %q", qi.Draft.Get())
	}

	// 2. Ctrl+Enter submits non-empty Draft in IslandModeReply.
	qi.Draft.Set("追问测试2")
	tt.Frame()
	tt.KeyPress(mygoui.Ctrl, mygoui.KeyEnter)
	tt.KeyRelease(mygoui.Ctrl, mygoui.KeyEnter)
	tt.Frame()
	if len(submitted) != 2 || submitted[1] != "追问测试2" {
		t.Fatalf("expected Ctrl+Enter in IslandModeReply to submit draft, got %v", submitted)
	}

	// 3. Enter and Ctrl+Enter stay disabled in IslandModeSettings.
	qi.Mode.Set(IslandModeSettings)
	qi.Draft.Set("设置模式不提交")
	tt.Frame()
	tt.KeyPress(0, mygoui.KeyEnter)
	tt.KeyRelease(0, mygoui.KeyEnter)
	tt.KeyPress(mygoui.Ctrl, mygoui.KeyEnter)
	tt.KeyRelease(mygoui.Ctrl, mygoui.KeyEnter)
	tt.Frame()
	if len(submitted) != 2 {
		t.Fatalf("expected Enter/Ctrl+Enter disabled in IslandModeSettings, got %v", submitted)
	}
	if qi.Draft.Get() != "设置模式不提交" {
		t.Fatalf("expected draft preserved in IslandModeSettings, got %q", qi.Draft.Get())
	}
}

func TestV093Issue33_OnIssueSurfacesErrorInReadOnlyIsland(t *testing.T) {
	app := NewDesktopAppWithOptions(DesktopAppOptions{
		Lang:      LangZH,
		SmokeExit: true,
	})
	defer app.Close()

	var lbCtx, qiCtx *mygoui.Context
	ttLB := mygoui.NewTester(func() {
		lbCtx = mygoui.Current()
		RenderLiveBar(app.LiveBar)
	}, 340, 44)
	defer ttLB.Close()
	ttQI := mygoui.NewTester(func() {
		qiCtx = mygoui.Current()
		RenderQuickInput(app.QuickInput)
	}, 404, 200)
	defer ttQI.Close()
	ttLB.Frame()
	ttQI.Frame()
	app.Dispatcher.RegisterContext(WindowRoleLiveBar, lbCtx)
	app.Dispatcher.RegisterContext(WindowRoleQuickInput, qiCtx)
	defer app.Dispatcher.UnregisterContext(WindowRoleLiveBar)
	defer app.Dispatcher.UnregisterContext(WindowRoleQuickInput)

	pumpAll := func() {
		ttLB.Frame()
		ttQI.Frame()
	}

	// Simulate read-only IslandSheet waiting for a reply with empty ReplyParagraphs.
	app.execModeActive.Store(false)
	app.islandHandoff.BeginOpen()
	app.islandHandoff.FinishOpen()
	app.turnBusy.Store(true)
	app.islandBusy.Store(true)
	app.QuickInput.Busy.Set(true)
	app.QuickInput.Mode.Set(IslandModeReply)
	app.QuickInput.ReplyParagraphs.Set(nil)
	app.QuickInput.ErrorText.Set("")
	pumpAll()

	iss := control.NewIssue(control.IssueNetworkDisconnected)
	app.Core.cb.OnIssue(iss)
	pumpAll()

	if app.turnBusy.Load() || app.islandBusy.Load() {
		t.Fatalf("expected turnBusy/islandBusy cleared on error, got turnBusy=%v islandBusy=%v", app.turnBusy.Load(), app.islandBusy.Load())
	}
	if app.QuickInput.Busy.Get() {
		t.Fatal("expected QuickInput.Busy cleared on error")
	}
	wantErr := iss.Title(string(LangZH))
	if got := app.QuickInput.ErrorText.Get(); got != wantErr {
		t.Fatalf("expected ErrorText=%q, got %q", wantErr, got)
	}
	if got := app.QuickInput.Mode.Get(); got != IslandModePrompt {
		t.Fatalf("expected empty IslandModeReply to revert to IslandModePrompt on error, got %v", got)
	}
	if app.LiveBar.ActiveIssue == nil || app.LiveBar.ActiveIssue.Get() == nil || app.LiveBar.ActiveIssue.Get().Code != control.IssueNetworkDisconnected {
		t.Fatalf("expected LiveBar.ActiveIssue to remain populated on error")
	}

	// Non-empty ReplyParagraphs should keep IslandModeReply while surfacing ErrorText.
	app.turnBusy.Store(true)
	app.islandBusy.Store(true)
	app.QuickInput.Busy.Set(true)
	app.QuickInput.Mode.Set(IslandModeReply)
	app.QuickInput.ReplyParagraphs.Set([]string{"已有部分回答。"})
	app.QuickInput.ErrorText.Set("")
	pumpAll()

	app.Core.cb.OnIssue(iss)
	pumpAll()
	if app.QuickInput.Busy.Get() {
		t.Fatal("expected QuickInput.Busy cleared on error with existing reply")
	}
	if got := app.QuickInput.ErrorText.Get(); got != wantErr {
		t.Fatalf("expected ErrorText=%q with existing reply, got %q", wantErr, got)
	}
	if got := app.QuickInput.Mode.Get(); got != IslandModeReply {
		t.Fatalf("expected non-empty IslandModeReply to stay open on error, got %v", got)
	}
}

func TestV093Issue33_OnTurnCompleteResetsBusyAndEmptyReply(t *testing.T) {
	app := NewDesktopAppWithOptions(DesktopAppOptions{
		Lang:      LangZH,
		SmokeExit: true,
	})
	defer app.Close()

	var lbCtx, qiCtx *mygoui.Context
	ttLB := mygoui.NewTester(func() {
		lbCtx = mygoui.Current()
		RenderLiveBar(app.LiveBar)
	}, 340, 44)
	defer ttLB.Close()
	ttQI := mygoui.NewTester(func() {
		qiCtx = mygoui.Current()
		RenderQuickInput(app.QuickInput)
	}, 404, 200)
	defer ttQI.Close()
	ttLB.Frame()
	ttQI.Frame()
	app.Dispatcher.RegisterContext(WindowRoleLiveBar, lbCtx)
	app.Dispatcher.RegisterContext(WindowRoleQuickInput, qiCtx)
	defer app.Dispatcher.UnregisterContext(WindowRoleLiveBar)
	defer app.Dispatcher.UnregisterContext(WindowRoleQuickInput)

	pumpAll := func() {
		ttLB.Frame()
		ttQI.Frame()
	}

	// 1. Empty IslandModeReply reverts to IslandModePrompt; LiveBar orb state stays untouched.
	app.execModeActive.Store(false)
	app.turnBusy.Store(true)
	app.islandBusy.Store(true)
	app.QuickInput.Busy.Set(true)
	app.QuickInput.Mode.Set(IslandModeReply)
	app.QuickInput.ReplyParagraphs.Set(nil)
	app.LiveBar.OrbOverride.Set(OrbDone)
	pumpAll()

	app.Core.cb.OnTurnComplete(1, "turn-empty")
	pumpAll()

	if app.turnBusy.Load() || app.islandBusy.Load() {
		t.Fatalf("expected turnBusy/islandBusy cleared on OnTurnComplete, got turnBusy=%v islandBusy=%v", app.turnBusy.Load(), app.islandBusy.Load())
	}
	if app.QuickInput.Busy.Get() {
		t.Fatal("expected QuickInput.Busy cleared on OnTurnComplete")
	}
	if got := app.QuickInput.Mode.Get(); got != IslandModePrompt {
		t.Fatalf("expected empty IslandModeReply reverted to IslandModePrompt, got %v", got)
	}
	if got := app.LiveBar.OrbOverride.Get(); got != OrbDone {
		t.Fatalf("expected OnTurnComplete to leave LiveBar.OrbOverride untouched (OrbDone), got %v", got)
	}

	// 2. Non-empty IslandModeReply stays intact while busy flags clear.
	app.turnBusy.Store(true)
	app.islandBusy.Store(true)
	app.QuickInput.Busy.Set(true)
	app.QuickInput.Mode.Set(IslandModeReply)
	app.QuickInput.ReplyParagraphs.Set([]string{"完整回答。"})
	pumpAll()

	app.Core.cb.OnTurnComplete(2, "turn-full")
	pumpAll()

	if app.turnBusy.Load() || app.islandBusy.Load() || app.QuickInput.Busy.Get() {
		t.Fatalf("expected busy flags cleared on non-empty OnTurnComplete")
	}
	if got := app.QuickInput.Mode.Get(); got != IslandModeReply {
		t.Fatalf("expected non-empty IslandModeReply to stay intact, got %v", got)
	}
	if len(app.QuickInput.ReplyParagraphs.Get()) != 1 || app.QuickInput.ReplyParagraphs.Get()[0] != "完整回答。" {
		t.Fatalf("expected ReplyParagraphs intact, got %v", app.QuickInput.ReplyParagraphs.Get())
	}
}
