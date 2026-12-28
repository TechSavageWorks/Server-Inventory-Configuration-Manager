package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestRecoverySustainedRoundTrip(t *testing.T) {
	seconds := 3
	if raw := os.Getenv("SIMM_RECOVERY_SECONDS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 3 || n > 120 {
			t.Fatal("set SIMM_RECOVERY_SECONDS to 3 through 120 per direction")
		}
		seconds = n
	}
	duration := time.Duration(seconds) * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute+2*duration)
	defer cancel()
	load := &tripLoad{duration: duration, origin: time.Now(), trial: rvNewID()}
	if os.Getenv("SIMM_RECOVERY_CAPTURE") == "1" {
		dir := filepath.Join("..", "..", "build", "work")
		returnOK(t, os.MkdirAll(dir, 0700))
		var err error
		load.capture, err = os.MkdirTemp(dir, "recovery-"+load.trial+"-")
		returnOK(t, err)
		t.Log("Synthetic observations in", load.capture)
	}
	runServerConfiguration(t, ctx, false, nil, false, load)
	if load.reports != 2 {
		t.Fatal("expected both handoff reports")
	}
}

// Keep the observer outside both images. Use elapsed monotonic time
// throughout, even when the test advances the agent's scheduling clock.
type tripLoad struct {
	duration time.Duration
	origin   time.Time
	trial    string
	capture  string
	evidence loadEvidence
	reports  int
}

func (l *tripLoad) now() time.Time { return l.origin.Add(time.Since(l.origin)).UTC() }

// Separate, initially empty pages per direction, outside the journal and
// inventory. A slot contains a short ID and a distinct synthetic payload.
const loadSize = 1024
const loadHeader = 32

func loadPage(d *tripDisk, direction string) []byte {
	if direction == "move" {
		return d.data[8<<20 : 12<<20]
	}
	return d.data[12<<20 : 16<<20]
}

func loadReceipt(slot []byte) recoveryWrite {
	sum := sha256.Sum256(slot)
	return recoveryWrite{string(bytes.TrimRight(slot[:loadHeader], "\x00")), hex.EncodeToString(sum[:])}
}

func loadWrite(page []byte, index int, id string) (recoveryWrite, error) {
	var data [loadSize]byte
	if index >= len(page)/loadSize || len(id) > loadHeader {
		return recoveryWrite{}, errors.New("test page full")
	}
	slot := page[index*loadSize : (index+1)*loadSize]
	if !bytes.Equal(slot, data[:]) {
		return recoveryWrite{}, errors.New("refusing to overwrite a test transaction")
	}
	copy(data[:], id)
	block := sha256.Sum256(data[:loadHeader])
	for off := loadHeader; off < len(data); off += len(block) {
		copy(data[off:], block[:])
		block = sha256.Sum256(block[:])
	}
	copy(slot, data[:])
	if !bytes.Equal(slot, data[:]) {
		return recoveryWrite{}, errors.New("test write uncertain, do not retry")
	}
	return loadReceipt(data[:]), nil
}

// Read the received bytes independently. Scan past gaps so a missing
// earlier receipt cannot hide a later duplicate or an unexpected write.
func loadRead(d *tripDisk, direction string) ([]recoveryWrite, int64) {
	d.receiverMu.Lock()
	defer d.receiverMu.Unlock()
	var empty [loadSize]byte
	rows := []recoveryWrite{}
	for p := loadPage(d, direction); len(p) > 0; p = p[loadSize:] {
		if !bytes.Equal(p[:loadSize], empty[:]) {
			rows = append(rows, loadReceipt(p[:loadSize]))
		}
	}
	return rows, d.written
}

