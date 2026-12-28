//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

// Reconstruct only the writer's file in memory. This is a diagnostic
// projection of the admitted records in stream order. An intermediate
// match does not prove completion, durability or application consistency.
type pointSurvey struct {
	offset      int64
	file        []byte
	values      map[string]int // distinct full file contents to one-based writer step
	hits        []pointHit
	last, clean int
}

type pointHit struct {
	data, disputed, clean uint64 // first record of each kind
}

func newPointSurvey(t *testing.T, offset int64, seed []byte, want [][]byte) *pointSurvey {
	t.Helper()
	p := &pointSurvey{offset: offset, file: bytes.Clone(seed), values: make(map[string]int, len(want)), hits: make([]pointHit, len(want)+1)}
	for i, value := range want {
		if len(value) != len(seed) || bytes.Equal(seed, value) || p.values[string(value)] != 0 {
			t.Fatal("ambiguous writer step")
		}
		p.values[string(value)] = i + 1
	}
	return p
}

// Only validated frames reach this method. Either edge of a partition
// write can extend past the writer's file.
func (p *pointSurvey) write(seq uint64, at int64, data []byte) {
	start := at - p.offset
	if start >= int64(len(p.file)) || start+int64(len(data)) <= 0 {
		return
	}
	if start < 0 {
		data = data[-start:]
		start = 0
	}
	copy(p.file[start:], data)
	if step := p.values[string(p.file)]; step != 0 && p.hits[step].data == 0 {
		p.hits[step].data = seq
	}
}

func (p *pointSurvey) dispute(seq uint64) {
	if step := p.values[string(p.file)]; step != 0 && p.hits[step].disputed == 0 {
		p.hits[step].disputed = seq
	}
}

func (p *pointSurvey) observe(seq uint64, file []byte) error {
	if !bytes.Equal(p.file, file) {
		return errors.New("projected file differs from independent partition replay")
	}
	step := p.values[string(p.file)]
	if step == 0 {
		return nil
	}
	if step < p.last || p.hits[step].data == 0 {
		return errors.New("regressing or unwritten file state")
	}
	if step > p.last {
		p.last = step
		p.clean++
		p.hits[step].clean = seq
	}
	return nil
}

func (p *pointSurvey) gaps() (disputed, dataOnly []string, missing []int) {
	for i, hit := range p.hits[1:] {
		switch {
		case hit.clean != 0:
			continue
		case hit.disputed != 0:
			disputed = append(disputed, fmt.Sprintf("%d@%d", i+1, hit.disputed))
		case hit.data != 0:
			dataOnly = append(dataOnly, fmt.Sprintf("%d@%d", i+1, hit.data))
		default:
			missing = append(missing, i+1)
		}
	}
	return
}

func TestPointObservation(t *testing.T) {
	assertGuest(t, "SIMM909-DST")
	seed := []byte("0000")
	want := [][]byte{[]byte("1100"), []byte("2200"), []byte("2233"), []byte("4444"), []byte("5555")}
	p := newPointSurvey(t, 8, seed, want)
	p.write(1, 6, []byte("AA11"))
	p.dispute(2)
	fail(t, p.observe(3, want[0]))
	fail(t, p.observe(4, want[0]))
	p.write(5, 8, []byte("22"))
	p.write(6, 10, []byte("33BB"))
	p.dispute(7)
	p.dispute(8)
	p.write(9, 6, []byte("CC5555DD"))
	p.write(10, 12, []byte("66"))
	p.write(11, 6, []byte("77"))
	if p.observe(12, want[3]) == nil {
		t.Fatal("accepted wrong partition")
	}
	fail(t, p.observe(12, want[4]))
	d, b, m := p.gaps()
	if p.clean != 2 || p.last != 5 || p.hits[1].clean != 3 || len(d) != 1 || d[0] != "3@7" || len(b) != 1 || b[0] != "2@5" || len(m) != 1 || m[0] != 4 || string(seed) != "0000" {
		t.Fatalf("wrong file observations: clean %d disputed %v data %v absent %v", p.clean, d, b, m)
	}
	p.write(13, 8, want[0])
	p.dispute(14)
	if p.observe(15, want[0]) == nil || p.clean != 2 {
		t.Fatal("accepted regression")
	}
}
