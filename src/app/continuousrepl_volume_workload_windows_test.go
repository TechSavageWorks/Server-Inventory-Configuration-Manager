//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
	lab "serverinventory/tests/volumelab"
)

type catalogEvent struct {
	Seq   int
	Units int
	Epoch string
}

func eventBytes(epoch string, i int) []byte {
	b, err := json.Marshal(catalogEvent{Seq: i, Units: 1 + i*17%53, Epoch: epoch})
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}

func checkEvents(log []byte, epoch string, n int, partial bool) ([]byte, error) {
	rest := log
	for seq := 1; seq <= n; seq++ {
		line, after, ok := bytes.Cut(rest, []byte{'\n'})
		var row catalogEvent
		if !ok || json.Unmarshal(line, &row) != nil || row.Epoch != epoch || row.Seq != seq || row.Units != 1+(seq*17)%53 ||
			!bytes.Equal(rest[:len(line)+1], eventBytes(epoch, seq)) {
			return nil, errJointMismatch
		}
		rest = after
	}
	var want []byte
	if partial {
		want = eventBytes(epoch, n+1)[:19]
	}
	if !bytes.Equal(rest, want) {
		return nil, errJointMismatch
	}
	return log[:len(log)-len(rest)], nil
}

func reportServer(epoch string, n int) string {
	return fmt.Sprintf("inventory-%s-%d.example.com", epoch, n)
}

func writeReport(t *testing.T, dir, epoch string, n int, events []byte, replace bool) {
	t.Helper()
	inventory := vmReportDemoInventory()
	inventory.Server = reportServer(epoch, n)
	data, err := json.Marshal(inventory)
	trialOK(t, err)
	html, err := vmReportHTML(vmReportBuild(inventory, vmTestNow), "")
	trialOK(t, err)
	pending := writeLedgerFile(t, dir, "inventory.pending", reportArchive(t, data, html, events))
	final := filepath.Join(dir, "inventory.zip")
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replace {
		jointArtifact(t, dir, "inventory.zip", 2<<20)
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	trialOK(t, windows.MoveFileEx(windows.StringToUTF16Ptr(pending), windows.StringToUTF16Ptr(final), flags))
}

var reportEntries = [3]string{"inventory.json", "inventory.html", "events.ndjson"}

func reportArchive(t *testing.T, data, html, events []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	for i, name := range reportEntries {
		dst, err := archive.Create(name)
		trialOK(t, err)
		_, err = dst.Write([3][]byte{data, html, events}[i])
		trialOK(t, err)
	}
	trialOK(t, archive.Close())
	return buf.Bytes()
}

func checkReport(raw []byte, epoch string, n int, events []byte) error {
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(archive.File) != len(reportEntries) {
		return errJointMismatch
	}
	expected := vmReportDemoInventory()
	expected.Server = reportServer(epoch, n)
	for i, file := range archive.File {
		const max = 4 << 20
		if file.Name != reportEntries[i] || !file.Mode().IsRegular() || file.UncompressedSize64 == 0 || file.UncompressedSize64 > max {
			return errJointMismatch
		}
		r, err := file.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(r, max+1))
		if errors.Join(err, r.Close()) != nil || uint64(len(b)) != file.UncompressedSize64 {
			return errJointMismatch
		}
		switch i {
		case 0:
			var inventory vmInventory
			fixture, err := json.Marshal(expected)
			if err != nil || json.Unmarshal(b, &inventory) != nil || inventory.Server != expected.Server || !bytes.Equal(b, fixture) {
				return errJointMismatch
			}
		case 1:
			// A valid archive can carry an unrelated page with the right
			// server name. This fixture has a pinned clock and renderer.
			want, err := vmReportHTML(vmReportBuild(expected, vmTestNow), "")
			if err != nil || !bytes.Equal(b, want) || !bytes.Contains(b, []byte(expected.Server)) || !bytes.Contains(b, []byte("</html>")) {
				return errJointMismatch
			}
		case 2:
			if !bytes.Equal(b, events) {
				return errJointMismatch
			}
		}
	}
	return nil
}