// The writer and the snapshot share the platform lock only while changing
// or cloning the image. Writes keep arriving during the HTTPS copy.
func (l *tripLoad) produce(ctx context.Context, p *tripPlatform) error {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	e := &l.evidence
	page := loadPage(p.disk, e.Direction)
	for i := 0; ; i++ {
		id := fmt.Sprintf("%s-%s-%05d", e.Trial, e.Direction, i+1)
		p.mu.Lock()
		w, err := loadWrite(page, i, id)
		at := l.now()
		p.mu.Unlock()
		if err != nil {
			return err
		}
		e.Acknowledged = append(e.Acknowledged, loadSuccess{w, p.disk.id, at})
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// Exercise only completed incremental rounds. Count actual receiver writes
// independently of the compressed payload recorded by the sending agent.
func (l *tripLoad) exercise(t *testing.T, ctx context.Context, direction string, p *tripPlatform, target *tripDisk, ledger *[]recoveryWrite, client *replAgentClient, job string, advance func(), round func(string) replJobView) {
	t.Helper()
	size := int64(loadSize)
	l.evidence = loadEvidence{
		loadScope:   loadScope{"simulation", l.trial, direction, job, p.disk.id, target.id, "sequential-1KiB", &size},
		Unconfirmed: []recoveryWrite{},
	}
	e := &l.evidence
	rows, before := loadRead(target, direction)
	if len(rows) != 0 {
		t.Fatal("the trial needs an empty test page")
	}
	e.EmptyAtStart = true
	writer, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var writeErr error
	e.Started = l.now()
	go func() {
		defer close(done)
		writeErr = l.produce(writer, p)
	}()
	stop := func() { cancel(); <-done }
	defer stop()
	period := l.duration / 4
	if period > 3*time.Second {
		period = 3 * time.Second
	}
	// A round of a fast computer ends within one write interval. An uneven
	// period keeps the rounds from falling between the same two writes, and
	// the report needs client writes during at least two of them.
	tick := time.NewTicker(period + 13*time.Millisecond)
	defer tick.Stop()
	writes := func() int {
		p.mu.Lock()
		defer p.mu.Unlock()
		rows, _ := loadRead(p.disk, direction)
		return len(rows)
	}
	active := 0
	for len(e.Rounds) < 3 || l.now().Sub(e.Started) < l.duration || active < 2 {
		select {
		case <-done:
			returnOK(t, writeErr)
			t.Fatal("workload interrupted")
		case <-tick.C:
		}
		advance()
		started := l.now()
		had := writes()
		returnOK(t, client.Action(ctx, job, "sync"))
		v := round(job)
		if writes() > had {
			active++
		}
		finished := l.now()
		history := v.Status.RecentRounds
		if v.Spec.ID != job || len(history) == 0 || len(v.Status.Disks) != 1 {
			t.Fatal("missing round evidence")
		}
		rec := history[len(history)-1]
		if rec.Kind != "sync" || rec.Status != "ok" || rec.Final || rec.Sent != v.Status.Disks[0].Sent {
			t.Fatal("expected one successful incremental round")
		}
		replica, total := loadRead(target, direction)
		applied, written := len(replica), total-before
		before = total
		e.Rounds = append(e.Rounds, loadRound{job, rec.Seq, started, finished, &rec.Sent, &written, &applied, loadPrefixes(replica)[applied]})
	}
	stop()
	e.Frozen = l.now()
	returnOK(t, writeErr)
	returnOK(t, ctx.Err())
	// Include every acknowledged receipt in the guided return review.
	// The inventory is built from disk, the ledger only from the client.
	inv := p.disk.read(t)
	observed, _ := loadRead(p.disk, direction)
	inv.Writes = append(inv.Writes, observed...)
	for _, w := range e.Acknowledged {
		*ledger = append(*ledger, w.recoveryWrite)
	}
	if returnJSON(inv.Writes) != returnJSON(*ledger) {
		t.Fatal("source history differs at freeze")
	}
	p.disk.saveInventory(t, inv)
}

func (l *tripLoad) checkCopy(t *testing.T, d *tripDisk) {
	t.Helper()
	e := &l.evidence
	e.Recovered, _ = loadRead(d, e.Direction)
	e.Complete = true
	// Reconcile before the first write on the new owner. Its success
	// time is intentionally still unknown at this point.
	report, err := e.measure()
	returnOK(t, err)
	if d.id != e.To || report.Loss == nil || len(report.Differences) != 0 {
		t.Fatal("hold the new owner", returnJSON(report))
	}
}

func (l *tripLoad) arrive(t *testing.T, d *tripDisk, ledger *[]recoveryWrite) {
	t.Helper()
	e := &l.evidence
	if d.id != e.To || e.First != nil {
		t.Fatal("wrong owner or repeated arrival")
	}
	inv := d.read(t)
	if returnJSON(inv.Writes) != returnJSON(*ledger) {
		t.Fatal("the receiving inventory differs before the probe")
	}
	id := e.Trial + "-" + e.Direction + "-probe"
	w, err := loadWrite(loadPage(d, e.Direction), len(e.Acknowledged), id)
	returnOK(t, err)
	e.First = &loadSuccess{w, d.id, l.now()}
	e.Recovered, _ = loadRead(d, e.Direction)
	data := returnJSON(e)
	if l.capture != "" {
		returnOK(t, os.WriteFile(filepath.Join(l.capture, e.Direction+".json"), []byte(data), 0600))
	}
	report := loadCommand(t, data, cliExitOK)
	t.Logf("Synthetic recovery measurement %s", returnJSON(report))
	if report.Kind != "simulation" || !report.Loss.clean() || *report.Downtime <= 0 || *report.Peak == 0 || *report.Payload <= 0 || *report.Written <= 0 {
		t.Fatal("expected real copy counters, concurrent writes and a client gap")
	}
	inv.Writes = append(inv.Writes, e.Recovered[len(e.Recovered)-1])
	*ledger = append(*ledger, w)
	if returnJSON(inv.Writes) != returnJSON(*ledger) {
		t.Fatal("unexpected history after arrival")
	}
	d.saveInventory(t, inv)
	l.reports++
}

// Mutate actual disposable records so both the scanner and the report
// have to find the faulty IDs, including one after a hole.
func TestRecoverySustainedReceiptScan(t *testing.T) {
	e := loadFixture()
	d := newTripDisk(t, e.To)
	page := loadPage(d, e.Direction)
	for i := range e.Acknowledged {
		w, err := loadWrite(page, i, e.Acknowledged[i].ID)
		returnOK(t, err)
		e.Acknowledged[i].recoveryWrite = w
	}
	w, err := loadWrite(page, len(e.Acknowledged), e.First.ID)
	returnOK(t, err)
	e.First.recoveryWrite = w
	_, err = loadWrite(page, 1, "again")
	returnRefuse(t, err)
	e.Recovered, _ = loadRead(d, e.Direction)
	prefix := loadPrefixes(e.Recovered)
	for i, x := range e.Rounds {
		e.Rounds[i].Prefix = prefix[*x.Applied]
	}
	loadCommand(t, returnJSON(e), cliExitOK)
	copy(page[loadSize:2*loadSize], make([]byte, loadSize))
	copy(page[6*loadSize:], page[2*loadSize:3*loadSize])
	page[4*loadSize+loadHeader] ^= 1
	e.Recovered, _ = loadRead(d, e.Direction)
	report := loadCommand(t, returnJSON(e), cliExitVerifyFail)
	want := []loadDifference{{"w5", "altered"}, {"w3", "duplicate"}, {"w2", "missing"}}
	if returnJSON(report.Differences) != returnJSON(want) || report.Loss.Gaps != 1 {
		t.Fatal("incorrect disk discrepancies", returnJSON(report))
	}
}
