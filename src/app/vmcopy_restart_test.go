package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Windows PE can start rebooting before the restart response is delivered.
// Test the actual HTTP client, including its normal copy retry machinery.
func TestFailbackRestartSentOnce(t *testing.T) {
	for _, tc := range []string{"disconnected", "short-body", "refused", "redirect", "not-confirmed", "accepted"} {
		t.Run(tc, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == vmReceiverAPI+"hello" {
					vmReceiverJSON(w, map[string]bool{"ok": true})
					return
				}
				if r.Method != http.MethodPost || r.URL.Path != vmReceiverAPI+"restart" {
					http.NotFound(w, r)
					return
				}
				requests.Add(1)
				switch tc {
				case "disconnected":
					panic(http.ErrAbortHandler)
				case "short-body":
					w.Header().Set("Content-Length", "80")
					w.Write([]byte("{"))
				case "refused":
					vmReceiverError(w, http.StatusInternalServerError, "restart failed")
				case "redirect":
					http.Redirect(w, r, r.URL.Path, http.StatusTemporaryRedirect)
				case "not-confirmed":
					vmReceiverJSON(w, map[string]bool{"ok": false})
				case "accepted":
					vmReceiverJSON(w, map[string]bool{"ok": true})
				}
			}))
			defer server.Close()
			thumb := sha256.Sum256(server.Certificate().Raw)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := vmReceiverRestart(ctx, server.Listener.Addr().String(), hex.EncodeToString(thumb[:]), "local-test")
			if (err == nil) != (tc == "accepted") || requests.Load() != 1 {
				t.Fatalf("got %d restart requests, result %v", requests.Load(), err)
			}
		})
	}
}

func TestFailbackRestartExcludesNewCopies(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	var unlock sync.Once
	resume := func() { unlock.Do(func() { close(release) }) }
	receiver, err := startVMReceiverWith("127.0.0.1:0", vmReceiverConfig{Folder: t.TempDir(), Restart: func() error {
		switch calls.Add(1) {
		case 1:
			return errors.New("failed to start")
		case 2:
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return errors.New("unexpected additional restart")
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Stop()
	defer resume()
	address := "127.0.0.1:" + strconv.Itoa(receiver.Port())
	restart := func() error { return vmReceiverRestart(ctx, address, receiver.Thumbprint(), receiver.Code()) }
	// A disk name has been claimed but the session has not yet been published.
	receiver.mu.Lock()
	receiver.names["pending.vhdx"] = ""
	receiver.mu.Unlock()
	if restart() == nil || calls.Load() != 0 {
		t.Fatal("restarted while opening the disk")
	}
	receiver.mu.Lock()
	delete(receiver.names, "pending.vhdx")
	receiver.mu.Unlock()
	if restart() == nil || calls.Load() != 1 {
		t.Fatal("a refused restart was acknowledged or retried")
	}
	// A fresh request after an explicit failure can start the restart.
	done := make(chan error, 1)
	go func() { done <- restart() }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("restart never started")
	}
	refuse := func() {
		t.Helper()
		if restart() == nil || calls.Load() != 2 {
			t.Fatal("duplicate restart reached the operating system")
		}
		sink, err := newVMRemoteSink(ctx, address, receiver.Thumbprint(), receiver.Code(), "late.vhdx")
		if err != nil {
			t.Fatal(err)
		}
		defer sink.Close()
		if _, _, err = sink.Open("source", 8<<20, 1<<20); err == nil || receiver.ActiveSessions() != 0 {
			t.Fatal("opened a copy after a restart request")
		}
	}
	refuse()
	resume()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	refuse()
}
