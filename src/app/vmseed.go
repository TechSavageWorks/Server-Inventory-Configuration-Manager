package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Start from a restored copy (gap item 14, AGENTS rule 222): a disk that
// already sits on the target side (an Acronis or Veeam restore, a VHDX or
// VMDK restored from backup, a disk shipped by hand) becomes the copy a
// replication or migration writes into, so its first round reads the source
// and sends only the chunks that differ instead of the whole disk.
//
// The restored file is either used as it is (a VHDX that is not a
// differencing disk, on the same volume as the copy: it is renamed into
// place and read once to hash every chunk, so it needs no extra space) or
// copied into a new VHDX (any format the Disk converter reads; the
// restored file is left as it was). The copy record then holds the hashes
// of what the file holds, no source and no change ID, and Seed says where
// it came from: the first round's sink adopts the source (vmLocalSink.Open)
// and, like a first copy that stopped part way, reads all used data once
// and writes only chunks that differ. Nothing is ever written over: a copy
// or record already at the target is refused.

// vmSeedOrigin is where a copy's first content came from.
type vmSeedOrigin struct {
	From    string    `json:"from"`
	Format  string    `json:"format"`
	InPlace bool      `json:"inPlace"`
	At      time.Time `json:"at"`
}

// vmSeedExtensions are the file names a restored copy may have; anything
// else is refused, so a seed can never move or read an arbitrary file.
var vmSeedExtensions = map[string]bool{".vhdx": true, ".vhd": true, ".vmdk": true, ".qcow2": true, ".img": true, ".raw": true, ".vdi": true}

// vmSeedCheck is what a restored copy holds and whether it fits a disk.
type vmSeedCheck struct {
	From        string   `json:"from"`
	Target      string   `json:"target"`
	Format      string   `json:"format"`
	FormatName  string   `json:"formatName"`
	Variant     string   `json:"variant,omitempty"`
	VirtualSize int64    `json:"virtualSize"`
	FileSize    int64    `json:"fileSize"`
	DataBytes   int64    `json:"dataBytes"`
	DiskSize    int64    `json:"diskSize,omitempty"`
	CanInPlace  bool     `json:"canInPlace"`
	InPlaceWhy  string   `json:"inPlaceWhy,omitempty"`
	Problems    []string `json:"problems"`
	Notes       []string `json:"notes"`
	OK          bool     `json:"ok"`
}

// vmSeedPathProblem checks the restored file's name before it is opened.
func vmSeedPathProblem(from string) string {
	from = strings.TrimSpace(from)
	if from == "" {
		return "type the full path of the restored copy"
	}
	if !filepath.IsAbs(from) && !strings.HasPrefix(from, `\\`) {
		return from + " is not a full path; type it with its drive or share, for example D:\\Restore\\APP01.vhdx"
	}
	if strings.Contains(filepath.ToSlash(from), "/../") || strings.HasSuffix(filepath.ToSlash(from), "/..") {
		return "the path must not contain .."
	}
	if !vmSeedExtensions[strings.ToLower(filepath.Ext(from))] {
		return filepath.Base(from) + " is not a disk image; choose a .vhdx, .vhd, .vmdk, .qcow2, .vdi, .img or .raw file"
	}
	return ""
}

// vmSeedTargetProblem refuses a target that already holds a copy.
func vmSeedTargetProblem(target string) string {
	if _, err := os.Stat(target); err == nil {
		return filepath.Base(target) + " already exists, so this disk already has a copy; a restored copy is used only for a disk that has not been copied yet"
	}
	if _, err := os.Stat(vmCopyStatePath(target)); err == nil {
		return filepath.Base(target) + " already has a copy record; a restored copy is used only for a disk that has not been copied yet"
	}
	return ""
}

// vmSameVolume says whether two paths are on one volume (a rename between
// them moves no data).
func vmSameVolume(a, b string) bool {
	return strings.EqualFold(filepath.VolumeName(a), filepath.VolumeName(b))
}

