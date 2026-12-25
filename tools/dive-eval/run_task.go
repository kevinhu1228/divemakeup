package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/web-casa/divemakeup/internal/broker"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/classic"
	"github.com/web-casa/divemakeup/internal/eval/arena"
	"github.com/web-casa/divemakeup/internal/executor"
	"github.com/web-casa/divemakeup/internal/ipc"
	"github.com/web-casa/divemakeup/internal/platform/observe"
	"github.com/web-casa/divemakeup/internal/platform/takeover"
	"github.com/web-casa/divemakeup/internal/ports"
	"github.com/web-casa/divemakeup/internal/privacy"
	"github.com/web-casa/divemakeup/internal/store"
	"github.com/web-casa/divemakeup/internal/telemetry"
)

const evalTargetDigestHalfSizePx = 48

type runtimeStdoutEnvelope struct {
	classic.RunResult
	CostNanoUSD      int64 `json:"cost_nano_usd"`
	CostTokens       int64 `json:"cost_tokens"`
	CostPricedReqs   int64 `json:"cost_priced_reqs"`
	CostUnpricedReqs int64 `json:"cost_unpriced_reqs"`
}

func runTaskSubcommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run-task", flag.ContinueOnError)
	fs.SetOutput(stderr)
	taskID := fs.String("task-id", "", "Skydive-Arena task slug (e.g. courier, festival, desk, cups, studio)")
	runtimeBin := fs.String("runtime-bin", "", "Path to dive-runtime executable")
	configPath := fs.String("config", "", "Path to isolated Dive Makeup config.json")
	promptFile := fs.String("prompt-file", "", "Path to task goal prompt text file")
	maxSteps := fs.Int("max-steps", 15, "Maximum discrete Classic steps")
	timeout := fs.Duration("timeout", 4*time.Minute, "Wall-clock timeout for this task run")
	convMode := fs.String("conversation-mode", "", "Optional override: prefix_cache | single_turn")
	reflectMode := fs.String("reflect-mode", "", "Optional override: smart | always | off")
	maxPrefixImages := fs.Int("max-prefix-images", 0, "Optional override: 1..6")
	provider := fs.String("provider", "openai", "Classic planner protocol: openai | openai_responses | anthropic")
	endpoint := fs.String("endpoint", "", "Optional HTTPS/loopback model endpoint override")
	model := fs.String("model", "", "Optional model ID override")
	apiKeyEnv := fs.String("api-key-env", "", "Environment variable name holding API key (never pass secret on CLI)")
	approvalTierFlag := fs.String("approval-tier", "relaxed_safe", "Isolated benchmark broker tier: standard | relaxed_safe | full_auto")
	allowHeadlessVM := fs.Bool("allow-headless-vm", false, "Allow running inside a cloud/headless benchmark VM without physical /dev/input/event* hardware")
	telemetryOut := fs.String("telemetry-out", "", "Optional output path for arena.TaskTelemetry JSON")
	rawResultOut := fs.String("raw-result-out", "", "Optional output path for full redacted runtime JSON output")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	slug := strings.TrimSpace(*taskID)
	spec, ok := arena.LookupTask(slug)
	if !ok {
		fmt.Fprintf(stderr, "dive-eval run-task: unknown --task-id %q\n", slug)
		return 2
	}
	rtPath := strings.TrimSpace(*runtimeBin)
	if rtPath == "" {
		exe, err := os.Executable()
		if err == nil && exe != "" {
			ext := ""
			if runtime.GOOS == "windows" {
				ext = ".exe"
			}
			rtPath = filepath.Join(filepath.Dir(exe), "dive-runtime"+ext)
		}
	}
	absRT, err := filepath.Abs(rtPath)
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval run-task: resolve --runtime-bin: %v\n", err)
		return 2
	}
	if resolved, rErr := filepath.EvalSymlinks(absRT); rErr == nil && resolved != "" {
		absRT = resolved
	}
	if _, stErr := os.Stat(absRT); stErr != nil {
		fmt.Fprintf(stderr, "dive-eval run-task: --runtime-bin not found at %s: %v\n", absRT, stErr)
		return 2
	}

	if strings.TrimSpace(*promptFile) == "" {
		fmt.Fprintln(stderr, "dive-eval run-task: --prompt-file is required")
		return 2
	}
	promptBytes, err := os.ReadFile(*promptFile)
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval run-task: read --prompt-file: %v\n", err)
		return 1
	}
	promptText := strings.TrimSpace(string(promptBytes))
	if promptText == "" {
		fmt.Fprintln(stderr, "dive-eval run-task: empty task prompt")
		return 2
	}

	tier := broker.ApprovalTierRelaxedSafe
	switch strings.TrimSpace(*approvalTierFlag) {
	case string(broker.ApprovalTierStandard):
		tier = broker.ApprovalTierStandard
	case string(broker.ApprovalTierRelaxedSafe):
		tier = broker.ApprovalTierRelaxedSafe
	case string(broker.ApprovalTierFullAuto):
		tier = broker.ApprovalTierFullAuto
	default:
		fmt.Fprintf(stderr, "dive-eval run-task: invalid --approval-tier %q\n", *approvalTierFlag)
		return 2
	}

	// Short private directory so AF_UNIX socket path stays well under 104/108 bytes on Unix and Windows 10/11.
	baseTmp := ""
	if runtime.GOOS != "windows" {
		baseTmp = "/tmp"
	}
	workDir, err := os.MkdirTemp(baseTmp, "dv-ev-")
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval run-task: mkdir temp: %v\n", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	socketPath := filepath.Join(workDir, "b.sock")
	dbPath := filepath.Join(workDir, "eval.db")
	ledgerPath := filepath.Join(workDir, "ledger.json")
	ticketDir := filepath.Join(workDir, "t")
	if err := os.MkdirAll(ticketDir, 0o700); err != nil {
		fmt.Fprintf(stderr, "dive-eval run-task: mkdir ticket dir: %v\n", err)
		return 1
	}

	taskStore, err := store.Open(dbPath, "")
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval run-task: open store: %v\n", err)
		return 1
	}
	defer func() { _ = taskStore.Close() }()

	sourceTag, err := evalMintSourceTag()
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval run-task: %v\n", err)
		return 1
	}
	sessionID := fmt.Sprintf("eval-%s-%d", slug, time.Now().UnixNano())
	epochs := domain.NewEpochController()
	ledger := broker.NewInputLedger(sessionID, epochs.Current(), ledgerPath)
	rec := telemetry.NewRecorder(512)
	obs := observe.New(observe.Options{})
	obs.SetAllowSensitiveCapture(tier == broker.ApprovalTierFullAuto)
	defer obs.Close()
	lockObs := observe.New(observe.Options{})
	defer lockObs.Close()

	var watcher *takeover.Watcher
	var liveDaemon atomic.Pointer[broker.Daemon]

	execEngine := executor.New(executor.Options{
		SourceTag: sourceTag,
		OnAutomationState: func(active bool) {
			if watcher != nil {
				watcher.SetAutomationActive(active)
			}
		},
		IsUserMouseButtonHeld: func() bool {
			return watcher != nil && watcher.IsMouseButtonHeld()
		},
	})

	liveVerifier := func(vctx context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
		capReq := ports.CaptureRequest{
			SessionID: p.SessionID,
			Epoch:     p.Epoch,
			ShareMode: domain.ShareFollowActive,
		}
		if p.Action.DisplayID != "" {
			capReq.ShareMode = domain.SharePinnedDisplay
			capReq.AuthorizedDisplayIDs = []string{p.Action.DisplayID}
		}
		var (
			snap domain.ObservationSnapshot
			cErr error
		)
		if evalActionHasTargetPoint(p.Action) {
			snap, cErr = obs.Capture(vctx, capReq)
		} else {
			snap, cErr = obs.CaptureMetadata(vctx, capReq)
		}
		if cErr != nil {
			return domain.ObservationSnapshot{}, cErr
		}
		if snap.ObservationID == "" {
			snap.ObservationID = fmt.Sprintf("obs-%d", time.Now().UnixNano())
		}
		if p.Action.Kind == domain.ActionFocusWindow && strings.TrimSpace(p.Action.TargetWindowID) != "" {
			if targetWin, lErr := obs.LookupWindow(vctx, p.Action.TargetWindowID); lErr == nil {
				snap.FocusTargetWindow = &targetWin
			}
		}
		snap.TargetRegionDigest = evalComputeTargetDigest(p, snap)
		return snap, nil
	}

	windowLockObserver := func(wctx context.Context) (domain.ObservationSnapshot, error) {
		win, wErr := lockObs.ActiveWindow(wctx, 0)
		if wErr != nil {
			return domain.ObservationSnapshot{}, wErr
		}
		return domain.ObservationSnapshot{
			SessionID:       sessionID,
			Epoch:           epochs.Current(),
			DisplayRevision: obs.DisplayRevision(),
			TargetRevision:  obs.TargetRevision(),
			CapturedAt:      time.Now(),
			ActiveWindow:    win,
		}, nil
	}

	brokerObserver := func(bctx context.Context, includeImage bool, _ int) (domain.ObservationSnapshot, error) {
		capReq := ports.CaptureRequest{
			SessionID: sessionID,
			Epoch:     epochs.Current(),
			ShareMode: domain.ShareFollowActive,
		}
		if !includeImage {
			return obs.CaptureMetadata(bctx, capReq)
		}
		return obs.Capture(bctx, capReq)
	}

	daemon, err := broker.NewDaemon(broker.DaemonConfig{
		SocketPath:    socketPath,
		Store:         taskStore,
		AllowedBinDir: filepath.Dir(absRT),
		TicketDir:     ticketDir,
		BrokerConfig: broker.Config{
			SessionID:              sessionID,
			Epochs:                 epochs,
			Ledger:                 ledger,
			Executor:               execEngine,
			Verifier:               liveVerifier,
			WindowLockObserver:     windowLockObserver,
			ObserverFn:             brokerObserver,
			PreDispatchSettleDelay: 35 * time.Millisecond,
			PostApprovalFocusWait:  broker.DefaultPostApprovalFocusWait,
			Telemetry:              rec,
			RelaxedApproval:        tier == broker.ApprovalTierRelaxedSafe || tier == broker.ApprovalTierFullAuto,
			LockdownModeEnabled:    executor.DetectDarwinLockdownMode(),
		},
	})
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval run-task: start broker daemon: %v\n", err)
		return 1
	}
	liveDaemon.Store(daemon)
	defer func() { _ = daemon.Close() }()
	if err := daemon.Broker().SetApprovalTier(tier); err != nil {
		fmt.Fprintf(stderr, "dive-eval run-task: set approval tier: %v\n", err)
		return 1
	}
	daemon.Broker().SetSelfPIDs([]int{os.Getpid()})

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	var watcherHealthy atomic.Bool
	watcher = takeover.New(takeover.Options{
		ExpectedSourceTag: sourceTag,
		OnHealthChange: func(healthy bool) {
			watcherHealthy.Store(healthy)
			if !healthy && ctx.Err() == nil {
				fmt.Fprintln(stderr, "dive-eval run-task: takeover monitor reported unhealthy")
			}
			daemon.Broker().SetTakeoverMonitorHealthy(healthy)
		},
	})
	watcher.SetMouseMode(takeover.MouseModeCoexist)
	watcherStarted := true
	if err := watcher.Start(ctx, func(sig ports.TakeoverSignal) {
		if sig.Reason == domain.RevokeEscPause || sig.Reason == domain.RevokeEscTerminate || daemon.Broker().HasActiveWork() {
			fmt.Fprintf(stderr, "dive-eval run-task: takeover signal reason=%s detail=%s\n", sig.Reason, arena.RedactSecrets(sig.Detail))
			_ = daemon.Broker().HandleTakeover(sig.Reason, sig.Detail)
		}
	}); err != nil {
		if *allowHeadlessVM && errors.Is(err, takeover.ErrTakeoverUnsupported) {
			watcherStarted = false
			fmt.Fprintf(stderr, "dive-eval run-task: headless benchmark VM lacks physical input device (%v); continuing under --allow-headless-vm\n", err)
			daemon.Broker().SetTakeoverMonitorHealthy(true)
		} else {
			fmt.Fprintf(stderr, "dive-eval run-task: start takeover watcher: %v\n", err)
			return 1
		}
	}
	// Note: defer runs LIFO, so cancel() MUST execute before watcher.Wait()!
	if watcherStarted {
		defer func() {
			cancel()
			watcher.Wait()
		}()
	}

	// Wait up to 3s for takeover monitor heartbeat to turn healthy.
	if watcherStarted {
		deadline := time.Now().Add(3 * time.Second)
		for !watcherHealthy.Load() && time.Now().Before(deadline) {
			time.Sleep(25 * time.Millisecond)
		}
		if !watcherHealthy.Load() {
			if !*allowHeadlessVM {
				fmt.Fprintln(stderr, "dive-eval run-task: fail-closed: takeover watcher did not report healthy within 3s (pass --allow-headless-vm only inside isolated headless VMs)")
				return 1
			}
			// In synthetic headless Xvfb environments without physical XI2 pointer devices,
			// only permit proceeding when explicitly opted into --allow-headless-vm.
			daemon.Broker().SetTakeoverMonitorHealthy(true)
		}
	}

	runTaskID := fmt.Sprintf("arena-%s-%d", slug, time.Now().Unix())
	ticketPath := filepath.Join(ticketDir, "rt.ticket")

	rtArgs := []string{
		"-stdin-bootstrap",
		"-classic-task-id", runTaskID,
		"-classic-share-mode", "follow_active",
		"-classic-max-steps", strconv.Itoa(*maxSteps),
		"-classic-exclude-pid", strconv.Itoa(os.Getpid()),
	}
	if strings.TrimSpace(*configPath) != "" {
		rtArgs = append(rtArgs, "-config", strings.TrimSpace(*configPath))
	}
	if strings.TrimSpace(*convMode) != "" {
		rtArgs = append(rtArgs, "-classic-conversation-mode", strings.TrimSpace(*convMode))
	}
	if strings.TrimSpace(*reflectMode) != "" {
		rtArgs = append(rtArgs, "-classic-reflect-mode", strings.TrimSpace(*reflectMode))
	}
	if *maxPrefixImages > 0 {
		rtArgs = append(rtArgs, "-classic-max-prefix-images", strconv.Itoa(*maxPrefixImages))
	}
	if strings.TrimSpace(*provider) != "" {
		rtArgs = append(rtArgs, "-classic-provider", strings.TrimSpace(*provider))
	}
	if strings.TrimSpace(*endpoint) != "" {
		rtArgs = append(rtArgs, "-classic-endpoint", strings.TrimSpace(*endpoint))
	}
	if strings.TrimSpace(*model) != "" {
		rtArgs = append(rtArgs, "-classic-model", strings.TrimSpace(*model))
	}
	if strings.TrimSpace(*apiKeyEnv) != "" {
		rtArgs = append(rtArgs, "-classic-api-key-env", strings.TrimSpace(*apiKeyEnv))
	}

	cmd := exec.CommandContext(ctx, absRT, rtArgs...)
	cmd.Env = os.Environ()
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		fmt.Fprintf(stderr, "dive-eval run-task: stdin pipe: %v\n", err)
		return 1
	}
	var stdoutBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	stderrPR, stderrPW := io.Pipe()
	cmd.Stderr = stderrPW

	var (
		stepMu        sync.Mutex
		stepLatencies []float64
		lastStepStart time.Time
		lastStepNum   int
	)
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		sc := bufio.NewScanner(stderrPR)
		for sc.Scan() {
			line := arena.RedactSecrets(sc.Text())
			fmt.Fprintln(stderr, line)
			if strings.HasPrefix(line, "DIVE_PROGRESS:") {
				var evt struct {
					Stage string `json:"stage"`
					Step  int    `json:"step"`
				}
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "DIVE_PROGRESS:")), &evt) == nil && evt.Step > 0 {
					now := time.Now()
					stepMu.Lock()
					if evt.Step != lastStepNum {
						if lastStepNum > 0 && !lastStepStart.IsZero() {
							stepLatencies = append(stepLatencies, float64(now.Sub(lastStepStart).Milliseconds()))
						}
						lastStepNum = evt.Step
						lastStepStart = now
					}
					stepMu.Unlock()
				}
			}
		}
	}()

	startWall := time.Now()
	if err := cmd.Start(); err != nil {
		_ = stderrPW.Close()
		fmt.Fprintf(stderr, "dive-eval run-task: start dive-runtime: %v\n", err)
		return 1
	}

	if err := daemon.ProvisionTicket("eval-runtime", domain.RoleRuntime, ipc.PeerIdentity{
		BinaryPath: absRT,
		PID:        cmd.Process.Pid,
	}, ticketPath); err != nil {
		_ = stdinPipe.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = stderrPW.Close()
		<-stderrDone
		fmt.Fprintf(stderr, "dive-eval run-task: provision ticket: %v\n", err)
		return 1
	}

	bootPayload, _ := json.Marshal(struct {
		TicketPath string `json:"ticket_path"`
		Prompt     string `json:"prompt"`
		MaxSteps   int    `json:"max_steps"`
	}{
		TicketPath: ticketPath,
		Prompt:     promptText,
		MaxSteps:   *maxSteps,
	})
	_, _ = stdinPipe.Write(append(bootPayload, '\n'))
	_ = stdinPipe.Close()

	runErr := cmd.Wait()
	wallDur := time.Since(startWall)
	_ = stderrPW.Close()
	<-stderrDone

	stepMu.Lock()
	if lastStepNum > 0 && !lastStepStart.IsZero() {
		stepLatencies = append(stepLatencies, float64(time.Since(lastStepStart).Milliseconds()))
	}
	latCopy := append([]float64(nil), stepLatencies...)
	stepMu.Unlock()

	var env runtimeStdoutEnvelope
	var hasCacheKnownPromptTokens bool
	rawOut := bytes.TrimSpace(stdoutBuf.Bytes())
	if len(rawOut) > 0 {
		if idx := bytes.LastIndexByte(rawOut, '\n'); idx >= 0 {
			rawOut = bytes.TrimSpace(rawOut[idx+1:])
		}
		_ = json.Unmarshal(rawOut, &env)
		var probe struct {
			Metrics *struct {
				CacheKnownPromptTokens *int64 `json:"cache_known_prompt_tokens"`
			} `json:"metrics"`
		}
		if json.Unmarshal(rawOut, &probe) == nil && probe.Metrics != nil && probe.Metrics.CacheKnownPromptTokens != nil {
			hasCacheKnownPromptTokens = true
		}
	}

	sanitizeRuntimeEnvelope(&env)
	if strings.TrimSpace(*rawResultOut) != "" {
		_ = writeJSONFile(*rawResultOut, env)
	}

	p50, p95 := computeLatencyPercentiles(latCopy, float64(wallDur.Milliseconds()), env.StepsRun)
	var tel arena.TaskTelemetry
	tel.TaskID = spec.ID
	tel.TaskCode = spec.Code
	tel.StepsRun = env.StepsRun
	tel.StepLatencyP50MS = p50
	tel.StepLatencyP95MS = p95

	if m := env.Metrics; m != nil {
		tel.CacheReadInputTokens = m.CachedReadTokens
		tel.CacheCreationInputTokens = m.CacheCreationTokens
		var basePrompt int64
		if hasCacheKnownPromptTokens {
			if m.CacheCallsKnown > 0 {
				basePrompt = m.CacheKnownPromptTokens
			}
		} else if m.CacheUsageKnown {
			basePrompt = m.PromptTokens
		}
		uncached := max(basePrompt-m.CachedReadTokens-m.CacheCreationTokens, 0)
		tel.UncachedInputTokens = uncached
		tel.CacheUsageKnown = m.CacheUsageKnown
		tel.ReflectorCalls = m.ReflectorCalls
		tel.ReflectorDoneRejections = m.ReflectorDoneRejections
		tel.PrefixCompactions = m.PrefixCompactions
		tel.Notes = arena.RedactSecrets(fmt.Sprintf(
			"status=%s wall_ms=%d wire_img_bytes=%d unique_imgs=%d prompt_tok=%d out_tok=%d cost_nano_usd=%d",
			env.Status, wallDur.Milliseconds(), m.TotalImageBytesSent, m.UniqueImagesSent, m.PromptTokens, m.OutputTokens, env.CostNanoUSD,
		))
	} else {
		tel.Notes = arena.RedactSecrets(fmt.Sprintf("status=%s wall_ms=%d cost_tok=%d cost_nano_usd=%d",
			env.Status, wallDur.Milliseconds(), env.CostTokens, env.CostNanoUSD))
	}

	if strings.TrimSpace(*telemetryOut) != "" {
		if wErr := writeJSONFile(*telemetryOut, tel); wErr != nil {
			fmt.Fprintf(stderr, "dive-eval run-task: write --telemetry-out: %v\n", wErr)
			return 1
		}
	}

	summaryEnc := json.NewEncoder(stdout)
	_ = summaryEnc.Encode(tel)
	if runErr != nil && env.Status == "" {
		fmt.Fprintf(stderr, "dive-eval run-task: dive-runtime exited with error: %v\n", runErr)
		return 1
	}
	return 0
}

