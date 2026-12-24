package uiclient

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
)

func TestV092ResumeExecTaskAndStageMapping(t *testing.T) {
	dir, err := os.MkdirTemp("", "dv-uic-v092-")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	peer := ipc.PeerIdentity{PID: os.Getpid(), BinaryPath: "/test/dive"}
	auth := ipc.NewAuthenticator(30 * time.Second)
	sec, err := auth.RegisterPrincipal("ui-v092", domain.RoleUI, peer)
	if err != nil {
		t.Fatalf("register principal: %v", err)
	}

	var gotReq ipc.UserIntentRequest
	sock := filepath.Join(dir, "l.sock")
	srv, err := ipc.NewServer(ipc.ServerConfig{
		SocketPath:    sock,
		Authenticator: auth,
		PeerInspector: func(_ net.Conn) (ipc.PeerIdentity, error) { return peer, nil },
		Handler: func(_ context.Context, _ ipc.VerifiedPrincipal, msgType string, payload []byte) (any, error) {
			if msgType != ipc.MsgUserIntent {
				return nil, ipc.ErrForbiddenRole
			}
			if err := json.Unmarshal(payload, &gotReq); err != nil {
				return nil, err
			}
			switch gotReq.Action {
			case "resume_exec_task":
				return ipc.UserIntentResponse{
					Mode:        "controlled_exec",
					BrokerReady: true,
					ExecTask: &ipc.ExecTaskStatusPayload{
						TaskID:          gotReq.ResumeTaskID,
						JobID:           "job-res-1",
						State:           "running",
						Stage:           "verifying\u200B",
						StepCount:       4,
						MaxSteps:        gotReq.MaxSteps,
						Summary:         "Resuming",
						CanResume:       false,
						ResumableTaskID: "",
					},
				}, nil
			case "exec_task_status":
				return ipc.UserIntentResponse{
					Mode:        "controlled_exec",
					BrokerReady: true,
					ExecTask: &ipc.ExecTaskStatusPayload{
						TaskID:          "task-paused-9",
						JobID:           gotReq.JobID,
						State:           "paused",
						Stage:           "verifying",
						StepCount:       15,
						MaxSteps:        15,
						CanResume:       true,
						ResumableTaskID: "task-paused-9\n",
					},
				}, nil
			default:
				return nil, ipc.ErrForbiddenRole
			}
		},
	})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	defer func() { _ = srv.Close() }()

	ticket := filepath.Join(dir, "ui-v092.ticket")
	if err := ipc.WriteTicketFileExclusive(ticket, ipc.Ticket{
		PrincipalID: "ui-v092",
		Role:        domain.RoleUI,
		SocketPath:  sock,
		SecretHex:   hex.EncodeToString(sec),
	}); err != nil {
		t.Fatalf("write ticket: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lc, err := DialLauncherTicket(ctx, ticket)
	if err != nil {
		t.Fatalf("DialLauncherTicket: %v", err)
	}
	defer func() { _ = lc.Close() }()

	if _, err := lc.ResumeExecTask(ctx, "   ", "continue", "follow_active", nil, 15); err == nil {
		t.Fatal("expected empty resumeTaskID rejected")
	}

	resSt, err := lc.ResumeExecTask(ctx, " task-paused-9 ", " continue safely ", " explicit_displays ", []string{"disp-1"}, 20)
	if err != nil {
		t.Fatalf("ResumeExecTask: %v", err)
	}
	if gotReq.Action != "resume_exec_task" ||
		gotReq.ResumeTaskID != "task-paused-9" ||
		gotReq.Prompt != "continue safely" ||
		gotReq.ShareMode != "explicit_displays" ||
		!slices.Equal(gotReq.DisplayIDs, []string{"disp-1"}) ||
		gotReq.MaxSteps != 20 {
		t.Fatalf("unexpected serialized ResumeExecTask request: %+v", gotReq)
	}
	if resSt.TaskID != "task-paused-9" || resSt.JobID != "job-res-1" || resSt.State != "running" || resSt.Stage != "verifying" || resSt.StepCount != 4 || resSt.MaxSteps != 20 {
		t.Fatalf("unexpected ResumeExecTask response mapping: %+v", resSt)
	}

	pollSt, err := lc.ExecTaskStatus(ctx, "job-paused-9")
	if err != nil {
		t.Fatalf("ExecTaskStatus: %v", err)
	}
	if !pollSt.CanResume || pollSt.ResumableTaskID != "task-paused-9" || pollSt.Stage != "verifying" || pollSt.State != "paused" {
		t.Fatalf("unexpected ExecTaskStatus checkpoint mapping: %+v", pollSt)
	}
}
