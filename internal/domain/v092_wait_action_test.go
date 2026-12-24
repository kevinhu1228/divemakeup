package domain

import "testing"

func TestActionWaitValidateAndEffectiveWaitMS(t *testing.T) {
	// Default wait_ms (0 -> 1000ms) and valid bounds.
	for _, tc := range []struct {
		waitMS int
		want   int
	}{
		{0, DefaultActionWaitMS},
		{1, 1},
		{1500, 1500},
		{MaxActionWaitMS, MaxActionWaitMS},
	} {
		act := Action{Kind: ActionWait, WaitMS: tc.waitMS, Summary: "wait for load"}
		if err := act.Validate(); err != nil {
			t.Fatalf("ActionWait(%d).Validate() unexpected error: %v", tc.waitMS, err)
		}
		got, err := act.EffectiveWaitMS()
		if err != nil || got != tc.want {
			t.Fatalf("EffectiveWaitMS(%d) = (%d, %v), want (%d, nil)", tc.waitMS, got, err, tc.want)
		}
	}

	// Out-of-range wait_ms and forbidden side-effect fields must fail closed.
	invalid := []struct {
		name string
		act  Action
	}{
		{"negative", Action{Kind: ActionWait, WaitMS: -1}},
		{"above_max", Action{Kind: ActionWait, WaitMS: MaxActionWaitMS + 1}},
		{"target_x", Action{Kind: ActionWait, TargetPoint: Point{X: 10}}},
		{"target_y", Action{Kind: ActionWait, TargetPoint: Point{Y: 20}}},
		{"end_point", Action{Kind: ActionWait, EndPoint: Point{X: 5, Y: 5}}},
		{"coord_less", Action{Kind: ActionWait, CoordinateLess: true}},
		{"delta_y", Action{Kind: ActionWait, DeltaY: -120}},
		{"keys", Action{Kind: ActionWait, Keys: []string{"return"}}},
		{"text", Action{Kind: ActionWait, Text: "hello"}},
		{"app", Action{Kind: ActionWait, App: "Safari"}},
		{"disable_inherit", Action{Kind: ActionWait, DisableBrowserInheritance: true}},
		{"mouse_button", Action{Kind: ActionWait, MouseButton: "left"}},
		{"hold", Action{Kind: ActionWait, Hold: true}},
		{"target_window_id", Action{Kind: ActionWait, TargetWindowID: "win-1"}},
		{"target_pid", Action{Kind: ActionWait, TargetPID: 42}},
		{"irreversible", Action{Kind: ActionWait, Irreversible: true}},
		{"non_l0_risk", Action{Kind: ActionWait, BaseRisk: RiskL1LowImpact}},
		{"wait_ms_on_click", Action{Kind: ActionClick, TargetPoint: Point{X: 10, Y: 20}, WaitMS: 500}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.act.Validate(); err == nil {
				t.Fatalf("%s: expected Validate() error, got nil", tc.name)
			}
		})
	}
}
