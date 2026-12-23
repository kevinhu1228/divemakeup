//go:build windows

package executor

import (
	"testing"

	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV0715ResolveWinMouseFlagsSwappedButtons(t *testing.T) {
	cases := []struct {
		name     string
		btn      string
		kind     domain.ActionKind
		swapped  bool
		wantDown uintptr
		wantUp   uintptr
	}{
		{"normal_left", "left", domain.ActionClick, false, uintptr(mouseEventfLeftDown), uintptr(mouseEventfLeftUp)},
		{"normal_empty_primary", "", domain.ActionClick, false, uintptr(mouseEventfLeftDown), uintptr(mouseEventfLeftUp)},
		{"normal_right_kind", "", domain.ActionRightClick, false, uintptr(mouseEventfRightDown), uintptr(mouseEventfRightUp)},
		{"normal_middle", "middle", domain.ActionClick, false, uintptr(mouseEventfMiddleDown), uintptr(mouseEventfMiddleUp)},
		{"swapped_left_uses_physical_right", "left", domain.ActionClick, true, uintptr(mouseEventfRightDown), uintptr(mouseEventfRightUp)},
		{"swapped_empty_primary_uses_physical_right", "", domain.ActionClick, true, uintptr(mouseEventfRightDown), uintptr(mouseEventfRightUp)},
		{"swapped_right_kind_uses_physical_left", "", domain.ActionRightClick, true, uintptr(mouseEventfLeftDown), uintptr(mouseEventfLeftUp)},
		{"swapped_right_btn_uses_physical_left", "right", domain.ActionClick, true, uintptr(mouseEventfLeftDown), uintptr(mouseEventfLeftUp)},
		{"swapped_middle_unchanged", "middle", domain.ActionClick, true, uintptr(mouseEventfMiddleDown), uintptr(mouseEventfMiddleUp)},
		{"swapped_drag_primary", "", domain.ActionDrag, true, uintptr(mouseEventfRightDown), uintptr(mouseEventfRightUp)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			down, up := resolveWinMouseFlags(tc.btn, tc.kind, tc.swapped)
			if down != tc.wantDown || up != tc.wantUp {
				t.Fatalf("resolveWinMouseFlags(%q, %q, %v) = (0x%x, 0x%x), want (0x%x, 0x%x)",
					tc.btn, tc.kind, tc.swapped, down, up, tc.wantDown, tc.wantUp)
			}
		})
	}
}
