package main

// The preview, the console and the paired Windows target use this same planner.
// Sizes are byte counts throughout. Never use the disk calculator's estimated
// partition overhead, or infer a disk number from the order of virtual disks.
import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	growMiB      int64 = 1 << 20
	growGiB      int64 = 1 << 30
	growMaxDisk  int64 = 64 << 40
	growMaxScale int64 = 16_000_000_000_000
)

type growPart struct {
	Number int    `json:"number"`
	Offset int64  `json:"offset"`
	Bytes  int64  `json:"bytes"`
	Kind   string `json:"kind"`
	Letter string `json:"letter"`
}

type growFacts struct {
	Computer  string   `json:"computer"`
	Machine   string   `json:"machine"`
	MACs      []string `json:"macs"`
	Letters   []string `json:"letters"`
	Letter    string   `json:"letter"`
	System    bool     `json:"system"`
	Disk      int      `json:"disk"`
	Serial    string   `json:"serial"`
	Style     string   `json:"style"`
	DiskBytes int64    `json:"diskBytes"`
	// Layout binds the disk identifier, all partition identities and
	// extents, volume identifier, and the registered Windows RE location.
	Layout        string     `json:"layout"`
	Part          int        `json:"part"`
	Parts         []growPart `json:"parts"`
	Bytes         int64      `json:"bytes"`
	SizeMax       int64      `json:"sizeMax"`
	ClusterBytes  int64      `json:"clusterBytes"`
	VolumeBytes   int64      `json:"volumeBytes,omitempty"`
	FreeBytes     int64      `json:"freeBytes"`
	Recovery      int        `json:"recovery"`
	ImageBytes    int64      `json:"imageBytes"`
	RecoveryIssue string     `json:"recoveryIssue,omitempty"`
	Block         string     `json:"block,omitempty"`
}

type growScaleDisk struct {
	VM       string `json:"vm"`
	VMID     string `json:"vmId"`
	ID       string `json:"id"`
	Capacity int64  `json:"capacity"`
	Match    string `json:"match"`
}

type growPlan struct {
	Facts         growFacts      `json:"facts"`
	Bytes         int64          `json:"bytes"`
	DiskBytes     int64          `json:"diskBytes"`
	RecoveryBytes int64          `json:"recoveryBytes"`
	Scale         *growScaleDisk `json:"scale,omitempty"`
	Server        string         `json:"server,omitempty"`
	Job           string         `json:"job,omitempty"`
}

func growLetter(s string) bool { return len(s) == 1 && s[0] >= 'A' && s[0] <= 'Z' }

func growRound(n int64) int64 { return (n + growMiB - 1) / growMiB * growMiB }

