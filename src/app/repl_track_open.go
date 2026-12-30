package main

// Files that stay open (rule 416). NTFS writes one change journal record for
// the first write to a file and none for later ones of the same kind, until
// the file's last handle is closed. A database, a virtual disk or a registry
// hive that stays open can so change for days without a new record. Each
// round therefore keeps which changed files were still open at its journal
// position, and the next round reads those too.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	replUsnClose = 0x80000000
	// replOpenBootSlack: a computer's clock can be corrected shortly after
	// it starts, so the journal has to reach back clearly further.
	replOpenBootSlack = time.Hour
)

// replOpenUnknownText ends the reason a volume is read whole because nobody
// can say which files were open.
const replOpenUnknownText = "its change journal does not go back to the last start of Windows, so a file open since then could change unseen"

// replOpenFiles holds the changed files not closed yet: file reference to its
// folder's reference.
type replOpenFiles map[uint64]uint64

// note takes in one journal record.
func (o replOpenFiles) note(file, parent uint64, reasons uint32) {
	if reasons&replUsnClose != 0 {
		delete(o, file)
		return
	}
	o[file] = parent
}

func (o replOpenFiles) list() [][2]uint64 {
	out := make([][2]uint64, 0, len(o))
	for file, parent := range o {
		out = append(out, [2]uint64{file, parent})
	}
	return out
}

func replOpenFrom(list [][2]uint64) replOpenFiles {
	out := replOpenFiles{}
	for _, f := range list {
		out[f[0]] = f[1]
	}
	return out
}

// replJournalReachesStart says whether a journal holds every record since
// Windows started, so every file open now is known: it was never cut off
// (first is 0), or its oldest record is from clearly before that start.
func replJournalReachesStart(first int64, oldest, started time.Time) bool {
	return first == 0 || !oldest.IsZero() && !started.IsZero() && oldest.Before(started.Add(-replOpenBootSlack))
}

// errReplJournalCut: Windows cut off the oldest records of the change journal
// while they were read (ERROR_JOURNAL_ENTRY_DELETED).
var errReplJournalCut = errors.New("the oldest records of the change journal were cut off")

// replReadCutJournal reads what the journal holds from first on. When Windows
// cuts off its beginning in the meantime, which a busy volume with a small
// journal does at any moment, it reads again from the new beginning. It
// returns where the reading that went through began (rule 646).
func replReadCutJournal(first int64, read func(first int64) error, beginning func() (int64, error)) (int64, error) {
	const most = 10
	for try := 1; ; try++ {
		err := read(first)
		if err == nil || !errors.Is(err, errReplJournalCut) || try == most {
			return first, err
		}
		now, err := beginning()
		if err != nil {
			return first, err
		}
		if now > first {
			first = now
		}
	}
}

// replOpenUnknownNote is what the job says while such a volume is read whole.
func replOpenUnknownNote(label string) string {
	return label + replReadWholeText + "because " + replOpenUnknownText + ". " + replOpenNoAnswer
}

// replOpenNoAnswer tells these agents, which ask (rule 434), from older ones.
const replOpenNoAnswer = "Windows did not say which files are in use."

// replAskFiles picks the files to ask Windows about when the journal does not
// go back to the last start (rule 434): the others have a record in what the
// journal still held at the round's position, from first up to mark. A shadow
// copy can give a file that is open a later one.
func replAskFiles(files []replMFTFile, first, mark int64) []replMFTFile {
	out := []replMFTFile{}
	for _, f := range files {
		if f.USN < first || f.USN >= mark {
			out = append(out, f)
		}
	}
	return out
}

var errReplOpenUnknown = errors.New(replOpenUnknownText)

