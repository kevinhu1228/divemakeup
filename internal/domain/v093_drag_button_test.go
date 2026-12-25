package domain

import (
	"strings"
	"testing"
)

func TestActionValidateDragMouseButton(t *testing.T) {
	valid := []string{"", "left"}
	for _, btn := range valid {
		act := Action{
			Kind:        ActionDrag,
			TargetPoint: Point{X: 10, Y: 10},
			EndPoint:    Point{X: 50, Y: 50},
			MouseButton: btn,
		}
		if err := act.Validate(); err != nil {
			t.Fatalf("expected drag with mouse_button=%q to succeed, got %v", btn, err)
		}
	}

	invalid := []string{"right", "middle", "LEFT", " left "}
	for _, btn := range invalid {
		act := Action{
			Kind:        ActionDrag,
			TargetPoint: Point{X: 10, Y: 10},
			EndPoint:    Point{X: 50, Y: 50},
			MouseButton: btn,
		}
		err := act.Validate()
		if err == nil || !strings.Contains(err.Error(), `drag action only supports mouse_button "left"`) {
			t.Fatalf("expected drag mouse_button error for %q, got %v", btn, err)
		}
	}
}
