package launcher

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/web-casa/divemakeup/internal/buildflags"
	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
	"github.com/web-casa/divemakeup/internal/platform"
	"github.com/web-casa/divemakeup/internal/telemetry"
)

// Version is stamped at release build time via -ldflags "-X github.com/web-casa/divemakeup/internal/launcher.Version=...".
var Version = "0.9.2"

const (
	defaultControlHeartbeat = 5 * time.Second
	brokerDialTimeout       = 8 * time.Second
	execReadyTimeout        = 10 * time.Second
	gracefulExitTimeout     = 5 * time.Second
	defaultChildStopGrace   = 5 * time.Second
	supervisorExitTimeout   = 6 * time.Second
)

// SiblingBinaries stores verified, non-symlink canonical paths to Dive Makeup's 6 sibling binaries.
type SiblingBinaries struct {
	Dir        string
	Dive       string
	Broker     string
	Approval   string
	Supervisor string
	Runtime    string
	MCP        string
}

func sameLauncherDir(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

type boundedStderrCapture struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func newBoundedStderrCapture(maxBytes int) *boundedStderrCapture {
	return &boundedStderrCapture{max: maxBytes}
}

func (b *boundedStderrCapture) Write(p []byte) (int, error) {
	b.mu.Lock()
	if rem := b.max - len(b.buf); rem > 0 {
		if len(p) <= rem {
			b.buf = append(b.buf, p...)
		} else {
			b.buf = append(b.buf, p[:rem]...)
		}
	}
	b.mu.Unlock()
	return len(p), nil
}

func (b *boundedStderrCapture) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// classifyBrokerExitCause translates dive-broker stderr diagnostics into a safe, secret-free
// structured reason token so dive UI displays accurate bilingual guidance instead of swallowing
// the failure cause (Audit P0-9).
func classifyBrokerExitCause(stderrText string) string {
	low := strings.ToLower(stderrText)
	switch {
	case strings.Contains(low, "macos_input_monitoring_required"):
		return "macos_input_monitoring_required"
	case strings.Contains(low, "macos_accessibility_required"):
		return "macos_accessibility_required"
	case strings.Contains(low, "os_execution_permission_required") || strings.Contains(low, "permission denied") || strings.Contains(low, "tap permission"):
		return "os_execution_permission_required"
	case strings.Contains(low, "store locked") || strings.Contains(low, "database is locked") || strings.Contains(low, "another instance"):
		return "store_locked"
	case strings.Contains(low, "reparse") || strings.Contains(low, "unsafe db path") || strings.Contains(low, "symlink"):
		return "unsafe_db_path"
	default:
		return ""
	}
}

func binName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func randHex12() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// DiscoverSiblingBinaries resolves and verifies sibling binaries inside binDir, rejecting symlinks
// or paths escaping binDir (Codex P0-2 & P1-06).
func DiscoverSiblingBinaries(binDir string) (SiblingBinaries, error) {
	if strings.TrimSpace(binDir) == "" {
		exe, err := os.Executable()
		if err != nil {
			return SiblingBinaries{}, fmt.Errorf("launcher: resolve executable: %w", err)
		}
		if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && resolved != "" {
			exe = resolved
		}
		binDir = filepath.Dir(exe)
	}
	resolvedDir, err := filepath.EvalSymlinks(binDir)
	if err != nil {
		return SiblingBinaries{}, fmt.Errorf("launcher: resolve binary directory: %w", err)
	}
	resolvedDir = filepath.Clean(resolvedDir)

	verify := func(base string) (string, error) {
		p := filepath.Join(resolvedDir, binName(base))
		fi, err := os.Lstat(p)
		if err != nil {
			return "", fmt.Errorf("launcher: missing sibling binary %s: %w", binName(base), err)
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return "", fmt.Errorf("launcher: sibling binary %s must be a regular non-symlink file", binName(base))
		}
		canon, err := filepath.EvalSymlinks(p)
		if err != nil {
			return "", fmt.Errorf("launcher: canonicalize sibling binary %s: %w", binName(base), err)
		}
		canon = filepath.Clean(canon)
		if !sameLauncherDir(filepath.Dir(canon), resolvedDir) {
			return "", fmt.Errorf("launcher: sibling binary %s escapes trusted directory", binName(base))
		}
		return canon, nil
	}

	var out SiblingBinaries
	out.Dir = resolvedDir
	if out.Dive, err = verify("dive"); err != nil {
		return SiblingBinaries{}, err
	}
	if out.Broker, err = verify("dive-broker"); err != nil {
		return SiblingBinaries{}, err
	}
	if out.Approval, err = verify("dive-approval"); err != nil {
		return SiblingBinaries{}, err
	}
	if out.Supervisor, err = verify("dive-supervisor"); err != nil {
		return SiblingBinaries{}, err
	}
	if out.Runtime, err = verify("dive-runtime"); err != nil {
		return SiblingBinaries{}, err
	}
	if out.MCP, err = verify("dive-mcp"); err != nil {
		return SiblingBinaries{}, err
	}
	return out, nil
}

// Config configures the zero-MyGo dive-launcher process orchestrator (ADR-0004).
type Config struct {
	BinDir                   string
	LauncherBinary           string
	ConfigPath               string
	RuntimeDir               string
	StateDir                 string
	IsolateStateInRuntimeDir bool
	SessionID                string
	RequireHealthyTakeover   bool
	PeerInspector            func(conn net.Conn) (ipc.PeerIdentity, error)
	Logger                   *slog.Logger
}

// ExecutionStatus reports the sanitized state of the controlled-execution plane.
type ExecutionStatus struct {
	Mode         string
	BrokerReady  bool
	ApprovalPID  int
	ApprovalTier string
	Epoch        uint64
}

type managedProc struct {
	cmd  *exec.Cmd
	done chan error
}

func startManaged(cmd *exec.Cmd) (*managedProc, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	mp := &managedProc{
		cmd:  cmd,
		done: make(chan error, 1),
	}
	go func() {
		mp.done <- cmd.Wait()
		close(mp.done)
	}()
	return mp, nil
}

func (mp *managedProc) pid() int {
	if mp == nil || mp.cmd == nil || mp.cmd.Process == nil {
		return 0
	}
	return mp.cmd.Process.Pid
}

func (mp *managedProc) waitTimeout(d time.Duration) (bool, error) {
	if mp == nil {
		return true, nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case err, ok := <-mp.done:
		if !ok {
			return true, nil
		}
		return true, err
	case <-timer.C:
		return false, nil
	}
}

func (mp *managedProc) stopBounded(grace time.Duration) {
	if mp == nil || mp.cmd == nil || mp.cmd.Process == nil {
		return
	}
	if grace <= 0 {
		grace = defaultChildStopGrace
	}
	if exited, _ := mp.waitTimeout(25 * time.Millisecond); exited {
		return
	}
	if err := sendGracefulStop(mp.cmd.Process); err == nil {
		if exited, _ := mp.waitTimeout(grace); exited {
			return
		}
	}
	_ = mp.cmd.Process.Kill()
	_, _ = mp.waitTimeout(2 * time.Second)
}

// Orchestrator coordinates the strictly isolated Dive Makeup multi-process topology (ADR-0004):
//   - Default startup launches ONLY read-only cmd/dive (zero broker/approval/supervisor, zero write permissions).
//   - Explicit user consent launches dive-broker (via inherited stdin bootstrap pipe),
//     dive-supervisor (NOT in Windows Job Object), and persistent cmd/dive-approval.
//   - All Enable/Disable/Close lifecycle transitions are strictly serialized under opMu + generation (Codex P1-07).
type Orchestrator struct {
	cfg           Config
	bins          SiblingBinaries
	launcherBin   string
	runtimeDir    string
	ownRuntimeDir bool
	stateDir      string
	controlSocket string
	brokerSocket  string
	dbPath        string
	logger        *slog.Logger
	guard         *ChildGuard
	controlAuth   *ipc.Authenticator
	controlSrv    *ipc.Server
	localLLM      *LocalLLMManager
	localSTT      *LocalSTTManager
	cliBridgeHostState
	ticketSeq      atomic.Uint64
	uiPrincipalSeq atomic.Uint64

	// opMu strictly serializes EnableExecution / DisableExecution / Close transactions (Codex P1-07).
	opMu sync.Mutex
	// tierMu serializes set_approval_tier hot-switches against the live broker and pendingTier.
	// Lock ordering: opMu -> tierMu -> mu (never hold mu while acquiring tierMu or doing IPC).
	tierMu sync.Mutex

	mu                       sync.Mutex
	closed                   bool
	closeCompleted           bool
	mode                     string // "tutor" | "starting" | "controlled_exec" | "stopping" | "failed"
	approvalTier             string
	pendingTier              string
	autoStarting             bool
	autoStartCancel          context.CancelFunc
	autoStartWG              sync.WaitGroup
	transitionGen            uint64
	configPath               string
	activeSession            string
	uiProc                   *managedProc
	uiPID                    int
	brokerProc               *managedProc
	brokerClient             *ipc.Client
	brokerHBCancel           context.CancelFunc
	approvalProc             *managedProc
	supervisorProc           *managedProc
	mcpProcs                 map[*managedProc]struct{}
	activeExecJob            *activeExecJob
	lastExecTask             execTaskSnapshot
	lastErr                  string
	lastErrCode              string
	tccResetRunner           func(ctx context.Context, args []string) error
	durableUnfinishedTasksFn func(ctx context.Context) ([]string, error)
}

type activeExecJob struct {
	jobID              string
	ownerID            string
	sourceResumeTaskID string
	gen                uint64
	mp                 *managedProc
	cancelCh           chan struct{}
	cancelOnce         sync.Once
	cancelFlag         atomic.Bool
	done               chan struct{}
	doneOnce           sync.Once
}

func (j *activeExecJob) markCancelled() {
	j.cancelFlag.Store(true)
	j.cancelOnce.Do(func() { close(j.cancelCh) })
}

func (j *activeExecJob) markDone() {
	j.doneOnce.Do(func() { close(j.done) })
}

type execTaskSnapshot struct {
	taskID           string
	jobID            string
	ownerID          string
	state            string
	stage            string
	stepCount        int
	maxSteps         int
	summary          string
	clarifyQuestion  string
	detail           string
	canResume        bool
	resumableTaskID  string
	costNanoUSD      int64
	costTokens       int64
	costPricedReqs   int64
	costUnpricedReqs int64
	updatedAtUnixMs  int64
}

func (s execTaskSnapshot) toPayload() *ipc.ExecTaskStatusPayload {
	return &ipc.ExecTaskStatusPayload{
		TaskID:           s.taskID,
		JobID:            s.jobID,
		State:            s.state,
		Stage:            s.stage,
		StepCount:        s.stepCount,
		MaxSteps:         s.maxSteps,
		Summary:          s.summary,
		ClarifyQuestion:  s.clarifyQuestion,
		Detail:           s.detail,
		CanResume:        s.canResume,
		ResumableTaskID:  s.resumableTaskID,
		CostNanoUSD:      s.costNanoUSD,
		CostTokens:       s.costTokens,
		CostPricedReqs:   s.costPricedReqs,
		CostUnpricedReqs: s.costUnpricedReqs,
		UpdatedAtUnixMs:  s.updatedAtUnixMs,
	}
}

func sanitizeLauncherText(raw string, maxBytes int) string {
	clean := telemetry.RedactString(strings.ToValidUTF8(strings.TrimSpace(raw), ""))
	var b strings.Builder
	for _, r := range clean {
		if r == '\r' || r == '\n' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	norm := strings.Join(strings.Fields(b.String()), " ")
	if maxBytes <= 0 || len(norm) <= maxBytes {
		return norm
	}
	cut := 0
	for idx, r := range norm {
		if idx+len(string(r)) > maxBytes {
			break
		}
		cut = idx + len(string(r))
	}
	return norm[:cut]
}

// New creates an Orchestrator, validates sibling binaries, provisions a short owner-only 0700
// runtime directory (guaranteed <= 96-byte AF_UNIX socket paths on macOS & Windows), and prepares
// the local RoleUI control server.
func New(cfg Config) (*Orchestrator, error) {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(platform.NewSafeStderrWriter(os.Stderr), nil))
	}
	bins, err := DiscoverSiblingBinaries(cfg.BinDir)
	if err != nil {
		return nil, err
	}
	launcherBin := strings.TrimSpace(cfg.LauncherBinary)
	if launcherBin == "" {
		exe, exeErr := os.Executable()
		if exeErr != nil {
			return nil, fmt.Errorf("launcher: resolve own executable: %w", exeErr)
		}
		launcherBin = exe
	}
	if resolved, rErr := filepath.EvalSymlinks(launcherBin); rErr == nil && resolved != "" {
		launcherBin = resolved
	}
	launcherBin = filepath.Clean(launcherBin)

	rtDir := strings.TrimSpace(cfg.RuntimeDir)
	ownRT := false
	if rtDir == "" {
		var mErr error
		rtDir, mErr = createShortRuntimeDir()
		if mErr != nil {
			return nil, mErr
		}
		ownRT = true
	} else {
		if err := os.MkdirAll(rtDir, 0o700); err != nil {
			return nil, fmt.Errorf("launcher: mkdir runtime dir: %w", err)
		}
	}
	_ = os.Chmod(rtDir, 0o700)

	controlSock := filepath.Join(rtDir, "l.sock")
	brokerSock := filepath.Join(rtDir, "b.sock")
	if err := ipc.ValidateSocketPath(controlSock); err != nil {
		if ownRT {
			_ = os.RemoveAll(rtDir)
		}
		return nil, fmt.Errorf("launcher: control socket path invalid: %w", err)
	}
	if err := ipc.ValidateSocketPath(brokerSock); err != nil {
		if ownRT {
			_ = os.RemoveAll(rtDir)
		}
		return nil, fmt.Errorf("launcher: broker socket path invalid: %w", err)
	}

	// Codex P2-06: Never fall back durable StateDir to ephemeral runtimeDir unless explicitly
	// requested for isolated concurrent --mcp-stdio sessions.
	// On Windows, let dive-broker's store.Open create/harden stateDir ACLs rather than pre-creating with default ACLs.
	stateDir := strings.TrimSpace(cfg.StateDir)
	if stateDir == "" && cfg.IsolateStateInRuntimeDir {
		stateDir = filepath.Join(rtDir, "state")
	}
	if stateDir == "" {
		cfgDir, uErr := os.UserConfigDir()
		if uErr != nil || strings.TrimSpace(cfgDir) == "" {
			if ownRT {
				_ = os.RemoveAll(rtDir)
			}
			return nil, fmt.Errorf("launcher: cannot resolve durable user config directory: %w", uErr)
		}
		stateDir = filepath.Join(cfgDir, "DiveMakeup", "state")
	}
	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			if ownRT {
				_ = os.RemoveAll(rtDir)
			}
			return nil, fmt.Errorf("launcher: mkdir state dir: %w", err)
		}
	}

	guard, err := newChildGuard()
	if err != nil {
		if ownRT {
			_ = os.RemoveAll(rtDir)
		}
		return nil, err
	}

	o := &Orchestrator{
		cfg:           cfg,
		configPath:    strings.TrimSpace(cfg.ConfigPath),
		bins:          bins,
		launcherBin:   launcherBin,
		runtimeDir:    rtDir,
		ownRuntimeDir: ownRT,
		stateDir:      stateDir,
		controlSocket: controlSock,
		brokerSocket:  brokerSock,
		dbPath:        filepath.Join(stateDir, "divemakeup.db"),
		logger:        logger,
		guard:         guard,
		controlAuth:   ipc.NewAuthenticator(30 * time.Second),
		localLLM:      NewLocalLLMManager(bins.Dir, filepath.Join(stateDir, "local-llm"), guard, logger),
		localSTT:      NewLocalSTTManager(filepath.Join(stateDir, "local-stt"), guard, logger),
		mode:          "tutor",
		approvalTier:  string(config.ApprovalPolicyStandard),
		mcpProcs:      make(map[*managedProc]struct{}),
	}
	o.localLLM.SetLauncherBinary(launcherBin)

	srv, err := ipc.NewServer(ipc.ServerConfig{
		SocketPath:    controlSock,
		Authenticator: o.controlAuth,
		PeerInspector: cfg.PeerInspector,
		Handler:       o.handleControlIPC,
		OnDisconnect: func(vp ipc.VerifiedPrincipal) {
			o.controlAuth.RevokePrincipal(vp.PrincipalID)
			if vp.Role == domain.RoleUI {
				o.handleControlUIDisconnect(vp.PrincipalID)
			}
		},
	})
	if err != nil {
		_ = guard.Close()
		if ownRT {
			_ = os.RemoveAll(rtDir)
		}
		return nil, fmt.Errorf("launcher: start control IPC server: %w", err)
	}
	o.controlSrv = srv
	return o, nil
}

// Binaries returns the verified sibling executable paths.
func (o *Orchestrator) Binaries() SiblingBinaries { return o.bins }

// ControlSocketPath returns dive-launcher's local RoleUI control socket path.
func (o *Orchestrator) ControlSocketPath() string { return o.controlSocket }

func (o *Orchestrator) launcherExePath() string {
	if p := strings.TrimSpace(o.launcherBin); p != "" {
		return p
	}
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && resolved != "" {
			return filepath.Clean(resolved)
		}
		return filepath.Clean(exe)
	}
	return ""
}

// BrokerSocketPath returns the short socket path used when dive-broker is active.
func (o *Orchestrator) BrokerSocketPath() string { return o.brokerSocket }

// Mode reports the current launcher mode ("tutor", "starting", "controlled_exec", "stopping", or "failed").
func (o *Orchestrator) Mode() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.mode
}

