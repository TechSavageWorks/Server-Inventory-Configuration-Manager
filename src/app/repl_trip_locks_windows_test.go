//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func tripSharePair(probe, worker string) []replShareLock {
	return []replShareLock{
		{Name: "SIMMOrders$", Path: "C:\\P7Returned\\Orders", SDDL: "O:SYG:SYD:(A;;FA;;;BA)(A;;0x1200a9;;;" + probe + ")"},
		{Name: "SIMMRecovery$", Path: "C:\\P7Returned\\Recovery", SDDL: "O:SYG:SYD:(A;;FA;;;BA)(A;;0x1301bf;;;" + probe + ")(A;;0x1301bf;;;" + worker + ")"},
	}
}

type tripSavedLocks struct {
	data                         []replShareLock
	reads, claims, writes, syncs int
	fail                         string
}

func tripSampleShares() []replShareLock {
	return tripSharePair("S-1-5-21-123-456-789-1001", "S-1-5-21-123-456-789-1004")
}
func tripLockedShares() []replShareLock {
	z := tripSampleShares()
	for i := range z {
		z[i].SDDL = replShareReadOnlySDDL(z[i].SDDL)
	}
	return z
}
func (r *tripSavedLocks) run(ctx context.Context, saved []replShareLock) error {
	expected := tripSampleShares()
	bad := errors.New("uncertain")
	return tripRestoreOnce(ctx, saved, expected,
		func() ([]replShareLock, error) {
			r.reads++
			if r.fail == "read" {
				return nil, bad
			}
			if r.fail == "drift" && r.reads == 3 {
				r.data[1].Path += "2"
			}
			if r.fail == "post" && r.syncs > 0 {
				r.data[0].SDDL += "x"
			}
			return append([]replShareLock(nil), r.data...), nil
		},
		func() error {
			r.claims++
			if r.claims != 1 || r.fail == "receipt" {
				return bad
			}
			return nil
		},
		func(l replShareLock) error {
			r.writes++
			for k, v := range r.data {
				if v.Name == l.Name {
					r.data[k] = l
				}
			}
			if r.fail == "write" {
				return bad
			}
			return nil
		},
		func() error {
			r.syncs++
			if r.fail == "flush" {
				return bad
			}
			return nil
		})
}

