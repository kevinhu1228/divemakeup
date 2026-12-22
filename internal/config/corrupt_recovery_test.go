package config

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/buildflags"
)

const corruptRecoveryHelperEnv = "DIVE_TEST_CORRUPT_RECOVERY_CONFIG"

// TestCorruptRecoveryHelperProcess is one "launch" for the subprocess test below, not a test itself.
func TestCorruptRecoveryHelperProcess(t *testing.T) {
	path := os.Getenv(corruptRecoveryHelperEnv)
	if path == "" {
		t.Skip("helper process only")
	}
	st, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("RESULT mode=%s tier=%s recovered=%v created=%v reason=%s", res.Config.Execution.EffectiveStartupMode(),
		res.Config.Execution.EffectiveApprovalTier(), res.RecoveredFromCorrupt, res.CreatedDefault, res.RecoveryReason)
}

// A damaged config.json must be backed up and atomically replaced in place (zero ENOENT window) so
// subsequent launches stay read-only/standard instead of falling back to permissive defaults.
func TestCorruptConfigStaysReadOnlyAcrossProcesses(t *testing.T) {
	for name, damaged := range map[string]string{
		"truncated":               `{"schema_version": 1, "execution": {"startup_mo`,
		"unknown execution field": `{"schema_version": 1, "execution": {"startup_mode": "readonly", "approval_tier": "strict", "zz": 1}}`,
		"unknown top-level key":   `{"schema_version": 1, "future_top_level": {"enabled": true}}`,
		"top-level typo exec":     `{"schema_version": 1, "executions": {"startup_mode": "readonly"}}`,
		"empty":                   ``,
		"oversized":               strings.Repeat(" ", maxConfigBytes+1),
		"inline secret":           `{"schema_version": 1, "provider": {"active": "mock", "api_key": "sk-secret-123"}}`,
		"duplicate shadow secret": `{"schema_version": 1, "provider": {"api_key": "sk-secret-shadow", "active": "mock", "API_KEY": "safe"}}`,
		"duplicate non-secret":    `{"schema_version": 1, "execution": {"startup_mode": "readonly", "startup_mode": "auto"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
				t.Fatal(err)
			}
			launch := func() string {
				t.Helper()
				cmd := exec.Command(os.Args[0], "-test.run=^TestCorruptRecoveryHelperProcess$", "-test.v")
				cmd.Env = append(os.Environ(), corruptRecoveryHelperEnv+"="+path)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("launch failed: %v\n%s", err, out)
				}
				return string(out)
			}
			first := launch()
			if !strings.Contains(first, "mode=readonly tier=standard recovered=true created=false") {
				t.Fatalf("first launch: %s", first)
			}
			if strings.Contains(first, "sk-secret") {
				t.Fatalf("secret leaked in recovery output: %s", first)
			}
			if got := launch(); !strings.Contains(got, "mode=readonly tier=standard recovered=false created=false") {
				t.Fatalf("second launch must stay read-only: %s", got)
			}
			backups, _ := filepath.Glob(path + ".corrupt.*")
			if len(backups) != 1 {
				t.Fatalf("expected one backup, got %v", backups)
			}
			if raw, err := os.ReadFile(backups[0]); err != nil || string(raw) != damaged {
				t.Fatalf("backup must keep the user's original bytes (err=%v)", err)
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*.tmp.*")); len(left) != 0 {
				t.Fatalf("temp files left behind: %v", left)
			}
		})
	}
}

func TestUnknownNonSecurityFieldsAreIgnoredAndPreserveSafetyMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	secretKeyName := "sk-live-secret-keyname-999"
	raw := `{
		"schema_version": 1,
		"execution": {"startup_mode": "readonly", "approval_tier": "strict"},
		"ui": {"language": "en", "future_widget": "supersecret-val", "` + secretKeyName + `": 1},
		"provider": {"active": "mock", "qwen_region": "cn", "qwen_model": "qwen3.8-omni-flash-realtime", "gemini_model": "gemini-4-live", "future_hint": "abc"}
	}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.Load()
	if err != nil {
		t.Fatalf("Load unexpected error: %v", err)
	}
	if res.RecoveredFromCorrupt {
		t.Fatalf("non-security unknown fields must NOT quarantine config (reason=%q)", res.RecoveryReason)
	}
	if res.Config.Execution.StartupMode != ExecutionModeReadOnly || res.Config.Execution.ApprovalTier != ApprovalPolicyStrict {
		t.Fatalf("expected readonly+strict preserved, got %+v", res.Config.Execution)
	}
	wantIgnored := []string{"provider.<unknown>", "ui.<unknown>"}
	if !slices.Equal(res.IgnoredUnknownFields, wantIgnored) {
		t.Fatalf("IgnoredUnknownFields = %v, want %v", res.IgnoredUnknownFields, wantIgnored)
	}
	joined := strings.Join(res.IgnoredUnknownFields, ",")
	for _, forbidden := range []string{"future_widget", "future_hint", "supersecret-val", secretKeyName} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("IgnoredUnknownFields leaked raw key/value %q: %v", forbidden, res.IgnoredUnknownFields)
		}
	}
	sum := sha256.Sum256([]byte(raw))
	if !res.FileExisted || res.FileSize != int64(len(raw)) || res.FileSHA256 != hex.EncodeToString(sum[:]) || res.FileModTime.IsZero() {
		t.Fatalf("unexpected file stamp: %+v", res)
	}
	if backups, _ := filepath.Glob(path + ".corrupt.*"); len(backups) != 0 {
		t.Fatalf("unexpected backup files: %v", backups)
	}
}