// ProvisionControlUITicket registers a verified RoleUI process instance on the launcher control server
// and writes an exclusive 0600 one-shot ticket file with a 30s server-side TTL.
func (o *Orchestrator) ProvisionControlUITicket(pid int, uiBinary string) (string, error) {
	if pid <= 0 {
		return "", errors.New("launcher: valid UI pid required")
	}
	if strings.TrimSpace(uiBinary) == "" {
		uiBinary = o.bins.Dive
	}
	if resolved, err := filepath.EvalSymlinks(uiBinary); err == nil && resolved != "" {
		uiBinary = filepath.Clean(resolved)
	}
	principalID := fmt.Sprintf("ui-ctrl-%d", o.uiPrincipalSeq.Add(1))
	secret, err := o.controlAuth.RegisterPrincipalWithTTL(principalID, domain.RoleUI, ipc.PeerIdentity{
		PID:        pid,
		BinaryPath: uiBinary,
	}, ipc.DefaultTicketTTL)
	if err != nil {
		return "", err
	}
	defer clear(secret)

	tPath := filepath.Join(o.runtimeDir, fmt.Sprintf("ctrl-%d.ticket", o.ticketSeq.Add(1)))
	if err := ipc.WriteTicketFileExclusive(tPath, ipc.Ticket{
		PrincipalID:     principalID,
		Role:            domain.RoleUI,
		SocketPath:      o.controlSocket,
		SecretHex:       hex.EncodeToString(secret),
		ExpiresAtUnixMs: time.Now().Add(ipc.DefaultTicketTTL).UTC().UnixMilli(),
	}); err != nil {
		o.controlAuth.RevokePrincipal(principalID)
		return "", err
	}
	return tPath, nil
}

func extractConfigPathFromArgs(args []string) string {
	for i := 0; i < len(args); i++ {
		a := strings.TrimSpace(args[i])
		if a == "-config" || a == "--config" {
			if i+1 < len(args) {
				return strings.TrimSpace(args[i+1])
			}
			return ""
		}
		if strings.HasPrefix(a, "-config=") {
			return strings.TrimSpace(strings.TrimPrefix(a, "-config="))
		}
		if strings.HasPrefix(a, "--config=") {
			return strings.TrimSpace(strings.TrimPrefix(a, "--config="))
		}
	}
	return ""
}

func formatExcludePIDsArg(pids ...int) string {
	out := make([]string, 0, len(pids))
	seen := make(map[int]struct{}, len(pids))
	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		if _, exists := seen[pid]; exists {
			continue
		}
		seen[pid] = struct{}{}
		out = append(out, strconv.Itoa(pid))
	}
	return strings.Join(out, ",")
}

// StartTutorUI spawns ONLY the read-only cmd/dive desktop binary and delivers its one-shot
// RoleUI control ticket via an atomic non-secret pointer file (zero secrets in argv/env).
func (o *Orchestrator) StartTutorUI(uiArgs []string) (*managedProc, error) {
	if cfgFromArgs := extractConfigPathFromArgs(uiArgs); cfgFromArgs != "" {
		o.mu.Lock()
		if o.configPath == "" {
			o.configPath = cfgFromArgs
		}
		o.mu.Unlock()
	}
	// Re-verify sibling binaries right before spawn (Codex P1-06).
	bins, err := DiscoverSiblingBinaries(o.bins.Dir)
	if err != nil {
		return nil, err
	}
	ptrPath := filepath.Join(o.runtimeDir, fmt.Sprintf("ui-%d.ptr", o.ticketSeq.Add(1)))
	args := make([]string, 0, len(uiArgs)+2)
	args = append(args, "-launcher-ticket-pointer", ptrPath)
	args = append(args, uiArgs...)

	cmd := exec.Command(bins.Dive, args...)
	env := replaceOrAppendEnv(os.Environ(), config.LocalLLMTokenFileEnv, o.localLLM.TokenFilePath())
	if desktopHint := resolveLinuxDesktopFileHint(env); desktopHint != "" {
		env = replaceOrAppendEnv(env, "BAMF_DESKTOP_FILE_HINT", desktopHint)
	}
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = platform.NewSafeStderrWriter(os.Stderr)
	mp, err := startManaged(cmd)
	if err != nil {
		return nil, fmt.Errorf("launcher: start dive UI: %w", err)
	}
	pid := mp.pid()
	if err := o.guard.Attach(pid); err != nil {
		mp.stopBounded(2 * time.Second)
		return nil, fmt.Errorf("launcher: attach dive UI to process guard failed: %w", err)
	}

	ticketPath, err := o.ProvisionControlUITicket(pid, bins.Dive)
	if err != nil {
		mp.stopBounded(2 * time.Second)
		return nil, err
	}
	if err := ipc.WriteTicketPointerExclusive(ptrPath, ticketPath); err != nil {
		_ = os.Remove(ticketPath)
		mp.stopBounded(2 * time.Second)
		return nil, err
	}

	o.mu.Lock()
	o.uiProc = mp
	o.uiPID = pid
	o.mu.Unlock()
	o.logger.Info("launched read-only Tutor UI (dive)", "pid", pid)
	return mp, nil
}

func normalizeExecApprovalTier(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(config.ApprovalPolicyFullAuto):
		return string(config.ApprovalPolicyFullAuto), nil
	case string(config.ApprovalPolicyRelaxedSafe):
		return string(config.ApprovalPolicyRelaxedSafe), nil
	case string(config.ApprovalPolicyStandard):
		return string(config.ApprovalPolicyStandard), nil
	case string(config.ApprovalPolicyStrict):
		return string(config.ApprovalPolicyStrict), nil
	default:
		return "", fmt.Errorf("launcher: unsupported approval tier %q (allowed: full_auto, relaxed_safe, standard, strict)", raw)
	}
}

func (o *Orchestrator) configuredUILang() string {
	o.mu.Lock()
	cfgPath := strings.TrimSpace(o.configPath)
	o.mu.Unlock()
	cs, err := config.NewStore(cfgPath)
	if err != nil {
		return ""
	}
	res, err := cs.Load()
	if err != nil {
		return ""
	}
	norm := config.NormalizeLanguageCode(res.Config.UI.Language)
	if norm == "" || norm == "system" || norm == "auto" {
		return ""
	}
	return norm
}

func (o *Orchestrator) configuredPlannerRuntimeArgs() (conversationMode, reflectMode string, maxPrefixImages int) {
	conversationMode = config.PlannerConversationPrefixCache
	reflectMode = config.PlannerReflectSmart
	maxPrefixImages = config.DefaultPlannerMaxInPrefixImages

	o.mu.Lock()
	cfgPath := strings.TrimSpace(o.configPath)
	o.mu.Unlock()
	cs, err := config.NewStore(cfgPath)
	if err != nil {
		return conversationMode, reflectMode, maxPrefixImages
	}
	if _, statErr := os.Stat(cs.Path()); statErr != nil {
		return conversationMode, reflectMode, maxPrefixImages
	}
	res, err := cs.Load()
	if err != nil {
		return conversationMode, reflectMode, maxPrefixImages
	}
	return res.Config.Planner.EffectiveConversationMode(),
		res.Config.Planner.EffectiveReflectMode(),
		res.Config.Planner.EffectiveMaxInPrefixImages()
}

func buildExecTaskArgs(
	params execTaskLaunchParams,
	customConfigPath, uiLang, conversationMode, reflectMode string,
	maxPrefixImages int,
	exclCSV string,
) []string {
	args := []string{
		"-stdin-bootstrap",
		"-classic-task-id", params.taskID,
		"-classic-share-mode", params.shareMode,
		"-classic-max-steps", strconv.Itoa(params.maxSteps),
	}
	if strings.TrimSpace(conversationMode) != "" {
		args = append(args, "-classic-conversation-mode", strings.TrimSpace(conversationMode))
	}
	if strings.TrimSpace(reflectMode) != "" {
		args = append(args, "-classic-reflect-mode", strings.TrimSpace(reflectMode))
	}
	if maxPrefixImages > 0 {
		args = append(args, "-classic-max-prefix-images", strconv.Itoa(maxPrefixImages))
	}
	if params.resumeCheckpointPath != "" {
		args = append(args, "-classic-resume-checkpoint", params.resumeCheckpointPath)
	}
	if customConfigPath != "" {
		args = append(args, "-config", customConfigPath)
	}
	if strings.TrimSpace(uiLang) != "" {
		args = append(args, "-classic-ui-lang", strings.TrimSpace(uiLang))
	}
	if len(params.displayIDs) > 0 {
		args = append(args, "-classic-display-ids", strings.Join(params.displayIDs, ","))
	}
	if exclCSV != "" {
		args = append(args, "-classic-exclude-pids", exclCSV)
	}
	return args
}

// RunUI starts cmd/dive in read-only Tutor mode, optionally enables controlled execution if
// initialConsent is explicitly true, and waits until either cmd/dive exits or ctx is cancelled.
func (o *Orchestrator) RunUI(ctx context.Context, uiArgs []string, initialConsent bool) error {
	return o.RunUIWithOptions(ctx, uiArgs, initialConsent, "")
}

// RunUIWithOptions starts cmd/dive in read-only Tutor mode, validating and storing initialTier
// even when initialConsent is false. When initialConsent is true on a build that supports
// controlled execution, autoStarting and initialTier are published BEFORE StartTutorUI so the
// UI's first Status() call observes "starting" immediately. Invalid/forbidden tiers fail closed
// and leave the launcher in read-only Tutor mode with the safe "standard" tier.
func (o *Orchestrator) RunUIWithOptions(ctx context.Context, uiArgs []string, initialConsent bool, initialTier string) error {
	tier := string(config.ApprovalPolicyStandard)
	tierOK := true
	if strings.TrimSpace(initialTier) != "" {
		normTier, normErr := normalizeExecApprovalTier(initialTier)
		if normErr != nil {
			o.logger.Warn("invalid initial approval tier; staying in read-only tutor mode", "err", normErr)
			tierOK = false
		} else {
			tier = normTier
		}
	}

	shouldAutoStart := initialConsent && tierOK && !buildflags.DisableControlledExecution
	var (
		autoCtx    context.Context
		autoCancel context.CancelFunc
	)
	o.mu.Lock()
	if !o.closed {
		o.approvalTier = tier
		if shouldAutoStart {
			autoCtx, autoCancel = context.WithCancel(ctx)
			o.autoStarting = true
			o.autoStartCancel = autoCancel
		}
	} else {
		shouldAutoStart = false
	}
	o.mu.Unlock()

	uiProc, err := o.StartTutorUI(uiArgs)
	if err != nil {
		if autoCancel != nil {
			o.mu.Lock()
			o.autoStarting = false
			o.autoStartCancel = nil
			o.mu.Unlock()
			autoCancel()
		}
		return err
	}
	if shouldAutoStart {
		o.mu.Lock()
		if o.closed || o.autoStartCancel == nil {
			o.autoStarting = false
			o.autoStartCancel = nil
			o.mu.Unlock()
			if autoCancel != nil {
				autoCancel()
			}
		} else {
			o.autoStartWG.Add(1)
			o.mu.Unlock()
			go func() {
				defer o.autoStartWG.Done()
				defer func() {
					autoCancel()
					o.mu.Lock()
					o.autoStarting = false
					o.autoStartCancel = nil
					o.mu.Unlock()
				}()
				if _, err := o.EnableExecutionWithTier(autoCtx, true, tier); err != nil {
					o.logger.Warn("initial execution plane startup failed; staying in read-only tutor mode", "err", err)
				}
			}()
		}
	}
	select {
	case <-ctx.Done():
		return o.Close(context.Background())
	case waitErr := <-uiProc.done:
		closeErr := o.Close(context.Background())
		if waitErr != nil {
			return waitErr
		}
		return closeErr
	}
}

// EnableExecution starts the controlled-execution plane (dive-broker via inherited stdin pipe
// bootstrap, dive-supervisor outside Windows Job Object, and persistent cmd/dive-approval)
// ONLY when consentAck is explicitly true (ADR-0004 fail-closed, serialized under opMu — Codex P1-07).
func (o *Orchestrator) EnableExecution(ctx context.Context, consentAck bool) (ExecutionStatus, error) {
	if buildflags.DisableControlledExecution {
		return ExecutionStatus{Mode: "tutor"}, errors.New("launcher: controlled execution is disabled on this build")
	}
	if !consentAck {
		return ExecutionStatus{Mode: "tutor"}, errors.New("launcher: explicit user consent required to enable controlled execution")
	}

	o.opMu.Lock()
	defer o.opMu.Unlock()
	o.mu.Lock()
	tier := o.approvalTier
	o.mu.Unlock()
	if strings.TrimSpace(tier) == "" {
		tier = string(config.ApprovalPolicyStandard)
	}
	return o.enableExecutionLocked(ctx, tier)
}

// EnableExecutionWithTier starts the controlled-execution plane with an explicitly validated
// approval tier ("relaxed_safe", "standard", or "strict").
func (o *Orchestrator) EnableExecutionWithTier(ctx context.Context, consentAck bool, tier string) (ExecutionStatus, error) {
	if buildflags.DisableControlledExecution {
		return ExecutionStatus{Mode: "tutor"}, errors.New("launcher: controlled execution is disabled on this build")
	}
	if !consentAck {
		return ExecutionStatus{Mode: "tutor"}, errors.New("launcher: explicit user consent required to enable controlled execution")
	}
	normTier, err := normalizeExecApprovalTier(tier)
	if err != nil {
		return ExecutionStatus{Mode: "tutor"}, err
	}

	o.opMu.Lock()
	defer o.opMu.Unlock()
	return o.enableExecutionLocked(ctx, normTier)
}

