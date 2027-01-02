package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// What a drive's files take once they are copied one by one (rule 737). Used
// space says less: a compressed or deduplicated file arrives in full, and a
// file with several names arrives once for each name. The old server's agent
// counts them on its own disk while the first copy starts.

// vsMeasured is that count. Done says that the whole drive was walked; Unread
// is how many folders could not be listed.
type vsMeasured struct {
	Files  int64 `json:"files"`
	Bytes  int64 `json:"bytes"`
	Unread int64 `json:"unread,omitempty"`
	Done   bool  `json:"done"`
}

const (
	vsMeasureAbandon = 2 * time.Minute // nobody asked for the count any more
	// vsMeasureKeep only has to outlast one console's questions: a count kept
	// longer answered for files that were there before (rule 758).
	vsMeasureKeep = 30 * time.Second
	// vsCountFirst is how long a first copy waits for its count.
	vsCountFirst = 15 * time.Second
	// vsMeasureFresh is how long a copy that can't fit waits on its count.
	// After that it starts again and the drive is counted again.
	vsMeasureFresh = time.Hour
)

type vsMeasureRun struct {
	now      vsMeasured
	asked    time.Time
	finished time.Time
}

type vsMeasurer struct {
	mu   sync.Mutex
	runs map[string]*vsMeasureRun
}

var vsMeasures vsMeasurer

// Ask starts the count of root, or says how far it is.
func (m *vsMeasurer) Ask(root string, system bool, now time.Time) vsMeasured {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := fmt.Sprint(strings.ToLower(root), system)
	r := m.runs[key]
	if r != nil && (r.finished.IsZero() || r.now.Done && now.Sub(r.finished) < vsMeasureKeep) {
		r.asked = now
		return r.now
	}
	r = &vsMeasureRun{asked: now}
	if m.runs == nil {
		m.runs = map[string]*vsMeasureRun{}
	}
	m.runs[key] = r
	go func() {
		got := vsMeasureTree(root, system, func(so vsMeasured) bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			r.now = so
			return time.Since(r.asked) < vsMeasureAbandon
		})
		m.mu.Lock()
		r.now, r.finished = got, time.Now()
		m.mu.Unlock()
	}()
	return r.now
}

// vsMeasureTree adds up the files that robocopy would copy from root, with the
// same folders and files left out (vsRobocopyArgsFor). going is told now and
// then how far it is and says whether to go on.
func vsMeasureTree(root string, system bool, going func(vsMeasured) bool) vsMeasured {
	var got vsMeasured
	sep := string(os.PathSeparator)
	root = strings.TrimRight(root, `\/`)
	todo := []string{""}
	for n := 0; len(todo) > 0; n++ {
		if n%256 == 0 && !going(got) {
			return got
		}
		rel := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		list, err := os.ReadDir(root + sep + rel)
		if err != nil {
			got.Unread++
		}
		for _, e := range list {
			name := e.Name()
			path := name
			if rel != "" {
				path = rel + sep + name
			}
			if system && vsIsSystemExcludedPath(path) {
				continue
			}
			if e.IsDir() {
				if !strings.EqualFold(name, "System Volume Information") && !strings.EqualFold(name, "$RECYCLE.BIN") {
					todo = append(todo, path)
				}
				continue
			}
			if e.Type()&os.ModeSymlink != 0 || containsFold([]string{"pagefile.sys", "hiberfil.sys", "swapfile.sys"}, name) {
				continue
			}
			if info, err := e.Info(); err == nil {
				got.Files++
				got.Bytes += info.Size()
			}
		}
	}
	got.Done = true
	return got
}

// vsMeasureWanted says whether a drive's files are counted beside this copy:
// its first one, as long as no listing of all its files is known.
func vsMeasureWanted(p vsPair, final bool, now time.Time) bool {
	return !final && !vsHadWholeCopy(p) && p.SourceBytes == 0 && !p.StagePending && now.Sub(p.MeasuredAt) >= vsMeasureFresh
}

// vsTooLarge says, in plain words, that what is still to come does not fit, or
// "". copied is what is there already.
func vsTooLarge(p vsPair, copied, free, total int64) string {
	if p.Measured <= 0 || p.SourceBytes > 0 || vsHadWholeCopy(p) {
		return ""
	}
	need := p.Measured + int64(spaceReserve(uint64(total)))
	if p.System {
		need = vsSystemNeed(p.Measured)
	}
	if need -= copied; copied < 0 || need <= free {
		return ""
	}
	more := ""
	if p.UsedBytes > 0 && p.Measured > p.UsedBytes+p.UsedBytes/20 {
		more = fmt.Sprintf(" That is more than the %s in use there, because compressed or deduplicated files and files with several names arrive in full.", vsGB(p.UsedBytes))
	}
	do, short := "Free up", need-free
	if p.System {
		do = "In Change, choose a copy of the disk for the Windows drive, or free up"
	}
	amount := vsGB(short)
	if add := vsAddNeed(p, short, total); vsGB(add) == amount {
		do += " or add"
	} else {
		amount += " or extend the drive by " + vsGB(add)
	}
	return fmt.Sprintf("The files of %s: take %s on this computer.%s The rest and its reserve need %s, and %s is free. %s %s. To copy anyway, choose Sync now; the copy then stops before the drive is full.",
		p.Letter, vsGB(p.Measured), more, vsGB(need), vsGB(free), do, amount)
}

// vsAddNeed is how much a drive must be extended when short bytes are missing
// on it: its reserve grows with it (fault 427). The system drive's does not.
func vsAddNeed(p vsPair, short, total int64) int64 {
	add := short
	for i := 0; i < 64 && !p.System; i++ {
		next := short + int64(spaceReserve(uint64(total+add))) - int64(spaceReserve(uint64(total)))
		if next == add {
			break
		}
		add = next
	}
	return add
}
