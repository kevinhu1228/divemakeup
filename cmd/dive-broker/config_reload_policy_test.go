package main

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/web-casa/divemakeup/internal/broker"
	"github.com/web-casa/divemakeup/internal/buildflags"
	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
)

func newTestSafetyBroker(t *testing.T, tier broker.ApprovalTier) *broker.SafetyBroker {
	t.Helper()
	epochs := domain.NewEpochController()
	b, err := broker.NewSafetyBroker(broker.Config{
		SessionID: "reload-test",
		Epochs:    epochs,
		Ledger:    broker.NewInputLedger("reload-test", epochs.Current(), ""),
		Executor:  smokeNoopExecutor{},
		Verifier:  smokeVerifier,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SetApprovalTier(tier); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestConfigReloadNeverLoosensSafetyMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	st, err := config.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	reload := func() (string, broker.ApprovalTier, bool) {
		t.Helper()
		res, err := st.Load()
		if err != nil {
			t.Fatal(err)
		}
		return executionPolicyFromReload(res)
	}

	if _, _, ok := reload(); ok {
		t.Fatal("a missing file must keep the current mode, not apply the defaults")
	}

	if err := os.WriteFile(path, []byte(`{"schema_version": 1, "exec`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, poll := range []string{"damaged file", "replacement file"} {
		mode, tier, ok := reload()
		if !ok || mode != "read_only" || tier != broker.ApprovalTierStandard {
			t.Fatalf("%s: mode=%q tier=%q ok=%v", poll, mode, tier, ok)
		}
	}

	if buildflags.DisableControlledExecution {
		return
	}
	cfg := config.DefaultConfig()
	cfg.Execution = config.ExecutionConfig{StartupMode: config.ExecutionModeApproval, ApprovalTier: config.ApprovalPolicyStrict}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if mode, tier, ok := reload(); !ok || mode != "standard" || tier != broker.ApprovalTierStrict {
		t.Fatalf("valid file: mode=%q tier=%q ok=%v", mode, tier, ok)
	}
}

func TestBrokerStartupAndHotReloadFailClosedMatrix(t *testing.T) {
	if buildflags.DisableControlledExecution {
		t.Skip("controlled execution disabled in store build")
	}

	t.Run("startup_readonly_locks_broker_immediately", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		st, err := config.NewStore(path)
		if err != nil {
			t.Fatal(err)
		}
		cfg := config.DefaultConfig()
		cfg.Execution = config.ExecutionConfig{
			StartupMode:  config.ExecutionModeReadOnly,
			ApprovalTier: config.ApprovalPolicyStrict,
		}
		if err := st.Save(cfg); err != nil {
			t.Fatal(err)
		}

		b := newTestSafetyBroker(t, broker.ApprovalTierRelaxedSafe)
		var mode atomic.Value
		mode.Store("relaxed_safe")
		var everExisted bool
		ok, stamp := applyBrokerConfigReload(nil, st, b, nil, nil, nil, &mode, true, &everExisted)
		if !ok || !stamp.exists || !everExisted {
			t.Fatalf("expected ok=true stamp.exists=true everExisted=true, got ok=%v stamp=%+v ever=%v", ok, stamp, everExisted)
		}
		if !b.IsReadOnlyLocked() || b.ApprovalTier() != broker.ApprovalTierStandard || mode.Load().(string) != "read_only" {
			t.Fatalf("startup readonly failed: locked=%v tier=%s mode=%v", b.IsReadOnlyLocked(), b.ApprovalTier(), mode.Load())
		}
	})

	t.Run("corrupt_disappear_and_dir_error_lock_then_recover_on_valid_save", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		st, err := config.NewStore(path)
		if err != nil {
			t.Fatal(err)
		}
		b := newTestSafetyBroker(t, broker.ApprovalTierRelaxedSafe)
		var mode atomic.Value
		mode.Store("relaxed_safe")
		var everExisted bool

		// 1. Brand-new install (never existed): preserve CLI flag tier.
		if ok, _ := applyBrokerConfigReload(nil, st, b, nil, nil, nil, &mode, true, &everExisted); !ok {
			t.Fatal("missing initial config should keep CLI tier")
		}
		if b.IsReadOnlyLocked() || b.ApprovalTier() != broker.ApprovalTierRelaxedSafe || everExisted {
			t.Fatalf("initial missing config mutated broker: locked=%v tier=%s ever=%v", b.IsReadOnlyLocked(), b.ApprovalTier(), everExisted)
		}

		// 2. Valid user save unlocks/configures strict/auto.
		validCfg := config.DefaultConfig()
		validCfg.Execution = config.ExecutionConfig{StartupMode: config.ExecutionModeAuto, ApprovalTier: config.ApprovalPolicyRelaxedSafe}
		if err := st.Save(validCfg); err != nil {
			t.Fatal(err)
		}
		ok, stamp := applyBrokerConfigReload(nil, st, b, nil, nil, nil, &mode, true, &everExisted)
		if !ok || !stamp.exists || !everExisted || b.IsReadOnlyLocked() || b.ApprovalTier() != broker.ApprovalTierRelaxedSafe {
			t.Fatalf("valid save failed: ok=%v stamp=%+v ever=%v locked=%v tier=%s", ok, stamp, everExisted, b.IsReadOnlyLocked(), b.ApprovalTier())
		}

		// 3. Corrupt hot-reload quarantines and locks read_only/standard.
		if err := os.WriteFile(path, []byte(`{"schema_version":1,"execution":{"bad":1}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		ok, postStamp := applyBrokerConfigReload(nil, st, b, nil, nil, nil, &mode, true, &everExisted)
		if !ok || !postStamp.exists || !b.IsReadOnlyLocked() || b.ApprovalTier() != broker.ApprovalTierStandard || mode.Load().(string) != "read_only" {
			t.Fatalf("corrupt reload must lock read_only/standard: ok=%v postStamp=%+v locked=%v tier=%s mode=%v", ok, postStamp, b.IsReadOnlyLocked(), b.ApprovalTier(), mode.Load())
		}

		// 4. Recovery back to valid config save works.
		validCfg.Execution = config.ExecutionConfig{StartupMode: config.ExecutionModeApproval, ApprovalTier: config.ApprovalPolicyStrict}
		if err := st.Save(validCfg); err != nil {
			t.Fatal(err)
		}
		if ok, _ := applyBrokerConfigReload(nil, st, b, nil, nil, nil, &mode, true, &everExisted); !ok || b.IsReadOnlyLocked() || b.ApprovalTier() != broker.ApprovalTierStrict || mode.Load().(string) != "standard" {
			t.Fatalf("valid recovery failed: locked=%v tier=%s mode=%v", b.IsReadOnlyLocked(), b.ApprovalTier(), mode.Load())
		}

		// 5. File disappearance after existing locks fail-closed.
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if ok, _ := applyBrokerConfigReload(nil, st, b, nil, nil, nil, &mode, true, &everExisted); ok || !b.IsReadOnlyLocked() || b.ApprovalTier() != broker.ApprovalTierStandard || mode.Load().(string) != "read_only" {
			t.Fatalf("disappeared config must lock fail-closed: ok=%v locked=%v tier=%s mode=%v", ok, b.IsReadOnlyLocked(), b.ApprovalTier(), mode.Load())
		}

		// 6. Unreadable path (directory replacing config.json) locks fail-closed.
		if err := st.Save(validCfg); err != nil {
			t.Fatal(err)
		}
		if ok, _ := applyBrokerConfigReload(nil, st, b, nil, nil, nil, &mode, true, &everExisted); !ok || b.IsReadOnlyLocked() {
			t.Fatalf("expected unlock before dir test")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if ok, _ := applyBrokerConfigReload(nil, st, b, nil, nil, nil, &mode, true, &everExisted); ok || !b.IsReadOnlyLocked() || b.ApprovalTier() != broker.ApprovalTierStandard || mode.Load().(string) != "read_only" {
			t.Fatalf("unreadable dir config must lock fail-closed: ok=%v locked=%v tier=%s mode=%v", ok, b.IsReadOnlyLocked(), b.ApprovalTier(), mode.Load())
		}
	})
}