func (p growPlan) revision() string {
	// Free space can change on a live volume between read and reservation.
	// The partition, NTFS allocation unit and disk geometry remain binding.
	p.Facts.Letters, p.Facts.MACs = nil, nil
	p.Facts.FreeBytes = 0
	raw, _ := json.Marshal(p)
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

// Capacity is compared only after identifying a unique VM and disk. HyperCore
// can report a byte capacity between MiB boundaries while the guest presents
// either boundary. Never use the rounded display strings or a percentage.
// The reservation and both post-write checks still compare exact raw values.
type growCapacityCheck struct {
	State      string `json:"state"`
	Difference int64  `json:"difference"` // Scale minus Windows, in bytes.
	Block      string `json:"block,omitempty"`
}

func compareGrowthCapacity(f growFacts, d *growScaleDisk) growCapacityCheck {
	if d == nil || d.ID == "" || d.VMID == "" || d.Capacity <= 0 || d.Capacity > growMaxScale || f.DiskBytes <= 0 || f.DiskBytes > growMaxDisk {
		return growCapacityCheck{State: "unknown", Block: "Check the matched VM, virtual disk and supported capacity. Both disk sizes must be available"}
	}
	c := growCapacityCheck{State: "exact", Difference: d.Capacity - f.DiskBytes}
	switch {
	case c.Difference >= growMiB:
		c.State = "scaleLarger"
		c.Block = fmt.Sprintf("Scale reports %d bytes more than Windows. The guest has not confirmed this capacity. Check the resize task and guest storage drivers. If a rescan still shows the old size, plan a guest restart before adding more space", c.Difference)
	case c.Difference <= -growMiB:
		c.State = "windowsLarger"
		c.Block = fmt.Sprintf("Windows reports %d bytes more than Scale. Check the cluster, VM and disk ID against the guest. Do not resize until the capacities agree", -c.Difference)
	case c.Difference != 0:
		c.State = "aligned"
		// The guest can expose a fractional MiB more than the backing
		// disk only if none of its partitions occupy that space.
		if c.Difference < 0 {
			for _, p := range f.Parts {
				if p.Bytes > 0 && p.Offset > d.Capacity-p.Bytes {
					c.State = "outside"
					c.Block = "A Windows partition extends beyond the capacity reported by Scale. Check the selected disk before continuing"
					break
				}
			}
		}
	}
	return c
}

// The readout, console review and paired target share the planning rules. A
// failed maximum calculation need not prevent entering a larger Scale size.
func growthReadout(f growFacts, disk *growScaleDisk) map[string]any {
	out := map[string]any{"ok": true, "facts": f, "available": int64(0)}
	if disk != nil {
		out["scale"], out["comparison"] = disk, compareGrowthCapacity(f, disk)
	}
	max, err := planGrowth(f, 0, disk)
	if err == nil {
		out["available"] = max.Bytes
	} else {
		out["availabilityIssue"] = err.Error()
	}
	// The editor can illustrate the space needed even if the current disk
	// cannot fit a second recovery partition yet. A direct maximum can also
	// fall before WinRE. Ask the same planner for the next aligned step.
	if max.RecoveryBytes == 0 && f.Recovery > 0 && f.SizeMax > 0 && f.SizeMax < growMaxDisk {
		max, _ = planGrowth(f, growRound(f.SizeMax+1), disk)
	}
	if max.RecoveryBytes > 0 {
		out["recoveryBytes"] = max.RecoveryBytes
	}
	return out
}

// A zero request means use the space already available, never grow a VM.
// A replacement recovery partition must fit *before* retiring the original.
func planGrowth(f growFacts, requested int64, scale *growScaleDisk) (growPlan, error) {
	p := growPlan{Facts: f, DiskBytes: f.DiskBytes, Scale: scale}
	if f.Block != "" {
		return p, errors.New(f.Block)
	}
	if !growLetter(f.Letter) || f.Computer == "" || f.Layout == "" || f.Disk < 0 || f.Part < 1 ||
		(f.Style != "GPT" && f.Style != "MBR") || f.DiskBytes <= 0 || f.DiskBytes > growMaxDisk ||
		f.Bytes <= 0 || f.SizeMax < f.Bytes || requested < 0 || requested > growMaxDisk || requested%growMiB != 0 ||
		f.ClusterBytes < 512 || f.ClusterBytes > growMiB*2 || f.ClusterBytes&(f.ClusterBytes-1) != 0 {
		return p, errors.New("Windows could not confirm the disk layout or requested size. Read the drive again")
	}
	common := f.DiskBytes
	if scale != nil {
		if c := compareGrowthCapacity(f, scale); c.Block != "" {
			return p, errors.New(c.Block)
		}
		if scale.Capacity < common {
			common = scale.Capacity
		}
	}
	index, recoveries, end := -1, 0, int64(0)
	seen := map[int]bool{}
	for i, v := range f.Parts {
		if v.Number <= 0 || seen[v.Number] || v.Offset < end || v.Bytes <= 0 || v.Offset > f.DiskBytes-v.Bytes {
			return p, errors.New("Missing, duplicate or overlapping partitions. No change is safe")
		}
		seen[v.Number] = true
		if v.Number == f.Part && v.Letter == f.Letter && v.Bytes == f.Bytes && v.Kind == "data" {
			index = i
		}
		if v.Kind == "recovery" {
			recoveries++
		}
		end = v.Offset + v.Bytes
	}
	if index < 0 {
		return p, errors.New("The drive did not match exactly one basic Windows data partition")
	}
	from := f.Parts[index].Offset
	limit := f.DiskBytes
	tail := f.Parts[index+1:]
	if len(tail) > 0 {
		limit = tail[0].Offset
	}
	if f.SizeMax > limit-from {
		return p, errors.New("Windows reported a conflicting extension boundary. Read the disk again")
	}
	direct := f.SizeMax / growMiB * growMiB
	// A sub-MiB difference never authorizes writing past the smaller end.
	// For a recovery move the reserved final MiB also protects this boundary.
	if direct > common-from {
		direct = (common - from) / growMiB * growMiB
	}
	// Leave aligned space at the physical end for GPT metadata. Use
	// Windows' actual supported maximum for the ordinary, no-move path.
	usable := (f.DiskBytes - growMiB) / growMiB * growMiB
	if requested == 0 && (len(tail) == 0 || tail[0].Kind != "recovery" || direct >= f.Bytes+growMiB) {
		requested = direct
	}
	if requested != 0 && requested <= f.Bytes {
		return p, fmt.Errorf("Choose a size larger than the current %s: drive. Shrinking is not supported", f.Letter)
	}
	if requested > f.SizeMax || requested == 0 {
		if len(tail) == 0 {
			if requested == 0 || requested <= usable-from {
				return p, errors.New("Windows does not allow an extension to that size on the current disk")
			}
			p.DiskBytes = growRound(from + requested + growMiB)
		} else {
			r := tail[0]
			if r.Kind != "recovery" {
				name := "Another partition"
				if growLetter(r.Letter) {
					name = r.Letter + ":"
				}
				return p, fmt.Errorf("%s follows %s: on disk %d. The application will not move or delete a data, boot or unknown partition", name, f.Letter, f.Disk)
			}
			if !f.System || len(tail) != 1 || recoveries != 1 || r.Letter != "" || r.Number != f.Recovery {
				return p, errors.New("Only one registered Windows Recovery partition immediately after the system drive can be moved")
			}
			if f.RecoveryIssue != "" {
				return p, errors.New(f.RecoveryIssue)
			}
			if f.ImageBytes <= 0 || f.ImageBytes > r.Bytes || r.Bytes > 16*growGiB {
				return p, errors.New("Windows Recovery image or partition size could not be verified")
			}
			if f.Style == "MBR" && len(f.Parts) >= 4 {
				return p, errors.New("This MBR disk has no spare primary partition slot for a verified replacement")
			}
			p.RecoveryBytes = growRound(f.ImageBytes + 384*growMiB)
			if p.RecoveryBytes < growGiB {
				p.RecoveryBytes = growGiB
			}
			if p.RecoveryBytes < r.Bytes {
				p.RecoveryBytes = growRound(r.Bytes)
			}
			// Keep the original intact until WinRE is registered and checked on the new partition.
			needed := growRound(end) + p.RecoveryBytes
			if requested == 0 {
				if needed > usable {
					return p, errors.New("There is not enough space to stage Windows Recovery. Enter a larger final size and connect to Scale, or expand the virtual disk first")
				}
				requested = (usable - from - p.RecoveryBytes) / growMiB * growMiB
			}
			if driveEnd := growRound(from+requested) + p.RecoveryBytes; driveEnd > needed {
				needed = driveEnd
			}
			if needed > usable {
				p.DiskBytes = needed + growMiB
			}
		}
	}
	if requested <= f.Bytes {
		return p, errors.New("No additional space is available. Enter a larger final size or rescan after growing the virtual disk")
	}
	if p.DiskBytes == f.DiskBytes && requested > common-from {
		return p, errors.New("This size would extend the partition beyond the capacity confirmed by Scale. Choose Use available space to stay within both limits")
	}
	p.Bytes = requested
	if requested > f.ClusterBytes*((1<<32)-1) {
		return p, fmt.Errorf("The requested size exceeds the NTFS limit for %d-byte allocation units", f.ClusterBytes)
	}
	if f.Style == "MBR" && p.DiskBytes > 2<<40 {
		return p, errors.New("This expansion exceeds the 2 TiB MBR limit")
	}
	if p.DiskBytes > growMaxDisk || (scale != nil && p.DiskBytes > growMaxScale) {
		return p, errors.New("The requested disk exceeds the supported capacity")
	}
	if p.DiskBytes > f.DiskBytes && scale == nil {
		return p, fmt.Errorf("Connect to Scale or enlarge the virtual disk to at least %.3f GB on the host, then rescan", float64((p.DiskBytes+999999)/1000000)/1000)
	}
	if scale != nil && p.DiskBytes > f.DiskBytes && p.DiskBytes <= scale.Capacity {
		return p, errors.New("Rescan Windows before growing this virtual disk again")
	}
	return p, nil
}

func growVerify(p growPlan, f growFacts) error {
	if f.Block != "" {
		return errors.New(f.Block)
	}
	if !strings.EqualFold(f.Computer, p.Facts.Computer) || f.Disk != p.Facts.Disk || f.Letter != p.Facts.Letter ||
		f.Part != p.Facts.Part || f.DiskBytes != p.DiskBytes || f.Bytes != p.Bytes || f.Style != p.Facts.Style ||
		f.ClusterBytes != p.Facts.ClusterBytes || f.System != p.Facts.System || f.Serial != p.Facts.Serial {
		return fmt.Errorf("Windows reported %d bytes on %s: after the change, expected %d. Read the disk again before any further changes", f.Bytes, f.Letter, p.Bytes)
	}
	if len(f.Parts) == 0 || len(f.Parts) != len(p.Facts.Parts) {
		return errors.New("The final partition count differs from the reviewed layout")
	}
	for i, old := range p.Facts.Parts {
		if p.RecoveryBytes > 0 && i == len(f.Parts)-1 {
			continue
		}
		if old.Number == p.Facts.Part {
			old.Bytes = p.Bytes
		}
		if f.Parts[i] != old {
			return errors.New("Windows returned an unexpected partition layout after the extension")
		}
	}
	if p.RecoveryBytes > 0 {
		if f.RecoveryIssue != "" || f.ImageBytes <= 0 || f.Recovery == 0 {
			return errors.New("Windows Recovery verification failed. Keep the backup and review the recorded recovery steps")
		}
		last := f.Parts[len(f.Parts)-1]
		if last.Kind != "recovery" || f.Recovery != last.Number || last.Letter != "" || last.Bytes != p.RecoveryBytes ||
			last.Offset != (p.DiskBytes-growMiB-p.RecoveryBytes)/growMiB*growMiB ||
			last.Offset < p.Facts.Parts[len(p.Facts.Parts)-1].Offset+p.Facts.Parts[len(p.Facts.Parts)-1].Bytes {
			return errors.New("Windows Recovery is not on the expected replacement partition")
		}
	}
	return nil
}

// growStepText is a line of the Windows script without the time it begins
// with: the log and the page add their own (rule 684).
func growStepText(line string) string {
	const stamp = "2006-01-02 15:04:05Z"
	if len(line) > len(stamp) && line[len(stamp)] == ' ' {
		if _, err := time.Parse(stamp, line[:len(stamp)]); err == nil {
			return line[len(stamp)+1:]
		}
	}
	return line
}
