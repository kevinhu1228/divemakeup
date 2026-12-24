package launcher

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/web-casa/divemakeup/internal/buildflags"
	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
	"github.com/web-casa/divemakeup/internal/store"
	"github.com/web-casa/divemakeup/internal/uiclient"
)

func setupV092ExecTestHarness(t *testing.T, rtScript string) (*Orchestrator, *uiclient.LauncherClient, string, string) {
	orch, lc, stateDir, uiBin, _ := setupV092ExecTestHarnessWithProvision(t, rtScript)
	return orch, lc, stateDir, uiBin
}

func setupV092ExecTestHarnessWithProvision(t *testing.T, rtScript string) (*Orchestrator, *uiclient.LauncherClient, string, string, *atomic.Bool) {
	t.Helper()
	binDir := t.TempDir()
	createStubBinaries(t, binDir)
	rtStub := filepath.Join(binDir, binName("dive-runtime"))
	if err := os.WriteFile(rtStub, []byte(rtScript), 0o755); err != nil {
		t.Fatalf("write dive-runtime stub: %v", err)
	}
	launcherBin := filepath.Join(binDir, binName("dive-launcher"))
	if err := os.WriteFile(launcherBin, []byte("launcher"), 0o755); err != nil {
		t.Fatalf("write dive-launcher stub: %v", err)
	}
	uiBin := filepath.Join(binDir, binName("dive"))
	if resolved, err := filepath.EvalSymlinks(uiBin); err == nil {
		uiBin = filepath.Clean(resolved)
	}
	peer := ipc.PeerIdentity{PID: os.Getpid(), BinaryPath: uiBin}

	rtDir, err := os.MkdirTemp("", "dv-v092-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rtDir) })
	stateDir := t.TempDir()

	var failProvision atomic.Bool
	brokerSock := filepath.Join(rtDir, "b.sock")
	brokerAuth := ipc.NewAuthenticator(30 * time.Second)
	lSec, err := brokerAuth.RegisterPrincipal("launcher-1", domain.RoleLauncher, peer)
	if err != nil {
		t.Fatalf("register launcher: %v", err)
	}
	brokerSrv, err := ipc.NewServer(ipc.ServerConfig{
		SocketPath:    brokerSock,
		Authenticator: brokerAuth,
		PeerInspector: func(_ net.Conn) (ipc.PeerIdentity, error) { return peer, nil },
		Handler: func(_ context.Context, _ ipc.VerifiedPrincipal, msgType string, _ []byte) (any, error) {
			switch msgType {
			case ipc.MsgProvisionPeer:
				if failProvision.Load() {
					return nil, fmt.Errorf("simulated provision failure")
				}
				tPath := filepath.Join(rtDir, fmt.Sprintf("rt-%d.ticket", time.Now().UnixNano()))
				_ = os.WriteFile(tPath, []byte("{}"), 0o600)
				return ipc.ProvisionPeerResponse{PrincipalID: fmt.Sprintf("rt-%d", time.Now().UnixNano()), TicketPath: tPath}, nil
			case ipc.MsgResetSessionTaint:
				return map[string]any{"ok": true}, nil
			default:
				return nil, ipc.ErrForbiddenRole
			}
		},
	})
	if err != nil {
		t.Fatalf("NewServer broker: %v", err)
	}
	t.Cleanup(func() { _ = brokerSrv.Close() })

	orch, err := New(Config{
		BinDir:         binDir,
		LauncherBinary: launcherBin,
		RuntimeDir:     rtDir,
		StateDir:       stateDir,
		PeerInspector:  func(_ net.Conn) (ipc.PeerIdentity, error) { return peer, nil },
	})
	if err != nil {
		t.Fatalf("New Orchestrator: %v", err)
	}
	t.Cleanup(func() { _ = orch.Close(context.Background()) })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	bc, err := ipc.Dial(ctx, brokerSock, "launcher-1", lSec)
	if err != nil {
		t.Fatalf("dial mock broker: %v", err)
	}
	t.Cleanup(func() { _ = bc.Close() })

	orch.mu.Lock()
	orch.mode = "controlled_exec"
	orch.brokerClient = bc
	orch.transitionGen = 1
	orch.uiPID = 111
	orch.mu.Unlock()

	tPath, err := orch.ProvisionControlUITicket(os.Getpid(), uiBin)
	if err != nil {
		t.Fatalf("ProvisionControlUITicket: %v", err)
	}
	lc, err := uiclient.DialLauncherTicket(ctx, tPath)
	if err != nil {
		t.Fatalf("DialLauncherTicket: %v", err)
	}
	t.Cleanup(func() { _ = lc.Close() })

	return orch, lc, stateDir, uiBin, &failProvision
}

func waitForExecTaskIdle(t *testing.T, orch *Orchestrator, lc *uiclient.LauncherClient, jobID string) uiclient.ExecTaskStatus {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		st, err := lc.ExecTaskStatus(ctx, jobID)
		if err != nil {
			t.Fatalf("ExecTaskStatus(%s): %v", jobID, err)
		}
		orch.mu.Lock()
		idle := orch.activeExecJob == nil
		orch.mu.Unlock()
		if idle && st.State != "running" && st.State != "awaiting_approval" {
			return st
		}
		if ctx.Err() != nil {
			t.Fatalf("timed out waiting for job %s to finish; last=%+v idle=%v", jobID, st, idle)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestV092ExecStepDefaultsAndStagePassthrough(t *testing.T) {
	if defaultExecTaskSteps != 15 || maxExecTaskStepsLimit != 35 {
		t.Fatalf("unexpected step limits: default=%d max=%d", defaultExecTaskSteps, maxExecTaskStepsLimit)
	}
	sm, _, ms, err := normalizeExecTaskParams("", nil, 0)
	if err != nil || sm != "follow_active" || ms != 15 {
		t.Fatalf("normalizeExecTaskParams(default): sm=%q ms=%d err=%v", sm, ms, err)
	}
	if _, _, ms, err := normalizeExecTaskParams("follow_active", nil, 99); err != nil || ms != 35 {
		t.Fatalf("normalizeExecTaskParams(clamp): ms=%d err=%v", ms, err)
	}

	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub for dive-runtime")
	}
	if buildflags.DisableControlledExecution {
		t.Skip("controlled execution disabled on this build")
	}

	gateDir := t.TempDir()
	goExec := filepath.Join(gateDir, "go_exec")
	goVer := filepath.Join(gateDir, "go_ver")
	goDone := filepath.Join(gateDir, "go_done")
	script := fmt.Sprintf(`#!/bin/sh
read line
echo 'DIVE_PROGRESS:{"stage":"planning","step":1,"detail":"planning step"}' >&2
while [ ! -f %q ]; do sleep 0.01; done
echo 'DIVE_PROGRESS:{"stage":"executing","step":2,"detail":"clicking"}' >&2
while [ ! -f %q ]; do sleep 0.01; done
echo 'DIVE_PROGRESS:{"stage":"verifying","step":3,"detail":"checking screen"}' >&2
while [ ! -f %q ]; do sleep 0.01; done
echo '{"TaskID":"task-ver","Status":"completed","StepsRun":3,"Summary":"verified ok"}'
`, goExec, goVer, goDone)

	orch, lc, _, _ := setupV092ExecTestHarness(t, script)
	ctx := context.Background()

	runSt, err := lc.RunExecTask(ctx, "Verify stage test", "follow_active", nil, 0)
	if err != nil {
		t.Fatalf("RunExecTask: %v", err)
	}
	if runSt.MaxSteps != 15 {
		t.Fatalf("expected default max_steps=15, got %d", runSt.MaxSteps)
	}

	waitStage := func(wantStage string, wantStep int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			st, err := lc.ExecTaskStatus(ctx, runSt.JobID)
			if err != nil {
				t.Fatalf("ExecTaskStatus: %v", err)
			}
			if st.State == "running" && st.Stage == wantStage && st.StepCount == wantStep {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("did not observe State=running Stage=%q Step=%d", wantStage, wantStep)
	}

	waitStage("planning", 1)
	_ = os.WriteFile(goExec, []byte("ok"), 0o600)
	waitStage("executing", 2)
	_ = os.WriteFile(goVer, []byte("ok"), 0o600)
	waitStage("verifying", 3)
	_ = os.WriteFile(goDone, []byte("ok"), 0o600)

	finalSt := waitForExecTaskIdle(t, orch, lc, runSt.JobID)
	if finalSt.State != "completed" || finalSt.Stage != "" || finalSt.CanResume || finalSt.ResumableTaskID != "" {
		t.Fatalf("unexpected final status: %+v", finalSt)
	}
}

func TestV092CheckpointFailClosedValidationAndPrune(t *testing.T) {
	stateDir := t.TempDir()
	orch := &Orchestrator{stateDir: stateDir}

	// Reject path traversal, malformed task IDs, and IDs exceeding SQLite's 52-char limit.
	for _, badID := range []string{"", "../evil", "a/b", `a\b`, "..", "task with space", "task.json", strings.Repeat("a", 53)} {
		if isSafeExecTaskID(badID) {
			t.Fatalf("expected isSafeExecTaskID(%q) == false", badID)
		}
		if _, _, _, err := orch.loadAndValidateExecCheckpoint(badID); err == nil {
			t.Fatalf("expected loadAndValidateExecCheckpoint(%q) rejected", badID)
		}
	}
	if !isSafeExecTaskID(strings.Repeat("a", 52)) {
		t.Fatal("expected 52-char task ID accepted")
	}

	// Fail-closed semantic validation matrix (aligned with classic.CheckpointState.ValidateForResume).
	badPayloads := []struct {
		name string
		raw  string
	}{
		{"ambiguous_true", `{"task_id":"task-1","prompt":"p","next_seq":2,"has_ambiguous_pending":true,"safe_to_resume":true}`},
		{"safe_false", `{"task_id":"task-1","prompt":"p","next_seq":2,"has_ambiguous_pending":false,"safe_to_resume":false}`},
		{"missing_ambiguous", `{"task_id":"task-1","prompt":"p","next_seq":2,"safe_to_resume":true}`},
		{"missing_safe", `{"task_id":"task-1","prompt":"p","next_seq":2,"has_ambiguous_pending":false}`},
		{"unknown_step", `{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"outcome":"unknown","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true}`},
		{"unconfirmed_submitted", `{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"outcome":"submitted","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true}`},
		{"unknown_completed_steps", `{"schema_version":1,"task_id":"task-1","original_prompt":"p","step_seq":2,"completed_steps":[{"seq":1,"outcome":"unknown","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true}`},
		{"unconfirmed_completed_steps", `{"schema_version":1,"task_id":"task-1","original_prompt":"p","step_seq":2,"completed_steps":[{"seq":1,"outcome":"submitted","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true}`},
		{"forged_no_delta_verified", `{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"action_kind":"click","outcome":"submitted_no_visual_delta","verified":true}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":1,"last_unchanged_action_key":"click:1:2"}`},
		{"no_delta_non_click_action", `{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"action_kind":"type_text","outcome":"submitted_no_visual_delta","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":1,"last_unchanged_action_key":"type:abc"}`},
		{"no_delta_empty_action_kind", `{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"outcome":"submitted_no_visual_delta","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":1,"last_unchanged_action_key":"click:1:2"}`},
		{"no_delta_trailing_zero_count", `{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"action_kind":"click","outcome":"submitted_no_visual_delta","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":0,"last_unchanged_action_key":"click:1:2"}`},
		{"no_delta_trailing_empty_key", `{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"action_kind":"click","outcome":"submitted_no_visual_delta","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":1,"last_unchanged_action_key":"   "}`},
		{"no_delta_completed_steps_missing_count", `{"schema_version":1,"task_id":"task-1","original_prompt":"p","step_seq":2,"completed_steps":[{"seq":1,"action_kind":"double_click","outcome":"submitted_no_visual_delta","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":0,"last_unchanged_action_key":"click:1:2"}`},
		{"neg_consecutive_unchanged", `{"task_id":"task-1","prompt":"p","next_seq":2,"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":-1}`},
		{"neg_same_action_unchanged", `{"task_id":"task-1","prompt":"p","next_seq":2,"has_ambiguous_pending":false,"safe_to_resume":true,"same_action_unchanged":-2}`},
		{"invalid_last_opened_browser", `{"task_id":"task-1","prompt":"p","next_seq":2,"has_ambiguous_pending":false,"safe_to_resume":true,"last_opened_browser":"cmd.exe"}`},
		{"seq_regression", `{"task_id":"task-1","prompt":"p","next_seq":1,"transcript":[{"seq":1,"outcome":"verified","verified":true}],"has_ambiguous_pending":false,"safe_to_resume":true}`},
		{"task_id_mismatch", `{"task_id":"task-other","prompt":"p","next_seq":2,"has_ambiguous_pending":false,"safe_to_resume":true}`},
		{"bad_schema_version", `{"schema_version":99,"task_id":"task-1","prompt":"p","next_seq":2,"has_ambiguous_pending":false,"safe_to_resume":true}`},
		{"trailing_garbage", `{"task_id":"task-1","prompt":"p","next_seq":2,"has_ambiguous_pending":false,"safe_to_resume":true}{"x":1}`},
		{"empty_prompt", `{"task_id":"task-1","prompt":"   ","next_seq":2,"has_ambiguous_pending":false,"safe_to_resume":true}`},
	}
	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := validateExecCheckpointJSON(json.RawMessage(tc.raw), "task-1"); err == nil {
				t.Fatalf("expected checkpoint %s rejected fail-closed", tc.name)
			}
		})
	}

	// Valid no-delta discrete click + valid browser passes validation.
	validNoDelta := json.RawMessage(`{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"action_kind":"right_click","outcome":"submitted_no_visual_delta","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":1,"same_action_unchanged":1,"last_unchanged_action_key":"right_click:10:20","last_opened_browser":"firefox"}`)
	if _, _, err := validateExecCheckpointJSON(validNoDelta, "task-1"); err != nil {
		t.Fatalf("expected valid no-delta checkpoint accepted, got %v", err)
	}

	// Sidecar metadata owner is mandatory.
	if err := orch.writeExecCheckpointAtomic("task-1", validNoDelta, execCheckpointMeta{ShareMode: "follow_active"}); err == nil {
		t.Fatal("expected writeExecCheckpointAtomic without owner_principal_id rejected")
	}

	// Valid classic checkpoint atomic write (0600) + sidecar (0600) + preserves extra fields verbatim + prunes both to <= 5.
	var writtenIDs []string
	for i := 1; i <= 7; i++ {
		tid := fmt.Sprintf("task-prune-%d", i)
		writtenIDs = append(writtenIDs, tid)
		raw := json.RawMessage(fmt.Sprintf(
			`{"task_id":"%s","prompt":"open notes","next_seq":2,"transcript":[{"seq":1,"action_id":"a1","action_kind":"click","summary":"ok","outcome":"verified","verified":true}],"has_ambiguous_pending":false,"safe_to_resume":true,"anti_repeat_advisory":"keep"}`,
			tid,
		))
		meta := execCheckpointMeta{OwnerPrincipalID: "ui-owner", ShareMode: "pinned_display", DisplayIDs: []string{"disp-1"}}
		if err := orch.writeExecCheckpointAtomic(tid, raw, meta); err != nil {
			t.Fatalf("writeExecCheckpointAtomic(%s): %v", tid, err)
		}
		// Ensure monotonic mtime spacing for deterministic pruning assertion.
		p, _ := orch.checkpointPathForTask(tid)
		mp, _ := orch.checkpointMetaPathForTask(tid)
		ts := time.Now().Add(time.Duration(i) * time.Second)
		_ = os.Chtimes(p, ts, ts)
		_ = os.Chtimes(mp, ts, ts)
	}

	cpDir, err := orch.execCheckpointsDir()
	if err != nil {
		t.Fatalf("execCheckpointsDir: %v", err)
	}
	entries, err := os.ReadDir(cpDir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	var ckptCount, metaCount int
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".meta.json") {
			metaCount++
		} else if strings.HasSuffix(e.Name(), ".json") {
			ckptCount++
		}
	}
	if ckptCount != 5 || metaCount != 5 {
		t.Fatalf("expected 5 retained checkpoints and 5 sidecars, got ckpt=%d meta=%d", ckptCount, metaCount)
	}
	for _, oldID := range writtenIDs[:2] {
		p, _ := orch.checkpointPathForTask(oldID)
		mp, _ := orch.checkpointMetaPathForTask(oldID)
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected old checkpoint %s pruned", oldID)
		}
		if _, err := os.Stat(mp); !os.IsNotExist(err) {
			t.Fatalf("expected old checkpoint meta %s pruned", oldID)
		}
	}
	latestPath, err := orch.checkpointPathForTask(writtenIDs[6])
	if err != nil {
		t.Fatalf("checkpointPathForTask latest: %v", err)
	}
	latestMetaPath, err := orch.checkpointMetaPathForTask(writtenIDs[6])
	if err != nil {
		t.Fatalf("checkpointMetaPathForTask latest: %v", err)
	}
	fi, err := os.Stat(latestPath)
	if err != nil {
		t.Fatalf("Stat latest: %v", err)
	}
	mfi, err := os.Stat(latestMetaPath)
	if err != nil {
		t.Fatalf("Stat latest meta: %v", err)
	}
	if runtime.GOOS != "windows" && (fi.Mode().Perm() != 0o600 || mfi.Mode().Perm() != 0o600) {
		t.Fatalf("expected 0600 modes for checkpoint and meta, got ckpt=%o meta=%o", fi.Mode().Perm(), mfi.Mode().Perm())
	}
	data, err := os.ReadFile(latestPath)
	if err != nil {
		t.Fatalf("ReadFile latest: %v", err)
	}
	if !strings.Contains(string(data), `"anti_repeat_advisory":"keep"`) {
		t.Fatalf("expected raw checkpoint extra fields preserved, got %s", string(data))
	}
	_, _, gotMeta, err := orch.loadAndValidateExecCheckpoint(writtenIDs[6])
	if err != nil {
		t.Fatalf("loadAndValidateExecCheckpoint latest: %v", err)
	}
	if gotMeta.OwnerPrincipalID != "ui-owner" || gotMeta.ShareMode != "pinned_display" || len(gotMeta.DisplayIDs) != 1 || gotMeta.DisplayIDs[0] != "disp-1" || gotMeta.BaseStepSeq != 1 {
		t.Fatalf("unexpected sidecar meta: %+v", gotMeta)
	}

	// Missing sidecar metadata must fail closed.
	noMetaID := "task-no-meta"
	noMetaPath, _ := orch.checkpointPathForTask(noMetaID)
	noMetaRaw := `{"task_id":"task-no-meta","prompt":"p","next_seq":2,"has_ambiguous_pending":false,"safe_to_resume":true}`
	if err := os.WriteFile(noMetaPath, []byte(noMetaRaw), 0o600); err != nil {
		t.Fatalf("write no-meta checkpoint: %v", err)
	}
	if _, _, _, err := orch.loadAndValidateExecCheckpoint(noMetaID); err == nil {
		t.Fatal("expected missing sidecar metadata rejected fail-closed")
	}
	_ = os.Remove(noMetaPath)

	// Tampered base_step_seq in sidecar must fail closed.
	tamperedID := "task-tampered-meta"
	if err := orch.writeExecCheckpointAtomic(tamperedID, json.RawMessage(`{"task_id":"task-tampered-meta","prompt":"p","next_seq":5,"has_ambiguous_pending":false,"safe_to_resume":true}`), execCheckpointMeta{OwnerPrincipalID: "ui-owner", ShareMode: "follow_active"}); err != nil {
		t.Fatalf("write tampered base checkpoint: %v", err)
	}
	tMetaPath, _ := orch.checkpointMetaPathForTask(tamperedID)
	if err := os.WriteFile(tMetaPath, []byte(`{"schema_version":1,"task_id":"task-tampered-meta","owner_principal_id":"ui-owner","share_mode":"follow_active","base_step_seq":99}`), 0o600); err != nil {
		t.Fatalf("tamper meta: %v", err)
	}
	if _, _, _, err := orch.loadAndValidateExecCheckpoint(tamperedID); err == nil {
		t.Fatal("expected tampered sidecar base_step_seq rejected fail-closed")
	}
	orch.deleteExecCheckpoint(tamperedID)

	// Symlink checkpoint and symlink meta files must be refused fail-closed on Unix.
	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "evil.json")
		evilBody := `{"task_id":"task-sym","prompt":"p","next_seq":2,"has_ambiguous_pending":false,"safe_to_resume":true}`
		if err := os.WriteFile(outside, []byte(evilBody), 0o600); err != nil {
			t.Fatalf("write outside file: %v", err)
		}
		symPath, _ := orch.checkpointPathForTask("task-sym")
		if err := os.Symlink(outside, symPath); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if _, _, _, err := orch.loadAndValidateExecCheckpoint("task-sym"); err == nil {
			t.Fatal("expected symlink checkpoint rejected fail-closed")
		}
		_ = os.Remove(symPath)

		outsideMeta := filepath.Join(t.TempDir(), "evil.meta.json")
		if err := os.WriteFile(outsideMeta, []byte(`{"schema_version":1,"task_id":"task-sym-meta","owner_principal_id":"ui-owner","share_mode":"follow_active","base_step_seq":1}`), 0o600); err != nil {
			t.Fatalf("write outside meta: %v", err)
		}
		smPath, _ := orch.checkpointPathForTask("task-sym-meta")
		smMetaPath, _ := orch.checkpointMetaPathForTask("task-sym-meta")
		if err := os.WriteFile(smPath, []byte(`{"task_id":"task-sym-meta","prompt":"p","next_seq":2,"has_ambiguous_pending":false,"safe_to_resume":true}`), 0o600); err != nil {
			t.Fatalf("write sym-meta checkpoint: %v", err)
		}
		if err := os.Symlink(outsideMeta, smMetaPath); err != nil {
			t.Fatalf("symlink meta: %v", err)
		}
		if _, _, _, err := orch.loadAndValidateExecCheckpoint("task-sym-meta"); err == nil {
			t.Fatal("expected symlink sidecar metadata rejected fail-closed")
		}
	}
}

