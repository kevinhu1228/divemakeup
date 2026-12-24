package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
	"github.com/web-casa/divemakeup/internal/uiclient"
)

func TestResolveOSSettingsURIAllowlistAndInjectionBlock(t *testing.T) {
	winCases := map[string]string{
		"microphone":       "ms-settings:privacy-microphone",
		"screen":           "ms-settings:privacy-graphicscaptureprogrammatic",
		"privacy":          "ms-settings:privacy",
		"apps":             "ms-settings:appsfeatures",
		"install_location": "ms-settings:appsfeatures",
		"startup":          "ms-settings:startupapps",
		"accessibility":    "ms-settings:privacy",
		"input_monitoring": "ms-settings:privacy",
		"execution":        "ms-settings:privacy",
	}
	for target, want := range winCases {
		got, ok := resolveWindowsSettingsURI(target)
		if !ok || got != want {
			t.Fatalf("resolveWindowsSettingsURI(%q) = (%q, %v), want (%q, true)", target, got, ok, want)
		}
		resolved, err := resolveOSExecutionSettingsURI("windows", target)
		if err != nil || resolved != want {
			t.Fatalf("resolveOSExecutionSettingsURI(windows, %q) = (%q, %v), want (%q, nil)", target, resolved, err, want)
		}
		if !isAllowlistedWindowsSettingsURI(got) {
			t.Fatalf("expected mapped URI %q to pass secondary allowlist", got)
		}
	}

	macCases := map[string]string{
		"accessibility":    "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
		"input_monitoring": "x-apple.systempreferences:com.apple.preference.security?Privacy_ListenEvent",
	}
	for target, want := range macCases {
		got, err := resolveOSExecutionSettingsURI("darwin", target)
		if err != nil || got != want {
			t.Fatalf("resolveOSExecutionSettingsURI(darwin, %q) = (%q, %v), want (%q, nil)", target, got, err, want)
		}
	}
	if _, err := resolveOSExecutionSettingsURI("darwin", "apps"); err == nil {
		t.Fatal("expected darwin to reject Windows-only target 'apps'")
	}

	badTargets := []string{
		"",
		" ",
		"camera",
		"MICROPHONE",
		"apps ",
		"ms-settings:windowsupdate",
		"ms-settings:privacy&cmd=calc.exe",
		"https://example.com",
		"file:///C:/Windows/System32/cmd.exe",
		"microphone;whoami",
		"accessibility && calc.exe",
		"screen\r\n",
		"../privacy",
	}
	for _, bad := range badTargets {
		if _, ok := resolveWindowsSettingsURI(bad); ok {
			t.Fatalf("resolveWindowsSettingsURI(%q) unexpectedly allowed", bad)
		}
		if _, err := resolveOSExecutionSettingsURI("windows", bad); err == nil {
			t.Fatalf("resolveOSExecutionSettingsURI(windows, %q) unexpectedly allowed", bad)
		}
		if _, err := resolveOSExecutionSettingsURI("darwin", bad); err == nil {
			t.Fatalf("resolveOSExecutionSettingsURI(darwin, %q) unexpectedly allowed", bad)
		}
		if _, err := resolveOSExecutionSettingsURI("linux", bad); err == nil {
			t.Fatalf("resolveOSExecutionSettingsURI(linux, %q) unexpectedly allowed", bad)
		}
	}

	for _, badURI := range []string{
		"",
		"ms-settings:windowsupdate",
		"ms-settings:privacy&foo=bar",
		"https://example.com",
		"ms-settings:appsfeatures ",
	} {
		if isAllowlistedWindowsSettingsURI(badURI) {
			t.Fatalf("isAllowlistedWindowsSettingsURI(%q) unexpectedly allowed", badURI)
		}
	}
}