func (o *Orchestrator) enableExecutionLocked(ctx context.Context, tier string) (ExecutionStatus, error) {
	if buildflags.DisableControlledExecution {
		return ExecutionStatus{Mode: "tutor"}, errors.New("launcher: controlled execution is disabled on this build")
	}
	normTier, err := normalizeExecApprovalTier(tier)
	if err != nil {
		return ExecutionStatus{Mode: "tutor"}, err
	}
	if err := ctx.Err(); err != nil {
		return ExecutionStatus{Mode: "tutor"}, err
	}
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return ExecutionStatus{Mode: "tutor"}, errors.New("launcher: orchestrator closed")
	}
	if o.mode == "failed" {
		errMsg := o.lastErr
		o.mu.Unlock()
		return ExecutionStatus{Mode: "failed"}, fmt.Errorf("launcher: execution plane locked after unconfirmed cleanup (%s)", errMsg)
	}
	if o.mode == "controlled_exec" && o.brokerClient != nil {
		bc := o.brokerClient
		appPID := o.approvalProc.pid()
		activeTier := o.approvalTier
		if activeTier == "" {
			activeTier = string(config.ApprovalPolicyStandard)
		}
		o.mu.Unlock()
		// Always push/confirm normTier against the live broker because dive-approval may mutate
		// the broker mode externally (e.g. standard -> full_auto -> read_only) without updating o.approvalTier.
		o.tierMu.Lock()
		confirmedTier, swErr := o.setLiveBrokerTier(ctx, bc, normTier)
		o.tierMu.Unlock()
		if swErr != nil {
			return ExecutionStatus{
				Mode:         "controlled_exec",
				BrokerReady:  true,
				ApprovalPID:  appPID,
				ApprovalTier: activeTier,
			}, swErr
		}
		return ExecutionStatus{
			Mode:         "controlled_exec",
			BrokerReady:  true,
			ApprovalPID:  appPID,
			ApprovalTier: confirmedTier,
		}, nil
	}
	o.transitionGen++
	myGen := o.transitionGen
	o.mode = "starting"
	o.autoStarting = false
	o.lastErrCode = ""
	o.mu.Unlock()

	// Codex P1-06: Re-verify all sibling binaries immediately prior to spawning privileged helpers!
	bins, err := DiscoverSiblingBinaries(o.bins.Dir)
	if err != nil {
		o.setModeIfGen(myGen, "tutor", "", "")
		return ExecutionStatus{Mode: "tutor"}, err
	}

	// Codex P1-14: Fresh unpredictable session ID + session-scoped ledger file so old supervisors
	// can NEVER interfere with or delete a newer session's ledger snapshot!
	sessSuffix, err := randHex12()
	if err != nil {
		o.setModeIfGen(myGen, "tutor", "", "")
		return ExecutionStatus{Mode: "tutor"}, fmt.Errorf("launcher: CSPRNG session ID: %w", err)
	}
	sessionID := "dive-" + sessSuffix
	if strings.TrimSpace(o.cfg.SessionID) != "" {
		sessionID = o.cfg.SessionID + "-" + sessSuffix[:8]
	}
	ledgerPath := filepath.Join(o.stateDir, fmt.Sprintf("ledger-%s.json", sessionID))

	// Clean any stale broker socket or tickets before starting fresh broker.
	_ = os.Remove(o.brokerSocket)
	_ = os.RemoveAll(filepath.Join(o.runtimeDir, "t"))

	// 1. Mint 32-byte CSPRNG launcher bootstrap secret (passed strictly via inherited stdin pipe, NEVER on disk!).
	bootSecret := make([]byte, 32)
	if _, err := rand.Read(bootSecret); err != nil {
		o.setModeIfGen(myGen, "tutor", "", "")
		return ExecutionStatus{Mode: "tutor"}, fmt.Errorf("launcher: mint bootstrap secret: %w", err)
	}
	defer clear(bootSecret)

	launcherPrincipalID := fmt.Sprintf("launcher-%d-%s", os.Getpid(), sessSuffix[:8])
	o.mu.Lock()
	brokerCustomCfg := strings.TrimSpace(o.configPath)
	o.mu.Unlock()
	brokerArgs := []string{
		"-smoke=false",
		"-serve",
		"-socket", o.brokerSocket,
		"-db", o.dbPath,
		"-session", sessionID,
		"-ledger-snapshot", ledgerPath,
		"-approval-tier", normTier,
		"-launcher-stdin-bootstrap",
	}
	if brokerCustomCfg != "" {
		brokerArgs = append(brokerArgs, "-config", brokerCustomCfg)
	}
	uiLang := o.configuredUILang()
	brokerCmd := exec.Command(bins.Broker, brokerArgs...)
	brokerEnv := replaceOrAppendEnv(os.Environ(), config.LocalLLMTokenFileEnv, o.localLLM.TokenFilePath())
	if uiLang != "" {
		brokerEnv = replaceOrAppendEnv(brokerEnv, "DIVE_LANG", uiLang)
	}
	brokerCmd.Env = brokerEnv
	configureBackgroundCmd(brokerCmd)
	brokerStderr := newBoundedStderrCapture(4096)
	brokerCmd.Stderr = io.MultiWriter(platform.NewSafeStderrWriter(os.Stderr), brokerStderr)
	stdinPipe, err := brokerCmd.StdinPipe()
	if err != nil {
		o.setModeIfGen(myGen, "tutor", "", "")
		return ExecutionStatus{Mode: "tutor"}, fmt.Errorf("launcher: create broker stdin pipe: %w", err)
	}
	brokerMP, err := startManaged(brokerCmd)
	if err != nil {
		_ = stdinPipe.Close()
		o.setModeIfGen(myGen, "tutor", "", "")
		return ExecutionStatus{Mode: "tutor"}, fmt.Errorf("launcher: start dive-broker: %w", err)
	}

	var localBC *ipc.Client
	var localHBCancel context.CancelFunc
	var localAppMP *managedProc
	var localSupMP *managedProc

	// Scoped local rollback touches ONLY processes created in this failed transaction (Codex P1-07).
	rollbackLocal := func(cause error) (ExecutionStatus, error) {
		if localHBCancel != nil {
			localHBCancel()
		}
		if localBC != nil {
			sdCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = localBC.Call(sdCtx, ipc.MsgBrokerShutdown, ipc.BrokerShutdownRequest{Reason: "startup rollback"}, nil)
			cancel()
			_ = localBC.Close()
		}
		if brokerMP != nil {
			brokerMP.stopBounded(defaultChildStopGrace)
		}
		if localAppMP != nil {
			localAppMP.stopBounded(defaultChildStopGrace)
		}
		if localSupMP != nil {
			if exited, _ := localSupMP.waitTimeout(2 * time.Second); !exited {
				localSupMP.stopBounded(defaultChildStopGrace)
			}
		}
		_ = os.RemoveAll(filepath.Join(o.runtimeDir, "t"))
		_ = os.Remove(o.brokerSocket)
		errCode := classifyBrokerExitCause(brokerStderr.String())
		if errCode != "" && cause != nil && !strings.Contains(strings.ToLower(cause.Error()), errCode) {
			cause = fmt.Errorf("%w (%s)", cause, errCode)
		}
		o.setModeIfGen(myGen, "tutor", "", errCode)
		return ExecutionStatus{Mode: "tutor"}, cause
	}

	o.mu.Lock()
	bootUIPID := o.uiPID
	o.mu.Unlock()
	bootPayload := ipc.LauncherBootstrap{
		PrincipalID:    launcherPrincipalID,
		LauncherPID:    os.Getpid(),
		UIPID:          bootUIPID,
		LauncherBinary: o.launcherBin,
		SecretHex:      hex.EncodeToString(bootSecret),
		IssuedAtUnixMs: time.Now().UTC().UnixMilli(),
	}
	wErr := ipc.WriteBootstrapToWriter(stdinPipe, bootPayload)
	bootPayload.SecretHex = ""
	cErr := stdinPipe.Close()
	if wErr != nil || cErr != nil {
		return rollbackLocal(fmt.Errorf("launcher: write broker bootstrap pipe: %w", errors.Join(wErr, cErr)))
	}

	// 2. Dial dive-broker with bounded retry until socket is bound and mutually authenticated.
	dialCtx, dialCancel := context.WithTimeout(ctx, brokerDialTimeout)
	defer dialCancel()
	brokerClient, err := o.dialBrokerWithRetry(dialCtx, brokerMP, brokerStderr, launcherPrincipalID, bootSecret)
	if err != nil {
		return rollbackLocal(err)
	}
	localBC = brokerClient
	hbCtx, hbCancel := context.WithCancel(context.Background())
	localHBCancel = hbCancel
	brokerClient.StartHeartbeat(hbCtx, defaultControlHeartbeat)

	provisionLocal := func(role domain.PrincipalRole, pid int, binPath string) (ipc.ProvisionPeerResponse, error) {
		pCtx, pCancel := context.WithTimeout(ctx, 5*time.Second)
		defer pCancel()
		var resp ipc.ProvisionPeerResponse
		if err := brokerClient.Call(pCtx, ipc.MsgProvisionPeer, ipc.ProvisionPeerRequest{
			Role:       role,
			PID:        pid,
			BinaryPath: binPath,
		}, &resp); err != nil {
			return ipc.ProvisionPeerResponse{}, err
		}
		return resp, nil
	}

	// 3. Spawn dive-supervisor (crash-recovery watchdog — intentionally NOT attached to Windows Job Object!).
	supCmd := exec.Command(bins.Supervisor,
		"-ledger-snapshot", ledgerPath,
		"-session-id", sessionID,
		"-ticket-stdin",
	)
	configureBackgroundCmd(supCmd)
	supCmd.Stderr = platform.NewSafeStderrWriter(os.Stderr)
	supStdin, err := supCmd.StdinPipe()
	if err != nil {
		return rollbackLocal(fmt.Errorf("launcher: supervisor stdin pipe: %w", err))
	}
	supMP, err := startManaged(supCmd)
	if err != nil {
		_ = supStdin.Close()
		return rollbackLocal(fmt.Errorf("launcher: start dive-supervisor: %w", err))
	}
	localSupMP = supMP

	supProv, err := provisionLocal(domain.RoleSupervisor, supMP.pid(), bins.Supervisor)
	if err != nil {
		_ = supStdin.Close()
		return rollbackLocal(fmt.Errorf("launcher: provision supervisor peer: %w", err))
	}
	_, wErr = io.WriteString(supStdin, supProv.TicketPath+"\n")
	cErr = supStdin.Close()
	if wErr != nil || cErr != nil {
		return rollbackLocal(fmt.Errorf("launcher: deliver supervisor ticket path: %w", errors.Join(wErr, cErr)))
	}

	// 4. Spawn persistent isolated cmd/dive-approval (MUST attach to ChildGuard on Windows; Codex P1-17).
	appCmd := exec.Command(bins.Approval, "-ticket-stdin")
	if uiLang != "" {
		appCmd.Env = replaceOrAppendEnv(os.Environ(), "DIVE_LANG", uiLang)
	}
	appCmd.Stderr = platform.NewSafeStderrWriter(os.Stderr)
	appStdin, err := appCmd.StdinPipe()
	if err != nil {
		return rollbackLocal(fmt.Errorf("launcher: approval stdin pipe: %w", err))
	}
	appMP, err := startManaged(appCmd)
	if err != nil {
		_ = appStdin.Close()
		return rollbackLocal(fmt.Errorf("launcher: start dive-approval: %w", err))
	}
	localAppMP = appMP
	if err := o.guard.Attach(appMP.pid()); err != nil {
		_ = appStdin.Close()
		return rollbackLocal(fmt.Errorf("launcher: attach dive-approval to process guard failed: %w", err))
	}

	appProv, err := provisionLocal(domain.RoleApproval, appMP.pid(), bins.Approval)
	if err != nil {
		_ = appStdin.Close()
		return rollbackLocal(fmt.Errorf("launcher: provision approval peer: %w", err))
	}
	_, wErr = io.WriteString(appStdin, appProv.TicketPath+"\n")
	cErr = appStdin.Close()
	if wErr != nil || cErr != nil {
		return rollbackLocal(fmt.Errorf("launcher: deliver approval ticket path: %w", errors.Join(wErr, cErr)))
	}

	// 5. Wait until broker confirms RoleApproval, RoleSupervisor, !Draining, and MonitorHealthy (Codex P1-09).
	readyCtx, readyCancel := context.WithTimeout(ctx, execReadyTimeout)
	defer readyCancel()
	status, err := o.waitForExecutionReady(readyCtx, brokerClient, brokerMP, appMP, supMP, brokerStderr)
	if err != nil {
		return rollbackLocal(err)
	}

	// Apply any approval tier changes requested while startup was in flight before exposing controlled_exec.
	appliedTier := normTier
	const maxPendingTierApplies = 16
	var committed bool
	for range maxPendingTierApplies {
		o.mu.Lock()
		pending := o.pendingTier
		if pending == "" {
			o.activeSession = sessionID
			o.brokerProc = brokerMP
			o.brokerClient = brokerClient
			o.brokerHBCancel = hbCancel
			o.approvalProc = appMP
			o.supervisorProc = supMP
			o.approvalTier = appliedTier
			o.pendingTier = ""
			o.lastErr = ""
			o.lastErrCode = ""
			o.mode = "controlled_exec"
			o.mu.Unlock()
			committed = true
			break
		}
		o.pendingTier = ""
		o.mu.Unlock()

		if pending == appliedTier {
			continue
		}
		o.mu.Lock()
		reqUIPID := o.uiPID
		o.mu.Unlock()
		o.tierMu.Lock()
		callCtx, callCancel := context.WithTimeout(ctx, 5*time.Second)
		var resp ipc.SetApprovalTierResponse
		callErr := brokerClient.Call(callCtx, ipc.MsgSetApprovalTier, ipc.SetApprovalTierRequest{Tier: pending, UIPID: reqUIPID}, &resp)
		callCancel()
		o.tierMu.Unlock()
		if callErr != nil {
			return rollbackLocal(fmt.Errorf("launcher: apply pending approval tier %q: %w", pending, callErr))
		}
		confirmedTier, normErr := normalizeExecApprovalTier(resp.Tier)
		if normErr != nil {
			return rollbackLocal(fmt.Errorf("launcher: broker returned invalid pending approval tier confirmation: %w", normErr))
		}
		appliedTier = confirmedTier
	}
	if !committed {
		return rollbackLocal(errors.New("launcher: exceeded pending approval tier updates during startup"))
	}

	// Codex P1-10: Monitor liveness of all mandatory execution children; if any dies unexpectedly,
	// immediately tear down the execution plane for myGen so the UI never believes exec is live.
	go o.watchExecutionChildren(myGen, brokerClient, brokerMP, appMP, supMP)

	o.logger.Info("controlled execution plane ready",
		"session", sessionID,
		"broker_pid", brokerMP.pid(),
		"approval_pid", appMP.pid(),
		"supervisor_pid", supMP.pid(),
		"approval_tier", appliedTier,
		"epoch", status.Epoch,
	)
	return ExecutionStatus{
		Mode:         "controlled_exec",
		BrokerReady:  true,
		ApprovalPID:  appMP.pid(),
		ApprovalTier: appliedTier,
		Epoch:        status.Epoch,
	}, nil
}

func (o *Orchestrator) setModeIfGen(gen uint64, mode, errMsg, errCode string) {
	o.mu.Lock()
	if o.transitionGen == gen {
		if o.pendingTier != "" {
			o.approvalTier = o.pendingTier
			o.pendingTier = ""
		}
		o.mode = mode
		o.lastErr = errMsg
		o.lastErrCode = errCode
	}
	o.mu.Unlock()
}

func (o *Orchestrator) reconcileBrokerTier(bc *ipc.Client) {
	if bc == nil {
		return
	}
	stCtx, stCancel := context.WithTimeout(context.Background(), 2*time.Second)
	var st ipc.BrokerStatusResponse
	stErr := bc.Call(stCtx, ipc.MsgBrokerStatus, nil, &st)
	stCancel()
	if stErr != nil {
		return
	}
	if actualTier, normErr := normalizeExecApprovalTier(st.ApprovalTier); normErr == nil {
		o.mu.Lock()
		if o.brokerClient == bc {
			o.approvalTier = actualTier
		}
		o.mu.Unlock()
	}
}

func (o *Orchestrator) setLiveBrokerTier(ctx context.Context, bc *ipc.Client, tier string) (string, error) {
	o.mu.Lock()
	reqUIPID := o.uiPID
	o.mu.Unlock()
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	var resp ipc.SetApprovalTierResponse
	callErr := bc.Call(callCtx, ipc.MsgSetApprovalTier, ipc.SetApprovalTierRequest{Tier: tier, UIPID: reqUIPID}, &resp)
	cancel()
	if callErr != nil {
		o.reconcileBrokerTier(bc)
		return "", fmt.Errorf("launcher: update broker approval tier: %w", callErr)
	}
	confirmedTier, normErr := normalizeExecApprovalTier(resp.Tier)
	if normErr != nil {
		o.reconcileBrokerTier(bc)
		return "", fmt.Errorf("launcher: broker returned invalid approval tier confirmation: %w", normErr)
	}
	o.mu.Lock()
	if o.brokerClient == bc {
		o.approvalTier = confirmedTier
	}
	o.mu.Unlock()
	return confirmedTier, nil
}

func (o *Orchestrator) watchExecutionChildren(gen uint64, bc *ipc.Client, brokerMP, appMP, supMP *managedProc) {
	var reason string
	select {
	case <-bc.Done():
		reason = "broker IPC connection dropped unexpectedly"
	case <-brokerMP.done:
		reason = "dive-broker process exited unexpectedly"
	case <-appMP.done:
		reason = "dive-approval process exited unexpectedly"
	case <-supMP.done:
		reason = "dive-supervisor watchdog exited unexpectedly"
	}

	o.mu.Lock()
	stillCurrent := o.transitionGen == gen && o.mode == "controlled_exec" && !o.closed
	o.mu.Unlock()
	if !stillCurrent {
		return
	}
	o.logger.Warn("critical controlled-execution child terminated; revoking execution plane fail-closed", "reason", reason)
	_ = o.disableExecutionIfGen(context.Background(), gen, reason)
}

func (o *Orchestrator) dialBrokerWithRetry(ctx context.Context, brokerMP *managedProc, brokerStderr *boundedStderrCapture, principalID string, secret []byte) (*ipc.Client, error) {
	var lastErr error
	for {
		c, err := ipc.Dial(ctx, o.brokerSocket, principalID, secret)
		if err == nil {
			// Verify mutual server authentication immediately via MsgBrokerStatus.
			var st ipc.BrokerStatusResponse
			if sErr := c.Call(ctx, ipc.MsgBrokerStatus, nil, &st); sErr == nil {
				return c, nil
			} else {
				_ = c.Close()
				lastErr = sErr
			}
		} else {
			lastErr = err
		}
		select {
		case exitErr := <-brokerMP.done:
			if brokerStderr != nil {
				if cause := classifyBrokerExitCause(brokerStderr.String()); cause != "" {
					return nil, fmt.Errorf("launcher: dive-broker exited during startup (%s): %v", cause, exitErr)
				}
			}
			return nil, fmt.Errorf("launcher: dive-broker exited during startup: %v (last dial err: %v)", exitErr, lastErr)
		case <-ctx.Done():
			return nil, fmt.Errorf("launcher: timed out connecting to dive-broker: %w (last err: %v)", ctx.Err(), lastErr)
		case <-time.After(40 * time.Millisecond):
		}
	}
}