func TestV092ResumeExecTaskEndToEndAndCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub for dive-runtime")
	}
	if buildflags.DisableControlledExecution {
		t.Skip("controlled execution disabled on this build")
	}

	captureDir := t.TempDir()
	argsLog := filepath.Join(captureDir, "args.log")
	bootLog := filepath.Join(captureDir, "boot.log")
	script := fmt.Sprintf(`#!/bin/sh
read line
task_id=""
is_resume="0"
prev=""
for arg in "$@"; do
  if [ "$prev" = "-classic-task-id" ]; then task_id="$arg"; fi
  if [ "$prev" = "-classic-resume-checkpoint" ]; then is_resume="1"; fi
  prev="$arg"
done
if [ "$is_resume" = "1" ]; then
  printf '%%s\n' "$*" > %q
  printf '%%s\n' "$line" > %q
  echo 'DIVE_PROGRESS:{"stage":"verifying","step":5,"detail":"verifying resumed step"}' >&2
  printf '{"TaskID":"%%s","Status":"completed","StepsRun":5,"Summary":"Resumed done"}\n' "$task_id"
  exit 0
fi
case "$line" in
  *UNSAFE_PAUSE*)
    printf '{"TaskID":"%%s","Status":"paused_unverified","StepsRun":2,"Summary":"Unverified","Checkpoint":{"task_id":"%%s","prompt":"unsafe","next_seq":3,"transcript":[{"seq":1,"outcome":"submitted","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true}}\n' "$task_id" "$task_id"
    exit 0
    ;;
  *SAFE_PAUSE*)
    printf '{"TaskID":"%%s","Status":"paused_max_steps","StepsRun":15,"Summary":"Paused at step cap","Checkpoint":{"task_id":"%%s","prompt":"original goal","next_seq":16,"transcript":[{"seq":1,"action_id":"a1","action_kind":"click","summary":"clicked","outcome":"verified","verified":true}],"has_ambiguous_pending":false,"safe_to_resume":true}}\n' "$task_id" "$task_id"
    exit 0
    ;;
esac
printf '{"TaskID":"%%s","Status":"completed","StepsRun":1,"Summary":"OK"}\n' "$task_id"
`, argsLog, bootLog)

	orch, lc, _, uiBin := setupV092ExecTestHarness(t, script)
	ctx := context.Background()

	// 1. Unsafe paused checkpoint must NOT persist or set CanResume.
	uRun, err := lc.RunExecTask(ctx, "UNSAFE_PAUSE task", "follow_active", nil, 0)
	if err != nil {
		t.Fatalf("RunExecTask unsafe: %v", err)
	}
	uFinal := waitForExecTaskIdle(t, orch, lc, uRun.JobID)
	if uFinal.State != "paused" || uFinal.CanResume || uFinal.ResumableTaskID != "" {
		t.Fatalf("expected unsafe paused task non-resumable, got %+v", uFinal)
	}
	uPath, _ := orch.checkpointPathForTask(uFinal.TaskID)
	if _, err := os.Stat(uPath); !os.IsNotExist(err) {
		t.Fatalf("expected unsafe checkpoint not written to disk: %s", uPath)
	}

	// 2. Safe paused_max_steps checkpoint persists (0600) and exposes CanResume + ResumableTaskID.
	sRun, err := lc.RunExecTask(ctx, "SAFE_PAUSE task", "follow_active", nil, 0)
	if err != nil {
		t.Fatalf("RunExecTask safe: %v", err)
	}
	sFinal := waitForExecTaskIdle(t, orch, lc, sRun.JobID)
	if sFinal.State != "paused" || !sFinal.CanResume || sFinal.ResumableTaskID != sFinal.TaskID {
		t.Fatalf("expected safe paused task resumable, got %+v", sFinal)
	}
	sPath, _ := orch.checkpointPathForTask(sFinal.TaskID)
	if fi, err := os.Stat(sPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 checkpoint at %s, got fi=%v err=%v", sPath, fi, err)
	}

	// 3. Reject path traversal and cross-principal resume attempts.
	if _, err := lc.ResumeExecTask(ctx, "../"+sFinal.TaskID, "", "follow_active", nil, 0); err == nil {
		t.Fatal("expected traversal resume_exec_task rejected")
	}
	tPath2, err := orch.ProvisionControlUITicket(os.Getpid(), uiBin)
	if err != nil {
		t.Fatalf("ProvisionControlUITicket 2: %v", err)
	}
	lc2, err := uiclient.DialLauncherTicket(ctx, tPath2)
	if err != nil {
		t.Fatalf("DialLauncherTicket 2: %v", err)
	}
	defer func() { _ = lc2.Close() }()
	if _, err := lc2.ResumeExecTask(ctx, sFinal.TaskID, "", "follow_active", nil, 0); err == nil {
		t.Fatal("expected cross-principal resume_exec_task rejected")
	}

	// 4. Resume allocates a fresh unique runTaskID (<= 52 chars), preserves base prompt separately from followup,
	// and cleans up source checkpoint + sidecar upon completion.
	rRun, err := lc.ResumeExecTask(ctx, sFinal.TaskID, "finish saving file", "follow_active", nil, 99)
	if err != nil {
		t.Fatalf("ResumeExecTask: %v", err)
	}
	if rRun.TaskID == sFinal.TaskID || !strings.HasPrefix(rRun.TaskID, "task-") || len(rRun.TaskID) != 17 || len(rRun.TaskID) > 52 {
		t.Fatalf("expected fresh unique task-<12hex> runTaskID != %q, got %q", sFinal.TaskID, rRun.TaskID)
	}
	if rRun.MaxSteps != 35 || rRun.Stage != "planning" {
		t.Fatalf("unexpected resume start status: %+v", rRun)
	}
	rFinal := waitForExecTaskIdle(t, orch, lc, rRun.JobID)
	if rFinal.State != "completed" || rFinal.CanResume || rFinal.ResumableTaskID != "" || rFinal.Summary != "Resumed done" {
		t.Fatalf("unexpected resumed final status: %+v", rFinal)
	}
	sMetaPath, _ := orch.checkpointMetaPathForTask(sFinal.TaskID)
	if _, err := os.Stat(sPath); !os.IsNotExist(err) {
		t.Fatalf("expected checkpoint cleaned up after completion: %s", sPath)
	}
	if _, err := os.Stat(sMetaPath); !os.IsNotExist(err) {
		t.Fatalf("expected checkpoint sidecar cleaned up after completion: %s", sMetaPath)
	}

	gotArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatalf("read args log: %v", err)
	}
	if !strings.Contains(string(gotArgs), "-classic-resume-checkpoint "+sPath) ||
		!strings.Contains(string(gotArgs), "-classic-max-steps 35") ||
		!strings.Contains(string(gotArgs), "-classic-task-id "+rRun.TaskID) {
		t.Fatalf("unexpected resume argv: %q", string(gotArgs))
	}

	gotBoot, err := os.ReadFile(bootLog)
	if err != nil {
		t.Fatalf("read boot log: %v", err)
	}
	var boot struct {
		TicketPath     string `json:"ticket_path"`
		Prompt         string `json:"prompt"`
		FollowupPrompt string `json:"followup_prompt"`
		MaxSteps       int    `json:"max_steps"`
	}
	if err := json.Unmarshal(gotBoot, &boot); err != nil {
		t.Fatalf("decode boot JSON %q: %v", string(gotBoot), err)
	}
	if boot.TicketPath == "" || boot.Prompt != "original goal" || boot.FollowupPrompt != "finish saving file" || boot.MaxSteps != 35 {
		t.Fatalf("unexpected resume bootstrap JSON (must not duplicate followup into prompt): %+v", boot)
	}
}

