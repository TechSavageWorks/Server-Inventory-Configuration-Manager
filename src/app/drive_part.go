//go:build drivetoolkit

package main

// The partition tools (rule 449): what may be done with which partition, and
// how the drive looks afterwards. The Windows side is drive_part_windows.go.

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf16"
)

// What can be done with a partition, or with free room or an empty drive.
const (
	ptExtend = iota
	ptShrink
	ptMove
	ptRename
	ptLetter
	ptCheck
	ptRepair
	ptFormat
	ptDelete
	ptCreate
	ptSetUp
	ptErase
	ptCount
)

var ptNames = [ptCount]string{"Extend", "Shrink", "Move", "Rename", "Drive letter", "Check for errors", "Repair", "Format", "Delete", "New partition", "Set up this drive", "Erase the whole drive"}

// ptKeys are the words the engine script knows them by.
var ptKeys = [ptCount]string{"", "shrink", "", "rename", "letter", "check", "repair", "format", "delete", "create", "setup", "erase"}

const (
	ptLeast  = 8 * growMiB   // the smallest new partition
	ptOpen   = 100 * growMiB // smaller free room is not worth offering
	ptNTFS   = "NTFS"
	ptExFAT  = "EXFAT"
	ptNoRoom = "There is no free room on this drive for a new partition"
)

// ptChange is one reviewed change.
type ptChange struct {
	Do     int    `json:"-"`
	Key    string `json:"do"`
	Disk   mvDisk `json:"target"` // as it was reviewed
	Part   mvPart `json:"part"`   // as it was reviewed; for a new one the free room
	Bytes  int64  `json:"bytes,omitempty"`
	Letter string `json:"letter"` // "" for none
	Label  string `json:"label"`
	FS     string `json:"fs,omitempty"`
}

// ptLimits is how small Windows can make a partition.
type ptLimits struct {
	Least int64 `json:"least"`
	Most  int64 `json:"most"`
}

type ptStatus struct {
	Running bool
	Do      int
	Done    string // what was done, in words
	Found   bool   // a check found errors
	Error   string
	Log     string
}

func (d mvDisk) empty() bool { return strings.EqualFold(d.Style, "RAW") && len(d.Parts) == 0 }

// inUse says whether this computer starts from the drive or keeps something
// on it that Windows needs. Everything on any other drive may go.
func (d mvDisk) inUse() bool {
	needed := d.Boot || d.System || d.PageFile
	for _, p := range d.Parts {
		needed = needed || p.Needed || p.PageFile
	}
	return needed
}

// ptFree is the free room of a drive that a partition can use.
func ptFree(d mvDisk) []mvPart {
	if d.Style != "GPT" && d.Style != "MBR" {
		return nil
	}
	end := d.Bytes / growMiB * growMiB
	if d.Style == "GPT" {
		end -= growMiB // the second copy of the partition table
	} else if most := int64(2 << 40); end > most && d.Sector <= 512 {
		end = most // an MBR drive cannot use more
	}
	var out []mvPart
	at := int64(growMiB)
	add := func(to int64) {
		if to = to / growMiB * growMiB; to-at >= ptOpen {
			out = append(out, mvPart{Kind: "free", Offset: at, Bytes: to - at})
		}
	}
	for _, p := range d.Parts {
		add(p.Offset)
		if next := mvRoundUp(p.Offset + p.Bytes); next > at {
			at = next
		}
	}
	add(end)
	return out
}

// ptDrive says why nothing may be changed on a drive, or "".
func ptDrive(f mvFacts, d mvDisk) string {
	switch {
	case f.Hold != "" && d.holds(f.Hold):
		return "Finish moving the partition on this drive first"
	case d.Style == "Dynamic":
		return "Windows spreads volumes over dynamic disks, which this program leaves alone"
	case d.Offline:
		return "This drive is offline"
	case d.ReadOnly:
		return "This drive is read-only"
	case d.Clustered || d.Bus == "Spaces":
		return "This drive belongs to a cluster or a storage pool"
	}
	return ""
}

