//go:build windows

package main

import (
	"context"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// replScanRecords is replScanLocations that also hashes every MFT record and
// returns the MFT's own runs and record size (lighter rounds, rule 267).
func replScanRecords(ctx context.Context, device string, previous []uint64) (locations []uint64, scan replMFTScan, hashes []uint64, mftRuns []replRun, recordSize int64, err error) {
	reader, err := newReplMFTReader(device)
	if err != nil {
		return nil, replMFTScan{}, nil, nil, 0, err
	}
	defer reader.Close()
	locations, scan, err = replMovedRuns(previous, func(each func(int64, []byte) error) error {
		return reader.Scan(ctx, func(index int64, record []byte) error {
			for int64(len(hashes)) < index {
				hashes = append(hashes, 0)
			}
			hashes = append(hashes, replRecordHash(record))
			return each(index, record)
		})
	})
	if err != nil {
		return nil, replMFTScan{}, nil, nil, 0, err
	}
	return locations, scan, hashes, append([]replRun(nil), reader.mftRuns...), reader.recordSize, nil
}

// replJournalEnd is the length of a volume's $UsnJrnl:$J stream: the next
// change number it holds. On a shadow copy it is exactly what the shadow
// copy holds (Windows refuses the journal query on a shadow copy device).
func replJournalEnd(root string) (int64, error) {
	handle, err := replOpenAttributes(root + `$Extend\$UsnJrnl:$J`)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(handle)
	var info struct {
		AllocationSize, EndOfFile int64
		Links                     uint32
		DeletePending, Directory  byte
		_                         [2]byte
	}
	if err = windows.GetFileInformationByHandleEx(handle, windows.FileStandardInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return 0, err
	}
	return info.EndOfFile, nil
}

// replLightenRuns takes the whole $MFT, $Bitmap and $UsnJrnl:$J out of a
// tracked round's runs and puts back only their parts that changed since
// the last round. shadowRoot ends in a backslash. journalFrom is the last
// round's journal mark. It returns the runs and the bytes it saved.
func replLightenRuns(shadowRoot string, clusterSize int64, runs, mftRuns []replRun, recordSize int64, prevHashes, hashes []uint64, prevRaw, raw []byte, journalFrom int64) ([]replRun, int64, error) {
	bitmapRuns, err := replPathRuns(shadowRoot + `$Bitmap`)
	if err != nil {
		// Windows Server 2025 refuses $Bitmap even on a shadow copy.
		reader, readerErr := newReplMFTReader(shadowRoot[:len(shadowRoot)-1])
		if readerErr != nil {
			return nil, 0, fmt.Errorf("$Bitmap: %v; %w", err, readerErr)
		}
		bitmapRuns, _, err = reader.Runs(6)
		reader.Close()
		if err != nil {
			return nil, 0, fmt.Errorf("$Bitmap: %w", err)
		}
	}
	journalLayout, err := replPathLayout(shadowRoot + `$Extend\$UsnJrnl:$J`)
	if err != nil {
		return nil, 0, fmt.Errorf("$UsnJrnl: %w", err)
	}
	journalRuns := replWithoutHoles(journalLayout)
	end, err := replJournalEnd(shadowRoot)
	if err != nil {
		return nil, 0, fmt.Errorf("$UsnJrnl: %w", err)
	}
	if end < journalFrom {
		return nil, 0, fmt.Errorf("the shadow copy's journal ends at %d, before the last round's %d", end, journalFrom)
	}
	mftRuns = replFileStart(mftRuns, clusterSize, int64(len(hashes))*recordSize)
	bitmapRuns = replFileStart(bitmapRuns, clusterSize, int64(len(raw)))
	before := replRunsClusters(runs)
	whole := append(append(append([]replRun{}, mftRuns...), bitmapRuns...), journalRuns...)
	light := replSubtractRuns(runs, whole)
	light = append(light, replFileRuns(mftRuns, clusterSize, replChangedRecords(prevHashes, hashes, recordSize))...)
	light = append(light, replFileRuns(bitmapRuns, clusterSize, replChangedBytes(prevRaw, raw, int(clusterSize)))...)
	// NTFS reserves clusters behind the last record. They hold what was there
	// before, and a later round would take that for a missed change (rule 435).
	light = append(light, replFileFrom(journalLayout, clusterSize, journalFrom)...)
	// So would clusters that became part of these files since the last round.
	light = append(light, replCommonRuns(replToggled(prevRaw, raw, int64(len(raw))*8), whole)...)
	light = replMergeRuns(light)
	saved := (before - replRunsClusters(light)) * clusterSize
	if saved < 0 {
		saved = 0
	}
	return light, saved, nil
}

func replRunsClusters(runs []replRun) int64 {
	var n int64
	for _, r := range replMergeRuns(runs) {
		n += r.Count
	}
	return n
}
