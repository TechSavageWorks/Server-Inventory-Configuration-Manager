package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Optional integration check. Supply an absolute Python 3 interpreter with
// sqlite3. It opens only copies of this test's own generated, disposable data.
// Neither the Go engine nor the shipped program depends on Python.
func TestFilePointSQLite(t *testing.T) {
	python := os.Getenv("SIMM_FILE_POINT_PYTHON")
	if !filepath.IsAbs(python) {
		t.Skip("set SIMM_FILE_POINT_PYTHON to run the SQLite fixture")
	}
	run := func(dir, program string, input []byte) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, python, "-I", "-c", program)
		cmd.Dir = dir
		cmd.Stdin = bytes.NewReader(input)
		return cmd.CombinedOutput()
	}
	var committed []int
	for i := 1; i <= 40; i++ {
		committed = append(committed, 5*i+3)
	}
	ledger, err := json.Marshal(committed)
	requireOK(t, err)
	source := t.TempDir()
	out, err := run(source, `
import json, os, sqlite3, sys
db = sqlite3.connect("ledger.db")
db.executescript("""
pragma page_size=4096;
pragma journal_mode=delete;
pragma synchronous=full;
pragma cache_size=5;
create table transactions(id integer primary key, payload blob);
""")
for n in json.load(sys.stdin):
    db.execute("insert into transactions values(?, zeroblob(3050))",(n,))
    db.commit()
db.execute("begin immediate")
db.execute("insert into transactions values(8191, zeroblob(3050))")
db.execute("update transactions set payload = randomblob(3050)")
# Abandon the open transaction, leaving a hot rollback journal.
os._exit(0)
`, ledger)
	if err != nil {
		t.Fatalf("create fixture: %v %s", err, out)
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(source, name))
		requireOK(t, err)
		return b
	}
	db, jr := read("ledger.db"), read("ledger.db-journal")
	if len(jr) <= fixturePage || !bytes.HasPrefix(jr, []byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}) {
		t.Fatal("expected an interrupted multi-page SQLite transaction")
	}
	// Place both files in descending, interleaved pages. Only the receiver
	// decoder below reads the directory. The writer places bytes directly.
	pages := func(n int) int { return (n + fixturePage - 1) / fixturePage }
	total := 2 * (pages(len(db)) + pages(len(jr)))
	image := make([]byte, (total+1)*fixturePage+8)
	p := FilePoint{NoDiscards: true}
	offset := 0
	for i, data := range [][]byte{db, jr} {
		layout := FixtureLayout{ID: uint64(i + 1), Name: []string{"ledger.db", "ledger.db-journal"}[i], Bytes: len(data)}
		binary.LittleEndian.PutUint32(image[offset:], uint32(len(data)))
		offset += 4
		for n := 0; n < pages(len(data)); n++ {
			page := total - i - 2*n
			layout.Pages = append(layout.Pages, uint32(page))
			binary.LittleEndian.PutUint32(image[offset:], uint32(page))
			offset += 4
			copy(image[page*fixturePage:(page+1)*fixturePage], data[n*fixturePage:])
		}
		p.Files = append(p.Files, layout)
		p.FileDigests = append(p.FileDigests, sha256.Sum256(data))
	}
	if offset > fixturePage {
		t.Fatal("directory overflow")
	}
	seed := make([]byte, len(image))
	copy(seed, image[:fixturePage])
	p.Tip = measured(t, 3200, seed).Boundary()
	target, root := t.TempDir(), t.TempDir()
	dst, err := CreateTarget(target, p.Tip.Stream, 2<<20)
	requireOK(t, err)
	keep(t, dst)
	_, err = dst.InstallSeed(p.Tip.Stream, bytes.NewReader(seed))
	requireOK(t, err)
	applyRange := func(at, n int) {
		payload := binary.BigEndian.AppendUint32(nil, uint32(at))
		var rec Record
		p.Tip, rec, err = p.Tip.advance(append(payload, image[at:at+n]...))
		requireOK(t, err)
		apply(t, dst, rec)
	}
	for at := fixturePage; at < len(image)-8; at += fixturePage {
		if !bytes.Equal(seed[at:at+fixturePage], image[at:at+fixturePage]) {
			applyRange(at, fixturePage)
		}
	}
	binary.BigEndian.PutUint64(image[len(image)-8:], p.Tip.Cursor-p.Tip.Stream.Seed.Cursor+1)
	applyRange(len(image)-8, 8)
	p.ImageDigest = sha256.Sum256(image)
	requireOK(t, dst.Close())
	dst, err = OpenTarget(target, p.Tip.Stream)
	requireOK(t, err)
	keep(t, dst)
	decode := func(r io.ReaderAt) ([]FixtureLayout, error) {
		dir := io.NewSectionReader(r, 0, fixturePage)
		files := []FixtureLayout{{ID: 1, Name: "ledger.db"}, {ID: 2, Name: "ledger.db-journal"}}
		for i := range files {
			var n uint32
			if err := binary.Read(dir, binary.LittleEndian, &n); err != nil || n > maxFixtureImage {
				return nil, ErrFilePoint
			}
			files[i].Bytes = int(n)
			files[i].Pages = make([]uint32, pages(int(n)))
			if err := binary.Read(dir, binary.LittleEndian, files[i].Pages); err != nil {
				return nil, err
			}
		}
		return files, nil
	}
	check := func(files map[string][]byte) error {
		isolated := t.TempDir()
		for name, data := range files {
			if err := writePointFile(isolated, name, data); err != nil {
				return err
			}
		}
		out, err := run(isolated, `
import json, sqlite3
db = sqlite3.connect("ledger.db")
assert db.execute("pragma integrity_check").fetchall() == [("ok",)]
rows = db.execute("select id,payload from transactions order by id").fetchall()
assert all(value == bytes(3050) for _,value in rows)
db.execute("insert into transactions values (9000, 'client')")
db.commit()
db.close()
db = sqlite3.connect("ledger.db")
assert db.execute("select payload from transactions where id=9000").fetchone() == ('client',)
print(json.dumps([n for n,_ in rows]))
`, nil)
		if err != nil {
			return fmt.Errorf("SQLite restore: %w %s", err, out)
		}
		var got []int
		if json.Unmarshal(out, &got) != nil || !reflect.DeepEqual(got, committed) {
			return errors.New("committed IDs do not match")
		}
		return nil
	}
	_, err = dst.StageFilePoint(root, p, FixtureChecks{decode, check})
	requireOK(t, err)
	requireOK(t, dst.Close())
	_, err = CheckFilePoint(root, p, check)
	requireOK(t, err)
	t.Logf("verified %d commits, excluded ID 8191, restored %d database bytes and %d journal bytes", len(committed), len(db), len(jr))
}