// ptBlock says why a partition does not allow something, or "".
func ptBlock(f mvFacts, d mvDisk, p mvPart, do int) string {
	if why := ptDrive(f, d); why != "" {
		return why
	}
	switch do {
	case ptSetUp:
		if !d.empty() {
			return "This drive is already set up"
		}
		return ""
	case ptErase:
		if d.inUse() {
			return "The computer needs this drive"
		}
		return ""
	case ptCreate:
		if p.Kind != "free" {
			return ptNoRoom
		}
		if d.Style == "MBR" && len(d.Parts) >= 4 {
			return "A drive with an MBR partition table holds four partitions at most"
		}
		return ""
	}
	windows := p.Letter != "" && p.Letter == f.Letter
	if p.Kind != "data" && do == ptDelete && !d.inUse() {
		return "" // left from another computer or system
	}
	switch p.Kind {
	case "start":
		if !d.inUse() {
			return "It holds start files of another system"
		}
		return "The computer starts from this partition. It is protected"
	case "reserved":
		return "Windows needs this small partition. It is protected"
	case "recovery":
		return "Windows Recovery is on it. It is protected"
	case "data":
	default:
		if !d.inUse() {
			return "Windows cannot read it. It may come from a Mac, Linux or another system"
		}
		return "This partition belongs to another system or to the maker of the computer. It is protected"
	}
	if p.Volume == "" && do != ptDelete {
		return "Windows cannot open this partition"
	}
	if p.Needed && do != ptCheck && !windows {
		return "The computer needs this partition to start. It is protected"
	}
	erases := do == ptFormat || do == ptDelete || do == ptLetter
	switch {
	case windows && erases || windows && do == ptMove:
		return "Windows runs from it"
	case windows && do == ptRepair:
		return "Windows repairs its own drive when it restarts"
	case erases && p.PageFile:
		return "Windows keeps its page file on it. Move that to another drive first"
	case p.BitLocker && (do == ptFormat || do == ptMove):
		return "It is protected by BitLocker. Turn BitLocker off for it first"
	case do == ptMove:
		return shBlock(f, d, p)
	case do == ptFormat || do == ptDelete || do == ptLetter:
		return ""
	case p.FS == "":
		return "Windows cannot read what is on it"
	case do == ptExtend && (p.Letter == "" || p.FS != ptNTFS):
		return "Only NTFS partitions with a drive letter can be extended"
	case do == ptShrink && p.FS != ptNTFS:
		return "Only NTFS partitions can be shrunk"
	}
	return ""
}

// ptLetters are the drive letters that are not in use, D: to Z:.
func ptLetters(f mvFacts, used map[string]bool) []string {
	var out []string
	for c := 'D'; c <= 'Z'; c++ {
		l := string(c)
		taken := used[l]
		for _, d := range f.Disks {
			for _, p := range d.Parts {
				taken = taken || p.Letter == l
			}
		}
		if !taken {
			out = append(out, l)
		}
	}
	return out
}

// ptLabel says what is wrong with a name for a volume, or "".
func ptLabel(fs, name string) string {
	most := 32
	if fs != ptNTFS && fs != "REFS" {
		most = 11
	}
	if n := len(utf16.Encode([]rune(name))); n > most {
		return fmt.Sprintf("At most %d characters.", most)
	}
	bad := "\"*/:<>?\\|"
	if fs != ptNTFS && fs != "REFS" {
		bad += "+,.;=[]"
	}
	for _, r := range name {
		if r < 32 || strings.ContainsRune(bad, r) {
			return "These characters cannot be used: " + strings.Join(strings.Split(bad, ""), " ")
		}
	}
	return ""
}

// ptAfter draws the drive as a change leaves it.
func ptAfter(c ptChange) mvDisk {
	d := c.Disk
	d.Parts = nil
	fresh := mvPart{Kind: "data", Offset: c.Part.Offset, Bytes: c.Bytes, Letter: c.Letter, Label: c.Label, FS: c.FS}
	if c.Do == ptErase {
		d.Style = "GPT"
		return d
	}
	if c.Do == ptSetUp {
		d.Style = "GPT"
	}
	for _, p := range c.Disk.Parts {
		if c.Do == ptCreate && fresh.Offset < p.Offset && fresh.Bytes > 0 {
			d.Parts = append(d.Parts, fresh)
			fresh.Bytes = 0
		}
		if p.Offset == c.Part.Offset {
			switch c.Do {
			case ptDelete:
				continue
			case ptShrink:
				p.Bytes = c.Bytes
			case ptRename:
				p.Label = c.Label
			case ptLetter:
				p.Letter = c.Letter
			case ptFormat:
				p.Label, p.FS, p.Used = c.Label, c.FS, 0
			}
		}
		d.Parts = append(d.Parts, p)
	}
	if c.Do == ptCreate && fresh.Bytes > 0 {
		d.Parts = append(d.Parts, fresh)
	}
	return d
}

