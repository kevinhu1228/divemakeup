package observe

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeAXSelectedTextAndSnapshotTypes(t *testing.T) {
	// Control chars normalized, secrets redacted BEFORE truncating to <= 512 runes.
	raw := "Hello\n\tWorld\x00 sk-1234567890abcdefghijklmnop " + strings.Repeat("中", 600)
	got := SanitizeAXSelectedText(raw)
	if !utf8.ValidString(got) {
		t.Fatal("SanitizeAXSelectedText returned invalid UTF-8")
	}
	if n := len([]rune(got)); n > MaxAXSelectedTextRunes {
		t.Fatalf("SanitizeAXSelectedText len = %d runes, want <= %d", n, MaxAXSelectedTextRunes)
	}
	if strings.Contains(got, "sk-1234567890abcdefghijklmnop") {
		t.Fatalf("secret leaked in SanitizeAXSelectedText: %q", got)
	}
	if strings.ContainsAny(got, "\n\t\x00") {
		t.Fatalf("control characters survived in SanitizeAXSelectedText: %q", got)
	}

	// Ensure AXElement alias matches UIElement and AXSnapshot carries FocusedElement + SelectedText.
	var snap AXSnapshot
	fe := AXElement{Role: "AXTextArea", Name: "Notes", Focused: true}
	snap.FocusedElement = &fe
	snap.SelectedText = SanitizeAXSelectedText("selected text")
	if snap.FocusedElement.Role != "AXTextArea" || snap.SelectedText != "selected text" {
		t.Fatalf("unexpected snapshot fields: %+v", snap)
	}

	// CurrentCursorPoint must never return invalid NaN/Inf coordinates.
	if pt, ok := CurrentCursorPoint(); ok && !pt.Valid() {
		t.Fatalf("CurrentCursorPoint returned invalid point: %+v", pt)
	}
}
