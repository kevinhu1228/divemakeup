package grounding

import (
	"context"
	"errors"
	"testing"

	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV0715ExtractSpatialHintMultiLocaleAndStandalonePreservation(t *testing.T) {
	cases := []struct {
		raw        string
		wantTarget string
		wantHint   SpatialHint
	}{
		// EN prefix/suffix + "the" + qualifiers
		{"right Save", "Save", SpatialRight},
		{"the right Save", "Save", SpatialRight},
		{"Save on the right", "Save", SpatialRight},
		{"the Save on the right", "Save", SpatialRight},
		{"leftmost Cancel", "Cancel", SpatialLeft},
		{"left one OK", "OK", SpatialLeft},
		{"top Refresh", "Refresh", SpatialTop},
		{"upper Tab", "Tab", SpatialTop},
		{"bottom Submit", "Submit", SpatialBottom},
		{"lower Close", "Close", SpatialBottom},
		{"Save rightmost", "Save", SpatialRight},
		{"Save bottom one", "Save", SpatialBottom},
		{`@"the left Save"`, "Save", SpatialLeft},
		// Hinglish colloquial
		{"right wala Save", "Save", SpatialRight},
		{"left wala Cancel", "Cancel", SpatialLeft},
		// ZH-CN
		{"右边的保存", "保存", SpatialRight},
		{"右侧 Save", "Save", SpatialRight},
		{"左边的取消", "取消", SpatialLeft},
		{"左侧的按钮", "按钮", SpatialLeft},
		{"上面的刷新", "刷新", SpatialTop},
		{"上方的标签", "标签", SpatialTop},
		{"下面的提交", "提交", SpatialBottom},
		{"下方的关闭", "关闭", SpatialBottom},
		{"保存右边", "保存", SpatialRight},
		{"保存的右侧", "保存", SpatialRight},
		// DE / JA / KO / ES / FR
		{"links Speichern", "Speichern", SpatialLeft},
		{"rechts OK", "OK", SpatialRight},
		{"oben Menu", "Menu", SpatialTop},
		{"unten Weiter", "Weiter", SpatialBottom},
		{"左の保存", "保存", SpatialLeft},
		{"右のキャンセル", "キャンセル", SpatialRight},
		{"上のタブ", "タブ", SpatialTop},
		{"下のボタン", "ボタン", SpatialBottom},
		{"왼쪽 저장", "저장", SpatialLeft},
		{"오른쪽 확인", "확인", SpatialRight},
		{"위쪽 새로고침", "새로고침", SpatialTop},
		{"아래쪽 닫기", "닫기", SpatialBottom},
		{"Guardar izquierda", "Guardar", SpatialLeft},
		{"derecha Enviar", "Enviar", SpatialRight},
		{"gauche Annuler", "Annuler", SpatialLeft},
		{"Valider droite", "Valider", SpatialRight},
		// Preserve literal names when no base noun remains
		{"Left", "Left", SpatialNone},
		{"Right", "Right", SpatialNone},
		{"the Right", "the Right", SpatialNone},
		{"the left one", "the left one", SpatialNone},
		{"leftmost", "leftmost", SpatialNone},
		{"左边", "左边", SpatialNone},
		{"右侧", "右侧", SpatialNone},
		{"links", "links", SpatialNone},
		{"左の", "左の", SpatialNone},
		{"왼쪽", "왼쪽", SpatialNone},
		{"gauche", "gauche", SpatialNone},
		// Word-boundary safety: do NOT strip substrings inside words
		{"Copyright", "Copyright", SpatialNone},
		{"Desktop", "Desktop", SpatialNone},
		{"Leftover", "Leftover", SpatialNone},
		{"Upright", "Upright", SpatialNone},
		{"All Rights", "All Rights", SpatialNone},
	}
	for _, tc := range cases {
		gotTarget, gotHint := ExtractSpatialHint(tc.raw)
		if gotTarget != tc.wantTarget || gotHint != tc.wantHint {
			t.Fatalf("ExtractSpatialHint(%q) = (%q, %q), want (%q, %q)", tc.raw, gotTarget, gotHint, tc.wantTarget, tc.wantHint)
		}
	}
}

func TestV0715SelectElementBySpatialHintAndResolveTarget(t *testing.T) {
	els := []Element{
		{ID: "save-l", Role: "Button", Name: "Save", Bounds: domain.Rect{X: 100, Y: 100, Width: 80, Height: 40}, Enabled: true},
		{ID: "save-r", Role: "Button", Name: "Save", Bounds: domain.Rect{X: 400, Y: 100, Width: 80, Height: 40}, Enabled: true},
		{ID: "tab-t", Role: "Tab", Name: "View", Bounds: domain.Rect{X: 200, Y: 50, Width: 80, Height: 30}, Enabled: true},
		{ID: "tab-b", Role: "Tab", Name: "View", Bounds: domain.Rect{X: 200, Y: 250, Width: 80, Height: 30}, Enabled: true},
		{ID: "lit-right", Role: "Button", Name: "Right Arrow", Bounds: domain.Rect{X: 50, Y: 300, Width: 60, Height: 30}, Enabled: true},
		{ID: "dup-near-1", Role: "Button", Name: "Near", Bounds: domain.Rect{X: 100, Y: 400, Width: 40, Height: 30}, Enabled: true},
		{ID: "dup-near-2", Role: "Button", Name: "Near", Bounds: domain.Rect{X: 105, Y: 400, Width: 40, Height: 30}, Enabled: true},
	}

	// SelectElementBySpatialHint requires >= 2 candidates and >= 8px separation.
	if _, ok := SelectElementBySpatialHint(els[:1], SpatialRight); ok {
		t.Fatal("single candidate must fail closed")
	}
	if _, ok := SelectElementBySpatialHint(els[5:7], SpatialRight); ok {
		t.Fatal("5px overlapping duplicates must fail closed (< 8px separation)")
	}
	if _, ok := SelectElementBySpatialHint(els[:2], SpatialNone); ok {
		t.Fatal("SpatialNone must fail closed")
	}
	chosen, ok := SelectElementBySpatialHint(els[:2], SpatialRight)
	if !ok || chosen.ID != "save-r" {
		t.Fatalf("expected save-r, got %+v ok=%v", chosen, ok)
	}
	chosenTop, ok := SelectElementBySpatialHint(els[2:4], SpatialTop)
	if !ok || chosenTop.ID != "tab-t" {
		t.Fatalf("expected tab-t, got %+v ok=%v", chosenTop, ok)
	}

	vlm := &spyVLM{pt: domain.Point{X: 10, Y: 10}, conf: 0.9}

	// Spoken spatial qualifier resolves duplicate "Save" uniquely in ax_only with 0 VLM calls.
	res, err := ResolveTarget(context.Background(), vlm, ResolveRequest{
		Mode:     ModeAXOnly,
		Target:   "Save on the right",
		Elements: els,
	})
	if err != nil || res.Source != "ax_spatial" || res.MatchedElement == nil || res.MatchedElement.ID != "save-r" || vlm.calls != 0 {
		t.Fatalf("expected ax_spatial save-r in ax_only, got res=%+v err=%v calls=%d", res, err, vlm.calls)
	}

	// External SpatialHint field resolves duplicate "View".
	resExt, err := ResolveTarget(context.Background(), vlm, ResolveRequest{
		Mode:        ModeAXOnly,
		Target:      "View",
		SpatialHint: SpatialBottom,
		Elements:    els,
	})
	if err != nil || resExt.Source != "ax_spatial" || resExt.MatchedElement == nil || resExt.MatchedElement.ID != "tab-b" {
		t.Fatalf("expected ax_spatial tab-b via ResolveRequest.SpatialHint, got res=%+v err=%v", resExt, err)
	}

	// Literal full-name match ("Right Arrow") takes precedence over stripping "Right".
	resLit, err := ResolveTarget(context.Background(), vlm, ResolveRequest{
		Mode:     ModeAXOnly,
		Target:   "Right Arrow",
		Elements: els,
	})
	if err != nil || resLit.Source != "ax_exact" || resLit.MatchedElement == nil || resLit.MatchedElement.ID != "lit-right" {
		t.Fatalf("literal match must take precedence over spatial stripping, got res=%+v err=%v", resLit, err)
	}

	// Overlapping duplicates fail closed in ax_only.
	_, err = ResolveTarget(context.Background(), vlm, ResolveRequest{
		Mode:     ModeAXOnly,
		Target:   "right Near",
		Elements: els,
	})
	if !errors.Is(err, ErrAXTargetAmbiguous) {
		t.Fatalf("overlapping spatial duplicates must return ErrAXTargetAmbiguous, got %v", err)
	}

	// Truncated snapshot in ax_only still fails closed even with spatial hint.
	_, err = ResolveTarget(context.Background(), vlm, ResolveRequest{
		Mode:              ModeAXOnly,
		Target:            "left Save",
		Elements:          els,
		SnapshotTruncated: true,
	})
	if !errors.Is(err, ErrAXTargetAmbiguous) {
		t.Fatalf("truncated ax_only snapshot must fail closed, got %v", err)
	}
}

func TestV0715OriginalPointCoverageGuard(t *testing.T) {
	els := []Element{
		{ID: "save-ax", Role: "Button", Name: "Save", Bounds: domain.Rect{X: 700, Y: 100, Width: 80, Height: 40}, Enabled: true},
		{ID: "other-btn", Role: "Button", Name: "Cancel", Bounds: domain.Rect{X: 100, Y: 100, Width: 80, Height: 40}, Enabled: true},
		{ID: "pwd-field", Role: "SecureTextField", Name: "Password", Bounds: domain.Rect{X: 100, Y: 300, Width: 120, Height: 40}, Enabled: true, Sensitive: true},
	}

	// 1. In ax_then_vlm, RawPoint lands inside a DIFFERENT interactive control outside save-ax+24px -> keep raw!
	rawOther := domain.Point{X: 140, Y: 120}
	res, err := ResolveTarget(context.Background(), nil, ResolveRequest{
		Mode:     ModeAXThenVLM,
		Target:   "Save",
		RawPoint: &rawOther,
		Elements: els,
	})
	if err != nil {
		t.Fatalf("coverage guard unexpected error: %v", err)
	}
	if res.Source != "raw" || res.Point != rawOther || res.MatchedElement == nil || res.MatchedElement.ID != "other-btn" || res.Confidence != 0.5 {
		t.Fatalf("expected raw point preserved on other-btn, got %+v", res)
	}

	// 2. In ax_then_vlm, RawPoint lands on empty whitespace outside save-ax+24px -> snap to ax_exact center.
	rawEmpty := domain.Point{X: 300, Y: 500}
	resEmpty, err := ResolveTarget(context.Background(), nil, ResolveRequest{
		Mode:     ModeAXThenVLM,
		Target:   "Save",
		RawPoint: &rawEmpty,
		Elements: els,
	})
	if err != nil || resEmpty.Source != "ax_exact" || resEmpty.MatchedElement == nil || resEmpty.MatchedElement.ID != "save-ax" {
		t.Fatalf("empty whitespace RawPoint should still snap to ax_exact, got res=%+v err=%v", resEmpty, err)
	}

	// 3. In ax_then_vlm, RawPoint lands within save-ax expanded by 24px -> snap to ax_exact center.
	rawNear := domain.Point{X: 685, Y: 90}
	resNear, err := ResolveTarget(context.Background(), nil, ResolveRequest{
		Mode:     ModeAXThenVLM,
		Target:   "Save",
		RawPoint: &rawNear,
		Elements: els,
	})
	if err != nil || resNear.Source != "ax_exact" || resNear.Point != els[0].Center() {
		t.Fatalf("nearby RawPoint should snap to ax_exact center, got res=%+v err=%v", resNear, err)
	}

	// 4. In ax_then_vlm, RawPoint lands inside a sensitive control outside save-ax+24px -> FAIL CLOSED!
	rawPwd := domain.Point{X: 150, Y: 320}
	_, err = ResolveTarget(context.Background(), nil, ResolveRequest{
		Mode:     ModeAXThenVLM,
		Target:   "Save",
		RawPoint: &rawPwd,
		Elements: els,
	})
	if !errors.Is(err, ErrHitTestSensitiveTarget) {
		t.Fatalf("RawPoint inside sensitive control must fail closed, got %v", err)
	}

	// 5. In ax_only, RawPoint is unused -> still snaps to ax_exact even if RawPoint lands on other-btn.
	resAXOnly, err := ResolveTarget(context.Background(), nil, ResolveRequest{
		Mode:     ModeAXOnly,
		Target:   "Save",
		RawPoint: &rawOther,
		Elements: els,
	})
	if err != nil || resAXOnly.Source != "ax_exact" || resAXOnly.Point != els[0].Center() {
		t.Fatalf("ax_only must ignore RawPoint and snap to ax_exact, got res=%+v err=%v", resAXOnly, err)
	}
}
