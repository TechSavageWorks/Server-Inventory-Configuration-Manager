//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/windows"

	"serverinventory/internal/continuousrepl"
)

// crVolumeSource takes shadow copies of one NTFS volume for continuous
// capture. dir is private to the job and keeps one base per round boundary.
type crVolumeSource struct {
	volume string // volume GUID path with a trailing backslash
	dir    string
	log    func(string)
}

func newCRVolumeSource(volume, dir string, log func(string)) (*crVolumeSource, error) {
	if !strings.HasSuffix(volume, `\`) || replVolumeKey(volume) == "" {
		return nil, fmt.Errorf("%q is not a volume name", volume)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if log == nil {
		log = func(string) {}
	}
	return &crVolumeSource{volume: volume, dir: dir, log: log}, nil
}

// Seed takes the snapshot the copy starts from and records its base.
func (s *crVolumeSource) Seed(ctx context.Context) (continuousrepl.VolumeSnapshot, error) {
	return s.snapshot(ctx, nil)
}

// Snapshot implements continuousrepl.VolumeSource.
func (s *crVolumeSource) Snapshot(ctx context.Context, since continuousrepl.Boundary) (continuousrepl.VolumeSnapshot, error) {
	return s.snapshot(ctx, &since)
}

type crSnapshot struct {
	set      *vssSnapshotSet
	file     *os.File
	boundary continuousrepl.Boundary
	changed  []continuousrepl.Extent
	size     int64
}

func (c *crSnapshot) Boundary() continuousrepl.Boundary { return c.boundary }

// Changed is nil for a seed snapshot: the whole volume is the seed.
func (c *crSnapshot) Changed() ([]continuousrepl.Extent, error) { return c.changed, nil }

// Size is the file system's length in bytes.
func (c *crSnapshot) Size() int64 { return c.size }

func (c *crSnapshot) ReadAt(p []byte, off int64) (int, error) { return c.file.ReadAt(p, off) }

func (c *crSnapshot) Close() error {
	err := c.file.Close()
	c.set.Close()
	return err
}

func (s *crVolumeSource) snapshot(ctx context.Context, since *continuousrepl.Boundary) (snap continuousrepl.VolumeSnapshot, err error) {
	liveDevice := strings.TrimSuffix(s.volume, `\`)
	before, err := continuousrepl.QueryJournal(liveDevice)
	if err != nil {
		return nil, fmt.Errorf("reading the change journal: %w", err)
	}
	if since != nil {
		// Prove continuity on the live journal before any shadow copy.
		if err = before.Continuous(*since, s.volume); err != nil {
			return nil, err
		}
	}
	set, err := vssCreateSnapshotSet([]string{s.volume})
	if err != nil {
		return nil, err
	}
	device := set.Devices[s.volume]
	if device == "" {
		set.Close()
		return nil, fmt.Errorf("no shadow copy of %s: %v", s.volume, set.Failed[s.volume])
	}
	c := &crSnapshot{set: set}
	defer func() {
		if err != nil {
			if c.file != nil {
				c.file.Close()
			}
			set.Close()
		}
	}()
	name, err := windows.UTF16PtrFromString(device)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, err
	}
	c.file = os.NewFile(uintptr(h), device)
	clusterSize, clusters, err := replNTFSGeometry(h)
	if err != nil {
		return nil, err
	}
	raw, err := replVolumeBitmap(h, clusters)
	if err != nil {
		return nil, err
	}
	c.size = clusterSize * clusters
	// The journal's end inside the shadow copy is exactly what it holds.
	// The same journal before and after the shadow copy proves its identity.
	end, err := continuousrepl.JournalEnd(device)
	if err != nil {
		return nil, fmt.Errorf("reading the change journal in the shadow copy: %w", err)
	}
	after, err := continuousrepl.QueryJournal(liveDevice)
	if err != nil {
		return nil, fmt.Errorf("reading the change journal: %w", err)
	}
	// A lower end only makes the next round list more again; a higher one
	// would claim changes the shadow copy does not hold.
	if after.Journal != before.Journal || end < before.Lowest || end > after.Next {
		return nil, fmt.Errorf("%w: the change journal changed while the shadow copy was taken (journal %x then %x, shadow end %d, live %d to %d, oldest %d)",
			continuousrepl.ErrContinuity, before.Journal, after.Journal, end, before.Next, after.Next, before.Lowest)
	}
	if end < before.Next {
		s.log(fmt.Sprintf("%s: the shadow copy's journal ends at %d, before the live %d; the next round lists from there.", s.volume, end, before.Next))
	}
	c.boundary = continuousrepl.Boundary{Volume: s.volume, Journal: after.Journal, Next: end}
	var base *crRoundBase
	if since != nil {
		if c.boundary.Journal != since.Journal || c.boundary.Next < since.Next {
			return nil, fmt.Errorf("%w: the shadow copy's journal does not follow the last round", continuousrepl.ErrContinuity)
		}
		if base, err = crLoadBase(s.dir, *since); err != nil {
			return nil, fmt.Errorf("%w: %v", continuousrepl.ErrContinuity, err)
		}
		if base.ClusterSize != clusterSize || base.Clusters != clusters {
			return nil, fmt.Errorf("%w: the volume changed size", continuousrepl.ErrContinuity)
		}
	}
	reader, err := newReplMFTReader(device)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	var hashes []uint64
	var previousLocations []uint64
	if base != nil {
		previousLocations = base.Locations
	}
	locations, scan, err := replMovedRuns(previousLocations, func(each func(int64, []byte) error) error {
		return reader.Scan(ctx, func(index int64, record []byte) error {
			for int64(len(hashes)) < index {
				hashes = append(hashes, 0)
			}
			hashes = append(hashes, crRecordHash(record))
			return each(index, record)
		})
	})
	if err != nil {
		return nil, err
	}
	clean := replClearRuns(raw, clusters, scan.DiffArea)
	next := &crRoundBase{ClusterSize: clusterSize, Clusters: clusters, RecordSize: reader.recordSize, Raw: raw, Clean: clean, Locations: locations, Hashes: hashes}
	if base != nil {
		live, err := replOpenVolume(strings.TrimSuffix(s.volume, `\`))
		if err != nil {
			return nil, err
		}
		previous := replVolumeTrack{JournalID: since.Journal, Mark: since.Next, ClusterSize: clusterSize, Clusters: clusters}
		runs, files, err := replTrackedRuns(ctx, device+`\`, 0, live, previous, base.Clean, clean, clusters, scan.Metadata)
		windows.CloseHandle(live)
		if err != nil {
			return nil, err
		}
		runs = append(runs, scan.Moved...)
		// The three large system files: only what changed in each.
		bitmapRuns, err := replPathRuns(device + `\$Bitmap`)
		if err != nil {
			if bitmapRuns, _, err = reader.Runs(6); err != nil {
				return nil, fmt.Errorf("$Bitmap: %w", err)
			}
		}
		journalRuns, _ := replPathRuns(device + `\$Extend\$UsnJrnl:$J`)
		runs = crSubtractRuns(runs, append(append(append([]replRun{}, reader.mftRuns...), bitmapRuns...), journalRuns...))
		runs = append(runs, crFileRuns(reader.mftRuns, clusterSize, crChangedRecords(base.Hashes, hashes, reader.recordSize))...)
		runs = append(runs, crFileRuns(bitmapRuns, clusterSize, crChangedBytes(base.Raw, raw, int(clusterSize)))...)
		runs = append(runs, crFileRuns(journalRuns, clusterSize, []crByteRange{{since.Next, c.boundary.Next - since.Next}})...)
		// The last cluster holds the backup boot sector.
		runs = append(runs, replRun{Start: clusters - 1, Count: 1})
		c.changed = crExtents(runs, clusterSize, c.size)
		var total int64
		for _, e := range c.changed {
			total += e.Length
		}
		s.log(fmt.Sprintf("%s: %d changed files, %s to read.", s.volume, files, vmFormatBytes(total)))
	}
	if err = crSaveBase(s.dir, c.boundary, next); err != nil {
		return nil, err
	}
	if since != nil {
		crPruneBases(s.dir, *since, c.boundary)
	} else {
		crPruneBases(s.dir, c.boundary)
	}
	return c, nil
}

var _ continuousrepl.VolumeSource = (*crVolumeSource)(nil)
