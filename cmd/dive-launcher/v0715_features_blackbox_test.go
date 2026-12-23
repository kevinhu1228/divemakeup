package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/broker"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/classic"
	"github.com/web-casa/divemakeup/internal/ipc"
	"github.com/web-casa/divemakeup/internal/ports"
	"github.com/web-casa/divemakeup/internal/store"
	"github.com/web-casa/divemakeup/internal/uiclient"
)

type v0715RecordedExec struct {
	mu      sync.Mutex
	actions []domain.Action
}

func (e *v0715RecordedExec) Execute(_ context.Context, act domain.Action) (domain.Outcome, error) {
	if act.Kind == domain.ActionOpenApp && strings.EqualFold(strings.TrimSpace(act.Text), "NonExistentDesktopAppXYZ") {
		return domain.OutcomeFailed, errors.New("executor: open_app \"NonExistentDesktopAppXYZ\" failed [open_app_not_found]: application not installed")
	}
	e.mu.Lock()
	cp := act
	cp.Keys = slices.Clone(act.Keys)
	e.actions = append(e.actions, cp)
	e.mu.Unlock()
	return domain.OutcomeVerified, nil
}

func (e *v0715RecordedExec) ReleaseKey(string) error    { return nil }
func (e *v0715RecordedExec) ReleaseButton(string) error { return nil }

func (e *v0715RecordedExec) snapshot() []domain.Action {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]domain.Action, len(e.actions))
	for i := range e.actions {
		out[i] = e.actions[i]
		out[i].Keys = slices.Clone(e.actions[i].Keys)
	}
	return out
}

type v0715IPCProposer struct {
	client *ipc.Client
}

func (p *v0715IPCProposer) Propose(ctx context.Context, prop domain.ActionProposal) (domain.ActionResult, error) {
	var resp ipc.ProposalResponse
	if err := p.client.Call(ctx, ipc.MsgActionProposal, ipc.ProposalRequest{Proposal: prop}, &resp); err != nil {
		out := domain.ActionResult{ActionID: prop.ActionID, Epoch: prop.Epoch, Outcome: domain.OutcomeUnknown, Reason: err.Error()}
		qCtx, qCancel := context.WithTimeout(ctx, 500*time.Millisecond)
		var ar ipc.ActionResultResponse
		qErr := p.client.Call(qCtx, ipc.MsgActionResult, ipc.ActionResultRequest{ActionID: prop.ActionID}, &ar)
		qCancel()
		if qErr == nil && ar.State == "finished" &&
			(ar.Outcome == domain.OutcomeRejected || ar.Outcome == domain.OutcomeFailed) {
			out.Outcome = ar.Outcome
			if ar.Epoch != 0 {
				out.Epoch = ar.Epoch
			}
			if strings.TrimSpace(ar.Reason) != "" {
				out.Reason = ar.Reason
			}
		}
		return out, err
	}
	return resp.Result, nil
}

type v0715StaticObs struct {
	snap domain.ObservationSnapshot
}

func (o v0715StaticObs) Displays(context.Context) ([]domain.DisplayInfo, error) { return nil, nil }
func (o v0715StaticObs) ActiveWindow(context.Context, int) (domain.WindowIdentity, error) {
	return o.snap.ActiveWindow, nil
}
func (o v0715StaticObs) Capture(_ context.Context, req ports.CaptureRequest) (domain.ObservationSnapshot, error) {
	cp := o.snap
	cp.Epoch = req.Epoch
	cp.CapturedAt = time.Now()
	return cp, nil
}

