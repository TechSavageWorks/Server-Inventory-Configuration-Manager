package continuousrepl_test

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

// Repeat handoffs and WAL creation, retirement and recreation within
// each history. Rotate whole histories to bound private temporary storage.
func runStockClock(t *testing.T, minutes string) {
	t.Helper()
	if os.Getenv("SIMM_SWITCH_ROWS") != "" {
		t.Fatal("use either the scale trial or the sustained trial")
	}
	var duration time.Duration
	switch minutes {
	case "1":
		duration = time.Minute
	case "60":
		duration = time.Hour
	case "90":
		duration = 90 * time.Minute
	default:
		t.Fatal("expected SIMM_ENDURANCE_MINUTES unset, 1, 60 or 90")
	}
	start := time.Now()
	var movements, cycles int
	var peak uint64
	for round := 1; ; round++ {
		rows := []int{256, 512, 1024}[(round-1)%3]
		batch := []int{16, 32, 8}[(round-1)%3]
		const repeats = 3
		complete := false
		if !t.Run(fmt.Sprintf("history-%05d", round), func(t *testing.T) {
			exerciseStockSwitch(t, rows, batch, repeats)
			complete = true
		}) || !complete {
			t.Fatal("incomplete SQLite history")
		}
		cycles += repeats
		movements += 4 * batch * repeats
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		if mem.HeapAlloc > peak {
			peak = mem.HeapAlloc
		}
		elapsed := time.Since(start)
		t.Logf("stock histories=%d cycles=%d movements=%d reopens=%d elapsed_ns=%d heap_sample_max=%d heap_now=%d sys=%d gc=%d goroutines=%d",
			round, cycles, movements, 17*cycles, elapsed.Nanoseconds(), peak, mem.HeapAlloc, mem.Sys, mem.NumGC, runtime.NumGoroutine())
		if elapsed >= duration {
			return
		}
	}
}