func redactEvalText(s string) string {
	return telemetry.RedactPatterns(arena.RedactSecrets(s))
}

func sanitizeRuntimeEnvelope(env *runtimeStdoutEnvelope) {
	if env == nil {
		return
	}
	env.Summary = redactEvalText(env.Summary)
	env.Detail = redactEvalText(env.Detail)
	env.ClarifyQuestion = redactEvalText(env.ClarifyQuestion)
	for i := range env.Transcript {
		env.Transcript[i].Summary = redactEvalText(env.Transcript[i].Summary)
	}
	env.Checkpoint.TaskID = redactEvalText(env.Checkpoint.TaskID)
	env.Checkpoint.Prompt = redactEvalText(env.Checkpoint.Prompt)
	env.Checkpoint.AntiRepeatAdvisory = redactEvalText(env.Checkpoint.AntiRepeatAdvisory)
	env.Checkpoint.LastUnchangedActionKey = redactEvalText(env.Checkpoint.LastUnchangedActionKey)
	env.Checkpoint.LastOpenedBrowser = redactEvalText(env.Checkpoint.LastOpenedBrowser)
	for i := range env.Checkpoint.Transcript {
		env.Checkpoint.Transcript[i].Summary = redactEvalText(env.Checkpoint.Transcript[i].Summary)
	}
}

