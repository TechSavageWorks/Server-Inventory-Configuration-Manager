package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func replTestSeal(p []byte) ([]byte, error) {
	out := make([]byte, len(p))
	for i, b := range p {
		out[i] = b ^ 0x5a
	}
	return out, nil
}

func TestConsoleAddsPollsAndManagesAgentsWithoutStoringKeys(t *testing.T) {
	agent, _, _, receiver, _ := replTestSetup(t)
	dir := t.TempDir()
	key := replNewAgentKey()
	config := replAgentConfig{KeyHash: replKeyHash(key)}
	certificate, thumbprint, err := replAgentCertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	server, err := startReplAgentServer("127.0.0.1:0", agent, config, certificate, thumbprint, "3.3.0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	address := "127.0.0.1:" + strconv.Itoa(server.Port())
	path := filepath.Join(t.TempDir(), "Replication", "agents.json")
	console, err := newReplConsole(path, replTestSeal, replTestSeal)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := console.Add(ctx, address, thumbprint, replNewAgentKey(), false); err == nil {
		t.Fatal("an agent was added with the wrong key")
	}
	record, err := console.Add(ctx, address, thumbprint, key, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte(key)) {
		t.Fatal("the agent key is stored in plain text")
	}
	client, err := console.Client(record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.SaveJob(ctx, replTestSpec(receiver)); err != nil {
		t.Fatal(err)
	}
	console.Refresh(ctx)
	rows, summary := console.Rows()
	if len(rows) != 1 || !rows[0].Live.Reachable || rows[0].Live.Version != "3.3.0" || len(rows[0].Live.Jobs) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	if summary.Jobs != 1 || summary.Behind != 1 {
		t.Fatalf("a job that has not run yet is behind: %+v", summary)
	}
	again, err := newReplConsole(path, replTestSeal, replTestSeal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.Client(record.ID); err != nil {
		t.Fatal(err)
	}
	// A restart (an update) still shows the last known jobs until the
	// agent answers again, never "No replication jobs yet".
	if rows, _ := again.Rows(); len(rows) != 1 || rows[0].Live.Reachable || len(rows[0].Live.Jobs) != 1 {
		t.Fatalf("the last known jobs were lost on restart: %+v", rows)
	}
	// Not asked yet is not "not answering" (rule 381).
	if rows, sum := again.Rows(); !rows[0].Live.Pending || sum.Unreachable != 0 {
		t.Fatalf("an agent nobody asked yet counts as not answering: %+v %+v", rows[0].Live, sum)
	}
	if cached, _ := os.ReadFile(replLiveCachePath(path)); bytes.Contains(cached, []byte(key)) {
		t.Fatal("the agent key reached the last known jobs file")
	}
	// Taken off the list and paired again, also after a restart, it is the
	// same server for its drive plan and its unfinished cutover (rule 684).
	if err := again.Forget(record.ID); err != nil {
		t.Fatal(err)
	}
	if again, err = newReplConsole(path, replTestSeal, replTestSeal); err != nil {
		t.Fatal(err)
	}
	if back, err := again.Add(ctx, address, thumbprint, key, false); err != nil || back.ID != record.ID || len(again.gone) != 0 {
		t.Fatalf("paired again: %+v %v", back, err)
	}
	server.Stop()
	console.Refresh(ctx)
	rows, summary = console.Rows()
	if rows[0].Live.Reachable || rows[0].Live.Pending || rows[0].Live.Error == "" || len(rows[0].Live.Jobs) != 1 || summary.Unreachable != 1 {
		t.Fatalf("unreachable row %+v", rows[0].Live)
	}
	if err := console.Forget(record.ID); err != nil {
		t.Fatal(err)
	}
	if rows, _ := console.Rows(); len(rows) != 0 {
		t.Fatal("the agent was not forgotten")
	}
	for _, bad := range []string{"", "a b", `\\host\share`, "host:99999"} {
		if _, err := replAgentAddress(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if got, _ := replAgentAddress("srv01"); !strings.HasSuffix(got, ":44390") {
		t.Fatal("the default agent port was not added")
	}
}

// Rule 405: why a cutover was refused goes to the job's log, unchanged on its
// way to the page.
func TestARefusalIsKeptForTheLog(t *testing.T) {
	seen := httptest.NewRecorder()
	r := &replRefusal{ResponseWriter: seen}
	r.WriteHeader(http.StatusConflict)
	_, _ = r.Write([]byte(`{"ok":false,"error":"The cutover was not started: drive D: has not been copied yet."}`))
	if r.Why() != "drive D: has not been copied yet." || seen.Code != http.StatusConflict || !strings.Contains(seen.Body.String(), "drive D:") {
		t.Fatal(r.Why(), seen.Code, seen.Body)
	}
	r = &replRefusal{ResponseWriter: httptest.NewRecorder()}
	r.WriteHeader(http.StatusOK)
	_, _ = r.Write([]byte(`{"ok":true}`))
	if r.Why() != "" {
		t.Fatal(r.Why())
	}
}
