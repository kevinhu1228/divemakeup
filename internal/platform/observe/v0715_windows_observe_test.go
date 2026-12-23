//go:build windows

package observe

import "testing"

func TestV0715WindowsPasswordClassAndTransientPopupFilters(t *testing.T) {
	for _, tc := range []struct {
		cls   string
		style uintptr
		want  bool
	}{
		{"Edit", winESPassword, true},
		{"RichEdit20W", winESPassword, true},
		{"Edit", 0, false},
		{"PasswordBox", 0, true},
		{"Windows.UI.Core.CredentialBox", 0, true},
		{"Button", 0, false},
	} {
		if got := isWindowsPasswordClass(tc.cls, tc.style); got != tc.want {
			t.Fatalf("isWindowsPasswordClass(%q, 0x%x) = %v, want %v", tc.cls, tc.style, got, tc.want)
		}
	}

	for _, cls := range []string{"tooltips_class32", "TOOLTIPS_CLASS32", "SysShadow", " sysshadow "} {
		if !isTransientPopupWindowClass(cls) {
			t.Fatalf("expected %q to be filtered as transient popup", cls)
		}
	}
	for _, cls := range []string{"Chrome_WidgetWin_1", "Notepad", "#32770", ""} {
		if isTransientPopupWindowClass(cls) {
			t.Fatalf("expected %q NOT to be filtered as transient popup", cls)
		}
	}
}
