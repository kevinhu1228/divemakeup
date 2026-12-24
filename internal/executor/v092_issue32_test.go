package executor

import "testing"

func TestV092DarwinKeycodeAliasesAndExtendedKeys(t *testing.T) {
	cases := []struct {
		token string
		want  uint16
	}{
		{"Page_Down", 0x79},
		{"pgdn", 0x79},
		{"Page_Up", 0x74},
		{"prior", 0x74},
		{"Arrow_Down", 0x7D},
		{"arrowup", 0x7E},
		{"arrow_left", 0x7B},
		{"arrowright", 0x7C},
		{"Caps_Lock", 0x39},
		{"Back_Space", 0x33},
		{"bksp", 0x33},
		{"Insert", 0x72},
		{"ins", 0x72},
		{"print_screen", 0x69},
		{"pause", 0x71},
		{"menu", 0x6E},
		{"num_lock", 0x47},
		{"scroll_lock", 0x6B},
		{"space_bar", 0x31},
	}
	for _, tc := range cases {
		got, ok := darwinKeycode(tc.token)
		if !ok || got != tc.want {
			t.Errorf("darwinKeycode(%q) = (0x%x, %v), want (0x%x, true)", tc.token, got, ok, tc.want)
		}
		var empty [128]rune
		gotT, okT := matchKeycodeFromTranslatedTable(tc.token, empty)
		if !okT || gotT != tc.want {
			t.Errorf("matchKeycodeFromTranslatedTable(%q) = (0x%x, %v), want (0x%x, true)", tc.token, gotT, okT, tc.want)
		}
	}
}