func TestV092ResumeCrossPrincipalOverwriteAndRestartFailClosed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub for dive-runtime")
	}
	if buildflags.DisableControlledExecution {
		t.Skip("controlled execution disabled on this build")
	}

	script := `#!/bin/sh
read line
task_id=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-classic-task-id" ]; then task_id="$arg"; fi
  prev="$arg"
done
case "$line" in
  *PAUSE_A*)
    printf '{"TaskID":"%s","Status":"paused_max_steps","StepsRun":2,"Summary":"Paused A","Checkpoint":{"task_id":"%s","prompt":"goal A","next_seq":3,"transcript":[{"seq":1,"action_kind":"click","outcome":"verified","verified":true}],"has_ambiguous_pending":false,"safe_to_resume":true}}\n' "$task_id" "$task_id"
    exit 0
    ;;
esac
printf '{"TaskID":"%s","Status":"completed","StepsRun":1,"Summary":"Done"}\n' "$task_id"
`
	orch, lc1, _, uiBin := setupV092ExecTestHarness(t, script)
	ctx := context.Background()

	// Principal 1 pauses task A.
	aRun, err := lc1.RunExecTask(ctx, "PAUSE_A task", "follow_active", nil, 0)
	if err != nil {
		t.Fatalf("RunExecTask A: %v", err)
	}
	aFinal := waitForExecTaskIdle(t, orch, lc1, aRun.JobID)
	if aFinal.State != "paused" || !aFinal.CanResume || aFinal.ResumableTaskID != aFinal.TaskID {
		t.Fatalf("expected task A resumable, got %+v", aFinal)
	}

	// Principal 2 runs task B, overwriting orch.lastExecTask.
	tPath2, err := orch.ProvisionControlUITicket(os.Getpid(), uiBin)
	if err != nil {
		t.Fatalf("ProvisionControlUITicket 2: %v", err)
	}
	lc2, err := uiclient.DialLauncherTicket(ctx, tPath2)
	if err != nil {
		t.Fatalf("DialLauncherTicket 2: %v", err)
	}
	defer func() { _ = lc2.Close() }()

	bRun, err := lc2.RunExecTask(ctx, "B task", "follow_active", nil, 0)
	if err != nil {
		t.Fatalf("RunExecTask B: %v", err)
	}
	_ = waitForExecTaskIdle(t, orch, lc2, bRun.JobID)

	// Cross-principal resume after lastExecTask overwrite MUST fail closed via sidecar owner check.
	if _, err := lc2.ResumeExecTask(ctx, aFinal.TaskID, "", "", nil, 0); err == nil {
		t.Fatal("expected cross-principal resume rejected after lastExecTask overwrite")
	}

	// Simulate launcher restart (in-memory lastExecTask wiped): principal 2 MUST still be rejected!
	orch.mu.Lock()
	orch.lastExecTask = execTaskSnapshot{}
	orch.mu.Unlock()
	if _, err := lc2.ResumeExecTask(ctx, aFinal.TaskID, "", "", nil, 0); err == nil {
		t.Fatal("expected cross-principal resume rejected after simulated restart")
	}

	// Original owner (principal 1) can still safely resume task A.
	rRun, err := lc1.ResumeExecTask(ctx, aFinal.TaskID, "", "", nil, 0)
	if err != nil {
		t.Fatalf("expected owner resume after restart/overwrite to succeed, got %v", err)
	}
	rFinal := waitForExecTaskIdle(t, orch, lc1, rRun.JobID)
	if rFinal.State != "completed" {
		t.Fatalf("expected owner resumed task completed, got %+v", rFinal)
	}
}

