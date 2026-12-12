package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// The estimate before an agent replication job starts (rule 223), like
// Double-Take's Throughput Diagnostics: from the disks the server lists
// (with the data its volumes use), the job's compression, schedule and
// bandwidth limits, this computer's limit, the receiver's free space and
// what this console's other jobs measured, it works out how long the first
// copy takes, how much a day keeping it in sync sends, how long the cutover
// keeps the services stopped and the room the copies need. It reads only;
// nothing is copied or changed. It answers the same drResult as the New
// migration estimate, so the page draws both the same way.

// rdInput is what the job editor sends.
type rdInput struct {
	Disks           []rdDisk           `json:"disks"`
	Compress        bool               `json:"compress"`
	CompressLevel   string             `json:"compressLevel"`
	Throttle        vmThrottleSchedule `json:"throttle"`
	IntervalMinutes int                `json:"intervalMinutes"`
	FullReadAtCut   bool               `json:"fullReadAtCutover"`
	// RawTarget is true when the copies go onto a new machine's own disks
	// (receiver media), which need each disk's whole size.
	RawTarget bool `json:"rawTarget"`
	FilesOnly bool `json:"filesOnly,omitempty"`
}

// rdDisk is one source disk: its size and the data its volumes use (0 when
// the agent did not say).
type rdDisk struct {
	ID   string `json:"id"`
	Size int64  `json:"size"`
	Used int64  `json:"used"`
}

// rdHistory is what this console's other jobs measured.
type rdHistory struct {
	rates  []float64 // bytes read a second, rounds of a GiB or more
	ratios []float64 // sent / read
	change []float64 // part of the data changed a day
}

// rdAssumedRatio is what compression leaves when nothing was measured.
var rdAssumedRatio = map[string]float64{"": 0.7, "normal": 0.6, "best": 0.55}

// rdHistoryFrom reads the jobs the console sees.
func rdHistoryFrom(views []replJobView) rdHistory {
	h := rdHistory{}
	for _, v := range views {
		st := v.Status
		if st.LastDuration >= 60 && st.LastRead >= drMinMeasured {
			h.rates = append(h.rates, float64(st.LastRead)/st.LastDuration)
		}
		if v.Spec.Compress {
			if ratio, ok := rdCompressRatio(st.Disks); ok {
				h.ratios = append(h.ratios, ratio)
			}
		}
		size := int64(0)
		for _, d := range st.Disks {
			size += vmNonZero64(d.WorkTotal, d.Size)
		}
		if st.Rounds > 1 && !st.InitialCopyAt.IsZero() && size > 0 && st.LastRead > 0 && st.LastRead < size {
			every := float64(v.Spec.IntervalMinutes) * 60
			if every < st.LastDuration+60 {
				every = st.LastDuration + 60
			}
			h.change = append(h.change, float64(st.LastRead)*(86400/every)/float64(size))
		}
	}
	return h
}

// rdCompressRatio is what compression left of the chunks a round actually
// sent. Read counts every chunk compared, including unchanged ones that never
// travel, so the ratio is taken against the changed chunks only, from enough
// changed data, and never below rdMinRatio (zero chunks travel as a hash and
// would otherwise look like compression).
func rdCompressRatio(disks []replDiskStatus) (float64, bool) {
	changed, sent := int64(0), int64(0)
	for _, d := range disks {
		if d.Changed <= 0 || d.Sent <= 0 {
			continue
		}
		changed += int64(d.Changed) * vmCopyChunkSize
		sent += d.Sent
	}
	if changed < rdMinRatioData || sent > changed {
		return 0, false
	}
	ratio := float64(sent) / float64(changed)
	if ratio < rdMinRatio {
		ratio = rdMinRatio
	}
	return ratio, true
}

const (
	rdMinRatio     = 0.2
	rdMinRatioData = 256 << 20
)