func TestPruneCompletedCheckpointsProtectsActiveAndResumable(t *testing.T) {
	binDir := t.TempDir()
	createStubBinaries(t, binDir)
	stateDir := t.TempDir()
	launcherBin := filepath.Join(binDir, binName("dive-launcher"))
	_ = os.WriteFile(launcherBin, []byte("launcher"), 0o755)
	uiBin := filepath.Join(binDir, binName("dive"))
	if resolved, err := filepath.EvalSymlinks(uiBin); err == nil {
		uiBin = filepath.Clean(resolved)
	}
	peer := ipc.PeerIdentity{PID: os.Getpid(), BinaryPath: uiBin}

	orch, err := New(Config{
		BinDir:         binDir,
		LauncherBinary: launcherBin,
		StateDir:       stateDir,
		PeerInspector:  func(_ net.Conn) (ipc.PeerIdentity, error) { return peer, nil },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = orch.Close(context.Background()) }()

	uiVP := ipc.VerifiedPrincipal{PrincipalID: "ui-prune", Role: domain.RoleUI, InstanceGen: 1}
	pruneRaw, _ := json.Marshal(ipc.UserIntentRequest{Action: "prune_completed_checkpoints"})

	// Missing directory returns clean status without error.
	res, err := orch.handleControlIPC(context.Background(), uiVP, ipc.MsgUserIntent, pruneRaw)
	if err != nil {
		t.Fatalf("prune on missing dir failed: %v", err)
	}
	if got := res.(ipc.UserIntentResponse).Detail; !strings.Contains(got, "0 checkpoints") {
		t.Fatalf("unexpected clean detail: %q", got)
	}

	// Populate checkpoints: stale pair, orphan meta, active job, active sourceResume, resumable task.
	ckptDir, err := orch.execCheckpointsDir()
	if err != nil {
		t.Fatalf("execCheckpointsDir: %v", err)
	}
	if err := os.MkdirAll(ckptDir, 0o700); err != nil {
		t.Fatalf("mkdir ckpt: %v", err)
	}
	writePair := func(id string) {
		if err := os.WriteFile(filepath.Join(ckptDir, id+".json"), []byte("{}"), 0o600); err != nil {
			t.Fatalf("write %s.json: %v", id, err)
		}
		if err := os.WriteFile(filepath.Join(ckptDir, id+".meta.json"), []byte("{}"), 0o600); err != nil {
			t.Fatalf("write %s.meta.json: %v", id, err)
		}
	}
	writePair("task-stale-1")
	if err := os.WriteFile(filepath.Join(ckptDir, "task-orphan-meta.meta.json"), []byte("{}"), 0o600); err != nil {
		t.Fatalf("write orphan meta: %v", err)
	}
	writePair("task-active")
	writePair("task-resume-src")
	writePair("task-resumable")

	// 1. Protect activeExecJob taskID and sourceResumeTaskID while removing stale pair + orphan meta.
	// Provide an empty durable unfinished set so this test verifies in-memory active/resumable protection.
	orch.durableUnfinishedTasksFn = func(_ context.Context) ([]string, error) {
		return nil, nil
	}
	orch.mu.Lock()
	orch.activeExecJob = &activeExecJob{
		jobID:              "job-1",
		ownerID:            "ui-prune",
		sourceResumeTaskID: "task-resume-src",
	}
	orch.lastExecTask = execTaskSnapshot{
		taskID:          "task-active",
		jobID:           "job-1",
		ownerID:         "ui-prune",
		state:           "paused",
		canResume:       true,
		resumableTaskID: "task-resumable",
	}
	orch.mu.Unlock()

	tPath, err := orch.ProvisionControlUITicket(os.Getpid(), uiBin)
	if err != nil {
		t.Fatalf("ProvisionControlUITicket: %v", err)
	}
	lc, err := uiclient.DialLauncherTicket(context.Background(), tPath)
	if err != nil {
		t.Fatalf("DialLauncherTicket: %v", err)
	}
	defer func() { _ = lc.Close() }()

	if err := lc.PruneCompletedCheckpoints(context.Background()); err != nil {
		t.Fatalf("uiclient PruneCompletedCheckpoints failed: %v", err)
	}

	for _, gone := range []string{"task-stale-1.json", "task-stale-1.meta.json", "task-orphan-meta.meta.json"} {
		if _, err := os.Lstat(filepath.Join(ckptDir, gone)); !os.IsNotExist(err) {
			t.Fatalf("expected stale checkpoint file %s to be deleted, err=%v", gone, err)
		}
	}
	for _, kept := range []string{"task-active.json", "task-resume-src.json", "task-resumable.json"} {
		if _, err := os.Lstat(filepath.Join(ckptDir, kept)); err != nil {
			t.Fatalf("expected protected checkpoint %s to remain, err=%v", kept, err)
		}
	}

	// 2. Once task is completed (no active job, canResume=false), pruning deletes the rest.
	orch.mu.Lock()
	orch.activeExecJob = nil
	orch.lastExecTask.canResume = false
	orch.lastExecTask.resumableTaskID = ""
	orch.mu.Unlock()

	res, err = orch.handleControlIPC(context.Background(), uiVP, ipc.MsgUserIntent, pruneRaw)
	if err != nil {
		t.Fatalf("second prune failed: %v", err)
	}
	if got := res.(ipc.UserIntentResponse).Detail; got != "pruned 3 checkpoints" {
		t.Fatalf("unexpected second prune detail: %q, want %q", got, "pruned 3 checkpoints")
	}
}

func TestFinishJobCancelledWinsOverPausedCanResumeRace(t *testing.T) {
	binDir := t.TempDir()
	createStubBinaries(t, binDir)
	stateDir := t.TempDir()
	launcherBin := filepath.Join(binDir, binName("dive-launcher"))
	_ = os.WriteFile(launcherBin, []byte("launcher"), 0o755)
	uiBin := filepath.Join(binDir, binName("dive"))
	if resolved, err := filepath.EvalSymlinks(uiBin); err == nil {
		uiBin = filepath.Clean(resolved)
	}
	peer := ipc.PeerIdentity{PID: os.Getpid(), BinaryPath: uiBin}

	orch, err := New(Config{
		BinDir:         binDir,
		LauncherBinary: launcherBin,
		StateDir:       stateDir,
		PeerInspector:  func(_ net.Conn) (ipc.PeerIdentity, error) { return peer, nil },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = orch.Close(context.Background()) }()

	ckptDir, err := orch.execCheckpointsDir()
	if err != nil {
		t.Fatalf("execCheckpointsDir: %v", err)
	}
	if err := os.MkdirAll(ckptDir, 0o700); err != nil {
		t.Fatalf("mkdir ckpt: %v", err)
	}
	const taskID = "task-cancel-race"
	for _, suffix := range []string{".json", ".meta.json"} {
		if err := os.WriteFile(filepath.Join(ckptDir, taskID+suffix), []byte("{}"), 0o600); err != nil {
			t.Fatalf("write checkpoint %s: %v", suffix, err)
		}
	}

	job := &activeExecJob{
		jobID:    "job-cancel-race",
		ownerID:  "ui-owner",
		cancelCh: make(chan struct{}),
		done:     make(chan struct{}),
	}
	job.cancelFlag.Store(true)

	orch.mu.Lock()
	orch.activeExecJob = job
	orch.lastExecTask = execTaskSnapshot{
		taskID:  taskID,
		jobID:   job.jobID,
		ownerID: job.ownerID,
		state:   "running",
	}
	orch.mu.Unlock()

	// Simulate race where runtime reported paused+resumable after cancelFlag was set.
	orch.finalizeExecJobState(job, taskID, "", "paused", "paused", "interrupted", true, taskID, false)

	orch.mu.Lock()
	snap := orch.lastExecTask
	active := orch.activeExecJob
	orch.mu.Unlock()

	if snap.state != "cancelled" || snap.canResume || snap.resumableTaskID != "" {
		t.Fatalf("expected cancelled with canResume=false and empty resumableTaskID, got %+v", snap)
	}
	if active != nil {
		t.Fatal("expected activeExecJob cleared")
	}
	for _, suffix := range []string{".json", ".meta.json"} {
		if _, err := os.Lstat(filepath.Join(ckptDir, taskID+suffix)); !os.IsNotExist(err) {
			t.Fatalf("expected orphan checkpoint %s deleted on cancel race, err=%v", taskID+suffix, err)
		}
	}
}

func TestCheckpointValidatorAcceptsScrollSoftUnchangedAndFailsClosed(t *testing.T) {
	validScroll := json.RawMessage(`{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"action_kind":"scroll","outcome":"submitted_soft_unchanged","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":1,"same_action_unchanged":1,"last_unchanged_action_key":"scroll:0:-240"}`)
	if _, _, err := validateExecCheckpointJSON(validScroll, "task-1"); err != nil {
		t.Fatalf("expected valid scroll soft-unchanged checkpoint accepted, got %v", err)
	}
	badPayloads := []struct {
		name string
		raw  string
	}{
		{"forged_verified", `{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"action_kind":"scroll","outcome":"submitted_soft_unchanged","verified":true}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":1,"last_unchanged_action_key":"scroll:0:-240"}`},
		{"non_scroll_kind", `{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"action_kind":"click","outcome":"submitted_soft_unchanged","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":1,"last_unchanged_action_key":"click:1:2"}`},
		{"missing_count", `{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"action_kind":"scroll","outcome":"submitted_soft_unchanged","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":0,"last_unchanged_action_key":"scroll:0:-240"}`},
		{"missing_key", `{"task_id":"task-1","prompt":"p","next_seq":2,"transcript":[{"seq":1,"action_kind":"scroll","outcome":"submitted_soft_unchanged","verified":false}],"has_ambiguous_pending":false,"safe_to_resume":true,"consecutive_unchanged":1,"last_unchanged_action_key":"   "}`},
	}
	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := validateExecCheckpointJSON(json.RawMessage(tc.raw), "task-1"); err == nil {
				t.Fatalf("expected soft-unchanged checkpoint %s rejected fail-closed", tc.name)
			}
		})
	}
}