func TestP7LocksMatchBothAndNoReplay(t *testing.T) {
	for i := 0; i < 2; i++ {
		r := tripSavedLocks{data: tripLockedShares()}
		if i == 1 {
			r.data[0], r.data[1] = r.data[1], r.data[0]
		}
		if r.run(context.Background(), tripSampleShares()) != nil || r.writes != 2 || r.claims != 1 || r.syncs != 1 || !tripSameShares(r.data, tripSampleShares()) {
			t.Fatal("not restored exactly")
		}
		if r.run(context.Background(), tripSampleShares()) == nil || r.writes != 2 || r.claims != 1 {
			t.Fatal("replayed")
		}
	}
}
func TestP7RejectMissingOrAlteredShare(t *testing.T) {
	for i := 0; i < 10; i++ {
		s := tripSampleShares()
		r := tripSavedLocks{data: tripLockedShares()}
		switch i {
		case 0:
			s = s[:1]
		case 1:
			s[0].Name = s[1].Name
		case 2:
			s[0].SDDL += "(A;;FA;;;WD)"
		case 3:
			s[1].Path += "."
		case 4:
			r.data = append(r.data, r.data[0])
		case 5:
			r.data[0].Name = "Other"
		case 6:
			r.data[1].SDDL = s[1].SDDL
		case 7:
			r.data[1].Path += "2"
		case 8:
			r.data[0].SDDL = strings.ReplaceAll(r.data[0].SDDL, "1001", "1002")
		case 9:
			r.data[1].Name = r.data[0].Name
		}
		if r.run(context.Background(), s) == nil || r.claims != 0 || r.writes != 0 {
			t.Fatalf("item %d", i)
		}
	}
}
func TestP7NoUncertainPermissionRetry(t *testing.T) {
	for _, x := range []struct {
		stage  string
		writes int
	}{{"read", 0}, {"receipt", 0}, {"drift", 1}, {"write", 1}, {"flush", 2}, {"post", 2}} {
		r := tripSavedLocks{data: tripLockedShares(), fail: x.stage}
		if r.run(context.Background(), tripSampleShares()) == nil || r.writes != x.writes {
			t.Fatal(x.stage, r.writes)
		}
		r.fail = ""
		if x.stage != "read" && (r.run(context.Background(), tripSampleShares()) == nil || r.writes != x.writes) {
			t.Fatal("replayed " + x.stage)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	r := tripSavedLocks{data: tripLockedShares()}
	if r.run(ctx, tripSampleShares()) == nil || r.claims != 0 || r.reads != 0 || r.writes != 0 {
		t.Fatal("cancel")
	}
}
func TestP7ConfinePriorProof(t *testing.T) {
	good := tripPlan{ClosedHistory: "held-example7", Work: "U:\\private\\next\\run", ReconciledOperation: "rv00000000000000"}
	if !good.closedHistoryShape() {
		t.Fatal("valid sibling")
	}
	for _, name := range []string{"..", "\\UNC", "held/run", "test.", "xx:", "next", "-UPPER", "other\\thing", "h\u00e9ld", strings.Repeat("a", 49)} {
		p := good
		p.ClosedHistory = name
		if p.closedHistoryShape() {
			t.Fatal(name)
		}
	}
	good.ReconciledOperation = ""
	if good.closedHistoryShape() {
		t.Fatal("orphan")
	}
	if tripStartupHoldSequence(nil, "used", time.Now(), time.Now(), false) {
		t.Fatal("no approval")
	}
}

func tripBoundIndex(t *testing.T, n int) (tripBlockFixture, *tripDeltaIndex, *tripBootPin) {
	t.Helper()
	a := newTripBlockFixture(t, n)
	a.p.ClientDrain = true
	pin := &tripBootPin{plan: a.p, run: strings.Repeat("A", 32), scope: strings.Repeat("a", 64)}
	x, err := a.p.indexBeforeDrain(context.Background(), pin.run, pin.scope)
	if err != nil || !x.fresh(a.p, pin.run, pin.scope) {
		t.Fatal("early index", err)
	}
	t.Cleanup(x.release)
	t.Cleanup(pin.close)
	return a, x, pin
}
func TestP7RoundTripLockedAndFull(t *testing.T) {
	ctx := context.Background()
	for _, blocks := range []int{62, 80, 93} {
		a, x, keep := tripBoundIndex(t, blocks)
		got, e := a.p.saveForBoot(ctx, a.src, a.out, x, keep)
		if e != nil || got != a.sum || !x.pin.verified || x.pin.base != nil || x.fresh(a.p, keep.run, keep.scope) || keep.check() != nil || keep.recheck(ctx) != nil {
			t.Fatal(blocks, e, got)
		}
		if x.pin.originalRoot != tripTableRoot(x.pin.source) || len(x.pin.source) != blocks || keep.sum != a.sum {
			t.Fatal("source table")
		}
		for _, f := range []string{a.src, a.out, a.base} {
			if h, e := os.OpenFile(f, os.O_WRONLY, 0); e == nil {
				h.Close()
				t.Fatal("not locked")
			}
		}
		if _, e := a.p.saveForBoot(ctx, a.src, a.out, x, keep); e == nil {
			t.Fatal("reuse")
		}
		keep.close()
		if keep.check() == nil || keep.recheck(ctx) == nil {
			t.Fatal("lost lock")
		}
		if e := a.p.requireFallback(ctx, a.out, a.sum, nil); e != nil {
			t.Fatal(e)
		}
	}
}
func TestP7RefusesChangedIndexAndScope(t *testing.T) {
	a, x, p := tripBoundIndex(t, 80)
	m := a.p
	m.FallbackZIPMiB++
	if x.fresh(m, p.run, p.scope) || x.fresh(a.p, "not-this", p.scope) || x.fresh(a.p, p.run, strings.Repeat("c", 64)) {
		t.Fatal("scope")
	}
	x.blocks[6][9] ^= 1
	if x.fresh(a.p, p.run, p.scope) {
		t.Fatal("changed table")
	}
	x.blocks[6][9] ^= 1
	if e := x.pin.base.file.Close(); e != nil {
		t.Fatal(e)
	}
	if x.fresh(a.p, p.run, p.scope) {
		t.Fatal("broken handle")
	}
	x.release()
	if x.fresh(a.p, p.run, p.scope) {
		t.Fatal("released")
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if y, err := a.p.indexBeforeDrain(ctx, p.run, p.scope); err == nil || y != nil {
		t.Fatal("canceled")
	}
	m = a.p
	m.FallbackBaseSHA = strings.Repeat("b", 64)
	if y, err := m.indexBeforeDrain(context.Background(), p.run, p.scope); err == nil || y != nil {
		t.Fatal("wrong base")
	}
}

type tripBadChecksum struct{ *bytes.Reader }

func (r tripBadChecksum) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if err != nil {
		return n, zip.ErrChecksum
	}
	return n, nil
}
func TestP7ReadEveryRecord(t *testing.T) {
	ctx := context.Background()
	a, x, _ := tripBoundIndex(t, 93)
	src, e := tripReadDisk(a.src, false)
	if e != nil {
		t.Fatal(e)
	}
	defer src.file.Close()
	var raw bytes.Buffer
	v, e := a.p.encode(ctx, src, &raw, x)
	if e != nil || v != a.sum {
		t.Fatal(e)
	}
	b := raw.Bytes()
	size := uint64(len(b))
	head := binary.Size(tripDeltaHeader{})
	if b[head] != 0 || b[head+1] != 1 || b[head+2+tripBlock] != 2 {
		t.Fatal("fixture")
	}
	if e = x.verifyRecords(ctx, bytes.NewReader(b), size); e != nil {
		t.Fatal(e)
	}
	for _, i := range []int{0, 9, head, head + 1, head + 2, head + 2 + tripBlock, len(b) - 1} {
		b[i] ^= 7
		if x.verifyRecords(ctx, bytes.NewReader(b), size) == nil {
			t.Fatal("changed", i)
		}
		b[i] ^= 7
	}
	x.blocks[0][4] ^= 1
	if x.verifyRecords(ctx, bytes.NewReader(b), size) == nil {
		t.Fatal("wrong referenced block")
	}
	x.blocks[0][4] ^= 1
	x.pin.source[3], x.pin.source[4] = x.pin.source[4], x.pin.source[3]
	if x.verifyRecords(ctx, bytes.NewReader(b), size) == nil {
		t.Fatal("order")
	}
	x.pin.source[3], x.pin.source[4] = x.pin.source[4], x.pin.source[3]
	closed, stop := context.WithCancel(ctx)
	stop()
	if x.verifyRecords(ctx, bytes.NewReader(b), size+1) == nil || x.verifyRecords(ctx, bytes.NewReader(b[:len(b)-1]), size) == nil || x.verifyRecords(ctx, bytes.NewReader(append(b, 1)), size) == nil || x.verifyRecords(ctx, tripBadChecksum{bytes.NewReader(b)}, size) == nil || x.verifyRecords(closed, bytes.NewReader(b), size) == nil {
		t.Fatal("boundaries")
	}
}

func TestP7SingleReadWithIndependentSnapshots(t *testing.T) {
	// Compile only the read portion against synthetic interfaces.
	read, _, ok := strings.Cut(bootNetworkScript, "function Confirm-BootLease")
	if !ok || strings.Contains(read, "Set-Net") || strings.Contains(read, "New-Net") {
		t.Fatal("inspection only")
	}
	const mocks = `
$global:n=0
function Test-Path {return $false}
function Get-Service { [pscustomobject]@{Status='Running'} }
function Get-NetAdapter { [pscustomobject]@{Status='Up';MacAddress='00-11-22-33-44-55';ifIndex=7;InterfaceGuid='sample'} }
function Get-NetIPAddress {
 param($InterfaceIndex,$PolicyStore)
 if($InterfaceIndex -ne 7){throw 'interface'}
 if($PolicyStore){return}
 $global:n++
 $state=if($q.candidate){'Tentative'}else{'Preferred'}
 [pscustomobject]@{IPAddress='192.0.2.20';PrefixLength=24;SkipAsSource=$false;Type='Unicast';AddressState=$state;PrefixOrigin='Manual';SuffixOrigin='Manual'}
}
function Get-CimInstance { [pscustomobject]@{LastBootUpTime=([datetimeoffset]::Parse('2026-12-01T01:00:00Z')).UtcDateTime} }
function Get-NetRoute { }
function Get-NetIPInterface { if($global:n -ne $q.want){throw 'count'} }
function Get-DnsClientServerAddress { [pscustomobject]@{ServerAddresses=@()} }
`
	var before bootReading
	for i, n := range []int{3, 1, 1} {
		q := map[string]any{"mac": "001122334455", "want": n, "candidate": i == 2}
		if i > 0 {
			q["sample"] = "read"
		}
		var now bootReading
		if e := bootCall(context.Background(), mocks+read, q, &now); e != nil {
			t.Fatal(i, e)
		}
		if i == 2 {
			if now.Refused != "dynamic" {
				t.Fatal("accepted tentative")
			}
			continue
		}
		if !recoveryDigest(now.Guard) || len(now.Profile.Addresses) != 1 || now.Started.IsZero() || now.Refused != "" || (i == 1 && nativeHash(now) != nativeHash(before)) {
			t.Fatal("mismatched", i)
		}
		before = now
	}
}