// ptChecked checks a change against the drives as they are now. The drive
// must still be the reviewed one, and so must the partition.
func ptChecked(f mvFacts, c ptChange) error {
	d := f.disk(c.Disk.Number)
	if d == nil {
		return errors.New("The drive is no longer connected. Press Refresh")
	}
	if d.identity() != c.Disk.identity() {
		return errors.New("The drive changed since you reviewed this. Nothing was done. Press Refresh and look again")
	}
	if c.Do < 0 || c.Do >= ptCount || ptKeys[c.Do] == "" {
		return errors.New("This cannot be done here")
	}
	part := mvPart{}
	switch c.Do {
	case ptSetUp, ptErase:
	case ptCreate:
		for _, free := range ptFree(*d) {
			if free.Offset == c.Part.Offset {
				part = free
			}
		}
	default:
		for _, p := range d.Parts {
			if p.Offset == c.Part.Offset && p.GUID == c.Part.GUID {
				part = p
			}
		}
		if part.Kind == "" {
			return errors.New("The partition is no longer there. Press Refresh")
		}
	}
	if why := ptBlock(f, *d, part, c.Do); why != "" {
		return errors.New(why)
	}
	switch c.Do {
	case ptCreate:
		if c.Bytes < ptLeast || c.Bytes > part.Bytes || c.Bytes%growMiB != 0 {
			return errors.New(ptNoRoom)
		}
	case ptShrink:
		if c.Bytes <= part.Used || c.Bytes >= part.Bytes || c.Bytes%growMiB != 0 {
			return errors.New("The partition cannot get this size")
		}
	}
	if (c.Do == ptCreate || c.Do == ptFormat) && c.FS != ptNTFS && c.FS != ptExFAT {
		return errors.New("Choose NTFS or exFAT")
	}
	if c.Do == ptCreate || c.Do == ptLetter {
		if c.Letter != "" && c.Letter != part.Letter {
			free := false
			for _, l := range ptLetters(f, nil) {
				free = free || l == c.Letter
			}
			if !free {
				return errors.New(c.Letter + ": is already in use")
			}
		}
	}
	if c.Do == ptCreate || c.Do == ptFormat || c.Do == ptRename {
		fs := c.FS
		if c.Do == ptRename {
			fs = part.FS
		}
		if why := ptLabel(fs, c.Label); why != "" {
			return errors.New(why)
		}
	}
	return nil
}

// ptWhole is a size typed in GB, as a whole number of MB. The amount shown
// for most means all of it.
func ptWhole(gb float64, text string, most int64) int64 {
	if text == shGB(most) {
		return most / growMiB * growMiB
	}
	return int64(math.Round(gb*1024)) * growMiB
}

// ptWhat names a partition so that nobody can mistake it.
func ptWhat(d mvDisk, p mvPart) string {
	return fmt.Sprintf("%s (%s) on %s, disk %d", mvPartTitle(p), vmFormatBytes(p.Bytes), mvDriveName(d), d.Number)
}

// ptDone says what a finished change did.
func ptDone(c ptChange) string {
	name := vmNonEmpty(mvIf(c.Part.Letter != "", c.Part.Letter+":"), mvPartTitle(c.Part))
	switch c.Do {
	case ptShrink:
		return fmt.Sprintf("%s is now %s large. The %s behind it are free.", name, vmFormatBytes(c.Bytes), vmFormatBytes(c.Part.Bytes-c.Bytes))
	case ptRename:
		return name + " is now called " + vmNonEmpty(c.Label, "nothing") + "."
	case ptLetter:
		if c.Letter == "" {
			return mvPartTitle(mvPart{Label: c.Part.Label, Number: c.Part.Number}) + " no longer has a drive letter."
		}
		return "The drive letter is now " + c.Letter + ":."
	case ptFormat:
		return name + " is empty and ready to use."
	case ptDelete:
		return name + " was deleted. Its room is free."
	case ptCreate:
		return fmt.Sprintf("The new partition %s(%s) is ready to use.", mvIf(c.Letter != "", c.Letter+": "), vmFormatBytes(c.Bytes))
	case ptErase:
		return mvDriveName(c.Disk) + " is empty. Now make a partition on it."
	case ptSetUp:
		return mvDriveName(c.Disk) + " is set up. Now make a partition on it."
	case ptCheck:
		return "Windows found no errors on " + name + "."
	case ptRepair:
		return "Windows repaired " + name + "."
	}
	return "Done."
}

// ptVerdict puts Windows' answer to a check into words.
func ptVerdict(c ptChange, answer string) (string, bool) {
	name := vmNonEmpty(mvIf(c.Part.Letter != "", c.Part.Letter+":"), mvPartTitle(c.Part))
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "noerrorsfound":
		return "Windows found no errors on " + name + ".", false
	case "errorsfixed":
		return "Windows found errors on " + name + " and repaired them.", false
	}
	if c.Do == ptRepair {
		return "Windows could not repair everything on " + name + " (" + strings.TrimSpace(answer) + "). Save the files you need to another drive.", true
	}
	return "Windows found errors on " + name + ". Save the files you need to another drive, then repair it.", true
}