func TestV092ResumeFailurePreservesSourceCheckpointScopeAndStepFold(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub for dive-runtime")
	}
	if buildflags.DisableControlledExecution {
		t.Skip("controlled execution disabled on this build")
	}

	captureDir := t.TempDir()
	argsLog := filepath.Join(captureDir, "args.log")
	gateCancel := filepath.Join(captureDir, "cancel_gate")
	script := fmt.Sprintf(`#!/bin/sh
read line
task_id=""
is_resume="0"
prev=""
for arg in "$@"; do
  if [ "$prev" = "-classic-task-id" ]; then task_id="$arg"; fi
  if [ "$prev" = "-classic-resume-checkpoint" ]; then is_resume="1"; fi
  prev="$arg"
done
if [ "$is_resume" = "1" ]; then
  printf '%%s\n' "$*" > %q
  case "$line" in
    *CRASH_RESUME*)
      echo 'transient crash' >&2
      exit 2
      ;;
    *BAD_REPAUSE*)
      printf '{"TaskID":"%%s","Status":"paused_unverified","StepsRun":1,"Summary":"Bad repause","Checkpoint":{"task_id":"%%s","prompt":"goal","next_seq":18,"transcript":[{"seq":1,"outcome":"submitted","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true}}\n' "$task_id" "$task_id"
      exit 0
      ;;
    *SLOW_CANCEL*)
      echo 'DIVE_PROGRESS:{"stage":"executing","step":16,"detail":"step 16"}' >&2
      while [ ! -f %q ]; do sleep 0.02; done
      exit 0
      ;;
    *GOOD_REPAUSE*)
      echo 'DIVE_PROGRESS:{"stage":"planning","step":16,"detail":"step 16"}' >&2
      sleep 0.05
      echo 'DIVE_PROGRESS:{"stage":"verifying","step":17,"detail":"step 17"}' >&2
      printf '{"TaskID":"%%s","Status":"paused_max_steps","StepsRun":2,"Summary":"Paused again","Checkpoint":{"task_id":"%%s","prompt":"pinned goal","next_seq":18,"transcript":[{"seq":1,"action_kind":"click","outcome":"verified","verified":true}],"has_ambiguous_pending":false,"safe_to_resume":true}}\n' "$task_id" "$task_id"
      exit 0
      ;;
  esac
fi
printf '{"TaskID":"%%s","Status":"paused_max_steps","StepsRun":15,"Summary":"Initial pause","Checkpoint":{"task_id":"%%s","prompt":"pinned goal","next_seq":16,"transcript":[{"seq":1,"action_kind":"click","outcome":"verified","verified":true}],"has_ambiguous_pending":false,"safe_to_resume":true}}\n' "$task_id" "$task_id"
`, argsLog, gateCancel)

	orch, lc, _, _, failProvision := setupV092ExecTestHarnessWithProvision(t, script)
	ctx := context.Background()

	// Start initial task pinned to disp-1 and pause at next_seq=16 (base_step_seq=15).
	initRun, err := lc.RunExecTask(ctx, "Initial pinned task", "pinned_display", []string{"disp-1"}, 15)
	if err != nil {
		t.Fatalf("RunExecTask initial: %v", err)
	}
	initFinal := waitForExecTaskIdle(t, orch, lc, initRun.JobID)
	if initFinal.State != "paused" || !initFinal.CanResume || initFinal.ResumableTaskID != initFinal.TaskID {
		t.Fatalf("unexpected initial paused state: %+v", initFinal)
	}
	origID := initFinal.TaskID
	origPath, _ := orch.checkpointPathForTask(origID)
	origMetaPath, _ := orch.checkpointMetaPathForTask(origID)

	// Scope widening must be rejected fail-closed.
	if _, err := lc.ResumeExecTask(ctx, origID, "", "follow_active", nil, 15); err == nil {
		t.Fatal("expected share_mode widening pinned_display -> follow_active rejected")
	}
	if _, err := lc.ResumeExecTask(ctx, origID, "", "explicit_displays", []string{"disp-2"}, 15); err == nil {
		t.Fatal("expected display_ids widening disp-1 -> disp-2 rejected")
	}

	// Pre-start ticket provisioning failure must NOT delete source checkpoint or clear CanResume.
	failProvision.Store(true)
	provRun, err := lc.ResumeExecTask(ctx, origID, "", "", nil, 15)
	if err != nil {
		t.Fatalf("ResumeExecTask prov fail start: %v", err)
	}
	provFinal := waitForExecTaskIdle(t, orch, lc, provRun.JobID)
	failProvision.Store(false)
	if provFinal.State != "failed" || !provFinal.CanResume || provFinal.ResumableTaskID != origID {
		t.Fatalf("expected source checkpoint preserved after provision failure, got %+v", provFinal)
	}
	if _, err := os.Stat(origPath); err != nil {
		t.Fatalf("source checkpoint deleted after provision failure: %v", err)
	}

	// Valid re-pause restores pinned_display/disp-1, folds steps 16/17 -> 1/2, points CanResume to new runTaskID,
	// and cleans up old origID checkpoint + sidecar.
	goodRun, err := lc.ResumeExecTask(ctx, origID, "GOOD_REPAUSE", "", nil, 15)
	if err != nil {
		t.Fatalf("ResumeExecTask good repause: %v", err)
	}
	goodFinal := waitForExecTaskIdle(t, orch, lc, goodRun.JobID)
	if goodFinal.State != "paused" || !goodFinal.CanResume || goodFinal.ResumableTaskID != goodRun.TaskID || goodRun.TaskID == origID {
		t.Fatalf("expected re-pause pointing to new runTaskID %q, got %+v", goodRun.TaskID, goodFinal)
	}
	if goodFinal.StepCount != 2 {
		t.Fatalf("expected folded step_count=2 (not 17/15), got %d", goodFinal.StepCount)
	}
	gotArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatalf("read args log: %v", err)
	}
	if !strings.Contains(string(gotArgs), "-classic-share-mode pinned_display") ||
		!strings.Contains(string(gotArgs), "-classic-display-ids disp-1") {
		t.Fatalf("expected resume to restore pinned_display/disp-1, got argv=%q", string(gotArgs))
	}
	if _, err := os.Stat(origPath); !os.IsNotExist(err) {
		t.Fatalf("expected replaced source checkpoint %s removed", origPath)
	}
	if _, err := os.Stat(origMetaPath); !os.IsNotExist(err) {
		t.Fatalf("expected replaced source meta %s removed", origMetaPath)
	}
	_, _, newMeta, err := orch.loadAndValidateExecCheckpoint(goodRun.TaskID)
	if err != nil {
		t.Fatalf("loadAndValidateExecCheckpoint new runTaskID: %v", err)
	}
	if newMeta.ShareMode != "pinned_display" || len(newMeta.DisplayIDs) != 1 || newMeta.DisplayIDs[0] != "disp-1" || newMeta.BaseStepSeq != 17 {
		t.Fatalf("unexpected new sidecar meta: %+v", newMeta)
	}

	// Post-launch runtime crash MUST NOT fall back to old source checkpoint and MUST delete it.
	crashSrcID := goodRun.TaskID
	crashSrcPath, _ := orch.checkpointPathForTask(crashSrcID)
	crashSrcMetaPath, _ := orch.checkpointMetaPathForTask(crashSrcID)
	crashRun, err := lc.ResumeExecTask(ctx, crashSrcID, "CRASH_RESUME", "", nil, 15)
	if err != nil {
		t.Fatalf("ResumeExecTask crash: %v", err)
	}
	crashFinal := waitForExecTaskIdle(t, orch, lc, crashRun.JobID)
	if crashFinal.State != "failed" || crashFinal.CanResume || crashFinal.ResumableTaskID != "" {
		t.Fatalf("expected post-launch crash NOT to fall back to old source checkpoint, got %+v", crashFinal)
	}
	if _, err := os.Stat(crashSrcPath); !os.IsNotExist(err) {
		t.Fatalf("expected source checkpoint deleted after post-launch crash, err=%v", err)
	}
	if _, err := os.Stat(crashSrcMetaPath); !os.IsNotExist(err) {
		t.Fatalf("expected source meta deleted after post-launch crash, err=%v", err)
	}

	// Paused_unverified / unsafe rejected repause checkpoint MUST NOT fall back to old source checkpoint and MUST delete it.
	badInitRun, err := lc.RunExecTask(ctx, "Initial for bad repause", "pinned_display", []string{"disp-1"}, 15)
	if err != nil {
		t.Fatalf("RunExecTask badInit: %v", err)
	}
	badInitFinal := waitForExecTaskIdle(t, orch, lc, badInitRun.JobID)
	if badInitFinal.State != "paused" || !badInitFinal.CanResume {
		t.Fatalf("unexpected badInit final: %+v", badInitFinal)
	}
	badSrcID := badInitFinal.TaskID
	badSrcPath, _ := orch.checkpointPathForTask(badSrcID)
	badSrcMetaPath, _ := orch.checkpointMetaPathForTask(badSrcID)
	badRepauseRun, err := lc.ResumeExecTask(ctx, badSrcID, "BAD_REPAUSE", "", nil, 15)
	if err != nil {
		t.Fatalf("ResumeExecTask bad repause: %v", err)
	}
	badRepauseFinal := waitForExecTaskIdle(t, orch, lc, badRepauseRun.JobID)
	if badRepauseFinal.State != "paused" || badRepauseFinal.CanResume || badRepauseFinal.ResumableTaskID != "" {
		t.Fatalf("expected paused_unverified/rejected repause NOT to fall back to old source checkpoint, got %+v", badRepauseFinal)
	}
	if _, err := os.Stat(badSrcPath); !os.IsNotExist(err) {
		t.Fatalf("expected source checkpoint deleted after paused_unverified repause, err=%v", err)
	}
	if _, err := os.Stat(badSrcMetaPath); !os.IsNotExist(err) {
		t.Fatalf("expected source meta deleted after paused_unverified repause, err=%v", err)
	}
	if _, err := lc.ResumeExecTask(ctx, badSrcID, "retry", "", nil, 15); err == nil {
		t.Fatal("expected retrying deleted source checkpoint after paused_unverified to fail")
	}

	// Explicit cancel on a resumed task clears CanResume and ResumableTaskID.
	cancelInitRun, err := lc.RunExecTask(ctx, "Initial for slow cancel", "pinned_display", []string{"disp-1"}, 15)
	if err != nil {
		t.Fatalf("RunExecTask cancelInit: %v", err)
	}
	cancelInitFinal := waitForExecTaskIdle(t, orch, lc, cancelInitRun.JobID)
	if cancelInitFinal.State != "paused" || !cancelInitFinal.CanResume {
		t.Fatalf("unexpected cancelInit final: %+v", cancelInitFinal)
	}
	slowRun, err := lc.ResumeExecTask(ctx, cancelInitFinal.TaskID, "SLOW_CANCEL", "", nil, 15)
	if err != nil {
		t.Fatalf("ResumeExecTask slow cancel: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st, err := lc.ExecTaskStatus(ctx, slowRun.JobID)
		if err == nil && st.StepCount == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancelSt, err := lc.CancelExecTask(ctx, slowRun.JobID)
	_ = os.WriteFile(gateCancel, []byte("go"), 0o600)
	if err != nil {
		t.Fatalf("CancelExecTask: %v", err)
	}
	if cancelSt.State != "cancelled" || cancelSt.CanResume || cancelSt.ResumableTaskID != "" {
		t.Fatalf("expected cancel to clear resumable flags, got %+v", cancelSt)
	}
	afterCancel := waitForExecTaskIdle(t, orch, lc, slowRun.JobID)
	if afterCancel.State != "cancelled" || afterCancel.CanResume || afterCancel.ResumableTaskID != "" {
		t.Fatalf("expected post-cancel state non-resumable, got %+v", afterCancel)
	}
}

func TestV092ResumeLargeFollowupPromptNeverExceedsBootstrapLimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub for dive-runtime")
	}
	if buildflags.DisableControlledExecution {
		t.Skip("controlled execution disabled on this build")
	}

	bootLog := filepath.Join(t.TempDir(), "boot.log")
	longBasePrompt := strings.Repeat("你", 1200) // 3600 UTF-8 bytes
	script := fmt.Sprintf(`#!/bin/sh
read line
task_id=""
is_resume="0"
prev=""
for arg in "$@"; do
  if [ "$prev" = "-classic-task-id" ]; then task_id="$arg"; fi
  if [ "$prev" = "-classic-resume-checkpoint" ]; then is_resume="1"; fi
  prev="$arg"
done
if [ "$is_resume" = "1" ]; then
  printf '%%s' "$line" > %q
  printf '{"TaskID":"%%s","Status":"completed","StepsRun":1,"Summary":"Large followup ok"}\n' "$task_id"
  exit 0
fi
printf '{"TaskID":"%%s","Status":"paused_max_steps","StepsRun":1,"Summary":"Paused","Checkpoint":{"task_id":"%%s","prompt":"%s","next_seq":2,"transcript":[{"seq":1,"action_kind":"click","outcome":"verified","verified":true}],"has_ambiguous_pending":false,"safe_to_resume":true}}\n' "$task_id" "$task_id"
`, bootLog, longBasePrompt)

	orch, lc, _, _ := setupV092ExecTestHarness(t, script)
	ctx := context.Background()

	initRun, err := lc.RunExecTask(ctx, "Initial long prompt", "follow_active", nil, 5)
	if err != nil {
		t.Fatalf("RunExecTask: %v", err)
	}
	initFinal := waitForExecTaskIdle(t, orch, lc, initRun.JobID)
	if !initFinal.CanResume {
		t.Fatalf("expected resumable initial task, got %+v", initFinal)
	}

	largeFollowup := strings.Repeat("A", maxExecTaskPromptBytes)
	rRun, err := lc.ResumeExecTask(ctx, initFinal.TaskID, largeFollowup, "", nil, 5)
	if err != nil {
		t.Fatalf("ResumeExecTask large followup: %v", err)
	}
	rFinal := waitForExecTaskIdle(t, orch, lc, rRun.JobID)
	if rFinal.State != "completed" {
		t.Fatalf("expected large followup resume to succeed without hitting 128KiB cap, got %+v", rFinal)
	}

	rawBoot, err := os.ReadFile(bootLog)
	if err != nil {
		t.Fatalf("read boot log: %v", err)
	}
	if len(rawBoot) >= maxRuntimeStdinBootstrapBytes {
		t.Fatalf("bootstrap payload too large: %d >= %d", len(rawBoot), maxRuntimeStdinBootstrapBytes)
	}
	var boot struct {
		Prompt         string `json:"prompt"`
		FollowupPrompt string `json:"followup_prompt"`
	}
	if err := json.Unmarshal(rawBoot, &boot); err != nil {
		t.Fatalf("unmarshal boot JSON: %v", err)
	}
	if !utf8.ValidString(boot.Prompt) || len(boot.Prompt) == 0 || len(boot.Prompt) > maxResumeBootPromptBytes {
		t.Fatalf("unexpected bounded base prompt: valid=%v len=%d", utf8.ValidString(boot.Prompt), len(boot.Prompt))
	}
	if len([]rune(boot.FollowupPrompt)) != maxResumeFollowupPromptRunes {
		t.Fatalf("expected followup truncated to %d runes, got %d", maxResumeFollowupPromptRunes, len([]rune(boot.FollowupPrompt)))
	}
}

