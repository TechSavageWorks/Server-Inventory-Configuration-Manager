package continuousrepl

import (
	"crypto/ed25519"
	"runtime"
	"sync"
)

// A replay reads only the known prefix in groups. A suffix of unknown
// length still needs the ordinary entry-by-entry EOF and length checks.
const guardBatchEntries = 256

func guardReadSize(entries uint64) int {
	if entries > guardBatchEntries {
		entries = guardBatchEntries
	}
	return int(entries) * guardEntry
}

// Verify every independent signature over the original message. All
// workers join before the caller checks links in order or reuses the
// buffer. Never share a mutable digest, file or cursor between workers.
func verifyGuardBatch(key ed25519.PublicKey, b []byte) bool {
	if len(key) != ed25519.PublicKeySize || len(b) == 0 || len(b)%guardEntry != 0 || len(b) > guardBatchEntries*guardEntry {
		return false
	}
	count := len(b) / guardEntry
	workers := runtime.GOMAXPROCS(0)
	if workers > 4 {
		workers = 4
	}
	if workers == 1 || count < 32 {
		return verifyGuardRun(key, b)
	}
	var ok [4]bool
	var wg sync.WaitGroup
	for i := 1; i < workers; i++ {
		lo, hi := count*i/workers, count*(i+1)/workers
		wg.Add(1)
		go func(i int, part []byte) {
			defer wg.Done()
			ok[i] = verifyGuardRun(key, part)
		}(i, b[lo*guardEntry:hi*guardEntry])
	}
	ok[0] = verifyGuardRun(key, b[:count/workers*guardEntry])
	wg.Wait()
	for _, valid := range ok[:workers] {
		if !valid {
			return false
		}
	}
	return true
}

func verifyGuardRun(key ed25519.PublicKey, b []byte) bool {
	for len(b) > 0 {
		if !ed25519.Verify(key, guardEntryMessage(b[:guardBody]), b[guardBody:guardEntry]) {
			return false
		}
		b = b[guardEntry:]
	}
	return true
}
