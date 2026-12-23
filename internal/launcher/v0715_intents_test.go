package launcher

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
)

func TestV0715UserIntentsUndoTCCAndPracticeApproval(t *testing.T) {
	uiVP := ipc.VerifiedPrincipal{
		PrincipalID: "ui-1",
		Role:        domain.RoleUI,
		InstanceGen: 1,
	}

	t.Run("undo_without_active_broker_returns_empty", func(t *testing.T) {
		o := &Orchestrator{mode: "tutor", approvalTier: "standard"}
		raw, _ := json.Marshal(ipc.UserIntentRequest{Action: "undo_last_action"})
		res, err := o.handleControlIPC(context.Background(), uiVP, ipc.MsgUserIntent, raw)
		if err != nil {
			t.Fatalf("undo_last_action failed: %v", err)
		}
		resp := res.(ipc.UserIntentResponse)
		if resp.UndoResult == nil || resp.UndoResult.Status != "empty" {
			t.Fatalf("expected empty UndoResult when broker inactive, got %+v", resp.UndoResult)
		}
	})

	t.Run("undo_forwards_to_live_broker_ipc", func(t *testing.T) {
		sockDir, err := os.MkdirTemp("", "dv-lu715-*")
		if err != nil {
			t.Fatalf("MkdirTemp: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
		sock := filepath.Join(sockDir, "b.sock")
		auth := ipc.NewAuthenticator(0)
		secret, err := auth.RegisterPrincipal("launcher-1", domain.RoleLauncher, ipc.PeerIdentity{
			PID:        100,
			BinaryPath: "/bin/fake",
		})
		if err != nil {
			t.Fatalf("RegisterPrincipal: %v", err)
		}
		var sawUndo bool
		srv, err := ipc.NewServer(ipc.ServerConfig{
			SocketPath:    sock,
			Authenticator: auth,
			PeerInspector: func(net.Conn) (ipc.PeerIdentity, error) {
				return ipc.PeerIdentity{PID: 100, BinaryPath: "/bin/fake"}, nil
			},
			Handler: func(_ context.Context, vp ipc.VerifiedPrincipal, msgType string, _ []byte) (any, error) {
				if vp.Role == domain.RoleLauncher && msgType == ipc.MsgUndoLastAction {
					sawUndo = true
					return ipc.UndoActionResponse{
						Status:        "undone",
						UndoneKind:    "scroll",
						UndoneSummary: "Scroll down",
					}, nil
				}
				return nil, ipc.ErrForbiddenRole
			},
		})
		if err != nil {
			t.Fatalf("NewServer: %v", err)
		}
		defer func() { _ = srv.Close() }()

		client, err := ipc.Dial(context.Background(), sock, "launcher-1", secret)
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		defer func() { _ = client.Close() }()

		o := &Orchestrator{
			mode:         "controlled_exec",
			approvalTier: "standard",
			brokerClient: client,
		}
		raw, _ := json.Marshal(ipc.UserIntentRequest{Action: "undo_last_action"})
		res, err := o.handleControlIPC(context.Background(), uiVP, ipc.MsgUserIntent, raw)
		if err != nil {
			t.Fatalf("undo_last_action failed: %v", err)
		}
		resp := res.(ipc.UserIntentResponse)
		if !sawUndo || resp.UndoResult == nil || resp.UndoResult.Status != "undone" || resp.UndoResult.UndoneKind != "scroll" {
			t.Fatalf("unexpected forwarded undo result: saw=%v resp=%+v", sawUndo, resp)
		}
	})

	t.Run("reset_macos_tcc_permission_validation_and_runner", func(t *testing.T) {
		var gotArgs [][]string
		o := &Orchestrator{
			mode:         "tutor",
			approvalTier: "standard",
			tccResetRunner: func(_ context.Context, args []string) error {
				gotArgs = append(gotArgs, slices.Clone(args))
				return nil
			},
		}
		badRaw, _ := json.Marshal(ipc.UserIntentRequest{Action: "reset_macos_tcc_permission", Target: "microphone"})
		if _, err := o.handleControlIPC(context.Background(), uiVP, ipc.MsgUserIntent, badRaw); err == nil {
			t.Fatal("expected unsupported TCC target to fail")
		}
		for _, tc := range []struct {
			target  string
			service string
		}{
			{"accessibility", "Accessibility"},
			{"screen_recording", "ScreenCapture"},
		} {
			raw, _ := json.Marshal(ipc.UserIntentRequest{Action: "reset_macos_tcc_permission", Target: tc.target})
			res, err := o.handleControlIPC(context.Background(), uiVP, ipc.MsgUserIntent, raw)
			if err != nil {
				t.Fatalf("reset_macos_tcc_permission(%s) failed: %v", tc.target, err)
			}
			resp := res.(ipc.UserIntentResponse)
			if runtime.GOOS == "darwin" {
				if len(gotArgs) == 0 || !slices.Equal(gotArgs[len(gotArgs)-1], []string{"reset", tc.service, "com.webcasa.divemakeup"}) {
					t.Fatalf("unexpected tccutil args: %v", gotArgs)
				}
			} else if resp.Detail == "" {
				t.Fatalf("expected non-empty unsupported detail on %s", runtime.GOOS)
			}
		}
	})

	t.Run("practice_approval_no_mutation", func(t *testing.T) {
		o := &Orchestrator{mode: "tutor", approvalTier: "standard"}
		raw, _ := json.Marshal(ipc.UserIntentRequest{Action: "practice_approval"})
		res, err := o.handleControlIPC(context.Background(), uiVP, ipc.MsgUserIntent, raw)
		if err != nil {
			t.Fatalf("practice_approval failed: %v", err)
		}
		resp := res.(ipc.UserIntentResponse)
		if resp.Detail != "practice_approval_ready" || resp.Mode != "tutor" {
			t.Fatalf("unexpected practice_approval response: %+v", resp)
		}
	})
}