func vmNonZero64(values ...int64) int64 {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

// rdEstimate works the estimate out. targetFree is the receiver's free
// space (-1 not known), global this computer's bandwidth limit.
func rdEstimate(in rdInput, history rdHistory, targetFree int64, global vmThrottleSchedule) (drResult, error) {
	r := drResult{VMs: []drVM{}, Datastores: []drDatastore{}, Assumptions: []string{}, Warnings: []string{}, CopyFree: targetFree, Concurrency: 1}
	if len(in.Disks) == 0 {
		return r, errors.New("choose the disks to replicate first")
	}
	r.Rate = drMedian(history.rates)
	r.RateMeasured, r.RateFrom = r.Rate > 0, len(history.rates)
	if !r.RateMeasured {
		r.Rate = drAssumedRate
		r.Assumptions = append(r.Assumptions, "No round of another job was measured on this console yet, so the server is taken to read about 100 MB a second. The first round measures it.")
	}
	ratio := 1.0
	if in.Compress {
		if measured := drMedian(history.ratios); measured > 0 {
			ratio = measured
			r.Assumptions = append(r.Assumptions, fmt.Sprintf("Compression sent %d%% of the data read in earlier rounds of other jobs.", int(ratio*100+0.5)))
		} else {
			ratio = rdAssumedRatio[in.CompressLevel]
			if ratio == 0 {
				ratio = rdAssumedRatio[""]
			}
			r.Assumptions = append(r.Assumptions, fmt.Sprintf("Compression is taken to send about %d%% of the data read; databases and files already compressed send more.", int(ratio*100+0.5)))
		}
	}
	// A limit applies to what travels, after compression.
	r.LimitMbps = drLimitMbps(in.Throttle, global)
	lane := r.Rate
	if r.LimitMbps > 0 {
		if capped := float64(r.LimitMbps) * 1000 * 1000 / 8 / ratio; capped < lane {
			lane = capped
		}
		r.Assumptions = append(r.Assumptions, fmt.Sprintf("Data on the network is limited to %d Mbps, business hours included.", r.LimitMbps))
	}
	every := in.IntervalMinutes
	if every <= 0 {
		every = 5
		r.Assumptions = append(r.Assumptions, "Continuous replication is taken as a round every 5 minutes.")
	}
	change := drMedian(history.change)
	changeMeasured := change > 0
	if !changeMeasured {
		change = drAssumedChangePerDay
		r.Assumptions = append(r.Assumptions, "The server is taken to change 3% of its used data a day; its first rounds replace that with what changed.")
	}
	usedUnknown := false
	finalBytes, used := int64(0), int64(0)
	for _, d := range in.Disks {
		vm := drVM{ID: d.ID, Name: "Disk " + d.ID, UsedBytes: d.Used}
		if vm.UsedBytes <= 0 || vm.UsedBytes > d.Size {
			vm.UsedBytes = d.Size
			usedUnknown = true
			vm.Note = "The data its volumes use is not known, so its whole size is counted."
		}
		vm.ChangePerDay = int64(float64(vm.UsedBytes) * change)
		vm.ChangeMeasured = changeMeasured
		vm.SeedSeconds = drSeconds(vm.UsedBytes, lane)
		vm.SyncBytes = vm.ChangePerDay * int64(every) / 1440
		vm.SyncSeconds = drSeconds(vm.SyncBytes, lane)
		final := vm.SyncBytes
		if in.FullReadAtCut {
			final = vm.UsedBytes
		}
		vm.CutoverSeconds = drSeconds(final, lane) + drSeconds(vm.UsedBytes, drVerifyRate)
		if in.RawTarget {
			vm.CopyNeed = d.Size
		} else {
			vm.CopyNeed = int64(float64(vm.UsedBytes)*1.05) + 1<<30
		}
		finalBytes += final
		used += vm.UsedBytes
		r.SeedBytes += vm.UsedBytes
		r.SeedSeconds += vm.SeedSeconds
		r.SyncBytesPerDay += vm.ChangePerDay
		r.CopyNeed += vm.CopyNeed
		r.VMs = append(r.VMs, vm)
	}
	// One round copies the disks one after another; the cutover keeps the
	// services stopped for the last round and its check.
	r.LongestCutover = drSeconds(finalBytes, lane) + drSeconds(used, drVerifyRate) + int64(drShutdown/time.Second)
	sent := float64(r.SyncBytesPerDay) * ratio
	r.SyncMbps = sent * 8 / 86400 / 1000 / 1000
	if usedUnknown {
		r.Assumptions = append(r.Assumptions, "The server's agent did not say how much data its volumes use, so whole disk sizes are counted; update the agent for a closer estimate.")
	}
	r.Assumptions = append(r.Assumptions, fmt.Sprintf("A cutover counts the last round, reading the copies back to verify them at about 300 MB a second and %s to shut the server down.", drShutdown))
	switch {
	case targetFree < 0:
		r.CopyOK = true
		r.Assumptions = append(r.Assumptions, "The receiver's free space is not known here; it checks each copy before writing.")
	case targetFree < r.CopyNeed:
		r.Warnings = append(r.Warnings, fmt.Sprintf("The receiver has %s free and the copies need about %s. Free space there or choose another folder before starting.", vmFormatBytes(targetFree), vmFormatBytes(r.CopyNeed)))
	default:
		r.CopyOK = true
	}
	if round := drSeconds(int64(float64(r.SyncBytesPerDay)*float64(every)/1440), lane); round > int64(every)*60 && in.IntervalMinutes > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("Each round needs about %s to send what changes in %d minutes, so rounds run back to back and the recovery point falls behind. Raise the bandwidth limit or replicate less often.", (time.Duration(round)*time.Second).String(), every))
	}
	if r.LimitMbps > 0 && r.SyncMbps > float64(r.LimitMbps)*0.8 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("Keeping in sync needs about %.1f Mbps of the %d Mbps limit, so the job may never catch up during busy days.", r.SyncMbps, r.LimitMbps))
	}
	if r.SeedSeconds > 7*86400 {
		r.Warnings = append(r.Warnings, "The first copy takes more than a week at this speed. Seed it from a copy on a disk carried to the new site, or raise the bandwidth limit.")
	}
	est := ceEstimateFromReplDryRun(in, r, lane, finalBytes, used, time.Time{})
	r.CutoverEstimate = &est
	r.CutoverPhases = est.Phases
	return r, nil
}

// rdDisksFrom turns the server's disk list into the estimate's disks: the
// data a disk's volumes use, where the agent reported it.
func rdDisksFrom(list []replDiskInfo, chosen []string) []rdDisk {
	want := map[string]bool{}
	for _, id := range chosen {
		want[strings.TrimSpace(id)] = true
	}
	out := []rdDisk{}
	for _, d := range list {
		if !want[d.ID] {
			continue
		}
		disk := rdDisk{ID: d.ID, Size: d.Size}
		known := true
		for _, v := range d.Volumes {
			if v.Used > 0 {
				disk.Used += v.Used
			} else if len(v.Mounts) > 0 {
				known = false
			} else {
				// Boot and recovery partitions have no drive to ask; they
				// are small and read whole.
				disk.Used += v.Length
			}
		}
		if !known {
			disk.Used = 0
		}
		out = append(out, disk)
	}
	return out
}
