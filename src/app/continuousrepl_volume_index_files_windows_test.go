//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	lab "serverinventory/tests/volumelab"
)

// Keep the database and its flush map on member zero. Member one
// contains only ESE logs, checkpoint and reserve files. Read everything
// before opening any private copy. Do not replay a partially read set.
type volumeIndexFile struct {
	member int
	name   string
	data   []byte
}

type volumeIndex []volumeIndexFile

var indexNames = [2]*regexp.Regexp{
	regexp.MustCompile("(?i)^events\\.(edb|jfm|edb\\.jfm)$"),
	regexp.MustCompile("(?i)^(edb\\.(chk|log|jtx)|edbtmp\\.(log|jtx)|edb[0-9a-f]{5,8}\\.(log|jtx)|edbres[0-9]{5}\\.jrs|res[12]\\.log)$"),
}

func (set volumeIndex) sum() ([32]byte, error) {
	var out [32]byte
	if len(set) < 3 || len(set) > 24 {
		return out, errJointMismatch
	}
	h := sha256.New()
	h.Write([]byte("SIMM909 paired ESE v1\n"))
	seen := make(map[string]bool)
	total := 0
	for i, file := range set {
		n := file.member
		if n < 0 || n > 1 || !indexNames[n].MatchString(file.name) || len(file.data) == 0 || len(file.data) > 8<<20 {
			return out, errJointMismatch
		}
		if i != 0 && (n < set[i-1].member || n == set[i-1].member && file.name <= set[i-1].name) {
			return out, errJointMismatch
		}
		key := strings.ToLower(file.name)
		if seen[key] || total+len(file.data) > 16<<20 {
			return out, errJointMismatch
		}
		total += len(file.data)
		seen[key] = true
		fmt.Fprintf(h, "%d %s %d\n", n, file.name, len(file.data))
		sum := sha256.Sum256(file.data)
		h.Write(sum[:])
	}
	if !seen["events.edb"] || !seen["edb.chk"] || seen["edb.log"] == seen["edb.jtx"] {
		return out, errJointMismatch
	}
	copy(out[:], h.Sum(nil))
	return out, nil
}

func regularIndexPath(t *testing.T, path string, directory bool) {
	t.Helper()
	w, err := windows.UTF16PtrFromString(path)
	trialOK(t, err)
	attrs, err := windows.GetFileAttributes(w)
	trialOK(t, err)
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory {
		t.Fatal("unexpected captured index path")
	}
}

func readVolumeIndex(t *testing.T, dirs [2]string) volumeIndex {
	t.Helper()
	var set volumeIndex
	var present, total int
	for i, dir := range dirs {
		path := dir + "-ese"
		_, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		trialOK(t, err)
		regularIndexPath(t, path, true)
		present++
		list, err := os.ReadDir(path) // same ordinal order as the ASCII shadow manifest
		trialOK(t, err)
		if len(list) == 0 || len(list)+len(set) > 24 {
			t.Fatal("unexpected ESE file count")
		}
		for _, f := range list {
			if !f.Type().IsRegular() || !indexNames[i].MatchString(f.Name()) {
				t.Fatalf("unexpected ESE entry on member %d: %.80q", i, f.Name())
			}
			regularIndexPath(t, filepath.Join(path, f.Name()), false)
			data := jointArtifact(t, path, f.Name(), 8<<20)
			total += len(data)
			if total > 16<<20 {
				t.Fatal("unexpected index size")
			}
			set = append(set, volumeIndexFile{i, f.Name(), data})
		}
	}
	if present == 0 {
		return nil
	}
	if present != 2 {
		t.Fatal("missing index member")
	}
	_, err := set.sum()
	trialOK(t, err)
	return set
}

func (set volumeIndex) negativeChecks(t *testing.T) {
	t.Helper()
	seal, err := set.sum()
	trialOK(t, err)
	// Every name, member, length and digest is part of the witness.
	refuse := func(v volumeIndex) {
		t.Helper()
		sum, err := v.sum()
		if err == nil && sum == seal {
			t.Fatal("accepted damaged index set")
		}
	}
	for i, f := range set {
		tmp := append(volumeIndex(nil), set...)
		tmp[i].member = 1 - f.member
		refuse(tmp)
		tmp[i] = f
		tmp[i].data = bytes.Clone(f.data)
		tmp[i].data[len(f.data)/2] ^= 1
		refuse(tmp)
		tmp[i] = f
		refuse(append(tmp[:i], tmp[i+1:]...))
	}
	refuse(append(append(volumeIndex(nil), set...), set[len(set)-1]))
	bad := append(volumeIndex(nil), set...)
	bad[0].name = "unknown.edb"
	refuse(bad)
	again, err := set.sum()
	trialOK(t, err)
	if again != seal {
		t.Fatal("fixture changed during negative checks")
	}
	t.Logf("paired ESE files=%d invalid sets refused=%d", len(set), 3*len(set)+2)
}

func volumeIndexRows(t *testing.T, epoch string, events []byte, n int) [][]byte {
	t.Helper()
	if n != lab.JointSeed && n != lab.JointFinal {
		t.Fatal("unexpected index boundary")
	}
	complete, err := checkEvents(events, epoch, n, n == lab.JointFinal)
	trialOK(t, err)
	rows := bytes.SplitAfter(complete, []byte{'\n'})
	if len(rows) != n+1 || len(rows[n]) != 0 {
		t.Fatal("unexpected event rows")
	}
	return rows[:n:n]
}

// Mix entire members from both points in the same trial. All filenames and
// component bytes are genuine. Neither combination may prove either
// complete point, even if it would pass a local file format check.
func crossedIndexSets(t *testing.T, seed, final volumeIndex) {
	t.Helper()
	a, err := seed.sum()
	trialOK(t, err)
	b, err := final.sum()
	trialOK(t, err)
	if a == b {
		t.Fatal("the two ESE checkpoints are identical")
	}
	for role := 0; role < 2; role++ {
		var mix volumeIndex
		for m := 0; m < 2; m++ {
			source := seed
			if m == role {
				source = final
			}
			for _, f := range source {
				if f.member == m {
					mix = append(mix, f)
				}
			}
		}
		digest, err := mix.sum()
		trialOK(t, err)
		if digest == a || digest == b {
			t.Fatal("mixed ESE checkpoints passed a full witness")
		}
	}
	t.Logf("paired ESE seed files=%d final files=%d both mixed checkpoints refused", len(seed), len(final))
}