func computeLatencyPercentiles(samples []float64, totalWallMS float64, stepsRun int) (float64, float64) {
	if len(samples) == 0 {
		if stepsRun <= 0 {
			return totalWallMS, totalWallMS
		}
		avg := totalWallMS / float64(stepsRun)
		return avg, avg
	}
	cp := append([]float64(nil), samples...)
	sort.Float64s(cp)
	pct := func(q float64) float64 {
		if len(cp) == 1 {
			return cp[0]
		}
		pos := q * float64(len(cp)-1)
		lo := int(pos)
		hi := lo + 1
		if hi >= len(cp) {
			return cp[len(cp)-1]
		}
		frac := pos - float64(lo)
		return cp[lo]*(1-frac) + cp[hi]*frac
	}
	return pct(0.50), pct(0.95)
}

func evalMintSourceTag() (uint64, error) {
	var b [8]byte
	for i := 0; i < 8; i++ {
		if _, err := rand.Read(b[:]); err != nil {
			return 0, err
		}
		if runtime.GOOS == "windows" {
			u31 := binary.LittleEndian.Uint32(b[:4]) & 0x7FFFFFFF
			if u31 != 0 {
				return uint64(u31), nil
			}
			continue
		}
		if tag := binary.LittleEndian.Uint64(b[:]); tag != 0 {
			return tag, nil
		}
	}
	return 1, nil
}

