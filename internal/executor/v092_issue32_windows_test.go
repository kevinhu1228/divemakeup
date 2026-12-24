//go:build windows

package executor

import "testing"

func TestV092WindowsKeycodeAliasesAndExtendedKeys(t *testing.T) {
	cases := []struct {
		token   string
		wantVK  uint16
		wantExt bool
	}{
		{"Page_Down", 0x22, true},
		{"pgdn", 0x22, true},
		{"next", 0x22, true},
		{"Page_Up", 0x21, true},
		{"prior", 0x21, true},
		{"Arrow_Down", 0x28, true},
		{"arrowup", 0x26, true},
		{"arrow_left", 0x25, true},
		{"arrowright", 0x27, true},
		{"Caps_Lock", 0x14, false},
		{"Back_Space", 0x08, false},
		{"bksp", 0x08, false},
		{"Insert", 0x2D, true},
		{"ins", 0x2D, true},
		{"print_screen", 0x2C, true},
		{"pause", 0x13, false},
		{"menu", 0x5D, true},
		{"num_lock", 0x90, true},
		{"scroll_lock", 0x91, false},
		{"space_bar", 0x20, false},
	}
	for _, tc := range cases {
		vk, ext, ok := winVirtualKey(tc.token)
		if !ok || vk != tc.wantVK || ext != tc.wantExt {
			t.Errorf("winVirtualKey(%q) = (0x%x, %v, %v), want (0x%x, %v, true)", tc.token, vk, ext, ok, tc.wantVK, tc.wantExt)
		}
	}
}