// vmSeedInspect reads a restored copy and says whether it can start the
// copy at target. diskSize is the source disk's size (0 when not known).
// It only reads.
func vmSeedInspect(from, target string, diskSize int64) vmSeedCheck {
	check := vmSeedCheck{From: strings.TrimSpace(from), Target: target, DiskSize: diskSize, Problems: []string{}, Notes: []string{}}
	if problem := vmSeedPathProblem(check.From); problem != "" {
		check.Problems = append(check.Problems, problem)
		return check
	}
	if problem := vmSeedTargetProblem(target); problem != "" {
		check.Problems = append(check.Problems, problem)
	}
	image, err := openDiskImage(check.From)
	if err != nil {
		if os.IsNotExist(errors.Unwrap(err)) || os.IsNotExist(err) {
			check.Problems = append(check.Problems, check.From+" was not found on this computer")
		} else {
			check.Problems = append(check.Problems, "the restored copy could not be read: "+err.Error())
		}
		return check
	}
	info := image.Info()
	image.Close()
	check.Format, check.FormatName, check.Variant = info.Format, info.FormatName, info.Variant
	check.VirtualSize, check.FileSize, check.DataBytes = info.VirtualSize, info.FileSize, info.DataBytes
	if diskSize > 0 && info.VirtualSize != diskSize {
		check.Problems = append(check.Problems, fmt.Sprintf("the restored copy is a %s disk and the disk it starts is %s; restore that same disk (the same size), or extend the restored copy to %s first", vmFormatBytes(info.VirtualSize), vmFormatBytes(diskSize), vmFormatBytes(diskSize)))
	}
	if info.VirtualSize > vhdxMaxSize {
		check.Problems = append(check.Problems, "the restored copy is larger than a VHDX can hold")
	}
	switch {
	case info.Format != vmDiskFormatVHDX:
		check.InPlaceWhy = "it is a " + info.FormatName + " file, so it is copied into a new VHDX and the restored file is left as it is"
	case info.Variant == "differencing" || len(info.Chain) > 1:
		check.InPlaceWhy = "it is a differencing disk, so it is copied (with its parents) into a new VHDX"
	case !vmSameVolume(check.From, target):
		check.InPlaceWhy = "it is on another volume than the copies, so it is copied into a new VHDX"
	default:
		check.CanInPlace = true
	}
	for _, note := range info.Notes {
		check.Notes = append(check.Notes, note)
	}
	check.OK = len(check.Problems) == 0
	return check
}

// vmSeedProgress reports a seed's phase ("copy" or "hash") and bytes.
type vmSeedProgress func(phase string, done, total int64)

// vmSeedAdopt makes the restored copy the copy at target, with a record of
// its hashes and no source, so the first round adopts its source and sends
// only chunks that differ. inPlace renames a VHDX into place; otherwise the
// image is copied into a new VHDX. A failure leaves the restored file where
// it was and nothing at target.
func vmSeedAdopt(ctx context.Context, from, target string, diskSize int64, inPlace bool, progress vmSeedProgress) (*vmCopyState, error) {
	check := vmSeedInspect(from, target, diskSize)
	if !check.OK {
		return nil, errors.New(strings.Join(check.Problems, "; "))
	}
	if inPlace && !check.CanInPlace {
		return nil, errors.New("the restored copy cannot be used as it is: " + check.InPlaceWhy)
	}
	if progress == nil {
		progress = func(string, int64, int64) {}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return nil, err
	}
	origin := &vmSeedOrigin{From: check.From, Format: check.FormatName, InPlace: inPlace, At: time.Now().UTC()}
	if inPlace {
		return vmSeedInPlace(ctx, check, target, origin, progress)
	}
	return vmSeedConvert(ctx, check, target, origin, progress)
}