func appendAndPublish(t *testing.T, dir, epoch string, first, last int, partial bool) {
	t.Helper()
	path := filepath.Join(dir, "events.ndjson")
	if first == 1 {
		writeLedgerFile(t, dir, "events.ndjson", nil)
	} else {
		_, err := checkEvents(jointArtifact(t, dir, "events.ndjson", 1<<16), epoch, first-1, false)
		trialOK(t, err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	trialOK(t, err)
	defer func() { trialOK(t, f.Close()) }()
	appendSync := func(b []byte) {
		t.Helper()
		_, err := f.Write(b)
		trialOK(t, errors.Join(err, f.Sync()))
	}
	for i := first; i <= last; i++ {
		appendSync(eventBytes(epoch, i))
	}
	log := jointArtifact(t, dir, "events.ndjson", 1<<16)
	_, err = checkEvents(log, epoch, last, false)
	trialOK(t, err)
	writeReport(t, dir, epoch, last, log, first != 1)
	if partial {
		appendSync(eventBytes(epoch, last+1)[:19])
	}
}

func verifyReport(t *testing.T, epoch string, n int, log, report []byte, extend bool) ([]byte, []byte) {
	t.Helper()
	partial := n == lab.JointFinal
	complete, err := checkEvents(log, epoch, n, partial)
	trialOK(t, err)
	trialOK(t, checkReport(report, epoch, n, complete))
	first := len(eventBytes(epoch, 1))
	swapped := append(bytes.Clone(log[first:first*2]), log[:first]...)
	swapped = append(swapped, log[2*first:]...)
	damaged := bytes.Clone(log)
	damaged[first/2] ^= 1
	for _, bad := range [][]byte{damaged, swapped, log[first:], append(bytes.Clone(log[:first]), log...), log[:len(log)-1], append(bytes.Clone(log), 'x')} {
		if _, err := checkEvents(bad, epoch, n, partial); err == nil {
			t.Fatal("malformed inventory log accepted")
		}
	}
	if checkReport(report[:len(report)-1], epoch, n, complete) == nil || checkReport(report, epoch, n-1, complete) == nil ||
		checkReport(report, epoch, n, complete[first:]) == nil {
		t.Fatal("incomplete or mismatched report accepted")
	}
	if extend {
		dir := t.TempDir()
		writeLedgerFile(t, dir, "events.ndjson", complete)
		writeLedgerFile(t, dir, "inventory.zip", report)
		appendAndPublish(t, dir, epoch, n+1, pairAdvance, false)
		log := jointArtifact(t, dir, "events.ndjson", 1<<16)
		_, err := checkEvents(log, epoch, pairAdvance, false)
		trialOK(t, err)
		report := jointArtifact(t, dir, "inventory.zip", 2<<20)
		trialOK(t, checkReport(report, epoch, pairAdvance, log))
		return log, report
	}
	return nil, nil
}

func checkAppFolder(t *testing.T, dir string, names []string) {
	t.Helper()
	volumeLedgerDir(t, dir, false)
	files, err := os.ReadDir(dir)
	trialOK(t, err)
	if len(files) != len(names) {
		t.Fatalf("unexpected application sidecars, expected %d entries got %d", len(names), len(files))
	}
	for i, file := range files {
		if file.Name() != names[i] || !file.Type().IsRegular() {
			t.Fatal("unexpected application file")
		}
	}
}

func appDirs(t *testing.T, files jointFiles, enabled, create bool) [2]string {
	t.Helper()
	var dirs [2]string
	for i, path := range files {
		dir := filepath.Dir(path) + "-apps"
		if !enabled {
			if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unexpected application directory")
			}
			continue
		}
		volumeLedgerDir(t, dir, create)
		dirs[i] = dir
	}
	return dirs
}

type appImage struct {
	main, wal, events, report []byte
}

func readApps(t *testing.T, dirs [2]string, n int) appImage {
	t.Helper()
	names := []string{"catalog.db"}
	if n == lab.JointFinal {
		names = append(names, "catalog.db-shm", "catalog.db-wal")
	}
	checkAppFolder(t, dirs[0], names)
	checkAppFolder(t, dirs[1], []string{"events.ndjson", "inventory.zip"})
	files := appImage{
		main:   jointArtifact(t, dirs[0], "catalog.db", 1<<20),
		events: jointArtifact(t, dirs[1], "events.ndjson", 1<<16),
		report: jointArtifact(t, dirs[1], "inventory.zip", 2<<20),
	}
	if n == lab.JointFinal {
		files.wal = jointArtifact(t, dirs[0], "catalog.db-wal", 1<<20)
		jointArtifact(t, dirs[0], "catalog.db-shm", 1<<20)
	}
	return files
}

// The shadow supervisor computes this independently on both sides of
// the freeze and again on the exposures. The transient WAL index is
// never used for recovery and is deliberately outside the digest.
func (a appImage) digest() string {
	h := sha256.New()
	for _, b := range [][]byte{a.main, a.wal, a.events, a.report} {
		if len(b) > 0 {
			sum := sha256.Sum256(b)
			h.Write(sum[:])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func verifyApps(t *testing.T, dirs [2]string, epoch string, n int, expected string, extend bool) appImage {
	t.Helper()
	a := readApps(t, dirs, n)
	if a.digest() != expected {
		t.Fatal("recovered application set differs from shadow pair")
	}
	var next appImage
	next.events, next.report = verifyReport(t, epoch, n, a.events, a.report, extend)
	next.main = recoverCatalog(t, epoch, a.main, a.wal, n, extend)
	if readApps(t, dirs, n).digest() != expected {
		t.Fatal("verification changed application files")
	}
	t.Logf("catalog, event log and SIMM inventory archive verified at %d", n)
	if extend {
		t.Log("private catalog and report continued to 32")
	}
	return next
}

// Reopen the transferred files, not the reference. A balanced edit in the
// database and an internally consistent but reordered archive must both fail.
func checkReturnedApps(t *testing.T, epoch, dir string, writers jointWriters) {
	t.Helper()
	a := readAppReturn(t, dir)
	checkCatalogExpectation(t, a.main, writers.local)
	verifyReport(t, epoch, pairAdvance, a.events, a.report, false)
	// Rebuild the entire ZIP, including its checksums. Keep the inventory,
	// original events, server identity and closing HTML tag intact.
	inventory := vmReportDemoInventory()
	inventory.Server = reportServer(epoch, pairAdvance)
	data, err := json.Marshal(inventory)
	trialOK(t, err)
	page, err := vmReportHTML(vmReportBuild(inventory, vmTestNow), "")
	trialOK(t, err)
	trialOK(t, checkReport(reportArchive(t, data, page, a.events), epoch, pairAdvance, a.events))
	changed := bytes.Replace(page, []byte("</body>"), []byte("<p>Unrecorded host</p></body>"), 1)
	if bytes.Equal(page, changed) || !bytes.Contains(changed, []byte(inventory.Server)) || !bytes.Contains(changed, []byte("</html>")) ||
		!errors.Is(checkReport(reportArchive(t, data, changed, a.events), epoch, pairAdvance, a.events), errJointMismatch) {
		t.Fatal("failed to distinguish changed report content")
	}
	t.Log("changed HTML refused with valid ZIP checksums, inventory and events")
	first := len(eventBytes(epoch, 1))
	reordered := bytes.Clone(a.events)
	copy(reordered[:first], a.events[first:2*first])
	copy(reordered[first:2*first], a.events[:first])
	bad := t.TempDir()
	writeReport(t, bad, epoch, pairAdvance, reordered, false)
	archive := jointArtifact(t, bad, "inventory.zip", 2<<20)
	trialOK(t, checkReport(archive, epoch, pairAdvance, reordered))
	if _, err := checkEvents(reordered, epoch, pairAdvance, false); err == nil || checkReport(archive, epoch, pairAdvance, a.events) == nil {
		t.Fatal("accepted reordered application history")
	}
	if !t.Run("continued-catalog", func(t *testing.T) {
		db := catalogDB(t, dir, false)
		trialOK(t, checkCatalog(db, epoch, pairAdvance))
		trialOK(t, db.exec("BEGIN IMMEDIATE; UPDATE inventory SET units=units+CASE seq WHEN 31 THEN 1 ELSE -1 END WHERE seq IN (31,32)"))
		trialOK(t, db.jointScalar("SELECT changes()", "2"))
		if !errors.Is(checkCatalog(db, epoch, pairAdvance), errJointMismatch) {
			t.Fatal("accepted a balanced catalog substitution")
		}
		trialOK(t, db.exec("ROLLBACK"))
		trialOK(t, checkCatalog(db, epoch, pairAdvance))
		commitCatalog(t, db, epoch, pairReturn, pairReturn)
	}) {
		t.FailNow()
	}
	t.Log("balanced catalog edit and matching reordered archive refused")
	appendAndPublish(t, dir, epoch, pairReturn, pairReturn, false)
	final := readAppReturn(t, dir)
	_, err = catalogExpectation(final.main, writers.source, writers.source, pairReturn)
	trialOK(t, err)
	t.Logf("private catalog verified writer %d at 32, local writer %d at 33", writers.local, writers.source)
	verifyReport(t, epoch, pairReturn, final.events, final.report, false)
	trialOK(t, checkCatalog(catalogDB(t, dir, false), epoch, pairReturn))
}

func sourceApps(t *testing.T, files jointFiles, dir, epoch, step string) {
	t.Helper()
	workload := os.Getenv("SIMM_JOINT_WORKLOAD")
	if os.Getenv("SIMM_CATALOG_CHILD") != "" || (workload != "" && workload != "reports") {
		t.Fatal("unknown application workload")
	}
	dirs := appDirs(t, files, workload == "reports", step == "seed")
	if workload == "" {
		return
	}
	pin := func(stage string) string {
		b := jointArtifact(t, dir, stage+".apps", 32)
		if len(b) != 32 {
			t.Fatal("incomplete shadow application digest")
		}
		return hex.EncodeToString(b)
	}
	switch step {
	case "seed":
		// Return from this subtest to close the only connection and
		// checkpoint the clean starting database before the seed freeze.
		if !t.Run("catalog-seed", func(t *testing.T) {
			db := catalogDB(t, dirs[0], true)
			commitCatalog(t, db, epoch, 1, lab.JointSeed)
		}) {
			t.FailNow()
		}
		appendAndPublish(t, dirs[1], epoch, 1, lab.JointSeed, false)
		checkAppFolder(t, dirs[0], []string{"catalog.db"})
	case "update", "recover":
		if readApps(t, dirs, lab.JointSeed).digest() != pin("seed") {
			t.Fatal("seed applications changed")
		}
		spillCatalog(t)
		appendAndPublish(t, dirs[1], epoch, lab.JointSeed+1, lab.JointFinal, true)
	case "interrupt":
		if readApps(t, dirs, lab.JointSeed).digest() != pin("seed") {
			t.Fatal("interrupted workload changed the seed")
		}
	case "final":
		readApps(t, dirs, lab.JointFinal)
	case "inspect":
		verifyApps(t, dirs, epoch, lab.JointFinal, pin("final"), false)
	}
}