// TestV0715FeaturesBlackBox verifies AGENTS.md §6.4 across real OS subprocess & IPC boundaries:
//  1. Real short-lived `dive-runtime` subprocesses proposing hover move (`ActionMove`), reversible
//     scroll (`ActionScroll`), reversible text (`ActionText`), and irreversible click (`ActionClick`)
//     against a live `broker.NewDaemon`, proving `ActionJournal` survives clean per-task subprocess
//     exit (`RevokeMCPControlChange`) for `RoleLauncher` `ipc.MsgUndoLastAction` while preserving
//     window-pinned safety, zero plaintext leakage, and LIFO non-skip semantics.
//  2. Live IPC `classic.Engine` + HTTP `127.0.0.1` OpenAI-compat server against `broker.NewDaemon`:
//     `"open Gmail"` executes in 1 step with 0 LLM HTTP hits (`https://mail.google.com`),
//     `"[DIVE_FAST_MOVE ...]"` executes `ActionMove` with 0 LLM HTTP hits, and
//     `"open NonExistentDesktopAppXYZ"` reconciles `[open_app_not_found]` over `MsgActionResult`
//     and seamlessly falls back to the HTTP Planner instead of aborting at step 1/12.
//  3. Real `uiclient.LauncherClient` (`RoleUI` ticket) over an OS socket exercising
//     `UndoLastAction`, `PracticeApproval`, and `ResetMacOSTCCPermission`.
func TestV0715FeaturesBlackBox(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping v0.7.15 multi-binary subprocess black-box test in -short mode")
	}

	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	binDir := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	rtBin := filepath.Join(binDir, "dive-runtime"+ext)
	buildCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	buildCmd := exec.CommandContext(buildCtx, "go", "build", "-o", rtBin, "./cmd/dive-runtime")
	buildCmd.Dir = repoRoot
	buildCmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, bErr := buildCmd.CombinedOutput(); bErr != nil {
		cancel()
		t.Fatalf("build dive-runtime failed: %v\n%s", bErr, string(out))
	}
	cancel()

	resolvedRTBin := v0710CanonicalPath(t, rtBin)
	resolvedBinDir := filepath.Dir(resolvedRTBin)
	testSelfBin, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	resolvedSelfBin := v0710CanonicalPath(t, testSelfBin)

	rtDir, mkErr := os.MkdirTemp("", "dv-v0715-bb-")
	if mkErr != nil {
		t.Fatalf("mktemp: %v", mkErr)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rtDir) })
	if runtime.GOOS != "windows" && ipc.ValidateSocketPath(filepath.Join(rtDir, "b.sock")) != nil {
		_ = os.RemoveAll(rtDir)
		var fbErr error
		rtDir, fbErr = os.MkdirTemp("/tmp", "dv-v0715-bb-")
		if fbErr != nil {
			t.Fatalf("fallback mktemp: %v", fbErr)
		}
		t.Cleanup(func() { _ = os.RemoveAll(rtDir) })
	}

	dbPath := filepath.Join(rtDir, "state", "divemakeup.db")
	st, stErr := store.Open(dbPath, "")
	if stErr != nil {
		t.Fatalf("store.Open: %v", stErr)
	}
	t.Cleanup(func() { _ = st.Close() })

	const (
		sessionID    = "bb-v0715-sess"
		targetWinID  = "win-editor-v0715"
		targetWinPID = 5200
		targetWinSeq = int64(777888)
	)
	var activeWinID atomic.Value
	activeWinID.Store(targetWinID)

	sampleJPEG := makeV0710TestJPEG(t, 160, 120)
	epochs := domain.NewEpochController()
	recExec := &v0715RecordedExec{}
	sockPath := filepath.Join(rtDir, "b.sock")

	daemon, dErr := broker.NewDaemon(broker.DaemonConfig{
		SocketPath: sockPath,
		Store:      st,
		TicketDir:  filepath.Join(rtDir, "t"),
		BrokerConfig: broker.Config{
			SessionID:       sessionID,
			Epochs:          epochs,
			Ledger:          broker.NewInputLedger(sessionID, epochs.Current(), filepath.Join(rtDir, "state", "ledger.json")),
			Executor:        recExec,
			Quiet:           broker.NewQuietPeriodGuard(broker.QuietPeriodConfig{}),
			RelaxedApproval: true,
			Verifier: func(_ context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
				curWin, _ := activeWinID.Load().(string)
				return domain.ObservationSnapshot{
					ObservationID:   p.ObservationID,
					SessionID:       sessionID,
					Epoch:           epochs.Current(),
					DisplayRevision: 1,
					TargetRevision:  1,
					CapturedAt:      time.Now(),
					EncodedJPEG:     sampleJPEG,
					ActiveWindow: domain.WindowIdentity{
						WindowID:             curWin,
						PID:                  targetWinPID,
						ProcessStartUnixNano: targetWinSeq,
						AppID:                "com.apple.Safari",
						Title:                "Dive Workspace",
						Integrity:            domain.IntegrityMedium,
						Bounds:               domain.Rect{X: 0, Y: 0, Width: 1280, Height: 800},
					},
				}, nil
			},
		},
	})
	if dErr != nil {
		t.Fatalf("broker.NewDaemon: %v", dErr)
	}
	t.Cleanup(func() { _ = daemon.Close() })
	daemon.Broker().SetTakeoverMonitorHealthy(true)
	if err := daemon.Broker().SetApprovalTier(broker.ApprovalTierRelaxedSafe); err != nil {
		t.Fatalf("SetApprovalTier(relaxed_safe): %v", err)
	}
	_ = resolvedBinDir

	// Register in-process RoleLauncher peer over the live socket to issue MsgUndoLastAction.
	launcherSecret, lErr := daemon.Authenticator().RegisterPrincipalWithTTL("launcher-bb-v0715", domain.RoleLauncher, ipc.PeerIdentity{
		PID:        os.Getpid(),
		BinaryPath: resolvedSelfBin,
	}, ipc.DefaultTicketTTL)
	if lErr != nil {
		t.Fatalf("register RoleLauncher: %v", lErr)
	}
	launcherClient, lDialErr := ipc.Dial(context.Background(), sockPath, "launcher-bb-v0715", launcherSecret)
	clear(launcherSecret)
	if lDialErr != nil {
		t.Fatalf("dial RoleLauncher: %v", lDialErr)
	}
	t.Cleanup(func() { _ = launcherClient.Close() })

	runOneShotRuntimeSubprocess := func(t *testing.T, actionSeq int, act domain.Action) domain.ActionResult {
		t.Helper()
		ctx, cCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cCancel()

		principalID := fmt.Sprintf("rt-sub-%d", actionSeq)
		cmd := exec.CommandContext(ctx, resolvedRTBin, "-ticket-file", filepath.Join(rtDir, principalID+".ticket"), "-proposal-file", "-")
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatalf("stdin pipe: %v", err)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatalf("start dive-runtime subprocess: %v", err)
		}

		secret, regErr := daemon.Authenticator().RegisterPrincipalWithTTL(principalID, domain.RoleRuntime, ipc.PeerIdentity{
			PID:        cmd.Process.Pid,
			BinaryPath: resolvedRTBin,
		}, ipc.DefaultTicketTTL)
		if regErr != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("register runtime principal: %v", regErr)
		}
		tPath := filepath.Join(rtDir, principalID+".ticket")
		if wErr := ipc.WriteTicketFileExclusive(tPath, ipc.Ticket{
			PrincipalID:     principalID,
			Role:            domain.RoleRuntime,
			SocketPath:      sockPath,
			SecretHex:       hex.EncodeToString(secret),
			ExpiresAtUnixMs: time.Now().Add(ipc.DefaultTicketTTL).UTC().UnixMilli(),
		}); wErr != nil {
			clear(secret)
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("write runtime ticket: %v", wErr)
		}
		clear(secret)

		prop := domain.ActionProposal{
			SessionID:     sessionID,
			ActionID:      fmt.Sprintf("bb-act-%d", actionSeq),
			ObservationID: fmt.Sprintf("bb-obs-%d", actionSeq),
			Action:        act,
		}
		rawProp, _ := json.Marshal(prop)
		_, _ = stdin.Write(rawProp)
		_ = stdin.Close()

		if wErr := cmd.Wait(); wErr != nil {
			t.Fatalf("dive-runtime subprocess #%d failed: %v (stderr=%s)", actionSeq, wErr, stderr.String())
		}
		var res domain.ActionResult
		if uErr := json.Unmarshal(stdout.Bytes(), &res); uErr != nil {
			t.Fatalf("decode dive-runtime stdout #%d: %v (raw=%s)", actionSeq, uErr, stdout.String())
		}
		return res
	}

	t.Run("SubprocessPerTaskUndoHoverAndWindowPinBlackBox", func(t *testing.T) {
		// 1. Subprocess #1 executes reversible scroll and exits cleanly (triggering RevokeMCPControlChange).
		r1 := runOneShotRuntimeSubprocess(t, 1, domain.Action{
			Kind:           domain.ActionScroll,
			TargetWindowID: targetWinID,
			TargetPoint:    domain.Point{X: 400, Y: 300},
			DeltaY:         -360,
			Summary:        "Scroll down",
		})
		if r1.Outcome != domain.OutcomeVerified && r1.Outcome != domain.OutcomeSubmitted {
			t.Fatalf("unexpected scroll outcome: %+v", r1)
		}

		// 2. Subprocess #2 executes pure hover move (must emit Hover visual and NOT poison ActionJournal!).
		r2 := runOneShotRuntimeSubprocess(t, 2, domain.Action{
			Kind:           domain.ActionMove,
			TargetWindowID: targetWinID,
			TargetPoint:    domain.Point{X: 80, Y: 60},
			Summary:        "Hover Submit",
		})
		if r2.Outcome != domain.OutcomeVerified && r2.Outcome != domain.OutcomeSubmitted {
			t.Fatalf("unexpected hover outcome: %+v", r2)
		}
		if av := daemon.Broker().LastActionVisual(); av == nil || av.ActionKind != "move" || av.BadgeText != "Hover" {
			t.Fatalf("expected Hover visual feedback after ActionMove, got %+v", av)
		}

		// 3. RoleLauncher issues MsgUndoLastAction AFTER both dive-runtime subprocesses exited!
		var undoScroll ipc.UndoActionResponse
		if err := launcherClient.Call(context.Background(), ipc.MsgUndoLastAction, map[string]any{}, &undoScroll); err != nil {
			t.Fatalf("MsgUndoLastAction failed: %v", err)
		}
		if undoScroll.Status != "undone" || undoScroll.UndoneKind != string(domain.ActionScroll) {
			t.Fatalf("expected scroll undone across subprocess exit + hover, got %+v", undoScroll)
		}
		acts := recExec.snapshot()
		last := acts[len(acts)-1]
		if last.Kind != domain.ActionScroll || last.DeltaY != 360 {
			t.Fatalf("expected inverse +360 scroll, got %+v", last)
		}

		// 4. Subprocess #3 types text; wrong-window Undo fails closed WITHOUT losing the top entry;
		// re-focusing original window undoes cleanly with zero plaintext leakage.
		const secretTyped = "NEVER-LEAK-THIS-DRAFT-7711"
		_ = runOneShotRuntimeSubprocess(t, 3, domain.Action{
			Kind:           domain.ActionText,
			TargetWindowID: targetWinID,
			Text:           secretTyped,
			Summary:        secretTyped,
		})
		activeWinID.Store("win-other-switched")
		var wrongWinUndo ipc.UndoActionResponse
		if err := launcherClient.Call(context.Background(), ipc.MsgUndoLastAction, map[string]any{}, &wrongWinUndo); err != nil {
			t.Fatalf("wrong-window MsgUndoLastAction failed: %v", err)
		}
		if wrongWinUndo.Status != "irreversible" {
			t.Fatalf("expected wrong-window undo to fail closed, got %+v", wrongWinUndo)
		}
		// User switches back to targetWinID and says "Undo that" again -> MUST succeed!
		activeWinID.Store(targetWinID)
		var rightWinUndo ipc.UndoActionResponse
		if err := launcherClient.Call(context.Background(), ipc.MsgUndoLastAction, map[string]any{}, &rightWinUndo); err != nil {
			t.Fatalf("refocused MsgUndoLastAction failed: %v", err)
		}
		if rightWinUndo.Status != "undone" || rightWinUndo.UndoneKind != string(domain.ActionText) {
			t.Fatalf("expected refocused text undo to succeed without entry loss, got %+v", rightWinUndo)
		}
		if strings.Contains(rightWinUndo.UndoneSummary, secretTyped) || strings.Contains(rightWinUndo.Detail, secretTyped) {
			t.Fatalf("SECURITY FAILURE: raw typed text leaked in UndoActionResponse: %+v", rightWinUndo)
		}

		// 5. Subprocess #4 executes irreversible click -> Undo fails closed as irreversible.
		_ = runOneShotRuntimeSubprocess(t, 4, domain.Action{
			Kind:           domain.ActionClick,
			TargetWindowID: targetWinID,
			TargetPoint:    domain.Point{X: 80, Y: 60},
			Summary:        "Click Submit",
		})
		beforeClicks := len(recExec.snapshot())
		var clickUndo ipc.UndoActionResponse
		if err := launcherClient.Call(context.Background(), ipc.MsgUndoLastAction, map[string]any{}, &clickUndo); err != nil {
			t.Fatalf("click MsgUndoLastAction failed: %v", err)
		}
		if clickUndo.Status != "irreversible" || len(recExec.snapshot()) != beforeClicks {
			t.Fatalf("expected irreversible click undo with 0 executions, got %+v", clickUndo)
		}
	})

	t.Run("LiveIPCClassicEngineOpenGmailFastMoveAndMissingAppFallback", func(t *testing.T) {
		var plannerHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits := plannerHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if hits == 1 {
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"done\":false,\"summary\":\"Open web fallback\",\"action\":{\"kind\":\"open_url\",\"text\":\"https://workspace.example.com\"}}"}}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"done\":true,\"summary\":\"Opened web fallback\"}"}}]}`)
		}))
		defer srv.Close()

		planner, pErr := classic.NewOpenAICompatPlanner(classic.OpenAICompatConfig{
			Endpoint:              srv.URL + "/v1/chat/completions",
			AllowLANPlaintextHTTP: true,
			Model:                 "gpt-5.4-mini",
			APIKeyBytes:           []byte("test-local-key"),
		})
		if pErr != nil {
			t.Fatalf("NewOpenAICompatPlanner: %v", pErr)
		}
		defer planner.Close()

		rtSecret, regErr := daemon.Authenticator().RegisterPrincipalWithTTL("rt-ipc-eng", domain.RoleRuntime, ipc.PeerIdentity{
			PID:        os.Getpid(),
			BinaryPath: resolvedSelfBin,
		}, ipc.DefaultTicketTTL)
		if regErr != nil {
			t.Fatalf("register rt-ipc-eng: %v", regErr)
		}
		rtClient, dErr := ipc.Dial(context.Background(), sockPath, "rt-ipc-eng", rtSecret)
		clear(rtSecret)
		if dErr != nil {
			t.Fatalf("dial rt-ipc-eng: %v", dErr)
		}
		defer func() { _ = rtClient.Close() }()

		var lease ipc.LeaseResponse
		if err := rtClient.Call(context.Background(), ipc.MsgLeaseAcquire, ipc.LeaseRequest{}, &lease); err != nil {
			t.Fatalf("acquire lease: %v", err)
		}

		eng, eErr := classic.NewEngine(classic.Config{
			SessionID:     sessionID,
			PrincipalID:   "rt-ipc-eng",
			PrincipalRole: domain.RoleRuntime,
			ShareMode:     domain.ShareFollowActive,
			MaxSteps:      4,
			Observer: v0715StaticObs{snap: domain.ObservationSnapshot{
				ObservationID:   "obs-eng",
				SessionID:       sessionID,
				DisplayRevision: 1,
				TargetRevision:  1,
				EncodedJPEG:     sampleJPEG,
				ActiveWindow: domain.WindowIdentity{
					WindowID:             targetWinID,
					PID:                  targetWinPID,
					ProcessStartUnixNano: targetWinSeq,
					AppID:                "com.apple.Safari",
					Title:                "Dive Workspace",
					Integrity:            domain.IntegrityMedium,
					Bounds:               domain.Rect{X: 0, Y: 0, Width: 1280, Height: 800},
				},
			}},
			Proposer: &v0715IPCProposer{client: rtClient},
			Planner:  planner,
		})
		if eErr != nil {
			t.Fatalf("classic.NewEngine: %v", eErr)
		}

		// A. "open Gmail" -> 1 step, 0 LLM hits, open_url https://mail.google.com.
		resGmail, gErr := eng.Run(context.Background(), "task-gmail", "open Gmail", epochs.Current())
		if gErr != nil || resGmail.Status != classic.RunCompleted || plannerHits.Load() != 0 {
			t.Fatalf("open Gmail failed: res=%+v err=%v plannerHits=%d", resGmail, gErr, plannerHits.Load())
		}
		acts := recExec.snapshot()
		last := acts[len(acts)-1]
		if last.Kind != domain.ActionOpenURL || last.Text != "https://mail.google.com" {
			t.Fatalf("expected open_url https://mail.google.com, got %+v", last)
		}

		// B. "[DIVE_FAST_MOVE x=310 y=220 label=\"Save\"]" -> 1 step, 0 LLM hits, ActionMove (310,220).
		resMove, mErr := eng.Run(context.Background(), "task-fastmove", `[DIVE_FAST_MOVE x=310 y=220 label="Save"]`, epochs.Current())
		if mErr != nil || resMove.Status != classic.RunCompleted || plannerHits.Load() != 0 {
			t.Fatalf("DIVE_FAST_MOVE failed: res=%+v err=%v plannerHits=%d", resMove, mErr, plannerHits.Load())
		}
		acts = recExec.snapshot()
		last = acts[len(acts)-1]
		if last.Kind != domain.ActionMove || last.TargetPoint.X != 310 || last.TargetPoint.Y != 220 {
			t.Fatalf("expected ActionMove (310,220), got %+v", last)
		}

		// C. "open NonExistentDesktopAppXYZ" -> reconciles [open_app_not_found] over real IPC and
		// falls back to HTTP Planner, completing cleanly via https://workspace.example.com!
		resFallback, fbErr := eng.Run(context.Background(), "task-missing-app", "open NonExistentDesktopAppXYZ", epochs.Current())
		if fbErr != nil || resFallback.Status != classic.RunCompleted || plannerHits.Load() < 2 {
			t.Fatalf("missing app fallback failed: res=%+v err=%v plannerHits=%d", resFallback, fbErr, plannerHits.Load())
		}
		acts = recExec.snapshot()
		last = acts[len(acts)-1]
		if last.Kind != domain.ActionOpenURL || last.Text != "https://workspace.example.com" {
			t.Fatalf("expected planner fallback open_url https://workspace.example.com, got %+v", last)
		}
	})

	t.Run("RoleUILauncherClientSocketBlackBox", func(t *testing.T) {
		uiSock := filepath.Join(rtDir, "u.sock")
		auth := ipc.NewAuthenticator(0)
		secret, regErr := auth.RegisterPrincipalWithTTL("ui-bb-v0715", domain.RoleUI, ipc.PeerIdentity{
			PID:        os.Getpid(),
			BinaryPath: resolvedSelfBin,
		}, ipc.DefaultTicketTTL)
		if regErr != nil {
			t.Fatalf("register RoleUI: %v", regErr)
		}
		var gotTCC string
		uiSrv, sErr := ipc.NewServer(ipc.ServerConfig{
			SocketPath:    uiSock,
			Authenticator: auth,
			PeerInspector: func(net.Conn) (ipc.PeerIdentity, error) {
				return ipc.PeerIdentity{PID: os.Getpid(), BinaryPath: resolvedSelfBin}, nil
			},
			Handler: func(ctx context.Context, vp ipc.VerifiedPrincipal, msgType string, payload []byte) (any, error) {
				if vp.Role != domain.RoleUI || msgType != ipc.MsgUserIntent {
					return nil, ipc.ErrForbiddenRole
				}
				var req ipc.UserIntentRequest
				if err := json.Unmarshal(payload, &req); err != nil {
					return nil, err
				}
				switch req.Action {
				case "undo_last_action":
					var u ipc.UndoActionResponse
					if err := launcherClient.Call(ctx, ipc.MsgUndoLastAction, map[string]any{}, &u); err != nil {
						return nil, err
					}
					return ipc.UserIntentResponse{Mode: "controlled_exec", BrokerReady: true, UndoResult: &u}, nil
				case "practice_approval":
					return ipc.UserIntentResponse{Mode: "controlled_exec", Detail: "practice_approval_ready"}, nil
				case "reset_macos_tcc_permission":
					gotTCC = req.Target
					return ipc.UserIntentResponse{Mode: "controlled_exec", Detail: "ok"}, nil
				default:
					return nil, errors.New("unexpected action")
				}
			},
		})
		if sErr != nil {
			t.Fatalf("ipc.NewServer: %v", sErr)
		}
		defer func() { _ = uiSrv.Close() }()

		tPath := filepath.Join(rtDir, "ui-bb-v0715.ticket")
		if err := ipc.WriteTicketFileExclusive(tPath, ipc.Ticket{
			PrincipalID:     "ui-bb-v0715",
			Role:            domain.RoleUI,
			SocketPath:      uiSock,
			SecretHex:       hex.EncodeToString(secret),
			ExpiresAtUnixMs: time.Now().Add(ipc.DefaultTicketTTL).UTC().UnixMilli(),
		}); err != nil {
			clear(secret)
			t.Fatalf("write UI ticket: %v", err)
		}
		clear(secret)

		lc, dialErr := uiclient.DialLauncherTicket(context.Background(), tPath)
		if dialErr != nil {
			t.Fatalf("uiclient.DialLauncherTicket: %v", dialErr)
		}
		defer func() { _ = lc.Close() }()

		pState, pErr := lc.PracticeApproval(context.Background())
		if pErr != nil || pState.Detail != "practice_approval_ready" {
			t.Fatalf("PracticeApproval = (%+v, %v)", pState, pErr)
		}
		if rErr := lc.ResetMacOSTCCPermission(context.Background(), "screen_recording"); rErr != nil || gotTCC != "screen_recording" {
			t.Fatalf("ResetMacOSTCCPermission = %v (gotTCC=%q)", rErr, gotTCC)
		}
		uRes, uErr := lc.UndoLastAction(context.Background())
		if uErr != nil || uRes.Status == "" {
			t.Fatalf("UndoLastAction = (%+v, %v)", uRes, uErr)
		}
	})
}