// replMissLines says where each missed chunk lies on the disk, which of its
// clusters differ and which files those belong to. owners is asked for a range
// of clusters on the volume; changed knows which clusters of a range differ
// from the last time they were read, nil when that is not known.
func replMissLines(label string, missed []int, chunkSize, volumeStart, clusterSize int64, owners func(from, to int64) []string, changed func(from, to int64) []replRun) []string {
	const most, mostRuns = 20, 12
	describe := func(from, to int64) string {
		if names := owners(from, to); len(names) > 0 {
			return replMissNames(names)
		}
		return "no file (free space or the volume's own areas)"
	}
	lines := []string{}
	for i, index := range missed {
		if i == most {
			lines = append(lines, fmt.Sprintf("%s: %d more missed chunks.", label, len(missed)-most))
			break
		}
		at := int64(index) * chunkSize
		from, to := (at-volumeStart)/clusterSize, (at-volumeStart+chunkSize)/clusterSize
		if from < 0 {
			from = 0
		}
		text := ""
		if changed != nil {
			for n, run := range changed(from, to) {
				if n == mostRuns {
					text += "; and more"
					break
				}
				if n > 0 {
					text += "; "
				}
				text += fmt.Sprintf("%d to %d: %s", run.Start, run.Start+run.Count-1, describe(run.Start, run.Start+run.Count))
			}
		}
		if text != "" {
			text = "changed clusters " + text
		} else {
			text = "which of them changed is not known. They belong to " + describe(from, to)
		}
		lines = append(lines, fmt.Sprintf("%s: missed chunk at disk offset %d, clusters %d to %d of the volume: %s", label, at, from, to-1, text))
	}
	return lines
}

func replMissNames(names []string) string {
	const most = 8
	text := ""
	for i, name := range names {
		if i == most {
			return text + fmt.Sprintf(" and %d more", len(names)-most)
		}
		if i > 0 {
			text += ", "
		}
		text += name
	}
	return text
}

// How much a round has to read (rule 417).
const (
	replReadAhead = "ahead" // before a cutover, with the services running: everything
	replReadFinal = "final" // after the services stopped
	// replWholeForFinal is how recently everything must have been compared
	// for the last round of a cutover to read only what changed since.
	replWholeForFinal = 2 * time.Hour
)

type replReadKey struct{}

// replWithRead tells OpenDisks which round it opens the disks for.
func replWithRead(ctx context.Context, final, ahead bool) context.Context {
	switch {
	case final:
		return context.WithValue(ctx, replReadKey{}, replReadFinal)
	case ahead:
		return context.WithValue(ctx, replReadKey{}, replReadAhead)
	}
	return ctx
}

// replWholeNow says why a round reads a whole volume although change
// tracking works, "" when it need not.
func replWholeNow(ctx context.Context, track replVolumeTrack, now time.Time) string {
	kind, _ := ctx.Value(replReadKey{}).(string)
	switch {
	case kind == replReadAhead:
		return "to compare everything before the cutover"
	case replFinalWhole(ctx, track, now):
		return replFinalWholeText
	case now.Sub(track.LastCheck) >= replTrackCheckEvery:
		return "to check change tracking"
	}
	return ""
}

const replFinalWholeText = "because nothing was compared whole shortly before this cutover"

// replFinalWhole says whether this is the last round of a cutover without a
// whole comparison shortly before it.
func replFinalWhole(ctx context.Context, track replVolumeTrack, now time.Time) bool {
	kind, _ := ctx.Value(replReadKey{}).(string)
	return kind == replReadFinal && (track.Whole == 0 || now.Unix() < track.Whole || now.Unix()-track.Whole > int64(replWholeForFinal/time.Second))
}

// replLargeRead is the size from which the log names a file a round reads
// whole, because it changed or is still open.
const replLargeRead = 100 << 20

// replLargeReads collects those files of one volume.
type replLargeReads struct {
	files []replLargeFile
}

type replLargeFile struct {
	name string
	size int64
	open bool
}

func (l *replLargeReads) add(name string, size int64, open bool) {
	if replIsPageFile(replMFTName{Parent: 5, Name: strings.TrimPrefix(name, `\`)}) || strings.HasSuffix(strings.ToLower(name), replDiffAreaSuffix) {
		return // reads as free space
	}
	l.files = append(l.files, replLargeFile{name, size, open})
}

// text names the largest ones, "" when there are none.
func (l *replLargeReads) text() string {
	const most = 5
	if len(l.files) == 0 {
		return ""
	}
	sort.SliceStable(l.files, func(i, j int) bool { return l.files[i].size > l.files[j].size })
	names := []string{}
	for i, f := range l.files {
		if i == most {
			names = append(names, fmt.Sprintf("%d more", len(l.files)-most))
			break
		}
		name := f.name + " " + vmFormatBytes(f.size)
		if f.open {
			name += " (open)"
		}
		names = append(names, name)
	}
	return fmt.Sprintf("the largest of the changed files, each read whole, with its size: %s.", strings.Join(names, ", "))
}