func (o *Orchestrator) waitForExecutionReady(ctx context.Context, bc *ipc.Client, brokerMP, appMP, supMP *managedProc, brokerStderr *boundedStderrCapture) (ipc.BrokerStatusResponse, error) {
	for {
		callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		var st ipc.BrokerStatusResponse
		err := bc.Call(callCtx, ipc.MsgBrokerStatus, nil, &st)
		cancel()
		if err == nil && !st.Draining && st.ApprovalReady && st.SupervisorReady && (!o.cfg.RequireHealthyTakeover || st.MonitorHealthy) {
			return st, nil
		}
		select {
		case exitErr := <-brokerMP.done:
			if brokerStderr != nil {
				if cause := classifyBrokerExitCause(brokerStderr.String()); cause != "" {
					return ipc.BrokerStatusResponse{}, fmt.Errorf("launcher: dive-broker exited before ready (%s): %v", cause, exitErr)
				}
			}
			return ipc.BrokerStatusResponse{}, fmt.Errorf("launcher: dive-broker exited before ready: %v", exitErr)
		case exitErr := <-appMP.done:
			return ipc.BrokerStatusResponse{}, fmt.Errorf("launcher: dive-approval exited before ready: %v", exitErr)
		case exitErr := <-supMP.done:
			return ipc.BrokerStatusResponse{}, fmt.Errorf("launcher: dive-supervisor exited before ready: %v", exitErr)
		case <-ctx.Done():
			return ipc.BrokerStatusResponse{}, fmt.Errorf("launcher: timed out waiting for execution readiness: %w (approval=%v supervisor=%v monitor=%v draining=%v)",
				ctx.Err(), st.ApprovalReady, st.SupervisorReady, st.MonitorHealthy, st.Draining)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (o *Orchestrator) provisionBrokerPeer(ctx context.Context, role domain.PrincipalRole, pid int, binPath string) (ipc.ProvisionPeerResponse, error) {
	o.mu.Lock()
	bc := o.brokerClient
	o.mu.Unlock()
	if bc == nil {
		return ipc.ProvisionPeerResponse{}, errors.New("launcher: broker is not active")
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var resp ipc.ProvisionPeerResponse
	if err := bc.Call(callCtx, ipc.MsgProvisionPeer, ipc.ProvisionPeerRequest{
		Role:       role,
		PID:        pid,
		BinaryPath: binPath,
	}, &resp); err != nil {
		return ipc.ProvisionPeerResponse{}, err
	}
	return resp, nil
}

// DisableExecution performs serialized, ordered cross-platform shutdown of the controlled-execution plane:
// proposers/MCP -> authenticated MsgBrokerShutdown (checking Cleaned=true!) -> wait broker clean exit
// (with supervisor alive!) -> reap dive-approval -> wait dive-supervisor recovery -> clean tickets (Codex P1-07 & P1-13).
func (o *Orchestrator) DisableExecution(ctx context.Context, reason string) error {
	o.opMu.Lock()
	defer o.opMu.Unlock()
	return o.disableExecutionLocked(ctx, 0, reason)
}

func (o *Orchestrator) disableExecutionIfGen(ctx context.Context, expectedGen uint64, reason string) error {
	o.opMu.Lock()
	defer o.opMu.Unlock()
	return o.disableExecutionLocked(ctx, expectedGen, reason)
}

func (o *Orchestrator) disableExecutionLocked(ctx context.Context, expectedGen uint64, reason string) error {
	o.mu.Lock()
	if expectedGen != 0 && o.transitionGen != expectedGen {
		o.mu.Unlock()
		return nil
	}
	o.transitionGen++
	myGen := o.transitionGen
	autoCancel := o.autoStartCancel
	o.autoStartCancel = nil
	o.autoStarting = false
	bc := o.brokerClient
	hbCancel := o.brokerHBCancel
	brokerMP := o.brokerProc
	appMP := o.approvalProc
	supMP := o.supervisorProc
	activeJob := o.activeExecJob
	var jobMP *managedProc
	if activeJob != nil {
		activeJob.markCancelled()
		jobMP = activeJob.mp
		if o.lastExecTask.jobID == activeJob.jobID {
			o.lastExecTask.state = "cancelled"
			o.lastExecTask.stage = ""
			o.lastExecTask.canResume = false
			o.lastExecTask.resumableTaskID = ""
			o.lastExecTask.summary = "Task cancelled"
			o.lastExecTask.detail = sanitizeLauncherText(reason, 240)
			o.lastExecTask.updatedAtUnixMs = time.Now().UTC().UnixMilli()
		}
	}
	mcps := make([]*managedProc, 0, len(o.mcpProcs))
	for mp := range o.mcpProcs {
		mcps = append(mcps, mp)
	}
	o.brokerClient = nil
	o.brokerHBCancel = nil
	o.brokerProc = nil
	o.approvalProc = nil
	o.supervisorProc = nil
	o.mcpProcs = make(map[*managedProc]struct{})
	if bc != nil || brokerMP != nil || appMP != nil || supMP != nil {
		o.mode = "stopping"
	} else if o.mode != "failed" {
		o.mode = "tutor"
	}
	o.mu.Unlock()

	if autoCancel != nil {
		autoCancel()
	}
	if hbCancel != nil {
		hbCancel()
	}

	// 1. Stop any active runtime exec task and MCP sessions before draining broker.
	if jobMP != nil {
		jobMP.stopBounded(defaultChildStopGrace)
	}
	if activeJob != nil {
		timer := time.NewTimer(defaultChildStopGrace + 2*time.Second)
		select {
		case <-activeJob.done:
		case <-timer.C:
		}
		timer.Stop()
	}
	for _, mp := range mcps {
		mp.stopBounded(defaultChildStopGrace)
	}

	// 2. Ask broker to latch draining, release InputLedger, and confirm Cleaned=true via authenticated IPC.
	var errs []error
	brokerCleaned := (bc == nil && brokerMP == nil)
	if bc != nil {
		sdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		var resp ipc.BrokerShutdownResponse
		if err := bc.Call(sdCtx, ipc.MsgBrokerShutdown, ipc.BrokerShutdownRequest{Reason: reason}, &resp); err != nil {
			errs = append(errs, fmt.Errorf("broker shutdown IPC failed: %w", err))
		} else if !resp.Cleaned || resp.CleanupErr != "" {
			errs = append(errs, fmt.Errorf("broker ledger cleanup unconfirmed (cleaned=%v err=%q)", resp.Cleaned, resp.CleanupErr))
		} else {
			brokerCleaned = true
		}
		cancel()
		_ = bc.Close()
	}

	// 3. Wait for broker to exit cleanly while dive-supervisor stays alive as crash safety net.
	if brokerMP != nil {
		exited, waitErr := brokerMP.waitTimeout(gracefulExitTimeout)
		if !exited {
			errs = append(errs, errors.New("dive-broker did not exit gracefully; forced stop"))
			brokerCleaned = false
			brokerMP.stopBounded(2 * time.Second)
		} else if waitErr != nil {
			errs = append(errs, fmt.Errorf("dive-broker exited with error: %w", waitErr))
			brokerCleaned = false
		}
	}

	// 4. Reap isolated approval UI (exits automatically on broker disconnect; bounded fallback).
	if appMP != nil {
		if exited, _ := appMP.waitTimeout(2 * time.Second); !exited {
			appMP.stopBounded(1 * time.Second)
		}
	}

	// 5. Wait generously for crash-recovery watchdog to complete ledger inspection/release cleanly (Codex P1-13).
	if supMP != nil {
		exited, supErr := supMP.waitTimeout(supervisorExitTimeout)
		if !exited {
			errs = append(errs, errors.New("dive-supervisor did not confirm clean exit"))
			supMP.stopBounded(1 * time.Second)
		} else if supErr != nil {
			errs = append(errs, fmt.Errorf("dive-supervisor recovery failed: %w", supErr))
		} else if !brokerCleaned {
			// Supervisor exited 0 cleanly AFTER broker exited -> crash recovery succeeded cleanly!
			brokerCleaned = true
			errs = nil
		}
	}

	_ = os.RemoveAll(filepath.Join(o.runtimeDir, "t"))
	_ = os.Remove(o.brokerSocket)

	joined := errors.Join(errs...)
	if joined != nil || !brokerCleaned {
		// Fail closed: lock execution plane in "failed" state until user restarts cleanly (Codex P1-13).
		msg := "cleanup unconfirmed"
		if joined != nil {
			msg = joined.Error()
		}
		o.setModeIfGen(myGen, "failed", msg, "")
		if joined == nil {
			joined = errors.New("launcher: controlled execution cleanup unconfirmed")
		}
		return joined
	}

	o.setModeIfGen(myGen, "tutor", "", "")
	return nil
}

// RunMCPStdio dynamically provisions a fresh RoleMCP session against a live SafetyBroker
// ONLY when consentAck is explicitly true (Codex P0-01 — zero silent auto-consent!),
// defaulting to the safe "standard" approval tier.
func (o *Orchestrator) RunMCPStdio(ctx context.Context, consentAck bool) error {
	return o.RunMCPStdioWithTier(ctx, consentAck, string(config.ApprovalPolicyStandard))
}

// RunMCPStdioWithTier dynamically provisions a fresh RoleMCP session against a live SafetyBroker
// ONLY when consentAck is explicitly true and tier is a valid allowed approval tier.
func (o *Orchestrator) RunMCPStdioWithTier(ctx context.Context, consentAck bool, tier string) error {
	if !consentAck {
		return errors.New("launcher: --mcp-stdio requires explicit --accept-execution-consent (fail-closed)")
	}
	normTier, err := normalizeExecApprovalTier(tier)
	if err != nil {
		return err
	}
	bins, err := DiscoverSiblingBinaries(o.bins.Dir)
	if err != nil {
		return err
	}
	if _, err := o.EnableExecutionWithTier(ctx, true, normTier); err != nil {
		return fmt.Errorf("launcher: start execution plane for MCP stdio: %w", err)
	}
	defer func() { _ = o.DisableExecution(context.Background(), "mcp stdio session ended") }()

	ptrPath := filepath.Join(o.runtimeDir, fmt.Sprintf("mcp-%d.ptr", o.ticketSeq.Add(1)))
	cmd := exec.Command(bins.MCP, "-ticket-pointer", ptrPath)
	cmd.Env = replaceOrAppendEnv(os.Environ(), config.LocalLLMTokenFileEnv, o.localLLM.TokenFilePath())
	configureBackgroundCmd(cmd)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = platform.NewSafeStderrWriter(os.Stderr)
	mp, err := startManaged(cmd)
	if err != nil {
		return fmt.Errorf("launcher: start dive-mcp: %w", err)
	}
	if err := o.guard.Attach(mp.pid()); err != nil {
		mp.stopBounded(2 * time.Second)
		return fmt.Errorf("launcher: attach dive-mcp to process guard failed: %w", err)
	}

	o.mu.Lock()
	o.mcpProcs[mp] = struct{}{}
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		delete(o.mcpProcs, mp)
		o.mu.Unlock()
	}()

	prov, err := o.provisionBrokerPeer(ctx, domain.RoleMCP, mp.pid(), bins.MCP)
	if err != nil {
		mp.stopBounded(2 * time.Second)
		return fmt.Errorf("launcher: provision RoleMCP peer: %w", err)
	}
	if err := ipc.WriteTicketPointerExclusive(ptrPath, prov.TicketPath); err != nil {
		_ = os.Remove(prov.TicketPath)
		mp.stopBounded(2 * time.Second)
		return fmt.Errorf("launcher: write MCP ticket pointer: %w", err)
	}

	select {
	case <-ctx.Done():
		mp.stopBounded(2 * time.Second)
		return nil
	case waitErr := <-mp.done:
		return waitErr
	}
}

// handleControlIPC serves dive-launcher's local AF_UNIX control socket strictly for verified RoleUI.
func (o *Orchestrator) handleControlIPC(ctx context.Context, vp ipc.VerifiedPrincipal, msgType string, payload []byte) (any, error) {
	if vp.Role != domain.RoleUI {
		return nil, ipc.ErrForbiddenRole
	}
	switch msgType {
	case ipc.MsgBrokerStatus:
		o.mu.Lock()
		mode := o.mode
		sess := o.activeSession
		o.mu.Unlock()
		return ipc.BrokerStatusResponse{
			SessionID:     sess,
			ApprovalReady: mode == "controlled_exec",
		}, nil

	case ipc.MsgUserIntent:
		var req ipc.UserIntentRequest
		if len(payload) > 0 {
			if err := json.Unmarshal(payload, &req); err != nil {
				return nil, fmt.Errorf("launcher: decode user intent: %w", err)
			}
		}
		switch req.Action {
		case "status":
			o.mu.Lock()
			mode := o.mode
			if mode == "tutor" && o.autoStarting {
				mode = "starting"
			}
			appPID := o.approvalProc.pid()
			ready := o.brokerClient != nil && mode == "controlled_exec"
			tier := o.approvalTier
			if (mode == "starting" || o.autoStarting) && o.pendingTier != "" {
				tier = o.pendingTier
			}
			if tier == "" {
				tier = string(config.ApprovalPolicyStandard)
			}
			lastErrCode := o.lastErrCode
			detail := o.lastErr
			o.mu.Unlock()
			var brokerTicketPath string
			var (
				winLockEnabled bool
				lockedWinID    string
				lockedAppLabel string
			)
			if mode == "controlled_exec" && ready {
				winLockEnabled, lockedWinID, lockedAppLabel = o.brokerWindowLockStatus(ctx)
			}
			if req.WantBrokerTicket && mode == "controlled_exec" && ready {
				uiProv, err := o.provisionBrokerPeer(ctx, domain.RoleUI, vp.Peer.PID, vp.Peer.BinaryPath)
				if err != nil {
					return nil, fmt.Errorf("launcher: provision RoleUI broker read ticket: %w", err)
				}
				brokerTicketPath = uiProv.TicketPath
			}
			var sttStatus *ipc.LocalSTTStatusPayload
			if o.localSTT != nil {
				st := o.localSTT.StatusPayload()
				sttStatus = &st
			}
			return ipc.UserIntentResponse{
				Mode:              mode,
				LauncherExePath:   o.launcherExePath(),
				BrokerTicketPath:  brokerTicketPath,
				ApprovalPID:       appPID,
				BrokerReady:       ready,
				ApprovalTier:      tier,
				WindowLockEnabled: winLockEnabled,
				LockedWindowID:    lockedWinID,
				LockedAppLabel:    lockedAppLabel,
				LastErrorCode:     lastErrCode,
				Detail:            detail,
				LocalSTT:          sttStatus,
			}, nil

		case "enable_execution":
			if !req.ConsentAcknowledged {
				return nil, errors.New("launcher: explicit user consent required")
			}
			var (
				st  ExecutionStatus
				err error
			)
			if strings.TrimSpace(req.ApprovalTier) != "" {
				st, err = o.EnableExecutionWithTier(ctx, true, req.ApprovalTier)
			} else {
				st, err = o.EnableExecution(ctx, true)
			}
			if err != nil {
				return nil, err
			}
			// Provision a strictly read-only RoleUI broker ticket for the caller's exact verified OS peer!
			uiProv, err := o.provisionBrokerPeer(ctx, domain.RoleUI, vp.Peer.PID, vp.Peer.BinaryPath)
			if err != nil {
				// Codex P1-24: Roll back execution plane if RoleUI read ticket provisioning fails!
				_ = o.DisableExecution(context.Background(), "RoleUI broker ticket provisioning failed")
				return nil, fmt.Errorf("launcher: provision RoleUI broker read ticket: %w", err)
			}
			return ipc.UserIntentResponse{
				Mode:             st.Mode,
				BrokerTicketPath: uiProv.TicketPath,
				ApprovalPID:      st.ApprovalPID,
				BrokerReady:      st.BrokerReady,
				ApprovalTier:     st.ApprovalTier,
			}, nil

		case "set_approval_tier":
			if buildflags.DisableControlledExecution {
				return nil, errors.New("launcher: controlled execution is disabled on this build")
			}
			tier, err := normalizeExecApprovalTier(req.ApprovalTier)
			if err != nil {
				return nil, err
			}
			o.tierMu.Lock()
			defer o.tierMu.Unlock()

			o.mu.Lock()
			mode := o.mode
			autoStarting := o.autoStarting
			appPID := o.approvalProc.pid()
			bc := o.brokerClient
			ready := bc != nil && mode == "controlled_exec"
			if ready {
				o.mu.Unlock()
				confirmedTier, swErr := o.setLiveBrokerTier(ctx, bc, tier)
				if swErr != nil {
					return nil, swErr
				}
				return ipc.UserIntentResponse{
					Mode:         mode,
					ApprovalPID:  appPID,
					BrokerReady:  true,
					ApprovalTier: confirmedTier,
				}, nil
			}
			if mode == "starting" || autoStarting {
				o.pendingTier = tier
				o.mu.Unlock()
				return ipc.UserIntentResponse{
					Mode:         "starting",
					ApprovalPID:  appPID,
					BrokerReady:  false,
					ApprovalTier: tier,
				}, nil
			}
			if mode == "stopping" {
				o.mu.Unlock()
				return nil, errors.New("launcher: cannot change approval tier while execution plane is stopping")
			}
			o.approvalTier = tier
			o.mu.Unlock()
			return ipc.UserIntentResponse{
				Mode:         mode,
				ApprovalPID:  appPID,
				BrokerReady:  false,
				ApprovalTier: tier,
			}, nil

		case "set_window_lock":
			if buildflags.DisableControlledExecution {
				return nil, errors.New("launcher: controlled execution is disabled on this build")
			}
			o.mu.Lock()
			mode := o.mode
			appPID := o.approvalProc.pid()
			bc := o.brokerClient
			tier := o.approvalTier
			ready := bc != nil && mode == "controlled_exec"
			o.mu.Unlock()
			if !ready {
				return nil, errors.New("launcher: controlled execution broker is not active")
			}
			if tier == "" {
				tier = string(config.ApprovalPolicyStandard)
			}
			callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			var lockResp ipc.SetWindowLockResponse
			callErr := bc.Call(callCtx, ipc.MsgSetWindowLock, ipc.SetWindowLockRequest{Enabled: req.WindowLockEnabled}, &lockResp)
			cancel()
			if callErr != nil {
				return nil, fmt.Errorf("launcher: update broker window lock: %w", callErr)
			}
			return ipc.UserIntentResponse{
				Mode:              mode,
				ApprovalPID:       appPID,
				BrokerReady:       true,
				ApprovalTier:      tier,
				WindowLockEnabled: lockResp.WindowLockEnabled,
				LockedWindowID:    lockResp.LockedWindowID,
				LockedAppLabel:    lockResp.LockedAppLabel,
			}, nil

		case "open_os_execution_settings":
			if buildflags.DisableControlledExecution {
				return nil, errors.New("launcher: controlled execution is disabled on this build")
			}
			uri, err := resolveOSExecutionSettingsURI(runtime.GOOS, req.Target)
			if err != nil {
				return nil, err
			}
			switch runtime.GOOS {
			case "darwin":
				rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				if err := exec.CommandContext(rctx, "/usr/bin/open", uri).Run(); err != nil {
					return nil, fmt.Errorf("launcher: open OS execution settings failed: %w", err)
				}
				return ipc.UserIntentResponse{
					Mode:   o.currentMode(),
					Detail: "opened OS execution settings",
				}, nil
			case "windows":
				rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				if err := openWindowsSettingsURI(rctx, uri); err != nil {
					return nil, err
				}
				return ipc.UserIntentResponse{
					Mode:   o.currentMode(),
					Detail: "opened OS execution settings",
				}, nil
			default:
				return ipc.UserIntentResponse{
					Mode:   o.currentMode(),
					Detail: "open_os_execution_settings is only available on macOS and Windows",
				}, nil
			}

		case "prune_completed_checkpoints":
			removed, err := o.pruneCompletedCheckpoints(ctx)
			if err != nil {
				return nil, err
			}
			o.mu.Lock()
			mode := o.mode
			appPID := o.approvalProc.pid()
			ready := o.brokerClient != nil && mode == "controlled_exec"
			o.mu.Unlock()
			detail := "clean (0 checkpoints pruned)"
			if removed > 0 {
				detail = fmt.Sprintf("pruned %d checkpoints", removed)
			}
			return ipc.UserIntentResponse{
				Mode:        mode,
				ApprovalPID: appPID,
				BrokerReady: ready,
				Detail:      detail,
			}, nil

		case "disable_execution":
			if err := o.DisableExecution(ctx, "user switched to read-only tutor mode"); err != nil {
				// Codex P1-24: Propagate disable/cleanup failure as an IPC error instead of masking as Tutor success!
				return nil, err
			}
			return ipc.UserIntentResponse{
				Mode:        "tutor",
				BrokerReady: false,
			}, nil

		case "emergency_stop":
			o.mu.Lock()
			bc := o.brokerClient
			mode := o.mode
			appPID := o.approvalProc.pid()
			activeJob := o.activeExecJob
			o.mu.Unlock()
			// Codex P0: Send MsgEmergencyStop to dive-broker FIRST immediately without holding task/exec wait locks;
			// concurrently signal/kill any active dive-runtime task so revocation is never delayed by reaping.
			if activeJob != nil {
				go o.cancelExecJobProcess(activeJob, "emergency stop")
			}
			if bc == nil {
				return ipc.UserIntentResponse{
					Mode:        mode,
					ApprovalPID: appPID,
					BrokerReady: false,
					Detail:      "no active broker",
				}, nil
			}
			stopCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			var stopResp ipc.EmergencyStopResponse
			err := bc.Call(stopCtx, ipc.MsgEmergencyStop, ipc.EmergencyStopPayload{
				Reason: domain.RevokeEscTerminate,
				Detail: "UI emergency stop relayed by dive-launcher",
			}, &stopResp)
			cancel()
			if err != nil {
				return nil, fmt.Errorf("launcher: emergency stop unconfirmed: %w", err)
			}
			if stopResp.CleanupErr != "" {
				return nil, fmt.Errorf("launcher: emergency stop ledger cleanup failed: %s", stopResp.CleanupErr)
			}
			return ipc.UserIntentResponse{
				Mode:        mode,
				ApprovalPID: appPID,
				BrokerReady: true,
				Detail:      fmt.Sprintf("revoked epoch %d -> %d", stopResp.OldEpoch, stopResp.NewEpoch),
			}, nil

		case "run_exec_task":
			return o.handleRunExecTask(vp, req)

		case "resume_exec_task":
			return o.handleResumeExecTask(vp, req)

		case "exec_task_status":
			return o.handleExecTaskStatus(vp, req)

		case "cancel_exec_task":
			return o.handleCancelExecTask(vp, req)

		case "local_llm_status":
			st := o.localLLM.Status()
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalLLM: &st}, nil

		case "local_llm_download":
			st, err := o.localLLM.StartDownload(req.ModelID, req.UseMirror)
			if err != nil {
				return nil, err
			}
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalLLM: &st}, nil

		case "local_llm_cancel":
			st := o.localLLM.CancelDownload()
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalLLM: &st}, nil

		case "local_llm_start":
			st, err := o.localLLM.Start(ctx, req.ModelID, req.CustomGGUFPath, req.CustomMMProjPath, config.LocalAccelerator(req.Accelerator), req.Port, req.ContextSize)
			if err != nil {
				return nil, err
			}
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalLLM: &st}, nil

		case "local_llm_stop":
			if err := o.localLLM.Stop(ctx); err != nil {
				return nil, err
			}
			st := o.localLLM.Status()
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalLLM: &st}, nil

		case "local_stt_download":
			if o.localSTT == nil {
				return nil, errors.New("launcher: local STT manager unavailable")
			}
			st, err := o.localSTT.StartDownload(req.STTModelID)
			if err != nil {
				return nil, err
			}
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalSTT: &st}, nil

		case "local_stt_cancel_download":
			if o.localSTT == nil {
				return nil, errors.New("launcher: local STT manager unavailable")
			}
			st := o.localSTT.CancelDownload()
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalSTT: &st}, nil

		case "local_stt_start":
			if o.localSTT == nil {
				return nil, errors.New("launcher: local STT manager unavailable")
			}
			st, err := o.localSTT.Start(ctx, req.STTModelID)
			if err != nil {
				return nil, err
			}
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalSTT: &st}, nil

		case "local_stt_stop":
			if o.localSTT == nil {
				return nil, errors.New("launcher: local STT manager unavailable")
			}
			if err := o.localSTT.Stop(ctx); err != nil {
				return nil, err
			}
			st := o.localSTT.StatusPayload()
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalSTT: &st}, nil

		case "undo_last_action":
			o.mu.Lock()
			mode := o.mode
			appPID := o.approvalProc.pid()
			bc := o.brokerClient
			tier := o.approvalTier
			ready := bc != nil && mode == "controlled_exec"
			o.mu.Unlock()
			if !ready {
				return ipc.UserIntentResponse{
					Mode:         mode,
					ApprovalPID:  appPID,
					BrokerReady:  false,
					ApprovalTier: tier,
					UndoResult: &ipc.UndoActionResponse{
						Status: "empty",
						Detail: "controlled execution is not active",
					},
				}, nil
			}
			callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			var undoResp ipc.UndoActionResponse
			callErr := bc.Call(callCtx, ipc.MsgUndoLastAction, map[string]any{}, &undoResp)
			cancel()
			if callErr != nil {
				return nil, fmt.Errorf("launcher: undo last action failed: %w", callErr)
			}
			return ipc.UserIntentResponse{
				Mode:         mode,
				ApprovalPID:  appPID,
				BrokerReady:  true,
				ApprovalTier: tier,
				UndoResult:   &undoResp,
			}, nil

		case "reset_macos_tcc_permission":
			var service string
			switch strings.ToLower(strings.TrimSpace(req.Target)) {
			case "accessibility":
				service = "Accessibility"
			case "screen_recording":
				service = "ScreenCapture"
			default:
				return nil, fmt.Errorf("launcher: unsupported macOS TCC reset target %q", req.Target)
			}
			if runtime.GOOS != "darwin" {
				return ipc.UserIntentResponse{
					Mode:   o.currentMode(),
					Detail: "reset_macos_tcc_permission is only available on macOS",
				}, nil
			}
			args := []string{"reset", service, "com.webcasa.divemakeup"}
			rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			runner := o.tccResetRunner
			if runner == nil {
				runner = func(c context.Context, a []string) error {
					return exec.CommandContext(c, "/usr/bin/tccutil", a...).Run()
				}
			}
			if err := runner(rctx, args); err != nil {
				return nil, fmt.Errorf("launcher: reset macOS TCC permission %s failed: %w", service, err)
			}
			return ipc.UserIntentResponse{
				Mode:   o.currentMode(),
				Detail: "reset macOS TCC permission: " + service,
			}, nil

		case "practice_approval":
			return ipc.UserIntentResponse{
				Mode:   o.currentMode(),
				Detail: "practice_approval_ready",
			}, nil

		case "reveal_app_in_finder":
			return o.handleRevealAppInFinder(ctx)

		default:
			return nil, fmt.Errorf("launcher: unknown user intent action %q", req.Action)
		}

	case ipc.MsgCLIBridge:
		return o.handleCLIBridge(ctx, payload)

	default:
		return nil, ipc.ErrForbiddenRole
	}
}