func TestPruneCompletedCheckpointsProtectsDurableUnfinishedAndFailsClosed(t *testing.T) {
	binDir := t.TempDir()
	createStubBinaries(t, binDir)
	stateDir := t.TempDir()
	launcherBin := filepath.Join(binDir, binName("dive-launcher"))
	if err := os.WriteFile(launcherBin, []byte("launcher"), 0o755); err != nil {
		t.Fatalf("write launcherBin: %v", err)
	}
	uiBin := filepath.Join(binDir, binName("dive"))
	if resolved, err := filepath.EvalSymlinks(uiBin); err == nil {
		uiBin = filepath.Clean(resolved)
	}
	peer := ipc.PeerIdentity{PID: os.Getpid(), BinaryPath: uiBin}
	orch, err := New(Config{
		BinDir:         binDir,
		LauncherBinary: launcherBin,
		StateDir:       stateDir,
		PeerInspector:  func(_ net.Conn) (ipc.PeerIdentity, error) { return peer, nil },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = orch.Close(context.Background()) }()

	ckptDir, err := orch.execCheckpointsDir()
	if err != nil {
		t.Fatalf("execCheckpointsDir: %v", err)
	}
	if err := os.MkdirAll(ckptDir, 0o700); err != nil {
		t.Fatalf("mkdir ckpt: %v", err)
	}
	for _, tid := range []string{"task-paused-a", "task-paused-b", "task-completed-c"} {
		for _, suffix := range []string{".json", ".meta.json"} {
			if err := os.WriteFile(filepath.Join(ckptDir, tid+suffix), []byte("{}"), 0o600); err != nil {
				t.Fatalf("write %s%s: %v", tid, suffix, err)
			}
		}
	}

	// Simulate launcher restart / lastExecTask pointing only to completed task C.
	orch.mu.Lock()
	orch.lastExecTask = execTaskSnapshot{taskID: "task-completed-c", state: "completed"}
	orch.mu.Unlock()

	// 1. Fail-closed when broker is unavailable (no durable query hook and brokerClient == nil).
	if removed, err := orch.pruneCompletedCheckpoints(context.Background()); err == nil || removed != 0 {
		t.Fatalf("expected fail-closed error when broker unavailable, got removed=%d err=%v", removed, err)
	}
	for _, tid := range []string{"task-paused-a", "task-paused-b", "task-completed-c"} {
		if _, err := os.Lstat(filepath.Join(ckptDir, tid+".json")); err != nil {
			t.Fatalf("checkpoint %s must remain intact when broker unavailable: %v", tid, err)
		}
	}

	// 2. Fail-closed when durable unfinished task query fails.
	orch.durableUnfinishedTasksFn = func(_ context.Context) ([]string, error) {
		return nil, errors.New("simulated broker query failure")
	}
	if removed, err := orch.pruneCompletedCheckpoints(context.Background()); err == nil || removed != 0 {
		t.Fatalf("expected fail-closed error on query failure, got removed=%d err=%v", removed, err)
	}
	for _, tid := range []string{"task-paused-a", "task-paused-b", "task-completed-c"} {
		if _, err := os.Lstat(filepath.Join(ckptDir, tid+".json")); err != nil {
			t.Fatalf("checkpoint %s must remain intact on query failure: %v", tid, err)
		}
	}

	// 3. When durable store reports tasks A and B unfinished, BOTH remain and ONLY completed task C is deleted.
	orch.durableUnfinishedTasksFn = func(_ context.Context) ([]string, error) {
		return []string{"task-paused-a", "task-paused-b"}, nil
	}
	removed, err := orch.pruneCompletedCheckpoints(context.Background())
	if err != nil {
		t.Fatalf("pruneCompletedCheckpoints: %v", err)
	}
	if removed != 1 {
		t.Fatalf("expected exactly 1 stale checkpoint pruned, got %d", removed)
	}
	for _, kept := range []string{"task-paused-a", "task-paused-b"} {
		for _, suffix := range []string{".json", ".meta.json"} {
			if _, err := os.Lstat(filepath.Join(ckptDir, kept+suffix)); err != nil {
				t.Fatalf("expected unfinished checkpoint %s%s preserved, got %v", kept, suffix, err)
			}
		}
	}
	for _, suffix := range []string{".json", ".meta.json"} {
		if _, err := os.Lstat(filepath.Join(ckptDir, "task-completed-c"+suffix)); !os.IsNotExist(err) {
			t.Fatalf("expected completed checkpoint task-completed-c%s deleted, err=%v", suffix, err)
		}
	}
}
