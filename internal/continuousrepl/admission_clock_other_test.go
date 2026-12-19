//go:build !windows && simm_repl_lab

package continuousrepl

import (
	"testing"
	"time"
)

// Retain monotonic durations for the portable synthetic lab.
func admissionClock(_ *testing.T) (func() (int64, bool), int64) {
	base := time.Now()
	return func() (int64, bool) { return time.Since(base).Nanoseconds(), true }, int64(time.Second)
}