func TestV092ResumeUniqueTaskIDCompatibleWithSQLiteStore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub for dive-runtime")
	}
	if buildflags.DisableControlledExecution {
		t.Skip("controlled execution disabled on this build")
	}

	script := `#!/bin/sh
read line
task_id=""
is_resume="0"
prev=""
for arg in "$@"; do
  if [ "$prev" = "-classic-task-id" ]; then task_id="$arg"; fi
  if [ "$prev" = "-classic-resume-checkpoint" ]; then is_resume="1"; fi
  prev="$arg"
done
if [ "$is_resume" = "1" ]; then
  printf '{"TaskID":"%s","Status":"completed","StepsRun":1,"Summary":"OK"}\n' "$task_id"
  exit 0
fi
printf '{"TaskID":"%s","Status":"paused_max_steps","StepsRun":1,"Summary":"Paused","Checkpoint":{"task_id":"%s","prompt":"sqlite goal","next_seq":2,"transcript":[{"seq":1,"action_kind":"click","outcome":"verified","verified":true}],"has_ambiguous_pending":false,"safe_to_resume":true}}\n' "$task_id" "$task_id"
`
	orch, lc, _, _ := setupV092ExecTestHarness(t, script)
	ctx := context.Background()

	st, err := store.Open(filepath.Join(t.TempDir(), "broker.db"), "broker-inst-1")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Round 1: initial run pauses and records durable task row owned by rt-principal-1.
	initRun, err := lc.RunExecTask(ctx, "sqlite goal", "follow_active", nil, 5)
	if err != nil {
		t.Fatalf("RunExecTask: %v", err)
	}
	initFinal := waitForExecTaskIdle(t, orch, lc, initRun.JobID)
	sourceTaskID := initFinal.TaskID
	if !initFinal.CanResume {
		t.Fatalf("expected round 1 paused & resumable, got %+v", initFinal)
	}
	if _, err := st.CreateTask(ctx, sourceTaskID, sourceTaskID, "sqlite goal", "rt-principal-1"); err != nil {
		t.Fatalf("round 1 CreateTask(%s): %v", sourceTaskID, err)
	}
	claim1, err := st.ClaimTask(ctx, sourceTaskID, "rt-principal-1")
	if err != nil {
		t.Fatalf("round 1 ClaimTask: %v", err)
	}
	if err := st.UpdateTaskStatus(ctx, sourceTaskID, claim1.ClaimGen, store.TaskPaused, "paused", "checkpoint saved"); err != nil {
		t.Fatalf("round 1 UpdateTaskStatus: %v", err)
	}

	// Confirm why reusing sourceTaskID with a new random broker principal would fail.
	if _, err := st.CreateTask(ctx, sourceTaskID, sourceTaskID, "sqlite goal", "rt-principal-2"); err == nil {
		t.Fatal("expected duplicate CreateTask on sourceTaskID to fail")
	}
	if _, err := st.ClaimTask(ctx, sourceTaskID, "rt-principal-2"); err == nil {
		t.Fatal("expected cross-principal ClaimTask on sourceTaskID to fail")
	}

	// Round 2: resume allocates a fresh unique runTaskID compatible with SQLite validTaskIDRe & new principal.
	resRun, err := lc.ResumeExecTask(ctx, sourceTaskID, "continue", "", nil, 5)
	if err != nil {
		t.Fatalf("ResumeExecTask: %v", err)
	}
	runTaskID := resRun.TaskID
	if runTaskID == sourceTaskID || len(runTaskID) > 52 {
		t.Fatalf("expected unique runTaskID <= 52 chars != %q, got %q", sourceTaskID, runTaskID)
	}
	if _, err := st.CreateTask(ctx, runTaskID, runTaskID, "sqlite goal", "rt-principal-2"); err != nil {
		t.Fatalf("round 2 CreateTask(%s) with new principal failed: %v", runTaskID, err)
	}
	claim2, err := st.ClaimTask(ctx, runTaskID, "rt-principal-2")
	if err != nil {
		t.Fatalf("round 2 ClaimTask(%s) with new principal failed: %v", runTaskID, err)
	}
	if err := st.UpdateTaskStatus(ctx, runTaskID, claim2.ClaimGen, store.TaskCompleted, "done", ""); err != nil {
		t.Fatalf("round 2 UpdateTaskStatus: %v", err)
	}
	resFinal := waitForExecTaskIdle(t, orch, lc, resRun.JobID)
	if resFinal.State != "completed" {
		t.Fatalf("expected resumed task completed, got %+v", resFinal)
	}
}

