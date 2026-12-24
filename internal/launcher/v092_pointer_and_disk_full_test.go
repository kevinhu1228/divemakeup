package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/buildflags"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
)

func TestV092RunExecTaskPointerBootstrap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub for dive-runtime")
	}
	if buildflags.DisableControlledExecution {
		t.Skip("controlled execution disabled on this build")
	}

	capFile := filepath.Join(t.TempDir(), "boot.json")
	script := fmt.Sprintf(`#!/bin/sh
IFS= read -r line
printf '%%s' "$line" > %q
echo '{"TaskID":"task-ptr","Status":"completed","StepsRun":1,"Summary":"ok"}'
`, capFile)

	orch, lc, _, uiBin, _ := setupV092ExecTestHarnessWithProvision(t, script)
	ctx := context.Background()

	// 1. Valid non-zero pointer forwards has_pointer/pointer_x/pointer_y.
	st, err := lc.RunExecTaskWithPointer(ctx, "click here", "follow_active", nil, 0, &domain.Point{X: 412.5, Y: 288.25})
	if err != nil {
		t.Fatalf("RunExecTaskWithPointer: %v", err)
	}
	waitForExecTaskIdle(t, orch, lc, st.JobID)
	raw, err := os.ReadFile(capFile)
	if err != nil {
		t.Fatalf("read captured bootstrap: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal bootstrap %q: %v", string(raw), err)
	}
	if hp, ok := payload["has_pointer"].(bool); !ok || !hp {
		t.Fatalf("expected has_pointer=true, got %#v", payload)
	}
	if payload["pointer_x"] != 412.5 || payload["pointer_y"] != 288.25 {
		t.Fatalf("unexpected pointer coords: %#v", payload)
	}

	// 2. Origin (0, 0) preserves explicit zero coordinates (no omitempty drop).
	_ = os.Remove(capFile)
	st, err = lc.RunExecTaskWithPointer(ctx, "click origin", "follow_active", nil, 0, &domain.Point{X: 0, Y: 0})
	if err != nil {
		t.Fatalf("RunExecTaskWithPointer(0,0): %v", err)
	}
	waitForExecTaskIdle(t, orch, lc, st.JobID)
	raw, err = os.ReadFile(capFile)
	if err != nil {
		t.Fatalf("read origin bootstrap: %v", err)
	}
	payload = nil
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal origin bootstrap %q: %v", string(raw), err)
	}
	if hp, ok := payload["has_pointer"].(bool); !ok || !hp {
		t.Fatalf("expected has_pointer=true for origin, got %#v", payload)
	}
	if x, ok := payload["pointer_x"].(float64); !ok || x != 0 {
		t.Fatalf("expected explicit pointer_x=0, got %#v", payload)
	}
	if y, ok := payload["pointer_y"].(float64); !ok || y != 0 {
		t.Fatalf("expected explicit pointer_y=0, got %#v", payload)
	}

	// 3. Plain text task omits pointer fields completely (backward-compatible JSON shape).
	_ = os.Remove(capFile)
	st, err = lc.RunExecTask(ctx, "plain text", "follow_active", nil, 0)
	if err != nil {
		t.Fatalf("RunExecTask: %v", err)
	}
	waitForExecTaskIdle(t, orch, lc, st.JobID)
	raw, err = os.ReadFile(capFile)
	if err != nil {
		t.Fatalf("read plain bootstrap: %v", err)
	}
	payload = nil
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal plain bootstrap %q: %v", string(raw), err)
	}
	for _, k := range []string{"has_pointer", "pointer_x", "pointer_y"} {
		if _, exists := payload[k]; exists {
			t.Fatalf("plain task must omit %q, got %s", k, string(raw))
		}
	}

	// 4. NaN / Inf pointer values passed directly to handleRunExecTask are ignored cleanly.
	vp := ipc.VerifiedPrincipal{
		PrincipalID: "ui-test",
		Role:        domain.RoleUI,
		Peer:        ipc.PeerIdentity{PID: os.Getpid(), BinaryPath: uiBin},
	}
	for _, tc := range []struct {
		name string
		x, y float64
	}{
		{"nan_x", math.NaN(), 100},
		{"inf_y", 100, math.Inf(1)},
		{"neg_inf_x", math.Inf(-1), 50},
	} {
		_ = os.Remove(capFile)
		resp, err := orch.handleRunExecTask(vp, ipc.UserIntentRequest{
			Action:     "run_exec_task",
			Prompt:     "bad ptr " + tc.name,
			ShareMode:  "follow_active",
			HasPointer: true,
			PointerX:   tc.x,
			PointerY:   tc.y,
		})
		if err != nil {
			t.Fatalf("handleRunExecTask(%s): %v", tc.name, err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			orch.mu.Lock()
			idle := orch.activeExecJob == nil
			orch.mu.Unlock()
			if idle {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if resp.ExecTask == nil || resp.ExecTask.JobID == "" {
			t.Fatalf("expected job ID for %s", tc.name)
		}
		raw, err = os.ReadFile(capFile)
		if err != nil {
			t.Fatalf("read bootstrap for %s: %v", tc.name, err)
		}
		payload = nil
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("unmarshal bootstrap(%s) %q: %v", tc.name, string(raw), err)
		}
		for _, k := range []string{"has_pointer", "pointer_x", "pointer_y"} {
			if _, exists := payload[k]; exists {
				t.Fatalf("%s must omit %q, got %s", tc.name, k, string(raw))
			}
		}
	}
}

func TestV092DiskFullDetectionAndNormalization(t *testing.T) {
	positive := []error{
		errors.New("write /secret/path: no space left on device"),
		errors.New("There is not enough space on the disk."),
		errors.New("Disk Full"),
		errors.New("insufficient disk space"),
		errors.New("disk_full: write temp"),
		errLocalDiskFull,
	}
	for _, err := range positive {
		if !isDiskFullError(err) {
			t.Fatalf("expected isDiskFullError(%q) == true", err)
		}
		norm := normalizeDiskFullError("write temp archive", err)
		if !strings.HasPrefix(norm.Error(), "disk_full: ") {
			t.Fatalf("expected disk_full: prefix, got %q", norm.Error())
		}
		if strings.Contains(norm.Error(), "/secret/path") {
			t.Fatalf("normalized error leaked raw path: %q", norm.Error())
		}
	}

	negative := []error{
		nil,
		errors.New("dial tcp 127.0.0.1:443: i/o timeout"),
		errors.New("connection refused"),
		errors.New("http 503 service unavailable"),
	}
	for _, err := range negative {
		if isDiskFullError(err) {
			t.Fatalf("expected isDiskFullError(%v) == false", err)
		}
		if got := normalizeDiskFullError("op", err); got != err {
			t.Fatalf("expected non-disk-full error unchanged, got %v want %v", got, err)
		}
	}

	// LocalLLM wrappers preserve errLocalDiskFull and stable disk_full: prefix while keeping
	// classifyLocalLLMError backward-compatible ("local_disk_full").
	llmDiskErr := wrapLocalLLMDiskIO("write temp", errors.New("no space left on device"))
	if !errors.Is(llmDiskErr, errLocalDiskFull) {
		t.Fatalf("expected errors.Is(errLocalDiskFull), got %v", llmDiskErr)
	}
	if !strings.HasPrefix(llmDiskErr.Error(), "disk_full: ") {
		t.Fatalf("expected disk_full: prefix from wrapLocalLLMDiskIO, got %q", llmDiskErr.Error())
	}
	if got := classifyLocalLLMError(llmDiskErr); got != "local_disk_full" {
		t.Fatalf("classifyLocalLLMError(llmDiskErr) = %q, want local_disk_full", got)
	}
	llmIOErr := wrapLocalLLMDiskIO("write temp", errors.New("permission denied"))
	if !errors.Is(llmIOErr, errLocalDiskIO) || errors.Is(llmIOErr, errLocalDiskFull) {
		t.Fatalf("expected non-disk-full IO error to wrap errLocalDiskIO only, got %v", llmIOErr)
	}
}