// Close shuts down the controlled-execution plane, UI child, control server, Win32 Job Object,
// and private runtime directory cleanly (serialized under opMu — Codex P1-07).
func (o *Orchestrator) Close(ctx context.Context) error {
	o.mu.Lock()
	o.closed = true
	o.autoStarting = false
	autoCancel := o.autoStartCancel
	o.autoStartCancel = nil
	o.mu.Unlock()
	if autoCancel != nil {
		autoCancel()
	}
	// Wait for any async auto-start goroutine BEFORE acquiring opMu so EnableExecutionWithTier cannot deadlock.
	o.autoStartWG.Wait()

	o.opMu.Lock()
	defer o.opMu.Unlock()

	o.mu.Lock()
	if o.closeCompleted {
		o.mu.Unlock()
		return nil
	}
	o.closeCompleted = true
	uiMP := o.uiProc
	o.uiProc = nil
	o.mu.Unlock()

	errExec := o.disableExecutionLocked(ctx, 0, "launcher shutdown")
	o.closeCLIBridge()
	var errLocal error
	if o.localLLM != nil {
		errLocal = o.localLLM.Close(ctx)
	}
	var errSTT error
	if o.localSTT != nil {
		errSTT = o.localSTT.Close(ctx)
	}
	if uiMP != nil {
		uiMP.stopBounded(2 * time.Second)
	}
	var errSrv error
	if o.controlSrv != nil {
		errSrv = o.controlSrv.Close()
	}
	var errGuard error
	if o.guard != nil {
		errGuard = o.guard.Close()
	}
	if o.ownRuntimeDir {
		_ = os.RemoveAll(o.runtimeDir)
	}
	return errors.Join(errExec, errLocal, errSTT, errSrv, errGuard)
}

func (o *Orchestrator) brokerWindowLockStatus(ctx context.Context) (bool, string, string) {
	o.mu.Lock()
	bc := o.brokerClient
	o.mu.Unlock()
	if bc == nil {
		return false, "", ""
	}
	stCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
	defer cancel()
	var st ipc.BrokerStatusResponse
	if err := bc.Call(stCtx, ipc.MsgBrokerStatus, nil, &st); err != nil {
		return false, "", ""
	}
	return st.WindowLockEnabled, st.LockedWindowID, st.LockedAppLabel
}

func (o *Orchestrator) currentMode() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.mode
}

const (
	maxExecTaskPromptBytes        = 64 * 1024
	maxResumeBootPromptBytes      = 2048
	maxResumeFollowupPromptRunes  = 4096
	maxRuntimeStdinBootstrapBytes = 128 * 1024
	maxExecTaskStepsLimit         = 35
	defaultExecTaskSteps          = 15
	maxRuntimeStdoutBytes         = 256 * 1024
	maxCheckpointBytes            = 256 * 1024
	maxCheckpointMetaBytes        = 16 * 1024
	maxRetainedExecCheckpoints    = 5
	maxExecTaskIDLen              = 52
	execCheckpointsSubdir         = "exec-checkpoints"
)

// execCheckpointMeta stores launcher-authoritative sidecar metadata alongside <taskID>.json
// without mutating the runtime-consumed checkpoint payload.
type execCheckpointMeta struct {
	SchemaVersion    int      `json:"schema_version"`
	TaskID           string   `json:"task_id"`
	OwnerPrincipalID string   `json:"owner_principal_id"`
	ShareMode        string   `json:"share_mode"`
	DisplayIDs       []string `json:"display_ids,omitempty"`
	BaseStepSeq      int      `json:"base_step_seq"`
}

// runtimeCheckpointStep mirrors Classic Engine step transcript entries for fail-closed validation.
type runtimeCheckpointStep struct {
	Seq        int    `json:"seq"`
	ActionID   string `json:"action_id"`
	ActionKind string `json:"action_kind"`
	Summary    string `json:"summary"`
	Outcome    string `json:"outcome"`
	Verified   bool   `json:"verified"`
}

// runtimeCheckpointMirror mirrors both current classic.CheckpointState fields (task_id/prompt/next_seq/transcript)
// and schema-v1 aliases (schema_version/original_prompt/step_seq/completed_steps) for fail-closed validation.
// Raw JSON bytes are preserved verbatim when persisting and passing -classic-resume-checkpoint to dive-runtime.
type runtimeCheckpointMirror struct {
	SchemaVersion          int                     `json:"schema_version,omitempty"`
	TaskID                 string                  `json:"task_id"`
	Prompt                 string                  `json:"prompt,omitempty"`
	OriginalPrompt         string                  `json:"original_prompt,omitempty"`
	NextSeq                int                     `json:"next_seq,omitempty"`
	StepSeq                int                     `json:"step_seq,omitempty"`
	Transcript             []runtimeCheckpointStep `json:"transcript,omitempty"`
	CompletedSteps         []runtimeCheckpointStep `json:"completed_steps,omitempty"`
	HasAmbiguousPending    *bool                   `json:"has_ambiguous_pending"`
	SafeToResume           *bool                   `json:"safe_to_resume"`
	ConsecutiveUnchanged   int                     `json:"consecutive_unchanged,omitempty"`
	SameActionUnchanged    int                     `json:"same_action_unchanged,omitempty"`
	LastUnchangedActionKey string                  `json:"last_unchanged_action_key,omitempty"`
	LastOpenedBrowser      string                  `json:"last_opened_browser,omitempty"`
}

func (c runtimeCheckpointMirror) effectivePrompt() string {
	if p := strings.TrimSpace(c.Prompt); p != "" {
		return p
	}
	return strings.TrimSpace(c.OriginalPrompt)
}

func (c runtimeCheckpointMirror) effectiveNextSeq() int {
	if c.NextSeq != 0 {
		return c.NextSeq
	}
	return c.StepSeq
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	var b strings.Builder
	b.Grow(maxBytes)
	used := 0
	for _, r := range s {
		n := utf8.RuneLen(r)
		if n < 0 {
			continue
		}
		if used+n > maxBytes {
			break
		}
		b.WriteRune(r)
		used += n
	}
	return b.String()
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func isDiscretePointerClickKind(kind domain.ActionKind) bool {
	return kind == domain.ActionClick || kind == domain.ActionDoubleClick || kind == domain.ActionRightClick
}

func clampExecMaxSteps(maxSteps int) int {
	if maxSteps <= 0 {
		return defaultExecTaskSteps
	}
	if maxSteps > maxExecTaskStepsLimit {
		return maxExecTaskStepsLimit
	}
	return maxSteps
}

func isSafeExecTaskID(id string) bool {
	if len(id) == 0 || len(id) > maxExecTaskIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func validateCheckpointSteps(steps []runtimeCheckpointStep, effectiveSeq int, cp runtimeCheckpointMirror) error {
	maxSeq := 0
	for _, st := range steps {
		if st.Seq <= 0 || st.Seq <= maxSeq {
			return errors.New("launcher: checkpoint step sequence is invalid")
		}
		maxSeq = st.Seq
		switch st.Outcome {
		case "verified":
			if !st.Verified {
				return errors.New("launcher: checkpoint contains unverified step")
			}
		case "submitted":
			if !st.Verified {
				return errors.New("launcher: checkpoint contains unconfirmed submitted step")
			}
		case "submitted_no_visual_delta":
			if st.Verified || !isDiscretePointerClickKind(domain.ActionKind(st.ActionKind)) {
				return errors.New("launcher: checkpoint contains inconsistent no-delta step")
			}
		case "submitted_soft_unchanged":
			if st.Verified || domain.ActionKind(st.ActionKind) != domain.ActionScroll {
				return errors.New("launcher: checkpoint contains inconsistent soft-unchanged step")
			}
		case "rejected", "failed":
			// Non-ambiguous terminal step outcomes.
		default:
			return errors.New("launcher: checkpoint contains unknown or ambiguous step outcome")
		}
	}
	if maxSeq > 0 && effectiveSeq <= maxSeq {
		return errors.New("launcher: checkpoint next sequence regresses behind completed steps")
	}
	if len(steps) > 0 {
		lastOutcome := steps[len(steps)-1].Outcome
		if lastOutcome == "submitted_no_visual_delta" || lastOutcome == "submitted_soft_unchanged" {
			if cp.ConsecutiveUnchanged < 1 || strings.TrimSpace(cp.LastUnchangedActionKey) == "" {
				return errors.New("launcher: checkpoint trailing no-delta step missing unchanged state")
			}
		}
	}
	return nil
}

func validateExecCheckpointJSON(raw json.RawMessage, expectedTaskID string) (runtimeCheckpointMirror, []byte, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: empty checkpoint payload")
	}
	if len(trimmed) > maxCheckpointBytes {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: checkpoint payload exceeds size limit")
	}
	if trimmed[0] != '{' {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: checkpoint payload must be a JSON object")
	}
	var cp runtimeCheckpointMirror
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(&cp); err != nil {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: invalid checkpoint JSON")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: checkpoint JSON has trailing data")
	}
	if cp.SchemaVersion != 0 && cp.SchemaVersion != 1 {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: unsupported checkpoint schema version")
	}
	if !isSafeExecTaskID(cp.TaskID) {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: invalid checkpoint task id")
	}
	if expectedTaskID != "" && cp.TaskID != expectedTaskID {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: checkpoint task id mismatch")
	}
	if cp.effectivePrompt() == "" {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: checkpoint missing original prompt")
	}
	if cp.NextSeq < 0 || cp.StepSeq < 0 {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: invalid checkpoint step sequence")
	}
	effectiveSeq := cp.effectiveNextSeq()
	if effectiveSeq < 1 {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: invalid checkpoint step sequence")
	}
	if cp.HasAmbiguousPending == nil || cp.SafeToResume == nil {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: checkpoint missing safety flags")
	}
	if *cp.HasAmbiguousPending || !*cp.SafeToResume {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: checkpoint is not safe to resume")
	}
	if cp.ConsecutiveUnchanged < 0 || cp.SameActionUnchanged < 0 {
		return runtimeCheckpointMirror{}, nil, errors.New("launcher: checkpoint unchanged counters must be non-negative")
	}
	if len(cp.Transcript) > 0 {
		if err := validateCheckpointSteps(cp.Transcript, effectiveSeq, cp); err != nil {
			return runtimeCheckpointMirror{}, nil, err
		}
	}
	if len(cp.CompletedSteps) > 0 {
		if err := validateCheckpointSteps(cp.CompletedSteps, effectiveSeq, cp); err != nil {
			return runtimeCheckpointMirror{}, nil, err
		}
	}
	if strings.TrimSpace(cp.LastOpenedBrowser) != "" {
		if _, err := domain.ValidateOpenURLBrowserTarget(cp.LastOpenedBrowser, runtime.GOOS); err != nil {
			return runtimeCheckpointMirror{}, nil, fmt.Errorf("launcher: invalid checkpoint last_opened_browser: %w", err)
		}
	}
	return cp, trimmed, nil
}

func (o *Orchestrator) execCheckpointsDir() (string, error) {
	if strings.TrimSpace(o.stateDir) == "" {
		return "", errors.New("launcher: state directory is not configured")
	}
	return filepath.Join(o.stateDir, execCheckpointsSubdir), nil
}

