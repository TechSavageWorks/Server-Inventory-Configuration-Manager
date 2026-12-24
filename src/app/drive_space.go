//go:build drivetoolkit

package main

// What uses a drive's space (rule 443): the tree a scan builds, and the
// things Windows can clean up. Sizes are the room files take on the drive.

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"

	ui "serverinventory/src/app/nativeui"
)

// spSmall is the size below which files and folders are only counted.
const spSmall = growMiB

type spVolume struct {
	Letter string
	Label  string
	Bytes  int64
	Free   int64
}

func (v spVolume) title() string { return mvPartTitle(mvPart{Letter: v.Letter, Label: v.Label}) }
func (v spVolume) used() int64   { return v.Bytes - v.Free }

// spItem is a folder or a file. The small ones of a folder share one item
// without a path.
type spItem struct {
	Name  string
	Bytes int64
	Files int64 // in it, 1 for a file
	Dir   bool
	Rest  bool // several things together, or what Windows does not list
	Shut  bool // Windows did not let the scan look inside
	Up    *spItem
	Kids  []*spItem
}

func (i *spItem) path() string {
	if i.Up == nil {
		return i.Name
	}
	return filepath.Join(i.Up.path(), i.Name)
}

// spSum adds up a folder once everything in it was read. files and room are
// its own small files. The largest come first.
func (i *spItem) sum() {
	var rest spItem
	kids := i.Kids[:0]
	for _, k := range i.Kids {
		if k.Dir {
			k.sum()
		}
		i.Bytes += k.Bytes
		i.Files += k.Files
		if k.Rest || k.Bytes < spSmall && !k.Shut {
			rest.Bytes += k.Bytes
			rest.Files += k.Files
			continue
		}
		kids = append(kids, k)
	}
	if rest.Files > 0 {
		kids = append(kids, &spItem{Name: "Small files", Bytes: rest.Bytes, Files: rest.Files, Rest: true, Up: i})
	}
	i.Kids = append([]*spItem(nil), kids...)
	sort.SliceStable(i.Kids, func(a, b int) bool { return i.Kids[a].Bytes > i.Kids[b].Bytes })
}

// spFinish closes the tree of a whole volume: what the volume uses beyond
// the files Windows listed is shown too, so the sizes add up.
func spFinish(root *spItem, used int64) {
	root.sum()
	if left := used - root.Bytes; left >= 64*growMiB {
		root.Bytes = used
		root.Kids = append(root.Kids, &spItem{Name: "Kept by Windows, not in any folder", Bytes: left, Rest: true, Up: root})
		sort.SliceStable(root.Kids, func(a, b int) bool { return root.Kids[a].Bytes > root.Kids[b].Bytes })
	}
}

type spScan struct {
	Running bool
	Letter  string
	Bytes   int64 // found so far
	Files   int64
	Used    int64 // what the volume says is used
	Root    *spItem
	Error   string
}

func spSize(n int64) string {
	switch {
	case n >= growGiB:
		return vmFormatBytes(n)
	case n >= growMiB:
		return fmt.Sprintf("%d MB", (n+growMiB/2)/growMiB)
	case n > 0:
		return fmt.Sprintf("%d KB", (n+1023)/1024)
	}
	return "0 MB"
}

// spMap lays out sizes, largest first, as rectangles of their share of r that
// are as close to squares as they can be (Bruls, Huizing and van Wijk).
func spMap(sizes []float64, r ui.Rect) []ui.Rect {
	out := make([]ui.Rect, len(sizes))
	left := 0.0
	for _, s := range sizes {
		left += s
	}
	for at := 0; at < len(sizes) && left > 0 && r.W > 0 && r.H > 0; {
		side, scale := math.Min(r.W, r.H), r.W*r.H/left
		worst := func(sum, high, low float64) float64 {
			return math.Max(side*side*high/(sum*sum), sum*sum/(side*side*low))
		}
		end, sum := at, 0.0
		best := math.Inf(1)
		for end < len(sizes) && sizes[end] > 0 {
			with := sum + sizes[end]*scale
			now := worst(with, sizes[at]*scale, sizes[end]*scale)
			if now > best {
				break
			}
			best, sum, end = now, with, end+1
		}
		if end == at {
			break
		}
		deep, along := sum/side, 0.0
		for i := at; i < end; i++ {
			long := sizes[i] * scale / deep
			if r.W >= r.H {
				out[i] = ui.Rect{X: r.X, Y: r.Y + along, W: deep, H: long}
			} else {
				out[i] = ui.Rect{X: r.X + along, Y: r.Y, W: long, H: deep}
			}
			along += long
			left -= sizes[i]
		}
		if r.W >= r.H {
			r.X, r.W = r.X+deep, r.W-deep
		} else {
			r.Y, r.H = r.Y+deep, r.H-deep
		}
		at = end
	}
	return out
}

// spKind is one of the things Windows' own Disk Cleanup can remove. Key is
// its name below HKLM\...\Explorer\VolumeCaches. Handlers of other makers and
// the ones that remove a person's own downloads or the files for a reset are
// left out on purpose.
type spKind struct {
	Key, Name, What string
	Warn            string // what cannot be undone
}

var spKinds = []spKind{
	{"Update Cleanup", "Old Windows updates", "Windows files that newer updates have replaced.", "Older updates can no longer be uninstalled."},
	{"Previous Installations", "Earlier Windows version", "The Windows from before a large upgrade, in Windows.old.", "You can no longer go back to that version, and files left in it are gone."},
	{"Temporary Files", "Temporary files", "Files that programs left in the temporary folders and have not used lately.", ""},
	{"Recycle Bin", "Recycle Bin", "Files you deleted on this drive.", "They can no longer be restored."},
	{"Delivery Optimization Files", "Update files kept for sharing", "Windows keeps them to share updates with other computers and downloads them again when needed.", ""},
	{"Temporary Setup Files", "Windows Setup leftovers", "Files that Windows Setup used and no longer needs.", ""},
	{"Device Driver Packages", "Old drivers", "Older versions of drivers that were replaced.", "You can no longer go back to an older driver."},
	{"System error memory dump files", "Crash memory files", "What was in memory when Windows crashed. Only useful to find the cause.", ""},
	{"System error minidump files", "Small crash files", "Short records of Windows crashes. Only useful to find the cause.", ""},
	{"Windows Error Reporting Files", "Error reports", "Reports about programs that stopped working.", ""},
	{"Windows Upgrade Log Files", "Upgrade logs", "What Windows wrote down during an upgrade. Only useful when an upgrade failed.", ""},
	{"D3D Shader Cache", "Graphics cache", "Games and programs make it again. Their next start can be slower.", ""},
	{"Thumbnail Cache", "Thumbnails", "Small previews of your pictures and files. Windows makes them again.", ""},
	{"Internet Cache Files", "Temporary internet files", "Pages and pictures Windows kept from the web.", ""},
	{"Old ChkDsk Files", "Disk check leftovers", "Pieces of files that a disk check saved.", "If you miss files after a disk check, look at these first."},
}

const (
	spWaiting = iota
	spSizing
	spSized
	spCleaning
	spCleaned
	spFailed
)

type spClean struct {
	spKind
	State int
	Bytes int64
	Error string
}

type spCleanStatus struct {
	Running  bool // sizes are being found, or things removed
	Cleaning bool
	Letter   string
	Items    []spClean // only what this Windows can clean on this volume
	Freed    int64     // measured on the volume after cleaning
	Free     int64
	Done     bool
	Error    string
}