func TestV092OrchestratorPassesClassicUILang(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub for dive-runtime")
	}
	if buildflags.DisableControlledExecution {
		t.Skip("controlled execution disabled on this build")
	}

	argsLog := filepath.Join(t.TempDir(), "runtime_args.log")
	script := fmt.Sprintf(`#!/bin/sh
read line
printf '%%s\n' "$*" >> %q
task_id=""
is_resume="0"
prev=""
for arg in "$@"; do
  if [ "$prev" = "-classic-task-id" ]; then task_id="$arg"; fi
  if [ "$prev" = "-classic-resume-checkpoint" ]; then is_resume="1"; fi
  prev="$arg"
done
if [ "$is_resume" = "1" ]; then
  printf '{"TaskID":"%%s","Status":"completed","StepsRun":1,"Summary":"OK"}\n' "$task_id"
  exit 0
fi
printf '{"TaskID":"%%s","Status":"paused_max_steps","StepsRun":1,"Summary":"Paused","Checkpoint":{"task_id":"%%s","prompt":"lang test","next_seq":2,"transcript":[{"seq":1,"action_kind":"click","outcome":"verified","verified":true}],"has_ambiguous_pending":false,"safe_to_resume":true}}\n' "$task_id" "$task_id"
`, argsLog)

	orch, lc, _, _ := setupV092ExecTestHarness(t, script)
	ctx := context.Background()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cs, err := config.NewStore(cfgPath)
	if err != nil {
		t.Fatalf("config.NewStore: %v", err)
	}
	cfgEn := config.DefaultConfig()
	cfgEn.UI.Language = "en"
	if err := cs.Save(cfgEn); err != nil {
		t.Fatalf("save config en: %v", err)
	}
	orch.mu.Lock()
	orch.configPath = cfgPath
	orch.mu.Unlock()

	run1, err := lc.RunExecTask(ctx, "lang test", "follow_active", nil, 5)
	if err != nil {
		t.Fatalf("RunExecTask(en): %v", err)
	}
	fin1 := waitForExecTaskIdle(t, orch, lc, run1.JobID)
	if !fin1.CanResume {
		t.Fatalf("expected resumable task, got %+v", fin1)
	}

	res1, err := lc.ResumeExecTask(ctx, fin1.TaskID, "continue", "", nil, 5)
	if err != nil {
		t.Fatalf("ResumeExecTask(en): %v", err)
	}
	waitForExecTaskIdle(t, orch, lc, res1.JobID)

	rawArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatalf("read args log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 runtime invocations (run+resume), got %d:\n%s", len(lines), string(rawArgs))
	}
	for i, line := range lines {
		if !strings.Contains(line, "-classic-ui-lang en") {
			t.Fatalf("invocation %d missing -classic-ui-lang en: %q", i, line)
		}
	}

	// system language must not pass -classic-ui-lang.
	cfgSys := config.DefaultConfig()
	cfgSys.UI.Language = "system"
	if err := cs.Save(cfgSys); err != nil {
		t.Fatalf("save config system: %v", err)
	}
	if err := os.WriteFile(argsLog, nil, 0o600); err != nil {
		t.Fatalf("truncate args log: %v", err)
	}
	run2, err := lc.RunExecTask(ctx, "lang test system", "follow_active", nil, 5)
	if err != nil {
		t.Fatalf("RunExecTask(system): %v", err)
	}
	waitForExecTaskIdle(t, orch, lc, run2.JobID)
	rawSys, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatalf("read args log (system): %v", err)
	}
	if strings.Contains(string(rawSys), "-classic-ui-lang") {
		t.Fatalf("system UI language must not pass -classic-ui-lang, got: %q", string(rawSys))
	}
}

