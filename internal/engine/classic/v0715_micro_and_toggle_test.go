package classic

import (
	"context"
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/decision/grounding"
	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV0715IsUndoMicroCommand(t *testing.T) {
	accept := []string{
		// EN
		"undo",
		"Undo.",
		"please undo that!",
		"undo it",
		"undo last",
		"undo last action",
		"undo last step",
		// ZH-CN
		"撤销",
		"帮我撤回。",
		"撤销上一步",
		"撤回上一步",
		"请撤销刚才那步",
		"撤销刚才的操作",
		// ZH-TW
		"復原",
		"復原上一步",
		"撤銷上一步",
		// JA
		"元に戻す",
		"直前の操作を元に戻す。",
		// DE
		"rückgängig",
		"rückgängig machen",
		// KO
		"실행 취소",
		"방금 작업 취소",
		// ES
		"deshacer",
		"deshacer eso",
		// FR
		"annuler",
		"annuler la dernière action",
	}
	for _, s := range accept {
		if !IsUndoMicroCommand(s) {
			t.Fatalf("expected IsUndoMicroCommand(%q) == true", s)
		}
	}

	reject := []string{
		"",
		"undo?",
		"undo？",
		"how to undo?",
		"can you undo that?",
		"undo and delete",
		"undo in photoshop",
		"撤销并删除",
		"撤销吗？",
		`"undo"`,
		"continue",
	}
	for _, s := range reject {
		if IsUndoMicroCommand(s) {
			t.Fatalf("expected IsUndoMicroCommand(%q) == false", s)
		}
	}
}

func TestV0715IsInterrogativeUtterance(t *testing.T) {
	yes := []string{
		"continue?",
		"resume?",
		"proceed?",
		"继续吗",
		"要继续吗",
		"可以继续吗",
		"继续？",
		"是吗",
		"是吗。",
		"what does this button do?",
		"真的要删除吗？",
	}
	for _, s := range yes {
		if !IsInterrogativeUtterance(s) {
			t.Fatalf("expected IsInterrogativeUtterance(%q) == true", s)
		}
	}

	no := []string{
		"",
		"continue",
		"resume",
		"proceed",
		"继续",
		"click Save",
		"撤销上一步",
	}
	for _, s := range no {
		if IsInterrogativeUtterance(s) {
			t.Fatalf("expected IsInterrogativeUtterance(%q) == false", s)
		}
	}
}

func TestV0715MatchHoverAndDeferredClickCommands(t *testing.T) {
	hoverCases := []struct {
		goal       string
		wantTarget string
		wantHint   grounding.SpatialHint
	}{
		{"hover over the left Save", "Save", grounding.SpatialLeft},
		{"hover on Export", "Export", grounding.SpatialNone},
		{"point at Save on the right", "Save", grounding.SpatialRight},
		{"point to Settings", "Settings", grounding.SpatialNone},
		{"move cursor to top Refresh", "Refresh", grounding.SpatialTop},
		{"move mouse to Cancel", "Cancel", grounding.SpatialNone},
		{"move to Help", "Help", grounding.SpatialNone},
		{"把鼠标移到右边的保存上", "保存", grounding.SpatialRight},
		{"把鼠标移到搜索框", "搜索框", grounding.SpatialNone},
		{"鼠标移到左侧菜单上", "菜单", grounding.SpatialLeft},
		{"鼠标移到确认", "确认", grounding.SpatialNone},
		{"移到提交上", "提交", grounding.SpatialNone},
		{"悬停在设置图标上", "设置图标", grounding.SpatialNone},
		{"悬停在下方链接", "链接", grounding.SpatialBottom},
		{"指一下取消", "取消", grounding.SpatialNone},
	}
	for _, tc := range hoverCases {
		gotTarget, gotHint, ok := MatchHoverTargetCommand(tc.goal)
		if !ok || gotTarget != tc.wantTarget || gotHint != tc.wantHint {
			t.Fatalf("MatchHoverTargetCommand(%q) = (%q, %q, %v), want (%q, %q, true)", tc.goal, gotTarget, gotHint, ok, tc.wantTarget, tc.wantHint)
		}
	}

	rejectHover := []string{
		"",
		"hover over Save and click",
		"hover over Save then click",
		"move cursor to Save and type hello",
		"把鼠标移到保存上并点击",
		"鼠标移到保存然后点",
		"把鼠标移到搜索框并输入abc",
		`hover over "Save"`,
		"hover over Save?",
		"把鼠标移到保存上？",
		"hover over ",
		"click Save",
	}
	for _, g := range rejectHover {
		if target, hint, ok := MatchHoverTargetCommand(g); ok {
			t.Fatalf("MatchHoverTargetCommand(%q) MUST reject, got (%q, %q)", g, target, hint)
		}
	}

	clickCases := []struct {
		goal string
		want string
	}{
		{"click it", "single"},
		{"click this", "single"},
		{"click here", "single"},
		{"click that", "single"},
		{"yes click it", "single"},
		{"yes, click it!", "single"},
		{"点它", "single"},
		{"点击它", "single"},
		{"就点这个", "single"},
		{"点这个", "single"},
		{"点击这里", "single"},
		{"就点它。", "single"},
		{"double click it", "double"},
		{"double-click it", "double"},
		{"双击它", "double"},
		{"双击这个", "double"},
		{"right click it", "right"},
		{"right-click it", "right"},
		{"右键点它", "right"},
		{"右键点击它", "right"},
	}
	for _, tc := range clickCases {
		got, ok := MatchDeferredClickItCommand(tc.goal)
		if !ok || got != tc.want {
			t.Fatalf("MatchDeferredClickItCommand(%q) = (%q, %v), want (%q, true)", tc.goal, got, ok, tc.want)
		}
	}

	for _, bad := range []string{"click it?", "点它吗？", "点它吗", "click it and type hi", `"click it"`, "click Save"} {
		if got, ok := MatchDeferredClickItCommand(bad); ok {
			t.Fatalf("MatchDeferredClickItCommand(%q) MUST reject, got %q", bad, got)
		}
	}
}

func TestV0715DesiredToggleStateAndEngineIdempotency(t *testing.T) {
	checkedTrue := true
	checkedFalse := false

	// Parser checks
	for _, p := range []string{"enable Dark Mode", "turn on Wi-Fi", "check Agree", "开启深色模式", "勾选同意"} {
		want, ok := desiredToggleStateFromPrompt(p)
		if !ok || !want {
			t.Fatalf("desiredToggleStateFromPrompt(%q) = (%v, %v), want (true, true)", p, want, ok)
		}
	}
	for _, p := range []string{"disable Dark Mode", "turn off Wi-Fi", "uncheck Agree", "关闭开关深色模式", "取消勾选同意"} {
		want, ok := desiredToggleStateFromPrompt(p)
		if !ok || want {
			t.Fatalf("desiredToggleStateFromPrompt(%q) = (%v, %v), want (false, true)", p, want, ok)
		}
	}
	for _, p := range []string{"open Safari", "打开 Safari", "打开 https://example.com", "关闭窗口", "enable A and B", "enable Dark Mode?"} {
		if want, ok := desiredToggleStateFromPrompt(p); ok {
			t.Fatalf("desiredToggleStateFromPrompt(%q) MUST return false, got (%v, true)", p, want)
		}
	}

	// 1. Already checked via element_id -> zero clicks, immediate RunCompleted!
	prop := &v078Proposer{}
	planner := funcPlanner{fn: func(context.Context, PlanRequest) (PlanDecision, error) {
		return PlanDecision{
			Summary:         "toggle dark mode",
			TargetElementID: 1,
			Action: &domain.Action{
				Kind:        domain.ActionClick,
				TargetPoint: domain.Point{X: 150, Y: 120},
				Summary:     "Dark Mode",
				BaseRisk:    domain.RiskL1LowImpact,
			},
		}, nil
	}}
	eng, err := NewEngine(Config{
		SessionID: "sess-toggle-idemp-1",
		ShareMode: domain.ShareFollowActive,
		Observer:  &v078Obs{frames: [][]byte{{1}}},
		Proposer:  prop,
		Planner:   planner,
		AXSnapshotFn: func(context.Context, int) ([]grounding.Element, bool) {
			return []grounding.Element{
				{ID: "sw-dark", Role: "CheckBox", Name: "Dark Mode", Bounds: domain.Rect{X: 100, Y: 100, Width: 100, Height: 40}, Enabled: true, Checked: &checkedTrue},
			}, false
		},
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	res, err := eng.Run(context.Background(), "t-toggle-on", "enable Dark Mode", 1)
	if err != nil || res.Status != RunCompleted || res.StepsRun != 0 || len(prop.actions) != 0 {
		t.Fatalf("expected 0-click idempotent completion, got res=%+v actions=%d err=%v", res, len(prop.actions), err)
	}
	if !strings.Contains(res.Summary, "already in requested state") || !strings.Contains(res.Summary, "Dark Mode") {
		t.Fatalf("unexpected idempotent summary: %q", res.Summary)
	}

	// 2. Opposite state (unchecked when asking to enable) -> MUST click normally!
	prop2 := &v078Proposer{}
	step := 0
	planner2 := funcPlanner{fn: func(context.Context, PlanRequest) (PlanDecision, error) {
		step++
		if step == 1 {
			return PlanDecision{
				Summary: "check Agree",
				Action: &domain.Action{
					Kind:        domain.ActionClick,
					TargetPoint: domain.Point{X: 150, Y: 120},
					Summary:     "Agree",
					BaseRisk:    domain.RiskL1LowImpact,
				},
			}, nil
		}
		return PlanDecision{Done: true, Summary: "done"}, nil
	}}
	eng2, _ := NewEngine(Config{
		SessionID: "sess-toggle-idemp-2",
		ShareMode: domain.ShareFollowActive,
		Observer:  &v078Obs{frames: [][]byte{{1}, {2}}},
		Proposer:  prop2,
		Planner:   planner2,
		AXSnapshotFn: func(context.Context, int) ([]grounding.Element, bool) {
			return []grounding.Element{
				{ID: "cb-agree", Role: "CheckBox", Name: "Agree", Bounds: domain.Rect{X: 100, Y: 100, Width: 100, Height: 40}, Enabled: true, Checked: &checkedFalse},
			}, false
		},
	})
	res2, err := eng2.Run(context.Background(), "t-toggle-click", "check Agree", 1)
	if err != nil || res2.Status != RunCompleted || len(prop2.actions) != 1 {
		t.Fatalf("expected 1 click when toggle state differs, got res=%+v actions=%d err=%v", res2, len(prop2.actions), err)
	}

	// 3. HitTest path (TargetElementID == 0) with checked==false and prompt "取消勾选同意" -> 0 clicks!
	prop3 := &v078Proposer{}
	planner3 := funcPlanner{fn: func(context.Context, PlanRequest) (PlanDecision, error) {
		return PlanDecision{
			Summary: "uncheck",
			Action: &domain.Action{
				Kind:        domain.ActionClick,
				TargetPoint: domain.Point{X: 150, Y: 120},
				Summary:     "同意",
				BaseRisk:    domain.RiskL1LowImpact,
			},
		}, nil
	}}
	eng3, _ := NewEngine(Config{
		SessionID: "sess-toggle-idemp-3",
		ShareMode: domain.ShareFollowActive,
		Observer:  &v078Obs{frames: [][]byte{{1}}},
		Proposer:  prop3,
		Planner:   planner3,
		AXSnapshotFn: func(context.Context, int) ([]grounding.Element, bool) {
			return []grounding.Element{
				{ID: "cb-zh", Role: "CheckBox", Name: "同意", Bounds: domain.Rect{X: 100, Y: 100, Width: 100, Height: 40}, Enabled: true, Checked: &checkedFalse},
			}, false
		},
	})
	res3, err := eng3.Run(context.Background(), "t-toggle-zh", "取消勾选同意", 1)
	if err != nil || res3.Status != RunCompleted || res3.StepsRun != 0 || len(prop3.actions) != 0 {
		t.Fatalf("expected 0-click HitTest idempotent completion, got res=%+v actions=%d err=%v", res3, len(prop3.actions), err)
	}
}