func TestFutureSchemaVersionFailsClosedWithoutOverwritingDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	future := `{"schema_version": 99, "execution": {"startup_mode": "auto", "new_future_guard": true}}`
	if err := os.WriteFile(path, []byte(future), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.Load()
	if err != nil {
		t.Fatalf("Load unexpected error: %v", err)
	}
	if !res.RecoveredFromCorrupt || res.RecoveryReason != "unsupported future schema_version" {
		t.Fatalf("unexpected load result: %+v", res)
	}
	if res.Config.Execution.EffectiveStartupMode() != ExecutionModeReadOnly || res.Config.Execution.EffectiveApprovalTier() != ApprovalPolicyStandard {
		t.Fatalf("future schema must fail closed to readonly/standard, got %+v", res.Config.Execution)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != future {
		t.Fatalf("future config.json must NOT be overwritten on disk (err=%v, got=%q)", err, string(after))
	}
	if backups, _ := filepath.Glob(path + ".corrupt.*"); len(backups) != 0 {
		t.Fatalf("future config.json must NOT be quarantined, got backups %v", backups)
	}
}

func TestRecoveryReasonRedactsRawEnumValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	secretEnum := "sk-pasted-secret-999"
	raw := `{"schema_version": 1, "execution": {"startup_mode": "` + secretEnum + `"}}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.Load()
	if err != nil {
		t.Fatalf("Load unexpected error: %v", err)
	}
	if !res.RecoveredFromCorrupt {
		t.Fatal("expected corrupt recovery")
	}
	if strings.Contains(res.RecoveryReason, secretEnum) || strings.Contains(res.RecoveryReason, "sk-pasted") {
		t.Fatalf("RecoveryReason leaked raw user value: %q", res.RecoveryReason)
	}
}

func TestSymlinkConfigFailsClosedWithoutFollowing(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.json")
	valid := `{"schema_version": 1, "execution": {"startup_mode": "auto", "approval_tier": "relaxed_safe"}}`
	if err := os.WriteFile(target, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	st, err := NewStore(link)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.Load()
	if err == nil {
		t.Fatal("expected error for symlink config.json")
	}
	if res.Config.Execution.EffectiveStartupMode() != ExecutionModeReadOnly || res.Config.Execution.EffectiveApprovalTier() != ApprovalPolicyStandard {
		t.Fatalf("symlink must fail closed to readonly/standard, got %+v", res.Config.Execution)
	}
	after, _ := os.ReadFile(target)
	if string(after) != valid {
		t.Fatalf("symlink target was modified: %q", string(after))
	}
}

func TestMissingConfigStillUsesFirstRunDefaults(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.Load()
	if err != nil || !res.CreatedDefault {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if got, want := res.Config.Execution, DefaultConfig().Execution; got != want {
		t.Fatalf("missing file: execution=%+v want %+v", got, want)
	}
}

func TestUnreadableConfigFailsClosed(t *testing.T) {
	// A directory at the config path cannot be read as a file on any OS.
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.Load()
	if err == nil {
		t.Fatal("expected a read error")
	}
	if res.Config.Execution.EffectiveStartupMode() != ExecutionModeReadOnly {
		t.Fatalf("read error returned mode %q", res.Config.Execution.EffectiveStartupMode())
	}
}

func TestRecoveryNeverOverwritesConcurrentReplacement(t *testing.T) {
	t.Run("valid_replacement_wins_and_is_reparsed", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.json")
		st, err := NewStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`{"schema_version":1,"broken`), 0o600); err != nil {
			t.Fatal(err)
		}
		oldRaw, origInfo, err := readBoundedFileWithInfo(path, maxConfigBytes)
		if err != nil {
			t.Fatal(err)
		}
		// Atomically replace config.json with a new inode containing a valid config.
		replacementCfg := DefaultConfig()
		replacementCfg.UI.Language = "fr"
		replacementCfg.Execution = ExecutionConfig{StartupMode: ExecutionModeReadOnly, ApprovalTier: ApprovalPolicyStrict}
		if err := st.Save(replacementCfg); err != nil {
			t.Fatal(err)
		}
		afterSave, _ := os.ReadFile(path)

		res, recErr := st.recoverCorruptLocked(LoadResult{Path: path}, origInfo, oldRaw, "malformed json syntax")
		if recErr != nil {
			t.Fatalf("recoverCorruptLocked failed: %v", recErr)
		}
		if res.RecoveredFromCorrupt {
			t.Fatalf("expected concurrent valid replacement to clear recovery flag, got %+v", res)
		}
		if res.Config.UI.Language != "fr" || res.Config.Execution.StartupMode != ExecutionModeReadOnly || res.Config.Execution.ApprovalTier != ApprovalPolicyStrict {
			t.Fatalf("expected replacement config parsed, got %+v", res.Config)
		}
		if !res.FileExisted || res.FileSHA256 != sha256Hex(afterSave) {
			t.Fatalf("expected replacement file stamp, got %+v", res)
		}
		if raw, _ := os.ReadFile(path); string(raw) != string(afterSave) {
			t.Fatalf("replacement was overwritten: %q", raw)
		}
		if backups, _ := filepath.Glob(path + ".corrupt.*"); len(backups) != 0 {
			t.Fatalf("concurrent replacement must NOT be quarantined: %v", backups)
		}
	})

	t.Run("unreadable_replacement_fails_closed_without_overwrite", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.json")
		st, err := NewStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`old-corrupt`), 0o600); err != nil {
			t.Fatal(err)
		}
		oldRaw, origInfo, err := readBoundedFileWithInfo(path, maxConfigBytes)
		if err != nil {
			t.Fatal(err)
		}
		tmp := filepath.Join(dir, "new-corrupt.tmp")
		newBytes := []byte(`{"schema_version":1,"newer_corrupt`)
		if err := os.WriteFile(tmp, newBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, path); err != nil {
			t.Fatal(err)
		}

		res, recErr := st.recoverCorruptLocked(LoadResult{Path: path}, origInfo, oldRaw, "malformed json syntax")
		if recErr != nil {
			t.Fatalf("recoverCorruptLocked failed: %v", recErr)
		}
		if !res.RecoveredFromCorrupt || !res.ReadError || res.Config.Execution.EffectiveStartupMode() != ExecutionModeReadOnly {
			t.Fatalf("expected fail-closed in-memory result, got %+v", res)
		}
		if raw, _ := os.ReadFile(path); string(raw) != string(newBytes) {
			t.Fatalf("replacement was overwritten: %q", raw)
		}
		if backups, _ := filepath.Glob(path + ".corrupt.*"); len(backups) != 0 {
			t.Fatalf("concurrent replacement must NOT be quarantined: %v", backups)
		}
	})

	if buildflags.DisableControlledExecution {
		return
	}
	if DefaultConfig().Execution == failClosedConfig().Execution {
		t.Fatal("fail-closed config must differ from the permissive defaults")
	}
}

func TestCrossProcessLockfileBreaksStaleLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	lockPath := path + ".lock"
	if err := os.WriteFile(lockPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-(crossProcessLockStaleAge + 2*time.Second))
	if err := os.Chtimes(lockPath, stale, stale); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(DefaultConfig()); err != nil {
		t.Fatalf("Save should break stale lockfile: %v", err)
	}
	if _, err := os.Lstat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("lockfile should be removed after Save, stat err=%v", err)
	}
}