func evalActionHasTargetPoint(act domain.Action) bool {
	switch act.Kind {
	case domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick,
		domain.ActionDrag, domain.ActionMove:
		return act.TargetPoint.Valid()
	default:
		return false
	}
}

func evalPointInBounds(pt domain.Point, b image.Rectangle) bool {
	return pt.X >= float64(b.Min.X) && pt.X < float64(b.Max.X) &&
		pt.Y >= float64(b.Min.Y) && pt.Y < float64(b.Max.Y)
}

func evalResolveTargetPoint(p domain.ActionProposal, snap domain.ObservationSnapshot, bounds image.Rectangle) (domain.Point, string, bool) {
	physicalSpace := domain.DesktopUsesPhysicalCoords(runtime.GOOS)
	pt := p.Action.TargetPoint
	if !pt.Valid() {
		return domain.Point{}, "", false
	}
	if len(snap.Layout.Tiles) > 0 {
		if snap.Layout.Validate() != nil {
			return domain.Point{}, "", false
		}
		if d := strings.TrimSpace(p.Action.DisplayID); d != "" {
			for _, tile := range snap.Layout.Tiles {
				if tile.DisplayID != d {
					continue
				}
				if !tile.ContainsDesktopPoint(pt, physicalSpace) {
					return domain.Point{}, "", false
				}
				mapped, err := snap.Layout.MapDesktopPointToModel(d, pt, physicalSpace)
				if err == nil && evalPointInBounds(mapped, bounds) {
					return mapped, d, true
				}
				return domain.Point{}, "", false
			}
			return domain.Point{}, "", false
		}
		for _, tile := range snap.Layout.Tiles {
			if !tile.ContainsDesktopPoint(pt, physicalSpace) {
				continue
			}
			mapped, err := snap.Layout.MapDesktopPointToModel(tile.DisplayID, pt, physicalSpace)
			if err == nil && evalPointInBounds(mapped, bounds) {
				return mapped, tile.DisplayID, true
			}
		}
		return domain.Point{}, "", false
	}
	if evalPointInBounds(pt, bounds) {
		return pt, strings.TrimSpace(p.Action.DisplayID), true
	}
	return domain.Point{}, "", false
}

func evalComputeTargetDigest(p domain.ActionProposal, snap domain.ObservationSnapshot) string {
	if evalActionHasTargetPoint(p.Action) {
		if len(snap.EncodedJPEG) > 0 {
			if img, err := jpeg.Decode(bytes.NewReader(snap.EncodedJPEG)); err == nil && img != nil {
				if targetPx, displayID, ok := evalResolveTargetPoint(p, snap, img.Bounds()); ok {
					if dig := privacy.ComputeScopedTargetDigest(img, displayID, snap.ActiveWindow, snap.TargetRevision, targetPx, evalTargetDigestHalfSizePx); dig != "" {
						return dig
					}
				}
			}
		}
		return broker.ComputeFrameDigest(snap.EncodedJPEG)
	}
	w := snap.ActiveWindow
	raw := fmt.Sprintf("win-struct:v1|disp=%d|wid=%s|pid=%d|pstart=%d|app=%s|bounds=%v",
		snap.DisplayRevision, w.WindowID, w.PID, w.ProcessStartUnixNano, w.AppID, w.Bounds)
	sum := sha256.Sum256([]byte(raw))
	return "sha256:" + hex.EncodeToString(sum[:])
}