func TestV092ResolveResumeShareScopeFollowActiveWhitelist(t *testing.T) {
	meta := execCheckpointMeta{
		SchemaVersion:    1,
		TaskID:           "task-fa-wl",
		OwnerPrincipalID: "ui-1",
		ShareMode:        "follow_active",
		DisplayIDs:       []string{"disp-A"},
	}

	// (a) Widening to disp-B must be rejected.
	if _, _, err := resolveResumeShareScope(meta, "follow_active", []string{"disp-B"}); err == nil {
		t.Fatal("expected follow_active resume with unauthorized display_ids [disp-B] rejected")
	}
	if _, _, err := resolveResumeShareScope(meta, "", []string{"disp-A", "disp-B"}); err == nil {
		t.Fatal("expected follow_active resume adding unauthorized disp-B rejected")
	}

	// (b) Passing empty display_ids must auto-narrow to [disp-A] (never widen to unrestricted empty slice).
	mode, ids, err := resolveResumeShareScope(meta, "follow_active", nil)
	if err != nil {
		t.Fatalf("expected empty display_ids to inherit origIDs, got err=%v", err)
	}
	if mode != "follow_active" || len(ids) != 1 || ids[0] != "disp-A" {
		t.Fatalf("expected inherited (follow_active, [disp-A]), got (%q, %v)", mode, ids)
	}
	mode2, ids2, err := resolveResumeShareScope(meta, "pinned_display", nil)
	if err != nil || mode2 != "pinned_display" || len(ids2) != 1 || ids2[0] != "disp-A" {
		t.Fatalf("expected narrowed (pinned_display, [disp-A]), got (%q, %v, %v)", mode2, ids2, err)
	}

	// (c) Passing [disp-A] explicitly passes.
	mode3, ids3, err := resolveResumeShareScope(meta, "follow_active", []string{"disp-A"})
	if err != nil || mode3 != "follow_active" || len(ids3) != 1 || ids3[0] != "disp-A" {
		t.Fatalf("expected explicit [disp-A] accepted, got (%q, %v, %v)", mode3, ids3, err)
	}
}
