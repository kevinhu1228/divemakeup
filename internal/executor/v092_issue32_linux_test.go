//go:build linux

package executor

import (
	"strings"
	"testing"
)

func TestV092LinuxKeycodeAliasesAndExtendedKeys(t *testing.T) {
	cases := []struct {
		token      string
		wantEvdev  uint32
		wantKeysym uint32
	}{
		{"Page_Down", 109, 0xFF56},
		{"pgdn", 109, 0xFF56},
		{"next", 109, 0xFF56},
		{"Page_Up", 104, 0xFF55},
		{"prior", 104, 0xFF55},
		{"Arrow_Down", 108, 0xFF54},
		{"arrowup", 103, 0xFF52},
		{"arrow_left", 105, 0xFF51},
		{"arrowright", 106, 0xFF53},
		{"Caps_Lock", 58, 0xFFE5},
		{"Back_Space", 14, 0xFF08},
		{"bksp", 14, 0xFF08},
		{"Insert", 110, 0xFF63},
		{"ins", 110, 0xFF63},
		{"print_screen", 99, 0xFF61},
		{"pause", 119, 0xFF13},
		{"menu", 127, 0xFF67},
		{"num_lock", 69, 0xFF7F},
		{"scroll_lock", 70, 0xFF14},
		{"spacebar", 57, 0x0020},
	}
	for _, tc := range cases {
		ev, ok := linuxEvdevCode(tc.token)
		if !ok || ev != tc.wantEvdev {
			t.Errorf("linuxEvdevCode(%q) = (%d, %v), want (%d, true)", tc.token, ev, ok, tc.wantEvdev)
		}
		ks, ok := linuxTokenToKeysym(tc.token)
		if !ok || ks != tc.wantKeysym {
			t.Errorf("linuxTokenToKeysym(%q) = (0x%x, %v), want (0x%x, true)", tc.token, ks, ok, tc.wantKeysym)
		}
	}
	if mod := linuxModifierBit("Caps_Lock"); mod != xkbModLock {
		t.Fatalf("linuxModifierBit(Caps_Lock) = %d, want %d", mod, xkbModLock)
	}
	keymap := string(buildStandardUSXKBKeymap())
	for _, sym := range []string{"<INS> = 118;", "<PRSC> = 107;", "<PAUS> = 127;", "<COMP> = 135;", "<NMLK> = 77;", "<SCLK> = 78;"} {
		if !strings.Contains(keymap, sym) {
			t.Errorf("standard XKB keymap missing %q", sym)
		}
	}
}
