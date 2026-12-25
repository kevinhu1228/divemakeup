package telemetry

import (
	"math"
	"sync"
	"testing"
)

func TestV093CostTrackerCacheCreationAndReadSeparation(t *testing.T) {
	// Anthropic claude-sonnet-4-5:
	// Input $3.00/1M, Cache Read $0.30/1M, Cache Creation $3.75/1M (1.25x), Output $15.00/1M.
	// Total input = 2000 (800 uncached + 700 cache read + 500 cache write), output = 200:
	//   800 * 3000  = 2_400_000
	//   700 * 300   =   210_000
	//   500 * 3750  = 1_875_000
	//   200 * 15000 = 3_000_000
	//   total       = 7_485_000 nanoUSD.
	tr := NewCostTracker()
	snap, priced := tr.Record(UsageRecord{
		Provider:                 "anthropic",
		Model:                    "claude-sonnet-4-5",
		InputTokens:              2000,
		CachedInputTokens:        700,
		CacheCreationInputTokens: 500,
		OutputTokens:             200,
	})
	if !priced {
		t.Fatal("expected claude-sonnet-4-5 priced")
	}
	if snap.InputTokens != 2000 || snap.CachedInputTokens != 700 || snap.CacheCreationInputTokens != 500 || snap.OutputTokens != 200 {
		t.Fatalf("cache read/write tokens merged or lost: %+v", snap)
	}
	if snap.TotalNanoUSD != 7_485_000 {
		t.Fatalf("TotalNanoUSD = %d, want 7485000", snap.TotalNanoUSD)
	}

	// Non-claude model routed via anthropic_compat still bills cache creation at 1.25x input rate.
	fallbackTr := NewCostTracker()
	fSnap, fPriced := fallbackTr.Record(UsageRecord{
		Provider:                 "anthropic_compat",
		Model:                    "deepseek-chat",
		InputTokens:              1000,
		CachedInputTokens:        0,
		CacheCreationInputTokens: 1000,
	})
	// deepseek-chat input = 270_000_000 nano/1M; 1.25x = 337_500_000 nano/1M -> 337_500 nanoUSD.
	if !fPriced || fSnap.TotalNanoUSD != 337_500 || fSnap.CacheCreationInputTokens != 1000 || fSnap.CachedInputTokens != 0 {
		t.Fatalf("anthropic_compat fallback billing unexpected: priced=%v snap=%+v", fPriced, fSnap)
	}

	// CacheCreationInputTokens clamped to remaining input after CachedInputTokens.
	clampTr := NewCostTracker()
	cSnap, _ := clampTr.Record(UsageRecord{
		Provider:                 "anthropic",
		Model:                    "claude-haiku-4-5",
		InputTokens:              1000,
		CachedInputTokens:        600,
		CacheCreationInputTokens: 900, // clamped to 400
	})
	// 600 * 80 + 400 * 1000 = 48_000 + 400_000 = 448_000 nanoUSD.
	if cSnap.CachedInputTokens != 600 || cSnap.CacheCreationInputTokens != 400 || cSnap.TotalNanoUSD != 448_000 {
		t.Fatalf("cache creation clamp unexpected: %+v", cSnap)
	}

	// Negative counts clamp to zero; overflow saturates without wrapping.
	ovTr := NewCostTracker()
	ovSnap, _ := ovTr.Record(UsageRecord{
		Provider:                 "anthropic",
		Model:                    "claude-opus-4",
		InputTokens:              math.MaxInt64,
		CachedInputTokens:        -10,
		CacheCreationInputTokens: math.MaxInt64,
	})
	if ovSnap.CachedInputTokens != 0 || ovSnap.CacheCreationInputTokens != math.MaxInt64 || ovSnap.TotalNanoUSD != math.MaxInt64 {
		t.Fatalf("overflow saturation failed: %+v", ovSnap)
	}

	// Concurrent accumulation under -race.
	raceTr := NewCostTracker()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				raceTr.Record(UsageRecord{
					Provider:                 "anthropic",
					Model:                    "claude-sonnet-4-5",
					InputTokens:              100,
					CachedInputTokens:        30,
					CacheCreationInputTokens: 20,
				})
			}
		}()
	}
	wg.Wait()
	rSnap := raceTr.Snapshot()
	if rSnap.CachedInputTokens != 12_000 || rSnap.CacheCreationInputTokens != 8_000 || rSnap.InputTokens != 40_000 {
		t.Fatalf("concurrent cache totals mismatch: %+v", rSnap)
	}
}
