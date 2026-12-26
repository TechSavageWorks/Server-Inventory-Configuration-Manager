//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestP7StoppedShape(t *testing.T) {
	dir := t.TempDir()
	h := func(s string) string { return nativeHash(s) }
	old := tripPlan{Name: "fixture", Prior: "job", Work: filepath.Join(dir, "old", "run"), MediaDir: filepath.Join(dir, "previous"), MoveIP: "192.168.123.35", ReturnIP: "192.168.123.36", ProtectionIP: "192.168.123.37", ClientDrain: true, FallbackBase: filepath.Join(dir, "image.vhdx"), FallbackBaseSHA: h("disk"), FallbackZIPMiB: 512}
	p := old
	p.Name = "new"
	p.Work = filepath.Join(dir, "new", "run")
	p.MoveIP, p.ReturnIP, p.ProtectionIP = "192.168.123.38", "192.168.123.39", "192.168.123.40"
	p.StoppedHistory, p.Retirement, p.StoppedProof = "old", h("claim"), h("proof")
	if !old.stoppedShape() || !p.stoppedShape() || !stoppedPair(old, p) {
		t.Fatal("distinct operation")
	}
	for _, change := range []func(*tripPlan){
		func(q *tripPlan) { q.Name = old.Name }, func(q *tripPlan) { q.MoveIP = old.ReturnIP }, func(q *tripPlan) { q.ReturnIP = old.ProtectionIP }, func(q *tripPlan) { q.ProtectionIP = old.MoveIP }, func(q *tripPlan) { q.ClientDrain = false }, func(q *tripPlan) { q.Work = old.Work }, func(q *tripPlan) { q.StoppedHistory = ".." }, func(q *tripPlan) { q.StoppedHistory = "new" }, func(q *tripPlan) { q.StoppedHistory = "" }, func(q *tripPlan) { q.StoppedProof = "" }, func(q *tripPlan) { q.StoppedProof = q.Retirement }, func(q *tripPlan) { q.Agent = "new" }, func(q *tripPlan) { q.TestIP = "192.168.123.45" }, func(q *tripPlan) { q.FallbackBaseSHA = h("other disk") }, func(q *tripPlan) { q.ConfirmedReturn = h("other") }, func(q *tripPlan) { q.ReconciledOperation = "x" }, func(q *tripPlan) { q.ReconciledDigest = h("wrong") }, func(q *tripPlan) { q.ClosedHistory = "past" }, func(q *tripPlan) { q.Retirement = "" }, func(q *tripPlan) { q.StoppedHistory = "bad/dir" },
	} {
		q := p
		change(&q)
		if stoppedPair(old, q) {
			t.Fatal("bad resumption")
		}
	}
	if stoppedPair(p, p) {
		t.Fatal("replay")
	}
}
func TestP7StoppedReceipt(t *testing.T) {
	ts := time.Now().UTC()
	prev := tripReview{ID: "old", At: ts.Add(-time.Hour)}
	r := tripReview{At: ts, Jobs: nativeHash("jobs"), Prior: nativeHash("prior")}
	n := tripPlan{Prior: "prior", Retirement: nativeHash(prev)}
	s := tripStoppedCopy{Used: prev.ID, Claim: n.Retirement, Prior: n.Prior, State: r.Prior, Raw: strings.ToUpper(nativeHash("raw")), Ledger: nativeHash("acks"), Job: "extra", Revision: nativeHash("spec"), Checkpoint: nativeHash("confirmed"), Jobs: r.Jobs, Journal: nativeHash("held"), Disk: nativeHash("disk"), At: ts.Add(-time.Minute)}
	n.StoppedProof = nativeHash(s)
	if !stoppedShapeProof(s, prev, n, r, r.Prior, s.Disk) {
		t.Fatal("matching sealed record")
	}
	for _, change := range []func(*tripStoppedCopy){
		func(a *tripStoppedCopy) { a.Checkpoint = "" }, func(a *tripStoppedCopy) { a.State = nativeHash("new") }, func(a *tripStoppedCopy) { a.At = ts.Add(time.Second) }, func(a *tripStoppedCopy) { a.At = prev.At }, func(a *tripStoppedCopy) { a.Ledger = "" }, func(a *tripStoppedCopy) { a.Jobs = nativeHash("other") }, func(a *tripStoppedCopy) { a.Claim = nativeHash("other") }, func(a *tripStoppedCopy) { a.Disk = nativeHash("wrong") }, func(a *tripStoppedCopy) { a.Used = "wrong" }, func(a *tripStoppedCopy) { a.Prior = "wrong" },
	} {
		v := s
		change(&v)
		a := n
		a.StoppedProof = nativeHash(v)
		if stoppedShapeProof(v, prev, a, r, r.Prior, s.Disk) {
			t.Fatal("insufficient proof")
		}
	}
	later := r
	later.At = ts.Add(6 * time.Hour)
	if stoppedShapeProof(s, prev, n, later, r.Prior, s.Disk) {
		t.Fatal("stale")
	}
}
func TestP7StoppedJournal(t *testing.T) {
	// Check the entire event namespace, including forbidden later actions.
	dir := t.TempDir()
	end := time.Now().Add(-time.Second).UTC()
	r := tripReview{ID: strings.Repeat("b", 32), At: end.Add(-2 * time.Hour), Jobs: stoppedIDs(map[string]string{"first": nativeHash("one")}), Live: nativeHash("data")}
	id, rev := "isolated", nativeHash("definition")
	for _, name := range strings.Fields("approve-move-copy-intent approve-setup-intent authorized initial-inventory initial-jobs move-detach-intent move-detach-issued move-image-intent move-media move-receiver-intent move-receiver-issued move-receiver-ready move-save-intent move-saved prior-disk prior-read-intent setup-restart-intent setup-restart-issued setup-retire-checked setup-retire-intent setup-serving setup-shutdown-intent setup-shutdown-issued setup-standard-client setup-stop-power held") {
		var v any = true
		at := r.At
		switch name {
		case "held":
			v = map[string]string{"last": "move-round-1", "reason": "move-round-1: evidence deadline expired. Check the single request"}
			at = end
		case "authorized":
			v = r
		case "move-media":
			v = map[string]string{"sha256": nativeHash("image")}
		case "move-saved":
			v = map[string]string{"job": id, "revision": rev}
		case "initial-jobs":
			v = map[string]string{"first": nativeHash("one")}
		case "setup-serving":
			v = r.Live
		}
		if tripSave(filepath.Join(dir, name+".json"), map[string]any{"UTC": at, "Run": r.ID, "Scope": nativeHash(r), "Event": name, "Evidence": v}) != nil {
			t.Fatal("evidence")
		}
	}
	if tripWrite(filepath.Join(dir, "move.iso"), []byte("optical")) != nil {
		t.Fatal("image")
	}
	if _, ok := stoppedJournal(dir, r, id, rev); !ok {
		t.Fatal("exact hold")
	}
	if _, ok := stoppedJournal(dir, r, id, nativeHash("changed")); ok {
		t.Fatal("changed job")
	}
	for _, f := range []string{"move-client-drain.receipt", "move-isolated.json", "move-start-intent.json", "complete.json"} {
		path := filepath.Join(dir, f)
		if tripWrite(path, []byte("later")) != nil {
			t.Fatal("fixture")
		}
		if _, ok := stoppedJournal(dir, r, id, rev); ok {
			t.Fatal("accepted later event", f)
		}
		if os.Remove(path) != nil {
			t.Fatal("cleanup")
		}
	}
}