func (o *Orchestrator) checkpointPathForTask(taskID string) (string, error) {
	if !isSafeExecTaskID(taskID) {
		return "", errors.New("launcher: invalid task id for checkpoint")
	}
	dir, err := o.execCheckpointsDir()
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, taskID+".json")
	if filepath.Clean(filepath.Dir(p)) != filepath.Clean(dir) || !strings.HasSuffix(p, ".json") || strings.HasSuffix(p, ".meta.json") {
		return "", errors.New("launcher: invalid checkpoint path")
	}
	return p, nil
}

func (o *Orchestrator) checkpointMetaPathForTask(taskID string) (string, error) {
	if !isSafeExecTaskID(taskID) {
		return "", errors.New("launcher: invalid task id for checkpoint metadata")
	}
	dir, err := o.execCheckpointsDir()
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, taskID+".meta.json")
	if filepath.Clean(filepath.Dir(p)) != filepath.Clean(dir) || !strings.HasSuffix(p, ".meta.json") {
		return "", errors.New("launcher: invalid checkpoint metadata path")
	}
	return p, nil
}

func writeFileAtomic0600(dir, pattern, targetPath string, data []byte) error {
	if fi, lErr := os.Lstat(targetPath); lErr == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return errors.New("launcher: checkpoint target must be a regular non-symlink file")
		}
	} else if !errors.Is(lErr, os.ErrNotExist) {
		return fmt.Errorf("launcher: stat checkpoint target: %w", lErr)
	}

	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return fmt.Errorf("launcher: create temp checkpoint: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("launcher: chmod temp checkpoint: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("launcher: write temp checkpoint: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("launcher: sync temp checkpoint: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("launcher: close temp checkpoint: %w", err)
	}
	if err := os.Rename(tmpName, targetPath); err != nil {
		return fmt.Errorf("launcher: publish checkpoint: %w", err)
	}
	cleanup = false
	return nil
}

func pruneExecCheckpoints(dir string, keepMax int, protectPath string) {
	if keepMax <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type ckptEntry struct {
		path    string
		modTime time.Time
		protect bool
	}
	cleanProtect := filepath.Clean(protectPath)
	files := make([]ckptEntry, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".meta.json") {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}
		fullPath := filepath.Join(dir, name)
		fi, err := os.Lstat(fullPath)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		files = append(files, ckptEntry{
			path:    fullPath,
			modTime: fi.ModTime(),
			protect: protectPath != "" && filepath.Clean(fullPath) == cleanProtect,
		})
	}
	if len(files) <= keepMax {
		return
	}
	slices.SortFunc(files, func(a, b ckptEntry) int {
		if a.protect != b.protect {
			if a.protect {
				return -1
			}
			return 1
		}
		if !a.modTime.Equal(b.modTime) {
			if a.modTime.After(b.modTime) {
				return -1
			}
			return 1
		}
		return strings.Compare(b.path, a.path)
	})
	for _, f := range files[keepMax:] {
		_ = os.Remove(f.path)
		_ = os.Remove(strings.TrimSuffix(f.path, ".json") + ".meta.json")
	}
}

func (o *Orchestrator) writeExecCheckpointAtomic(taskID string, raw json.RawMessage, meta execCheckpointMeta) error {
	cp, validatedRaw, err := validateExecCheckpointJSON(raw, taskID)
	if err != nil {
		return err
	}
	ownerID := strings.TrimSpace(meta.OwnerPrincipalID)
	if ownerID == "" {
		return errors.New("launcher: checkpoint owner_principal_id is required")
	}
	shareMode, displayIDs, _, err := normalizeExecTaskParams(meta.ShareMode, meta.DisplayIDs, 0)
	if err != nil {
		return err
	}
	cleanMeta := execCheckpointMeta{
		SchemaVersion:    1,
		TaskID:           taskID,
		OwnerPrincipalID: ownerID,
		ShareMode:        shareMode,
		DisplayIDs:       displayIDs,
		BaseStepSeq:      cp.effectiveNextSeq() - 1,
	}
	metaBytes, err := json.Marshal(cleanMeta)
	if err != nil {
		return fmt.Errorf("launcher: encode checkpoint metadata: %w", err)
	}
	if len(metaBytes) > maxCheckpointMetaBytes {
		return errors.New("launcher: checkpoint metadata exceeds size limit")
	}

	dir, err := o.execCheckpointsDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("launcher: create checkpoint dir: %w", err)
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil || dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return errors.New("launcher: checkpoint directory must not be a symlink")
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(dir, 0o700)
	}
	targetPath, err := o.checkpointPathForTask(taskID)
	if err != nil {
		return err
	}
	metaPath, err := o.checkpointMetaPathForTask(taskID)
	if err != nil {
		return err
	}
	// Publish sidecar metadata before checkpoint JSON so a checkpoint file never exists without its sidecar.
	if err := writeFileAtomic0600(dir, ".ckpt-meta-*.tmp", metaPath, metaBytes); err != nil {
		return err
	}
	if err := writeFileAtomic0600(dir, ".ckpt-*.tmp", targetPath, validatedRaw); err != nil {
		_ = os.Remove(metaPath)
		return err
	}
	pruneExecCheckpoints(dir, maxRetainedExecCheckpoints, targetPath)
	return nil
}

func (o *Orchestrator) deleteExecCheckpoint(taskID string) {
	if !isSafeExecTaskID(taskID) {
		return
	}
	dir, err := o.execCheckpointsDir()
	if err != nil {
		return
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil || dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return
	}
	if p, err := o.checkpointPathForTask(taskID); err == nil {
		_ = os.Remove(p)
	}
	if mp, err := o.checkpointMetaPathForTask(taskID); err == nil {
		_ = os.Remove(mp)
	}
}

func (o *Orchestrator) loadAndValidateExecCheckpoint(taskID string) (string, runtimeCheckpointMirror, execCheckpointMeta, error) {
	if !isSafeExecTaskID(taskID) {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: invalid resume task id")
	}
	dir, err := o.execCheckpointsDir()
	if err != nil {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, err
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint not found")
		}
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint directory unavailable")
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint directory must not be a symlink")
	}
	path, err := o.checkpointPathForTask(taskID)
	if err != nil {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, err
	}
	f, fi, err := openRegularNoFollow(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint not found")
		}
		if errors.Is(err, errLocalSymlinkBlocked) {
			return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint must not be a symlink")
		}
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: unable to open checkpoint")
	}
	defer func() { _ = f.Close() }()
	if fi.Size() <= 0 || fi.Size() > maxCheckpointBytes {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint file size is invalid")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxCheckpointBytes+1))
	if err != nil {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: unable to read checkpoint")
	}
	cp, _, err := validateExecCheckpointJSON(raw, taskID)
	if err != nil {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, err
	}

	metaPath, err := o.checkpointMetaPathForTask(taskID)
	if err != nil {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, err
	}
	mf, mfi, err := openRegularNoFollow(metaPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint metadata not found")
		}
		if errors.Is(err, errLocalSymlinkBlocked) {
			return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint metadata must not be a symlink")
		}
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: unable to open checkpoint metadata")
	}
	defer func() { _ = mf.Close() }()
	if mfi.Size() <= 0 || mfi.Size() > maxCheckpointMetaBytes {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint metadata size is invalid")
	}
	metaRaw, err := io.ReadAll(io.LimitReader(mf, maxCheckpointMetaBytes+1))
	if err != nil {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: unable to read checkpoint metadata")
	}
	trimmedMeta := bytes.TrimSpace(metaRaw)
	if len(trimmedMeta) == 0 || len(trimmedMeta) > maxCheckpointMetaBytes || trimmedMeta[0] != '{' {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: invalid checkpoint metadata JSON")
	}
	var meta execCheckpointMeta
	mdec := json.NewDecoder(bytes.NewReader(trimmedMeta))
	if err := mdec.Decode(&meta); err != nil {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: invalid checkpoint metadata JSON")
	}
	var trailing any
	if err := mdec.Decode(&trailing); err != io.EOF {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint metadata JSON has trailing data")
	}
	if meta.SchemaVersion != 1 || meta.TaskID != taskID {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint metadata mismatch")
	}
	meta.OwnerPrincipalID = strings.TrimSpace(meta.OwnerPrincipalID)
	if meta.OwnerPrincipalID == "" {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint metadata missing owner")
	}
	normMode, normIDs, _, err := normalizeExecTaskParams(meta.ShareMode, meta.DisplayIDs, 0)
	if err != nil {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: invalid checkpoint metadata share scope")
	}
	meta.ShareMode = normMode
	meta.DisplayIDs = normIDs
	if meta.BaseStepSeq < 0 || meta.BaseStepSeq != cp.effectiveNextSeq()-1 {
		return "", runtimeCheckpointMirror{}, execCheckpointMeta{}, errors.New("launcher: checkpoint metadata base_step_seq mismatch")
	}
	return path, cp, meta, nil
}

func (o *Orchestrator) isExecCheckpointResumable(taskID, ownerPrincipalID string) bool {
	if ownerPrincipalID == "" {
		return false
	}
	_, _, meta, err := o.loadAndValidateExecCheckpoint(taskID)
	return err == nil && meta.OwnerPrincipalID == ownerPrincipalID
}

func resolveResumeShareScope(meta execCheckpointMeta, reqShareMode string, reqDisplayIDs []string) (string, []string, error) {
	origMode, origIDs, _, err := normalizeExecTaskParams(meta.ShareMode, meta.DisplayIDs, 0)
	if err != nil {
		return "", nil, err
	}
	rawReqMode := strings.ToLower(strings.TrimSpace(reqShareMode))
	var cleanedReqIDs []string
	for _, id := range reqDisplayIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			cleanedReqIDs = append(cleanedReqIDs, trimmed)
		}
	}
	if rawReqMode == "" && len(cleanedReqIDs) == 0 {
		return origMode, slices.Clone(origIDs), nil
	}
	effReqMode := rawReqMode
	if effReqMode == "" {
		effReqMode = origMode
	}
	if len(origIDs) > 0 && len(cleanedReqIDs) == 0 {
		cleanedReqIDs = slices.Clone(origIDs)
	}
	normReqMode, normReqIDs, _, err := normalizeExecTaskParams(effReqMode, cleanedReqIDs, 0)
	if err != nil {
		return "", nil, err
	}
	if origMode != "follow_active" && normReqMode == "follow_active" {
		return "", nil, errors.New("launcher: resume cannot widen share_mode beyond original checkpoint authorization")
	}
	if len(origIDs) > 0 {
		allowed := make(map[string]struct{}, len(origIDs))
		for _, id := range origIDs {
			allowed[id] = struct{}{}
		}
		for _, id := range normReqIDs {
			if _, ok := allowed[id]; !ok {
				return "", nil, errors.New("launcher: resume cannot widen display_ids beyond original checkpoint authorization")
			}
		}
	}
	return normReqMode, normReqIDs, nil
}

type execTaskLaunchParams struct {
	taskID               string
	sourceResumeTaskID   string
	baseStepSeq          int
	prompt               string
	followupPrompt       string
	resumeCheckpointPath string
	shareMode            string
	displayIDs           []string
	maxSteps             int
	uiPID                int
	appPID               int
	hasPointer           bool
	pointerX             float64
	pointerY             float64
}

func normalizeExecTaskParams(shareMode string, displayIDs []string, maxSteps int) (string, []string, int, error) {
	sm := strings.ToLower(strings.TrimSpace(shareMode))
	if sm == "" {
		sm = "follow_active"
	}
	switch sm {
	case "follow_active", "pinned_display", "explicit_displays":
	default:
		return "", nil, 0, fmt.Errorf("launcher: invalid share_mode %q", sm)
	}
	var cleanedIDs []string
	for _, id := range displayIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			cleanedIDs = append(cleanedIDs, trimmed)
		}
	}
	if sm != "follow_active" && len(cleanedIDs) == 0 {
		return "", nil, 0, errors.New("launcher: display_ids required for pinned_display/explicit_displays")
	}
	ms := maxSteps
	if ms <= 0 {
		ms = defaultExecTaskSteps
	}
	if ms > maxExecTaskStepsLimit {
		ms = maxExecTaskStepsLimit
	}
	return sm, cleanedIDs, ms, nil
}

func (o *Orchestrator) handleControlUIDisconnect(principalID string) {
	o.mu.Lock()
	active := o.activeExecJob
	shouldCancel := active != nil && active.ownerID == principalID
	logger := o.logger
	o.mu.Unlock()
	if !shouldCancel {
		return
	}
	if logger != nil {
		logger.Warn("RoleUI control connection disconnected while execution task active; stopping child with bounded grace",
			"principal_id", principalID, "job_id", active.jobID)
	}
	go o.cancelExecJobProcessWithGrace(active, "RoleUI control connection disconnected", defaultChildStopGrace)
}

const maxPruneTaskListLimit = 200

func (o *Orchestrator) listDurableUnfinishedTaskIDs(ctx context.Context) (map[string]struct{}, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if o.durableUnfinishedTasksFn != nil {
		ids, err := o.durableUnfinishedTasksFn(ctx)
		if err != nil {
			return nil, err
		}
		out := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			if isSafeExecTaskID(id) {
				out[id] = struct{}{}
			}
		}
		return out, nil
	}
	o.mu.Lock()
	bc := o.brokerClient
	o.mu.Unlock()
	if bc == nil {
		return nil, errors.New("launcher: broker unavailable; cannot verify durable unfinished tasks before pruning checkpoints")
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var resp ipc.TaskListResponse
	if err := bc.Call(callCtx, ipc.MsgTaskList, ipc.TaskListRequest{Limit: maxPruneTaskListLimit}, &resp); err != nil {
		return nil, fmt.Errorf("launcher: query durable unfinished tasks: %w", err)
	}
	if len(resp.Tasks) >= maxPruneTaskListLimit {
		return nil, fmt.Errorf("launcher: durable task list reached limit (%d); refusing to prune checkpoints", maxPruneTaskListLimit)
	}
	out := make(map[string]struct{})
	for _, t := range resp.Tasks {
		switch strings.ToLower(strings.TrimSpace(t.Status)) {
		case "active", "paused", "queued":
			if isSafeExecTaskID(t.ID) {
				out[t.ID] = struct{}{}
			}
		}
	}
	return out, nil
}

func (o *Orchestrator) pruneCompletedCheckpoints(ctx context.Context) (int, error) {
	dir, err := o.execCheckpointsDir()
	if err != nil {
		return 0, err
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("launcher: stat checkpoint dir: %w", err)
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return 0, errors.New("launcher: checkpoint directory must not be a symlink")
	}
	unfinished, err := o.listDurableUnfinishedTaskIDs(ctx)
	if err != nil {
		return 0, err
	}

	// Snapshot protected task IDs (durable unfinished tasks + in-memory active/resumable task).
	keep := make(map[string]struct{}, len(unfinished)+4)
	for id := range unfinished {
		keep[id] = struct{}{}
	}
	o.mu.Lock()
	if o.activeExecJob != nil {
		if isSafeExecTaskID(o.lastExecTask.taskID) && o.lastExecTask.jobID == o.activeExecJob.jobID {
			keep[o.lastExecTask.taskID] = struct{}{}
		}
		if isSafeExecTaskID(o.activeExecJob.sourceResumeTaskID) {
			keep[o.activeExecJob.sourceResumeTaskID] = struct{}{}
		}
	}
	if o.lastExecTask.canResume {
		if isSafeExecTaskID(o.lastExecTask.resumableTaskID) {
			keep[o.lastExecTask.resumableTaskID] = struct{}{}
		}
		if isSafeExecTaskID(o.lastExecTask.taskID) {
			keep[o.lastExecTask.taskID] = struct{}{}
		}
	}
	o.mu.Unlock()

	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, fmt.Errorf("launcher: read checkpoint dir: %w", err)
	}
	staleTaskIDs := make(map[string]struct{})
	for _, e := range entries {
		name := e.Name()
		var taskID string
		switch {
		case strings.HasSuffix(name, ".meta.json"):
			taskID = strings.TrimSuffix(name, ".meta.json")
		case strings.HasSuffix(name, ".json"):
			taskID = strings.TrimSuffix(name, ".json")
		default:
			continue
		}
		if !isSafeExecTaskID(taskID) {
			continue
		}
		if _, protected := keep[taskID]; protected {
			continue
		}
		staleTaskIDs[taskID] = struct{}{}
	}

	removed := 0
	var firstErr error
	for taskID := range staleTaskIDs {
		removedAny := false
		for _, suffix := range []string{".json", ".meta.json"} {
			fullPath := filepath.Join(dir, taskID+suffix)
			fi, lErr := os.Lstat(fullPath)
			if lErr != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
				continue
			}
			if rmErr := os.Remove(fullPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				if firstErr == nil {
					firstErr = fmt.Errorf("launcher: remove stale checkpoint: %w", rmErr)
				}
				continue
			}
			removedAny = true
		}
		if removedAny {
			removed++
		}
	}
	return removed, firstErr
}

func (o *Orchestrator) cancelExecJobProcess(job *activeExecJob, reason string) {
	o.cancelExecJobProcessWithGrace(job, reason, defaultChildStopGrace)
}

func (o *Orchestrator) cancelExecJobProcessWithGrace(job *activeExecJob, reason string, grace time.Duration) {
	o.mu.Lock()
	job.markCancelled()
	mp := job.mp
	if o.lastExecTask.jobID == job.jobID &&
		(o.lastExecTask.state == "running" || o.lastExecTask.state == "awaiting_approval") {
		o.lastExecTask.state = "cancelled"
		o.lastExecTask.stage = ""
		o.lastExecTask.canResume = false
		o.lastExecTask.resumableTaskID = ""
		o.lastExecTask.summary = "Cancelling task"
		o.lastExecTask.detail = sanitizeLauncherText(reason, 240)
		o.lastExecTask.updatedAtUnixMs = time.Now().UTC().UnixMilli()
	}
	o.mu.Unlock()
	if mp != nil {
		mp.stopBounded(grace)
	}
}

