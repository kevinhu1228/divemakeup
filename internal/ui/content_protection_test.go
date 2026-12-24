package ui

import (
	"sync"
	"testing"

	"github.com/egoist/mygo"
)

func TestContentProtectionEnabledInDefaultBuild(t *testing.T) {
	if qaVisibleForBlackbox {
		t.Fatalf("qa_visible_for_blackbox build tag MUST NOT be active in default or release builds")
	}
}

func TestWindowProtectionLatchDeduplication(t *testing.T) {
	var latch windowProtectionLatch

	if latch.shouldApply(nil, true) {
		t.Fatal("nil window must never apply")
	}

	w1 := new(mygo.Window)
	w2 := new(mygo.Window)

	if !latch.shouldApply(w1, true) {
		t.Fatal("first apply for w1=true should return true")
	}
	if latch.shouldApply(w1, true) {
		t.Fatal("repeated apply for w1=true should be skipped")
	}
	if !latch.shouldApply(w2, true) {
		t.Fatal("distinct window w2=true should apply independently")
	}
	if !latch.shouldApply(w1, false) {
		t.Fatal("transition w1 true->false should apply")
	}
	if latch.shouldApply(w1, false) {
		t.Fatal("repeated apply for w1=false should be skipped")
	}
	if !latch.shouldApply(w1, true) {
		t.Fatal("transition w1 false->true should apply")
	}

	latch.clearWindow(w1)
	if !latch.shouldApply(w1, true) {
		t.Fatal("after clearWindow, w1=true should re-apply")
	}
}

func TestWindowProtectionLatchBoundedEviction(t *testing.T) {
	var latch windowProtectionLatch
	wins := make([]*mygo.Window, maxWindowProtectionCacheEntries+2)
	for i := range wins {
		wins[i] = new(mygo.Window)
		if !latch.shouldApply(wins[i], true) {
			t.Fatalf("window %d initial apply should return true", i)
		}
	}
	if len(latch.state) > maxWindowProtectionCacheEntries {
		t.Fatalf("latch exceeded bound: got %d, max %d", len(latch.state), maxWindowProtectionCacheEntries)
	}
}

func TestWindowProtectionLatchConcurrentRace(t *testing.T) {
	var latch windowProtectionLatch
	wins := []*mygo.Window{new(mygo.Window), new(mygo.Window), new(mygo.Window)}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				w := wins[(id+i)%len(wins)]
				target := (id+i)%2 == 0
				_ = latch.shouldApply(w, target)
				if i%25 == 0 {
					latch.clearWindow(w)
				}
			}
		}(g)
	}
	wg.Wait()
}
