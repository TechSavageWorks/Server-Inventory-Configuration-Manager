package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVMReceiverTargetHandlerDispatchAndAuth(t *testing.T) {
	dir := t.TempDir()
	rec, err := startVMReceiverWith("127.0.0.1:0", vmReceiverConfig{Folder: dir}, nil)
	if err != nil {
		t.Fatalf("startVMReceiverWith: %v", err)
	}
	defer rec.Stop()

	addr := fmt.Sprintf("127.0.0.1:%d", rec.Port())
	wrongClient, err := newReplTargetClient(addr, rec.Thumbprint(), strings.Repeat("0", 64))
	if err != nil {
		t.Fatalf("newReplTargetClient(wrong): %v", err)
	}
	status, _, _, err := wrongClient.Proxy(context.Background(), http.MethodGet, "info", "", nil)
	if err != nil {
		t.Fatalf("Proxy(wrong): %v", err)
	}
	if status != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token, got %d", status)
	}

	goodClient, err := newReplTargetClient(addr, rec.Thumbprint(), rec.targetKey)
	if err != nil {
		t.Fatalf("newReplTargetClient(good): %v", err)
	}
	status, _, _, err = goodClient.Proxy(context.Background(), http.MethodGet, "info", "", nil)
	if err != nil {
		t.Fatalf("Proxy(nil TargetHandler): %v", err)
	}
	if status != http.StatusNotFound {
		t.Fatalf("expected 404 when TargetHandler is nil, got %d", status)
	}

	// The pairing code manages the target too, unless it needs its key.
	sender := *goodClient
	sender.code = rec.Code()
	if status, _, _, err := sender.Proxy(context.Background(), http.MethodGet, "info", "", nil); err != nil || status != http.StatusNotFound {
		t.Fatalf("pairing code on a target without a handler: %d %v", status, err)
	}
	rec.requireTargetKey = true
	defer func() { rec.requireTargetKey = false }()
	for _, route := range []string{"info", "source-link", "volsync", "livecut", "boothere", "failover", "monitor"} {
		status, _, _, err = sender.Proxy(context.Background(), http.MethodPost, route, "", nil)
		if err != nil || status != http.StatusForbidden {
			t.Fatalf("disk sender on %s: %d %v", route, status, err)
		}
	}
	called := false
	rec.SetTargetHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.URL.Path != "/v1/target/info" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(replTargetInfo{OK: true, Computer: "TARGET-NODE01"})
	}))

	info, err := goodClient.Info(context.Background())
	if err != nil {
		t.Fatalf("Info after SetTargetHandler: %v", err)
	}
	if !called || !info.OK || info.Computer != "TARGET-NODE01" {
		t.Fatalf("unexpected target handler response: called=%v info=%+v", called, info)
	}
	if _, _, body, pErr := goodClient.Proxy(context.Background(), http.MethodGet, "unknown", "", nil); pErr != nil || !strings.Contains(strings.ToLower(string(body)), "not found") {
		t.Fatalf("unexpected fallback answer: err=%v body=%q", pErr, string(body))
	}
}

func TestTargetSyncFileIfNewer(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src", "state.json")
	dst := filepath.Join(dir, "dst", "state.json")
	if err := os.MkdirAll(filepath.Dir(src), 0700); err != nil {
		t.Fatal(err)
	}
	tOld := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	tMid := tOld.Add(5 * time.Minute)
	tNew := tOld.Add(10 * time.Minute)

	if err := os.WriteFile(src, []byte("v1"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(src, tOld, tOld); err != nil {
		t.Fatal(err)
	}
	if err := targetSyncFileIfNewer(src, dst); err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	if raw, err := os.ReadFile(dst); err != nil || string(raw) != "v1" {
		t.Fatalf("expected dst=v1, got %q (%v)", string(raw), err)
	}

	// Destination is newer: must NOT overwrite.
	if err := os.WriteFile(dst, []byte("newer-dst"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dst, tMid, tMid); err != nil {
		t.Fatal(err)
	}
	if err := targetSyncFileIfNewer(src, dst); err != nil {
		t.Fatalf("sync when dst newer: %v", err)
	}
	if raw, err := os.ReadFile(dst); err != nil || string(raw) != "newer-dst" {
		t.Fatalf("expected newer dst preserved, got %q (%v)", string(raw), err)
	}

	// Source becomes newer: must overwrite dst.
	if err := os.WriteFile(src, []byte("v2"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(src, tNew, tNew); err != nil {
		t.Fatal(err)
	}
	if err := targetSyncFileIfNewer(src, dst); err != nil {
		t.Fatalf("sync when src newer: %v", err)
	}
	if raw, err := os.ReadFile(dst); err != nil || string(raw) != "v2" {
		t.Fatalf("expected dst overwritten with v2, got %q (%v)", string(raw), err)
	}
}