func (o *Orchestrator) handleRunExecTask(vp ipc.VerifiedPrincipal, req ipc.UserIntentRequest) (ipc.UserIntentResponse, error) {
	if buildflags.DisableControlledExecution {
		return ipc.UserIntentResponse{}, errors.New("launcher: controlled execution is disabled on this build")
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return ipc.UserIntentResponse{}, errors.New("launcher: execution task prompt is required")
	}
	if len(prompt) > maxExecTaskPromptBytes {
		return ipc.UserIntentResponse{}, fmt.Errorf("launcher: execution task prompt exceeds %d bytes", maxExecTaskPromptBytes)
	}
	shareMode, displayIDs, maxSteps, err := normalizeExecTaskParams(req.ShareMode, req.DisplayIDs, req.MaxSteps)
	if err != nil {
		return ipc.UserIntentResponse{}, err
	}
	var (
		hasPointer bool
		pointerX   float64
		pointerY   float64
	)
	if req.HasPointer && !math.IsNaN(req.PointerX) && !math.IsInf(req.PointerX, 0) &&
		!math.IsNaN(req.PointerY) && !math.IsInf(req.PointerY, 0) {
		hasPointer = true
		pointerX = req.PointerX
		pointerY = req.PointerY
	}

	suffix, err := randHex12()
	if err != nil {
		return ipc.UserIntentResponse{}, fmt.Errorf("launcher: generate task ID: %w", err)
	}
	jobID := "job-" + suffix[:12]
	taskID := "task-" + suffix[12:]
	nowMs := time.Now().UTC().UnixMilli()

	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, errors.New("launcher: orchestrator closed")
	}
	if o.mode != "controlled_exec" || o.brokerClient == nil {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, errors.New("launcher: controlled_exec mode must be active before running execution tasks")
	}
	if o.activeExecJob != nil {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, errors.New("launcher: another execution task is already running")
	}
	job := &activeExecJob{
		jobID:    jobID,
		ownerID:  vp.PrincipalID,
		gen:      o.transitionGen,
		cancelCh: make(chan struct{}),
		done:     make(chan struct{}),
	}
	uiPID := o.uiPID
	appPID := o.approvalProc.pid()
	o.activeExecJob = job
	o.lastExecTask = execTaskSnapshot{
		taskID:          taskID,
		jobID:           jobID,
		ownerID:         vp.PrincipalID,
		state:           "running",
		stage:           "planning",
		stepCount:       0,
		maxSteps:        maxSteps,
		summary:         "Starting task",
		updatedAtUnixMs: nowMs,
	}
	snap := o.lastExecTask.toPayload()
	o.mu.Unlock()

	go o.runExecTaskAsync(job, execTaskLaunchParams{
		taskID:     taskID,
		prompt:     prompt,
		shareMode:  shareMode,
		displayIDs: displayIDs,
		maxSteps:   maxSteps,
		uiPID:      uiPID,
		appPID:     appPID,
		hasPointer: hasPointer,
		pointerX:   pointerX,
		pointerY:   pointerY,
	})

	return ipc.UserIntentResponse{
		Mode:        "controlled_exec",
		ApprovalPID: appPID,
		BrokerReady: true,
		ExecTask:    snap,
	}, nil
}

func (o *Orchestrator) handleResumeExecTask(vp ipc.VerifiedPrincipal, req ipc.UserIntentRequest) (ipc.UserIntentResponse, error) {
	if buildflags.DisableControlledExecution {
		return ipc.UserIntentResponse{}, errors.New("launcher: controlled execution is disabled on this build")
	}
	resumeTaskID := strings.TrimSpace(req.ResumeTaskID)
	if !isSafeExecTaskID(resumeTaskID) {
		return ipc.UserIntentResponse{}, errors.New("launcher: invalid resume task id")
	}
	followupPrompt := strings.TrimSpace(req.Prompt)
	if len(followupPrompt) > maxExecTaskPromptBytes {
		return ipc.UserIntentResponse{}, fmt.Errorf("launcher: execution task prompt exceeds %d bytes", maxExecTaskPromptBytes)
	}
	maxSteps := clampExecMaxSteps(req.MaxSteps)

	// Quick pre-check before touching checkpoint file on disk.
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, errors.New("launcher: orchestrator closed")
	}
	if o.mode != "controlled_exec" || o.brokerClient == nil {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, errors.New("launcher: controlled_exec mode must be active before resuming execution tasks")
	}
	if o.activeExecJob != nil {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, errors.New("launcher: another execution task is already running")
	}
	if o.lastExecTask.taskID == resumeTaskID && o.lastExecTask.ownerID != "" && o.lastExecTask.ownerID != vp.PrincipalID {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, ipc.ErrForbiddenRole
	}
	o.mu.Unlock()

	cpPath, cp, meta, err := o.loadAndValidateExecCheckpoint(resumeTaskID)
	if err != nil {
		return ipc.UserIntentResponse{}, err
	}
	// Authoritative principal check strictly from sidecar metadata (survives lastExecTask overwrites and restarts).
	if meta.OwnerPrincipalID != vp.PrincipalID {
		return ipc.UserIntentResponse{}, ipc.ErrForbiddenRole
	}

	shareMode, displayIDs, err := resolveResumeShareScope(meta, req.ShareMode, req.DisplayIDs)
	if err != nil {
		return ipc.UserIntentResponse{}, err
	}

	// Keep bootstrap prompt concise (<= 2048 UTF-8 bytes) and send bounded followup separately (<= 4096 runes)
	// so large follow-up prompts are never duplicated past the 128 KiB stdin bootstrap cap.
	bootBasePrompt := truncateUTF8Bytes(cp.effectivePrompt(), maxResumeBootPromptBytes)
	boundedFollowup := truncateRunes(followupPrompt, maxResumeFollowupPromptRunes)

	var jobID, runTaskID string
	for i := 0; i < 4; i++ {
		suffix, err := randHex12()
		if err != nil {
			return ipc.UserIntentResponse{}, fmt.Errorf("launcher: generate task ID: %w", err)
		}
		jobID = "job-" + suffix[:12]
		runTaskID = "task-" + suffix[12:]
		if runTaskID != resumeTaskID {
			break
		}
	}
	if runTaskID == "" || runTaskID == resumeTaskID || !isSafeExecTaskID(runTaskID) {
		return ipc.UserIntentResponse{}, errors.New("launcher: failed to allocate unique resume task ID")
	}
	nowMs := time.Now().UTC().UnixMilli()

	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, errors.New("launcher: orchestrator closed")
	}
	if o.mode != "controlled_exec" || o.brokerClient == nil {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, errors.New("launcher: controlled_exec mode must be active before resuming execution tasks")
	}
	if o.activeExecJob != nil {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, errors.New("launcher: another execution task is already running")
	}
	if o.lastExecTask.taskID == resumeTaskID && o.lastExecTask.ownerID != "" && o.lastExecTask.ownerID != vp.PrincipalID {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, ipc.ErrForbiddenRole
	}
	job := &activeExecJob{
		jobID:              jobID,
		ownerID:            vp.PrincipalID,
		sourceResumeTaskID: resumeTaskID,
		gen:                o.transitionGen,
		cancelCh:           make(chan struct{}),
		done:               make(chan struct{}),
	}
	uiPID := o.uiPID
	appPID := o.approvalProc.pid()
	o.activeExecJob = job
	o.lastExecTask = execTaskSnapshot{
		taskID:          runTaskID,
		jobID:           jobID,
		ownerID:         vp.PrincipalID,
		state:           "running",
		stage:           "planning",
		stepCount:       0,
		maxSteps:        maxSteps,
		summary:         "Resuming task",
		updatedAtUnixMs: nowMs,
	}
	snap := o.lastExecTask.toPayload()
	o.mu.Unlock()

	go o.runExecTaskAsync(job, execTaskLaunchParams{
		taskID:               runTaskID,
		sourceResumeTaskID:   resumeTaskID,
		baseStepSeq:          meta.BaseStepSeq,
		prompt:               bootBasePrompt,
		followupPrompt:       boundedFollowup,
		resumeCheckpointPath: cpPath,
		shareMode:            shareMode,
		displayIDs:           displayIDs,
		maxSteps:             maxSteps,
		uiPID:                uiPID,
		appPID:               appPID,
	})

	return ipc.UserIntentResponse{
		Mode:        "controlled_exec",
		ApprovalPID: appPID,
		BrokerReady: true,
		ExecTask:    snap,
	}, nil
}

func (o *Orchestrator) handleExecTaskStatus(vp ipc.VerifiedPrincipal, req ipc.UserIntentRequest) (ipc.UserIntentResponse, error) {
	reqJobID := strings.TrimSpace(req.JobID)
	o.mu.Lock()
	mode := o.mode
	appPID := o.approvalProc.pid()
	ready := o.brokerClient != nil && mode == "controlled_exec"
	last := o.lastExecTask
	o.mu.Unlock()

	if last.jobID == "" {
		if reqJobID != "" {
			return ipc.UserIntentResponse{}, errors.New("launcher: execution task job not found")
		}
		return ipc.UserIntentResponse{
			Mode:        mode,
			ApprovalPID: appPID,
			BrokerReady: ready,
			ExecTask:    &ipc.ExecTaskStatusPayload{State: "idle"},
		}, nil
	}
	if last.ownerID != vp.PrincipalID {
		return ipc.UserIntentResponse{}, ipc.ErrForbiddenRole
	}
	if reqJobID != "" && last.jobID != reqJobID {
		return ipc.UserIntentResponse{}, errors.New("launcher: execution task job not found")
	}
	return ipc.UserIntentResponse{
		Mode:        mode,
		ApprovalPID: appPID,
		BrokerReady: ready,
		ExecTask:    last.toPayload(),
	}, nil
}

func (o *Orchestrator) handleCancelExecTask(vp ipc.VerifiedPrincipal, req ipc.UserIntentRequest) (ipc.UserIntentResponse, error) {
	reqJobID := strings.TrimSpace(req.JobID)
	o.mu.Lock()
	mode := o.mode
	appPID := o.approvalProc.pid()
	ready := o.brokerClient != nil && mode == "controlled_exec"
	active := o.activeExecJob
	last := o.lastExecTask
	if active == nil {
		o.mu.Unlock()
		if last.jobID == "" {
			if reqJobID != "" {
				return ipc.UserIntentResponse{}, errors.New("launcher: execution task job not found")
			}
			return ipc.UserIntentResponse{
				Mode:        mode,
				ApprovalPID: appPID,
				BrokerReady: ready,
				ExecTask:    &ipc.ExecTaskStatusPayload{State: "idle"},
			}, nil
		}
		if last.ownerID != vp.PrincipalID {
			return ipc.UserIntentResponse{}, ipc.ErrForbiddenRole
		}
		if reqJobID != "" && last.jobID != reqJobID {
			return ipc.UserIntentResponse{}, errors.New("launcher: execution task job not found")
		}
		return ipc.UserIntentResponse{
			Mode:        mode,
			ApprovalPID: appPID,
			BrokerReady: ready,
			ExecTask:    last.toPayload(),
		}, nil
	}
	if active.ownerID != vp.PrincipalID {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, ipc.ErrForbiddenRole
	}
	if reqJobID != "" && reqJobID != active.jobID {
		o.mu.Unlock()
		return ipc.UserIntentResponse{}, errors.New("launcher: execution task job ID mismatch")
	}
	active.markCancelled()
	mp := active.mp
	if o.lastExecTask.jobID == active.jobID {
		o.lastExecTask.state = "cancelled"
		o.lastExecTask.stage = ""
		o.lastExecTask.canResume = false
		o.lastExecTask.resumableTaskID = ""
		o.lastExecTask.summary = "Cancelling task"
		o.lastExecTask.updatedAtUnixMs = time.Now().UTC().UnixMilli()
	}
	o.mu.Unlock()

	// Cancel ONLY the launcher-spawned dive-runtime process; never revoke unrelated MCP leases.
	if mp != nil {
		mp.stopBounded(defaultChildStopGrace)
	}
	timer := time.NewTimer(defaultChildStopGrace + 2*time.Second)
	select {
	case <-active.done:
	case <-timer.C:
	}
	timer.Stop()

	o.mu.Lock()
	resSnap := o.lastExecTask
	mode = o.mode
	appPID = o.approvalProc.pid()
	ready = o.brokerClient != nil && mode == "controlled_exec"
	o.mu.Unlock()
	return ipc.UserIntentResponse{
		Mode:        mode,
		ApprovalPID: appPID,
		BrokerReady: ready,
		ExecTask:    resSnap.toPayload(),
	}, nil
}

func (o *Orchestrator) finalizeExecJobState(
	job *activeExecJob,
	taskID, sourceResumeTaskID string,
	state, summary, detail string,
	canResume bool,
	resumableTaskID string,
	allowSourceFallback bool,
) {
	if job.cancelFlag.Load() {
		state = "cancelled"
	}
	switch {
	case state == "completed":
		canResume = false
		resumableTaskID = ""
		o.deleteExecCheckpoint(taskID)
		if sourceResumeTaskID != "" && sourceResumeTaskID != taskID {
			o.deleteExecCheckpoint(sourceResumeTaskID)
		}
	case state == "cancelled":
		canResume = false
		resumableTaskID = ""
		o.deleteExecCheckpoint(taskID)
	case canResume && resumableTaskID != "":
		if sourceResumeTaskID != "" && sourceResumeTaskID != resumableTaskID {
			o.deleteExecCheckpoint(sourceResumeTaskID)
		}
	default:
		o.deleteExecCheckpoint(taskID)
		if allowSourceFallback && sourceResumeTaskID != "" && sourceResumeTaskID != taskID && o.isExecCheckpointResumable(sourceResumeTaskID, job.ownerID) {
			canResume = true
			resumableTaskID = sourceResumeTaskID
		} else {
			canResume = false
			resumableTaskID = ""
			if sourceResumeTaskID != "" && sourceResumeTaskID != taskID {
				o.deleteExecCheckpoint(sourceResumeTaskID)
			}
		}
	}
	o.mu.Lock()
	if o.lastExecTask.jobID == job.jobID {
		o.lastExecTask.state = state
		o.lastExecTask.stage = ""
		o.lastExecTask.canResume = canResume
		o.lastExecTask.resumableTaskID = resumableTaskID
		if summary != "" {
			o.lastExecTask.summary = sanitizeLauncherText(summary, 240)
		}
		o.lastExecTask.detail = sanitizeLauncherText(detail, 512)
		o.lastExecTask.updatedAtUnixMs = time.Now().UTC().UnixMilli()
	}
	if o.activeExecJob == job {
		o.activeExecJob = nil
	}
	o.mu.Unlock()
}

