package uiclient

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
)

func TestTieredTimeoutHelpersAndNeverShortensCallerDeadline(t *testing.T) {
	// Standard actions default to 10s.
	for _, action := range []string{"status", "set_approval_tier", "set_window_lock", "exec_task_status", "prune_completed_checkpoints"} {
		if got := intentDefaultTimeout(action); got != defaultStandardIPCTimeout {
			t.Fatalf("intentDefaultTimeout(%q) = %v, want %v", action, got, defaultStandardIPCTimeout)
		}
	}
	// Heavy actions default to 120s (>= 60s, covering child stop grace + cleanup).
	for _, action := range []string{
		"enable_execution",
		"disable_execution",
		"cancel_exec_task",
		"local_llm_download",
		"local_llm_start",
		"local_llm_stop",
		"local_stt_download",
		"local_stt_start",
		"local_stt_stop",
		"run_exec_task",
		"resume_exec_task",
	} {
		got := intentDefaultTimeout(action)
		if got != defaultHeavyIPCTimeout || got < 60*time.Second {
			t.Fatalf("intentDefaultTimeout(%q) = %v, want %v (>= 60s)", action, got, defaultHeavyIPCTimeout)
		}
	}

	// Unbounded context receives fallback deadline.
	ctx, cancel := ensureContextTimeout(context.Background(), 2*time.Second)
	defer cancel()
	dl, ok := ctx.Deadline()
	if !ok {
		t.Fatal("expected deadline to be set on unbounded context")
	}
	if rem := time.Until(dl); rem <= 0 || rem > 2*time.Second {
		t.Fatalf("unexpected remaining deadline: %v", rem)
	}

	// Caller's shorter deadline must NEVER be extended or replaced.
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer shortCancel()
	wantDL, _ := shortCtx.Deadline()
	gotCtx, gotCancel := ensureContextTimeout(shortCtx, defaultHeavyIPCTimeout)
	defer gotCancel()
	gotDL, ok := gotCtx.Deadline()
	if !ok || !gotDL.Equal(wantDL) {
		t.Fatalf("caller deadline modified: got %v (ok=%v), want %v", gotDL, ok, wantDL)
	}

	// Nil context is safely bounded.
	var nilCtx context.Context
	safeCtx, safeCancel := ensureContextTimeout(nilCtx, defaultStandardIPCTimeout)
	defer safeCancel()
	if _, ok := safeCtx.Deadline(); !ok {
		t.Fatal("expected deadline on nil context fallback")
	}
}

func TestPruneCompletedCheckpointsAndWindowsSettingsTargets(t *testing.T) {
	dir, err := os.MkdirTemp("", "dv-uic-w14-")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	peer := ipc.PeerIdentity{PID: os.Getpid(), BinaryPath: "/test/dive"}
	auth := ipc.NewAuthenticator(30 * time.Second)
	sec, err := auth.RegisterPrincipal("ui-w14", domain.RoleUI, peer)
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	var gotPrune bool
	var gotTargets []string
	sock := filepath.Join(dir, "w14.sock")
	srv, err := ipc.NewServer(ipc.ServerConfig{
		SocketPath:    sock,
		Authenticator: auth,
		PeerInspector: func(_ net.Conn) (ipc.PeerIdentity, error) { return peer, nil },
		Handler: func(_ context.Context, _ ipc.VerifiedPrincipal, msgType string, payload []byte) (any, error) {
			if msgType != ipc.MsgUserIntent {
				return nil, ipc.ErrForbiddenRole
			}
			var req ipc.UserIntentRequest
			if err := json.Unmarshal(payload, &req); err != nil {
				return nil, err
			}
			switch req.Action {
			case "prune_completed_checkpoints":
				gotPrune = true
				return ipc.UserIntentResponse{Mode: "tutor", Detail: "pruned 2 checkpoints"}, nil
			case "open_os_execution_settings":
				gotTargets = append(gotTargets, req.Target)
				return ipc.UserIntentResponse{Mode: "tutor", Detail: "ok"}, nil
			default:
				return nil, ipc.ErrForbiddenRole
			}
		},
	})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	defer func() { _ = srv.Close() }()

	tPath := filepath.Join(dir, "ui.ticket")
	if err := ipc.WriteTicketFileExclusive(tPath, ipc.Ticket{
		PrincipalID: "ui-w14",
		Role:        domain.RoleUI,
		SocketPath:  sock,
		SecretHex:   hex.EncodeToString(sec),
	}); err != nil {
		t.Fatalf("write ticket: %v", err)
	}

	ctx := context.Background()
	lc, err := DialLauncherTicket(ctx, tPath)
	if err != nil {
		t.Fatalf("DialLauncherTicket: %v", err)
	}
	defer func() { _ = lc.Close() }()

	if err := lc.PruneCompletedCheckpoints(ctx); err != nil || !gotPrune {
		t.Fatalf("PruneCompletedCheckpoints failed: gotPrune=%v err=%v", gotPrune, err)
	}

	allowed := []string{
		"accessibility", "input_monitoring", "execution",
		"microphone", "screen", "privacy", "apps", "install_location", "startup",
	}
	for _, target := range allowed {
		if err := lc.OpenOSExecutionSettings(ctx, target); err != nil {
			t.Fatalf("OpenOSExecutionSettings(%q) failed: %v", target, err)
		}
	}
	if len(gotTargets) != len(allowed) {
		t.Fatalf("forwarded targets = %v, want %v", gotTargets, allowed)
	}

	for _, bad := range []string{
		"", "camera", "ms-settings:windowsupdate", "https://evil.example",
		"accessibility;whoami", "ACCESSIBILITY", "microphone ", "../apps",
	} {
		if err := lc.OpenOSExecutionSettings(ctx, bad); err == nil {
			t.Fatalf("expected target %q rejected", bad)
		}
	}
}
