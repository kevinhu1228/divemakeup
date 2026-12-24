package observe

import (
	"sync"
	"time"
)

const defaultSleepWakeDriftThreshold = 10 * time.Second

// sleepWakeDetector detects OS suspend/resume transitions purely in Go by comparing
// elapsed wall-clock time against elapsed monotonic time. A forward drift strictly
// exceeding threshold indicates the host slept while monotonic time paused.
type sleepWakeDetector struct {
	mu        sync.Mutex
	threshold time.Duration
	clock     func() (wallNano int64, monoNano int64)
	lastWall  int64
	lastMono  int64
	init      bool
}

func newSleepWakeDetector(threshold time.Duration, clock func() (wallNano int64, monoNano int64)) *sleepWakeDetector {
	if threshold <= 0 {
		threshold = defaultSleepWakeDriftThreshold
	}
	if clock == nil {
		monoEpoch := time.Now()
		clock = func() (int64, int64) {
			now := time.Now()
			return now.UnixNano(), now.Sub(monoEpoch).Nanoseconds()
		}
	}
	return &sleepWakeDetector{
		threshold: threshold,
		clock:     clock,
	}
}

// Check records the current wall/monotonic sample and returns true once when
// (wallDelta - monoDelta) > threshold since the previous sample.
func (d *sleepWakeDetector) Check() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	wall, mono := d.clock()
	if !d.init {
		d.lastWall = wall
		d.lastMono = mono
		d.init = true
		return false
	}
	wallDelta := time.Duration(wall - d.lastWall)
	monoDelta := time.Duration(mono - d.lastMono)
	d.lastWall = wall
	d.lastMono = mono
	return wallDelta-monoDelta > d.threshold
}