func vmSeedInPlace(ctx context.Context, check vmSeedCheck, target string, origin *vmSeedOrigin, progress vmSeedProgress) (*vmCopyState, error) {
	if err := os.Rename(check.From, target); err != nil {
		return nil, fmt.Errorf("the restored copy could not be moved into place (is it attached to a VM or open in another program?): %w", err)
	}
	putBack := func() { os.Remove(vmCopyStatePath(target)); os.Rename(target, check.From) }
	disk, err := openVHDX(target, true)
	if err != nil {
		putBack()
		return nil, err
	}
	size := disk.Size()
	state := &vmCopyState{Version: vmCopyStateVersion, Target: target, Size: size, ChunkSize: vmCopyChunkSize, Hashes: make([]string, (size+vmCopyChunkSize-1)/vmCopyChunkSize), Seed: origin}
	err = vmRescanHashes(ctx, disk, state, func(done, total int) {
		progress("hash", vmVerifyBytesOf(done, state.ChunkSize, size), size)
	})
	disk.Close()
	if err == nil {
		err = vmSeedSaveRecord(state)
	}
	if err != nil {
		putBack()
		return nil, err
	}
	return state, nil
}

func vmSeedConvert(ctx context.Context, check vmSeedCheck, target string, origin *vmSeedOrigin, progress vmSeedProgress) (*vmCopyState, error) {
	image, err := openDiskImage(check.From)
	if err != nil {
		return nil, err
	}
	defer image.Close()
	sink := &vmLocalSink{target: target}
	options := vmCopyOptions{Progress: func(p vmCopyProgress) {
		progress("copy", vmVerifyBytesOf(p.Done, vmCopyChunkSize, image.Size()), image.Size())
	}}
	if allocated := image.Allocated(); allocated != nil {
		options.Ranges, options.ZeroOutside = vmReplicaNonNil(vmMergeRanges(allocated)), true
	}
	copied, err := vmCopyTo(ctx, image, sink, options)
	sink.Close()
	if err != nil {
		os.Remove(target)
		os.Remove(vmCopyStatePath(target))
		vmDropCopyPoints(target)
		return nil, err
	}
	state := vmCopyStateClone(&copied.State)
	state.Target, state.Seed = target, origin
	if err := vmSeedSaveRecord(state); err != nil {
		os.Remove(target)
		os.Remove(vmCopyStatePath(target))
		return nil, err
	}
	return state, nil
}

// vmSeedSaveRecord saves a seed's record: hashes of what the file holds,
// no source, no change ID and no finished pass, so the first round adopts
// its source, compares, and is never taken as a whole copy before then.
func vmSeedSaveRecord(state *vmCopyState) error {
	state.Source, state.ChangeID, state.Round, state.Writer = "", "", "", ""
	state.Passes, state.Complete, state.Verified = 0, false, false
	state.Machine, state.PointAt = nil, time.Time{}
	vmDropCopyPoints(state.Target)
	return saveVMCopyState(state)
}

// vmSeedAdoptSource gives a seed record the source of the first round that
// opens it. It refuses a disk of another size; a round with another chunk
// size has its hashes rebuilt (rehash).
func vmSeedAdoptSource(state *vmCopyState, source string, size, chunkSize int64) (rehash bool, err error) {
	if state.Size != size {
		return false, fmt.Errorf("%s was started from a restored copy of a %s disk; this source disk is %s. Restore the same disk, or delete %s and its record to copy it in full", filepath.Base(state.Target), vmFormatBytes(state.Size), vmFormatBytes(size), filepath.Base(state.Target))
	}
	state.Source = source
	if state.ChunkSize != chunkSize {
		state.ChunkSize = chunkSize
		state.Hashes = make([]string, (size+chunkSize-1)/chunkSize)
		return true, nil
	}
	return false, nil
}

// vmIsSeedRecord says whether a record is a restored copy no round has
// opened yet.
func vmIsSeedRecord(state *vmCopyState) bool {
	return state != nil && state.Seed != nil && state.Source == ""
}