func (o *Orchestrator) runExecTaskAsync(
	job *activeExecJob,
	params execTaskLaunchParams,
) {
	taskID := params.taskID
	sourceResumeTaskID := params.sourceResumeTaskID
	shareMode := params.shareMode
	displayIDs := params.displayIDs
	maxSteps := params.maxSteps
	uiPID := params.uiPID
	appPID := params.appPID
	var unconsumedTicket string
	defer func() {
		if unconsumedTicket != "" {
			_ = os.Remove(unconsumedTicket)
		}
		o.mu.Lock()
		if o.activeExecJob == job {
			o.activeExecJob = nil
		}
		o.mu.Unlock()
		job.markDone()
	}()

	finishJob := func(state, summary, detail string, canResume bool, resumableTaskID string, allowSourceFallback bool) {
		o.finalizeExecJobState(job, taskID, sourceResumeTaskID, state, summary, detail, canResume, resumableTaskID, allowSourceFallback)
	}

	isStaleOrCancelled := func() bool {
		o.mu.Lock()
		defer o.mu.Unlock()
		return job.cancelFlag.Load() || o.closed || o.mode != "controlled_exec" || o.transitionGen != job.gen
	}

	if isStaleOrCancelled() {
		finishJob("cancelled", "Task cancelled", "", false, "", false)
		return
	}

	bins, err := DiscoverSiblingBinaries(o.bins.Dir)
	if err != nil {
		finishJob("failed", "Sibling binary verification failed", err.Error(), false, "", true)
		return
	}

	o.mu.Lock()
	customConfigPath := strings.TrimSpace(o.configPath)
	o.mu.Unlock()

	convMode, reflectMode, maxPrefixImgs := o.configuredPlannerRuntimeArgs()
	args := buildExecTaskArgs(
		params,
		customConfigPath,
		strings.TrimSpace(o.configuredUILang()),
		convMode,
		reflectMode,
		maxPrefixImgs,
		formatExcludePIDsArg(os.Getpid(), uiPID, appPID),
	)

	// Reset broker session web taint on every fresh human-initiated task (UI / voice bar),
	// preserving windowLock and never exposing taint reset to RoleMCP.
	if isStaleOrCancelled() {
		finishJob("cancelled", "Task cancelled", "", false, "", false)
		return
	}
	o.mu.Lock()
	bc := o.brokerClient
	o.mu.Unlock()
	if bc != nil {
		resetCtx, resetCancel := context.WithTimeout(context.Background(), 2*time.Second)
		if rErr := bc.Call(resetCtx, ipc.MsgResetSessionTaint, map[string]any{}, nil); rErr != nil {
			o.logger.Warn("launcher: reset broker session taint before human task failed", "task_id", taskID, "err", rErr)
		}
		resetCancel()
	}
	if isStaleOrCancelled() {
		finishJob("cancelled", "Task cancelled", "", false, "", false)
		return
	}

	cmd := exec.Command(bins.Runtime, args...)
	cmd.Env = replaceOrAppendEnv(os.Environ(), config.LocalLLMTokenFileEnv, o.localLLM.TokenFilePath())
	configureBackgroundCmd(cmd)

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		finishJob("failed", "Failed to create runtime stdin pipe", err.Error(), false, "", true)
		return
	}
	stdoutPR, stdoutPW, err := os.Pipe()
	if err != nil {
		_ = stdinPipe.Close()
		finishJob("failed", "Failed to create runtime stdout pipe", err.Error(), false, "", true)
		return
	}
	stderrPR, stderrPW, err := os.Pipe()
	if err != nil {
		_ = stdinPipe.Close()
		_ = stdoutPR.Close()
		_ = stdoutPW.Close()
		finishJob("failed", "Failed to create runtime stderr pipe", err.Error(), false, "", true)
		return
	}
	cmd.Stdout = stdoutPW
	cmd.Stderr = stderrPW

	if isStaleOrCancelled() {
		_ = stdinPipe.Close()
		_ = stdoutPR.Close()
		_ = stdoutPW.Close()
		_ = stderrPR.Close()
		_ = stderrPW.Close()
		finishJob("cancelled", "Task cancelled", "", false, "", false)
		return
	}

	mp, err := startManaged(cmd)
	_ = stdoutPW.Close()
	_ = stderrPW.Close()
	if err != nil {
		_ = stdinPipe.Close()
		_ = stdoutPR.Close()
		_ = stderrPR.Close()
		finishJob("failed", "Failed to start dive-runtime", err.Error(), false, "", true)
		return
	}
	defer func() {
		_ = stdoutPR.Close()
		_ = stderrPR.Close()
	}()

	o.mu.Lock()
	job.mp = mp
	stale := job.cancelFlag.Load() || o.closed || o.mode != "controlled_exec" || o.transitionGen != job.gen
	o.mu.Unlock()
	if stale {
		_ = stdinPipe.Close()
		mp.stopBounded(2 * time.Second)
		finishJob("cancelled", "Task cancelled", "", false, "", false)
		return
	}

	if err := o.guard.Attach(mp.pid()); err != nil {
		_ = stdinPipe.Close()
		mp.stopBounded(2 * time.Second)
		finishJob("failed", "Failed to attach dive-runtime to process guard", err.Error(), false, "", true)
		return
	}

	provCtx, provCancel := context.WithTimeout(context.Background(), 5*time.Second)
	prov, err := o.provisionBrokerPeer(provCtx, domain.RoleRuntime, mp.pid(), bins.Runtime)
	provCancel()
	if err != nil {
		_ = stdinPipe.Close()
		mp.stopBounded(2 * time.Second)
		finishJob("failed", "Failed to provision runtime ticket", err.Error(), false, "", true)
		return
	}
	unconsumedTicket = prov.TicketPath

	// Recheck generation/cancellation strictly BEFORE writing stdin bootstrap JSON.
	if isStaleOrCancelled() {
		_ = stdinPipe.Close()
		mp.stopBounded(2 * time.Second)
		finishJob("cancelled", "Task cancelled", "", false, "", false)
		return
	}

	var rawBoot []byte
	if params.resumeCheckpointPath != "" {
		bootPayload := struct {
			TicketPath     string `json:"ticket_path"`
			Prompt         string `json:"prompt"`
			FollowupPrompt string `json:"followup_prompt,omitempty"`
			MaxSteps       int    `json:"max_steps,omitempty"`
		}{
			TicketPath:     prov.TicketPath,
			Prompt:         params.prompt,
			FollowupPrompt: params.followupPrompt,
			MaxSteps:       maxSteps,
		}
		rawBoot, err = json.Marshal(bootPayload)
		bootPayload.Prompt = ""
		bootPayload.FollowupPrompt = ""
	} else if params.hasPointer {
		bootPayload := struct {
			TicketPath string  `json:"ticket_path"`
			Prompt     string  `json:"prompt"`
			HasPointer bool    `json:"has_pointer"`
			PointerX   float64 `json:"pointer_x"`
			PointerY   float64 `json:"pointer_y"`
		}{
			TicketPath: prov.TicketPath,
			Prompt:     params.prompt,
			HasPointer: true,
			PointerX:   params.pointerX,
			PointerY:   params.pointerY,
		}
		rawBoot, err = json.Marshal(bootPayload)
		bootPayload.Prompt = ""
	} else {
		bootPayload := struct {
			TicketPath string `json:"ticket_path"`
			Prompt     string `json:"prompt"`
		}{
			TicketPath: prov.TicketPath,
			Prompt:     params.prompt,
		}
		rawBoot, err = json.Marshal(bootPayload)
		bootPayload.Prompt = ""
	}
	if err != nil {
		_ = stdinPipe.Close()
		mp.stopBounded(2 * time.Second)
		finishJob("failed", "Failed to encode runtime bootstrap", err.Error(), false, "", true)
		return
	}
	rawBoot = append(rawBoot, '\n')
	if len(rawBoot) > maxRuntimeStdinBootstrapBytes {
		clear(rawBoot)
		_ = stdinPipe.Close()
		mp.stopBounded(2 * time.Second)
		finishJob("failed", "Runtime bootstrap payload exceeds size limit", "", false, "", true)
		return
	}
	_, wErr := stdinPipe.Write(rawBoot)
	clear(rawBoot)
	cErr := stdinPipe.Close()
	// os/exec's Wait() closes StdinPipe automatically if a fast child exits right after
	// reading the bootstrap payload; ignore os.ErrClosed when Write succeeded.
	if wErr != nil || (cErr != nil && !errors.Is(cErr, os.ErrClosed)) {
		mp.stopBounded(2 * time.Second)
		finishJob("failed", "Failed to send runtime bootstrap", errors.Join(wErr, cErr).Error(), false, "", wErr != nil)
		return
	}

	// Drain stderr (DIVE_PROGRESS: JSON lines) and bounded stdout (RunResult JSON) concurrently.
	// Using os.Pipe() with parent write ends closed prevents cmd.Wait() from truncating output.
	var drainWG sync.WaitGroup
	var drainMu sync.Mutex
	var stdoutBytes []byte
	var stdoutTruncated bool
	var stderrTail string

	drainWG.Add(2)
	go func() {
		defer drainWG.Done()
		b, _ := io.ReadAll(io.LimitReader(stdoutPR, maxRuntimeStdoutBytes))
		truncated := false
		if len(b) == maxRuntimeStdoutBytes {
			n, _ := io.Copy(io.Discard, stdoutPR)
			truncated = n > 0
		}
		drainMu.Lock()
		stdoutBytes = b
		stdoutTruncated = truncated
		drainMu.Unlock()
	}()
	go func() {
		defer drainWG.Done()
		scanner := bufio.NewScanner(stderrPR)
		scanner.Buffer(make([]byte, 0, 8*1024), 64*1024)
		var lastLines []string
		const prefix = "DIVE_PROGRESS:"
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, prefix) {
				var p struct {
					Stage            string `json:"stage"`
					Step             int    `json:"step"`
					Detail           string `json:"detail"`
					CostNanoUSD      int64  `json:"cost_nano_usd"`
					CostTokens       int64  `json:"cost_tokens"`
					CostPricedReqs   int64  `json:"cost_priced_reqs"`
					CostUnpricedReqs int64  `json:"cost_unpriced_reqs"`
				}
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, prefix)), &p); err == nil {
					nextState := ""
					nextStage := ""
					switch p.Stage {
					case "awaiting_approval":
						nextState = "awaiting_approval"
						nextStage = "awaiting_approval"
					case "planning", "executing", "verifying":
						nextState = "running"
						nextStage = p.Stage
					}
					hasCost := p.CostNanoUSD > 0 || p.CostTokens > 0 || p.CostPricedReqs > 0 || p.CostUnpricedReqs > 0
					if nextState != "" || hasCost {
						o.mu.Lock()
						if !job.cancelFlag.Load() && o.lastExecTask.jobID == job.jobID &&
							(o.lastExecTask.state == "running" || o.lastExecTask.state == "awaiting_approval") {
							if nextState != "" {
								o.lastExecTask.state = nextState
							}
							if nextStage != "" {
								o.lastExecTask.stage = nextStage
							}
							displayStep := p.Step
							if params.baseStepSeq > 0 && p.Step > params.baseStepSeq {
								displayStep = p.Step - params.baseStepSeq
							}
							if displayStep > o.lastExecTask.stepCount {
								o.lastExecTask.stepCount = displayStep
							}
							if d := sanitizeLauncherText(p.Detail, 240); d != "" {
								o.lastExecTask.detail = d
							}
							if p.CostNanoUSD > o.lastExecTask.costNanoUSD {
								o.lastExecTask.costNanoUSD = p.CostNanoUSD
							}
							if p.CostTokens > o.lastExecTask.costTokens {
								o.lastExecTask.costTokens = p.CostTokens
							}
							if p.CostPricedReqs > o.lastExecTask.costPricedReqs {
								o.lastExecTask.costPricedReqs = p.CostPricedReqs
							}
							if p.CostUnpricedReqs > o.lastExecTask.costUnpricedReqs {
								o.lastExecTask.costUnpricedReqs = p.CostUnpricedReqs
							}
							o.lastExecTask.updatedAtUnixMs = time.Now().UTC().UnixMilli()
						}
						o.mu.Unlock()
					}
				}
				continue
			}
			sanitized := sanitizeLauncherText(line, 240)
			if sanitized != "" {
				lastLines = append(lastLines, sanitized)
				if len(lastLines) > 4 {
					lastLines = lastLines[len(lastLines)-4:]
				}
			}
		}
		tail := strings.Join(lastLines, " | ")
		drainMu.Lock()
		stderrTail = tail
		drainMu.Unlock()
	}()

	waitErr := <-mp.done
	drainDone := make(chan struct{})
	go func() {
		drainWG.Wait()
		close(drainDone)
	}()
	// Bound post-exit pipe draining so an orphaned grandchild inheriting stdout/stderr
	// can never wedge activeExecJob cleanup.
	drainTimer := time.NewTimer(1 * time.Second)
	select {
	case <-drainDone:
	case <-drainTimer.C:
	}
	drainTimer.Stop()

	drainMu.Lock()
	finalStdout := stdoutBytes
	finalStdoutTruncated := stdoutTruncated
	finalStderrTail := stderrTail
	drainMu.Unlock()

	if job.cancelFlag.Load() {
		finishJob("cancelled", "Task cancelled", "", false, "", false)
		return
	}

	if finalStdoutTruncated {
		detail := "runtime stdout exceeded 256 KiB limit"
		if finalStderrTail != "" {
			detail = detail + " | " + finalStderrTail
		}
		finishJob("failed", "Runtime output truncated", detail, false, "", false)
		return
	}

	var rtResult struct {
		TaskID           string          `json:"TaskID"`
		Status           string          `json:"Status"`
		StepsRun         int             `json:"StepsRun"`
		Summary          string          `json:"Summary"`
		ClarifyQuestion  string          `json:"ClarifyQuestion"`
		Detail           string          `json:"Detail"`
		Checkpoint       json.RawMessage `json:"Checkpoint"`
		CostNanoUSD      int64           `json:"cost_nano_usd"`
		CostTokens       int64           `json:"cost_tokens"`
		CostPricedReqs   int64           `json:"cost_priced_reqs"`
		CostUnpricedReqs int64           `json:"cost_unpriced_reqs"`
	}
	if len(finalStdout) > 0 && json.Unmarshal(finalStdout, &rtResult) == nil && rtResult.Status != "" {
		o.mu.Lock()
		if o.lastExecTask.jobID == job.jobID {
			if rtResult.StepsRun > o.lastExecTask.stepCount {
				o.lastExecTask.stepCount = rtResult.StepsRun
			}
			if rtResult.ClarifyQuestion != "" {
				o.lastExecTask.clarifyQuestion = sanitizeLauncherText(rtResult.ClarifyQuestion, 240)
			}
			if rtResult.CostNanoUSD > o.lastExecTask.costNanoUSD {
				o.lastExecTask.costNanoUSD = rtResult.CostNanoUSD
			}
			if rtResult.CostTokens > o.lastExecTask.costTokens {
				o.lastExecTask.costTokens = rtResult.CostTokens
			}
			if rtResult.CostPricedReqs > o.lastExecTask.costPricedReqs {
				o.lastExecTask.costPricedReqs = rtResult.CostPricedReqs
			}
			if rtResult.CostUnpricedReqs > o.lastExecTask.costUnpricedReqs {
				o.lastExecTask.costUnpricedReqs = rtResult.CostUnpricedReqs
			}
		}
		o.mu.Unlock()

		state := "paused"
		switch rtResult.Status {
		case "completed":
			state = "completed"
		case "failed":
			state = "failed"
		}
		canResume := false
		resumableTaskID := ""
		if state == "paused" && !job.cancelFlag.Load() && len(bytes.TrimSpace(rtResult.Checkpoint)) > 0 {
			cpMeta := execCheckpointMeta{
				OwnerPrincipalID: job.ownerID,
				ShareMode:        shareMode,
				DisplayIDs:       displayIDs,
			}
			if err := o.writeExecCheckpointAtomic(taskID, rtResult.Checkpoint, cpMeta); err != nil {
				o.logger.Warn("launcher: paused checkpoint rejected fail-closed", "task_id", taskID, "err", err)
			} else {
				canResume = true
				resumableTaskID = taskID
			}
		}
		summary := rtResult.Summary
		detail := rtResult.Detail
		if rtResult.ClarifyQuestion != "" {
			if summary == "" {
				summary = rtResult.ClarifyQuestion
			}
			if detail == "" || detail == "planner requested user clarification before acting" {
				detail = rtResult.ClarifyQuestion
			}
		}
		if summary == "" {
			summary = "Task " + state
		}
		if detail == "" && finalStderrTail != "" && state == "failed" {
			detail = finalStderrTail
		}
		finishJob(state, summary, detail, canResume, resumableTaskID, false)
		return
	}

	if waitErr != nil {
		detail := finalStderrTail
		if detail == "" {
			detail = waitErr.Error()
		}
		finishJob("failed", "Runtime task exited with error", detail, false, "", false)
		return
	}
	finishJob("paused", "Task ended", finalStderrTail, false, "", false)
}

func resolveAppRevealPath(exePath string) string {
	clean := filepath.Clean(strings.TrimSpace(exePath))
	if clean == "" || clean == "." {
		return ""
	}
	cur := clean
	for {
		if strings.HasSuffix(strings.ToLower(filepath.Base(cur)), ".app") {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		cur = parent
	}
}

func (o *Orchestrator) handleRevealAppInFinder(ctx context.Context) (ipc.UserIntentResponse, error) {
	if runtime.GOOS != "darwin" {
		return ipc.UserIntentResponse{
			Mode:   o.currentMode(),
			Detail: "reveal_app_in_finder is only available on macOS",
		}, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return ipc.UserIntentResponse{}, fmt.Errorf("launcher: resolve executable for reveal: %w", err)
	}
	if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && resolved != "" {
		exe = resolved
	}
	target := resolveAppRevealPath(exe)
	if target == "" {
		return ipc.UserIntentResponse{}, errors.New("launcher: empty executable reveal path")
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := exec.CommandContext(rctx, "/usr/bin/open", "-R", target).Run(); err != nil {
		return ipc.UserIntentResponse{}, fmt.Errorf("launcher: reveal app in Finder failed: %w", err)
	}
	return ipc.UserIntentResponse{
		Mode:   o.currentMode(),
		Detail: "revealed in Finder",
	}, nil
}

// MCPConfigJSON returns a ready-to-paste Claude Desktop / Cursor MCP client config snippet
// WITHOUT silently attaching --accept-execution-consent (Codex P0-01: user must explicitly opt in
// after reviewing controlled execution permissions!).
func MCPConfigJSON(launcherExe string) (string, error) {
	return MCPConfigForHost(launcherExe, "default")
}

// MCPConfigForHost returns a zero-secret, ready-to-copy MCP configuration snippet for the requested
// host ("default"/"claude"/"cursor", "antigravity"/"agy", "codex", "opencode", or "all").
// None of the emitted snippets silently inject --accept-execution-consent.
func MCPConfigForHost(launcherExe, host string) (string, error) {
	if strings.TrimSpace(launcherExe) == "" {
		exe, err := os.Executable()
		if err != nil {
			launcherExe = "dive-launcher"
		} else {
			launcherExe = exe
		}
	}
	const consentNote = "Add \"--accept-execution-consent\" to args ONLY after reviewing controlled execution & OS approval requirements."
	mcpServersCfg := func() map[string]any {
		return map[string]any{
			"mcpServers": map[string]any{
				"divemakeup": map[string]any{
					"command": launcherExe,
					"args":    []string{"--mcp-stdio"},
				},
			},
		}
	}
	opencodeCfg := func() map[string]any {
		return map[string]any{
			"mcp": map[string]any{
				"divemakeup": map[string]any{
					"type":    "local",
					"command": []string{launcherExe, "--mcp-stdio"},
				},
			},
		}
	}
	codexTOML := func() string {
		return fmt.Sprintf(
			"# %s\n[mcp_servers.divemakeup]\ncommand = %s\nargs = [\"--mcp-stdio\"]\n",
			consentNote,
			strconv.Quote(launcherExe),
		)
	}

	switch strings.ToLower(strings.TrimSpace(host)) {
	case "", "default", "claude", "claude_desktop", "claude-desktop", "cursor", "antigravity", "agy":
		raw, err := json.MarshalIndent(mcpServersCfg(), "", "  ")
		if err != nil {
			return "", err
		}
		return string(raw) + "\n", nil
	case "codex":
		return codexTOML(), nil
	case "opencode":
		raw, err := json.MarshalIndent(opencodeCfg(), "", "  ")
		if err != nil {
			return "", err
		}
		return string(raw) + "\n", nil
	case "all":
		bundle := map[string]any{
			"antigravity":    mcpServersCfg(),
			"claude_desktop": mcpServersCfg(),
			"cursor":         mcpServersCfg(),
			"codex_toml":     codexTOML(),
			"opencode":       opencodeCfg(),
		}
		raw, err := json.MarshalIndent(bundle, "", "  ")
		if err != nil {
			return "", err
		}
		return string(raw) + "\n", nil
	default:
		return "", fmt.Errorf("launcher: unsupported --mcp-host %q (allowed: default, antigravity, agy, claude, cursor, codex, opencode, all)", host)
	}
}
