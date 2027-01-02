package screens

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// A block-copied disk's card and Drive Inspector model, as driveDiskMetrics
// builds it, with the page's speed measurement (rpMeasure) and the round's
// own meter (rpDiskMeter).

// DiskTransfer is replTransfer: what one round of a disk planned, sent and
// had confirmed by the receiver.
type DiskTransfer struct {
	Planned      int64  `json:"planned"`
	Remaining    int64  `json:"remaining"`
	Confirmed    int64  `json:"confirmed"`
	Checkpoint   int64  `json:"checkpoint"`
	ResumeFailed bool   `json:"resumeFailed"`
	SampledAt    string `json:"sampledAt"`
	VerifyTotal  int64  `json:"verifyTotal"`
	VerifyBytes  int64  `json:"verifyBytes"`
	RateKnown    bool   `json:"rateKnown"`
	// RateEarly: the copy only started, so its speed says nothing about the
	// time left yet (rule 684).
	RateEarly     bool    `json:"rateEarly"`
	ReadRate      float64 `json:"readRate"`
	SendRate      float64 `json:"sendRate"`
	ExtraRead     int64   `json:"extraRead"`
	TrackedResume bool    `json:"trackedResume"`
	Complete      bool    `json:"complete"`
}

// DiskForward is a disk passed on to the next receiver.
type DiskForward struct {
	State  string `json:"state"`
	At     string `json:"at"`
	Chunks int    `json:"chunks"`
	Done   int    `json:"done"`
	Error  string `json:"error"`
}

// ForwardText is rpForwardText.
func ForwardText(f *DiskForward, now time.Time) string {
	if f == nil {
		return ""
	}
	switch f.State {
	case "done":
		at := ""
		if f.At != "" {
			at = FmtWhen(f.At, now, false)
		}
		return "Passed on " + at
	case "running":
		s := "Passing on now"
		if f.Chunks > 0 {
			s += fmt.Sprintf(" (%d%%)", f.Done*100/f.Chunks)
		}
		return s
	case "failed":
		return "Not passed on yet; it tries again after the next round"
	case "waiting":
		return "Passed on after its first whole round"
	}
	return f.State
}

// RateMeter is rpMeasure: a running speed from successive figures, kept
// per disk while the screen shows them.
type RateMeter struct {
	mu sync.Mutex
	m  map[string]*rateSample
}

type rateSample struct {
	t, moved    time.Time
	first       time.Time
	read, done  float64
	rate, crate float64
}

// Measure returns the speed text and the time left, as rpMeasure does.
func (r *RateMeter) Measure(key string, read, done, total float64, now time.Time) (speed, left string) {
	if r == nil {
		return "measuring speed", ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil {
		r.m = map[string]*rateSample{}
	}
	m := r.m[key]
	if m == nil || done < m.done {
		m = &rateSample{t: now, first: now, read: read, done: done}
		r.m[key] = m
	} else if now.Sub(m.t) >= 1500*time.Millisecond && (read > m.read || done > m.done) {
		sec := now.Sub(m.t).Seconds()
		rr, c := math.Max(0, (read-m.read)/sec), math.Max(0, (done-m.done)/sec)
		m.moved = now
		if m.rate > 0 {
			m.rate = 0.7*m.rate + 0.3*rr
		} else {
			m.rate = rr
		}
		if m.crate > 0 {
			m.crate = 0.7*m.crate + 0.3*c
		} else {
			m.crate = c
		}
		m.t, m.read, m.done = now, read, done
	}
	// Figures that did not change are an old snapshot, not a speed of zero.
	if !m.moved.IsZero() && now.Sub(m.moved) > time.Minute {
		return "measuring speed", ""
	}
	speed = "measuring speed"
	if m.rate >= 1024 {
		speed = BytesShort(m.rate) + "/s"
	}
	if !(done >= total || m.crate == 0 || m.rate < 1024 || now.Sub(m.first) < 15*time.Second) {
		left = XferDuration((total - done) / m.crate)
	}
	return speed, left
}

func capFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// meterFresh is rpMeterFresh.
func meterFresh(at string, limit time.Duration, now time.Time) bool {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return false
	}
	ago := now.Sub(t)
	return ago >= -30*time.Second && ago <= limit
}

// DiskMeter is rpDiskMeter's result.
type DiskMeter struct {
	Phase, Left, LeftLabel, Rate, Wire, Eta string
	Pct                                     int // -1 for none
	Live                                    bool
	Facts                                   [][2]string
}

// diskMeter is rpDiskMeter.
func diskMeter(d DiskStatus, st JobStatus, offline bool, now time.Time) *DiskMeter {
	t := d.Transfer
	if t == nil || t.Planned < 0 || t.Remaining < 0 || t.Confirmed < 0 || t.Confirmed > t.Planned || t.Remaining > t.Planned {
		return nil
	}
	finished := t.Complete
	active := !offline && d.Error == "" && !finished && (st.State == "syncing" || st.State == "cutting-over")
	if finished || !active && d.Error == "" && t.Checkpoint == 0 && !t.ResumeFailed {
		return nil
	}
	fresh := active && meterFresh(t.SampledAt, 30*time.Second, now)
	verify := t.VerifyTotal > 0
	measured := fresh && !verify && t.RateKnown && t.ReadRate >= 0 && t.SendRate >= 0
	left, total := t.Remaining, t.Planned
	if verify {
		left, total = t.VerifyTotal-t.VerifyBytes, t.VerifyTotal
		if left < 0 {
			left = 0
		}
	}
	m := &DiskMeter{Pct: -1, Live: fresh, Left: BytesShort(float64(left)), LeftLabel: "To check"}
	if verify {
		m.LeftLabel = "To verify"
	}
	if total > 0 {
		m.Pct = int(math.Max(0, math.Min(100, math.Floor(float64(total-left)*100/float64(total)))))
	}
	switch {
	case offline:
		m.Phase = "Offline"
	case d.Error != "":
		m.Phase = "Interrupted"
	case !active:
		m.Phase = "Paused"
	case !fresh:
		m.Phase = "Last sample"
	case verify:
		m.Phase = "Verifying"
	case left == 0:
		m.Phase = "Finishing"
	case t.TrackedResume:
		m.Phase = "Resuming changes"
	case d.ResumedAt > 0:
		m.Phase = "Resuming"
	default:
		m.Phase = "Copying"
	}
	if measured {
		m.Rate, m.Wire = BytesShort(t.ReadRate)+"/s", BytesShort(t.SendRate)+"/s"
		if !t.RateEarly && t.ReadRate > 0 && left > 0 {
			m.Eta = XferDuration(math.Ceil(float64(left) / t.ReadRate))
		}
	}
	b := func(v int64) string { return BytesShort(float64(v)) }
	first := "Checked"
	if verify {
		first = "Read back"
	}
	m.Facts = [][2]string{{first, b(total-left) + " of " + b(total)}, {"Saved by receiver", b(t.Confirmed) + " of " + b(t.Planned) + " in this pass"}, {"Sent over network", b(d.Sent)}}
	if t.ExtraRead > 0 {
		m.Facts = append(m.Facts, [2]string{"Rechecked after reconnect", b(t.ExtraRead)})
	}
	if d.ResumedAt > 0 {
		m.Facts = append(m.Facts, [2]string{"Resumed at", b(d.ResumedAt) + " on disk · newer changes are rechecked"})
	}
	if t.Checkpoint > 0 {
		m.Facts = append(m.Facts, [2]string{"Saved position", b(t.Checkpoint) + " on disk"})
	}
	if t.ResumeFailed {
		m.Facts = append(m.Facts, [2]string{"Checkpoint", "Unavailable. The next round will compare the copy again."})
	}
	if rpTime(t.SampledAt) != "" {
		m.Facts = append(m.Facts, [2]string{"Sample", FmtWhen(t.SampledAt, now, false)})
	}
	return m
}

// DiskItemAt is driveDiskMetrics: the card and the Drive Inspector's model
// of one block-copied disk. specID keys the speed measurement; away is a job
// whose agent does not answer (rpAway).
func DiskItemAt(d DiskStatus, st JobStatus, specID string, meter *RateMeter, now time.Time, away bool) DriveItem {
	syncing := st.State == "syncing" || st.State == "cutting-over"
	// The host keeps the copy for a VM that runs from it: a planned pause,
	// not a failed disk.
	held := st.State == "held"
	if held {
		d.Error = ""
	}
	key := specID + "|" + d.Source
	byData := syncing && d.Error == "" && d.WorkTotal > 0
	speed, left := "", ""
	switch {
	case byData:
		speed, left = meter.Measure(key, float64(d.WorkDone), float64(d.WorkDone), float64(d.WorkTotal), now)
		if left == "" && d.WorkDone < d.WorkTotal {
			left = "Working it out"
		}
	case syncing && d.Error == "" && d.Chunks > 0:
		speed, left = meter.Measure(key, float64(d.Read), float64(d.Done), float64(d.Chunks), now)
		if left == "" && d.Done < d.Chunks {
			left = "Working it out"
		}
	}
	cover := diskCover(d)
	hasChunks := d.Chunks > 0
	// A disk added to a job that copied before has had no round itself
	// (rule 684), and neither has the first disk of a job that only copied
	// files (rule 700).
	fresh := rpTime(st.RecoveryPoint) == "" && rpTime(st.InitialCopyAt) == ""
	for _, x := range st.Disks {
		fresh = fresh || x.Chunks > 0 || x.Passes > 0
	}
	fresh = fresh && !hasChunks && d.Passes == 0 && !syncing
	dp := 0
	switch {
	case hasChunks && byData && cover >= 0:
		dp = int(math.Floor(cover * 100))
	case hasChunks && byData:
		dp = int(math.Min(100, math.Floor(float64(d.WorkDone)*100/float64(d.WorkTotal))))
	case hasChunks && d.Error != "" && !(d.Done > 0):
		dp = 0
	case hasChunks:
		dp = int(math.Floor(float64(d.Done) * 100 / float64(d.Chunks)))
	case d.Error == "" && !fresh && !syncing && st.Rounds > 0:
		dp = 100
	}
	active := syncing && d.Error == "" && dp < 100
	dd := d
	it := DriveItem{Key: "disk:" + d.Source, Kind: "disk", Name: d.Source, Pct: dp, Disk: &dd, Held: held}
	switch {
	case d.Error != "":
		it.Tone, it.Badge = "danger", "Failed"
	case active:
		it.Tone, it.Badge = "active", "Copying"
	case held:
		it.Tone, it.Badge = "muted", "Paused"
	case away:
		it.Tone, it.Badge = "muted", "Not copying"
		if st.Rounds > 0 {
			it.Badge = "Last known"
		}
	case fresh:
		it.Tone, it.Badge = "muted", "Not copied yet"
	case d.Verified:
		it.Tone, it.Badge = "good", "Verified"
	case dp >= 100 || (!syncing && st.Rounds > 0):
		it.Tone, it.Badge = "good", "Up to date"
	case !hasChunks:
		it.Tone, it.Badge = "muted", "Not started"
	default:
		it.Tone, it.Badge = "muted", "Waiting"
	}
	b := func(v int64) string { return BytesShort(float64(v)) }
	checked := func() string {
		s := b(d.Read)
		if d.Size > 0 {
			s += " of " + b(d.Size)
		}
		return s + " checked"
	}
	switch {
	case d.Error != "":
		if hasChunks && d.Read > 0 {
			it.Amount, it.Eta = checked(), "Waiting for retry"
		} else {
			it.Amount = "Waiting for retry"
		}
	case hasChunks && active:
		switch {
		case byData && cover >= 0:
			it.Amount = b(int64(math.Round(cover*float64(d.DiskSize)))) + " of " + b(d.DiskSize) + " copied"
			it.Ctx = "Resumed at " + b(d.ResumedAt)
			it.CtxTip = it.Ctx + " of " + b(d.DiskSize) + " (" + b(d.WorkDone) + " of " + b(d.WorkTotal) + " left in this pass)"
		case byData:
			it.Amount = b(d.WorkDone) + " of " + b(d.WorkTotal) + " copied"
			if d.Sent > 0 {
				it.Ctx = b(d.Sent) + " sent"
			}
		default:
			it.Amount = checked()
			if d.Sent > 0 {
				it.Ctx = b(d.Sent) + " sent"
			}
		}
		meas := speed == "" || strings.HasPrefix(strings.ToLower(speed), "measuring")
		it.Rate, it.RateMuted = speed, meas
		if meas {
			it.Rate = "Measuring speed"
		}
		switch {
		case left == "":
		case strings.HasPrefix(left, "Working"):
			it.Eta = left
		default:
			it.Eta = capFirst(left) + " left"
		}
	case hasChunks:
		switch {
		case d.WorkTotal > 0 && cover >= 0:
			it.Amount = b(int64(math.Round(cover*float64(d.DiskSize)))) + " of " + b(d.DiskSize) + " copied"
		case d.WorkTotal > 0:
			it.Amount = b(d.WorkDone) + " of " + b(d.WorkTotal) + " copied"
		default:
			it.Amount = checked()
		}
		if d.Sent > 0 {
			it.Ctx = b(d.Sent) + " sent"
		}
	case st.Rounds > 0 && d.Size > 0 && !fresh:
		sent := d.Sent
		if sent == 0 {
			sent = st.LastSent
		}
		it.Amount = b(sent) + " sent last round"
	case d.Size > 0:
		it.Amount, it.Eta = b(d.Size)+" disk", "Waiting for first round"
	default:
		it.Amount = "Not started"
	}
	meterV := diskMeter(d, st, false, now)
	if meterV != nil && d.Error == "" {
		if meterV.Pct >= 0 {
			dp = meterV.Pct
			it.Pct = dp
		}
		active = syncing
		it.Badge, it.Tone = meterV.Phase, "muted"
		if meterV.Live {
			it.Tone = "active"
		}
		it.Amount = meterV.Left + " " + strings.ToLower(meterV.LeftLabel)
		it.Rate, it.RateMuted = meterV.Rate, meterV.Rate == ""
		it.Eta = ""
		if meterV.Eta != "" {
			it.Eta = meterV.Eta + " left"
		}
		switch {
		case meterV.Wire != "":
			it.Ctx = meterV.Wire + " sent"
		case d.ResumedAt > 0:
			it.Ctx = "Resumed at " + b(d.ResumedAt)
		default:
			it.Ctx = ""
		}
		facts := make([]string, len(meterV.Facts))
		for i, f := range meterV.Facts {
			facts[i] = f[0] + " " + f[1]
		}
		it.CtxTip = strings.Join(facts, " · ")
	}
	target := d.Target
	if target == "" {
		target = "the receiver"
	}
	it.Where = "Goes to " + target
	if d.Forward != nil {
		it.Where += " · Next receiver: " + ForwardText(d.Forward, now)
	}
	it.Last = "Not copied yet"
	if rp := rpTime(st.RecoveryPoint); rp != "" && !fresh {
		it.Last = "Last copy " + FmtWhen(rp, now, false)
	} else if !fresh && !syncing && st.Rounds > 0 && d.Chunks > 0 && d.Done >= d.Chunks {
		it.Last = "Copied before; the next round checks it" // adding a disk cleared the recovery point (rule 724)
	}
	it.Sub = "Goes to " + target
	if d.Size > 0 {
		it.Sub += " · " + b(d.Size) + " disk"
	}
	it.Sub += " · " + it.Last
	if active && hasChunks {
		facts := [][2]string{{"Disk progress", fmt.Sprintf("%s (%d%%)", it.Amount, dp)}}
		if it.Rate != "" {
			facts = append(facts, [2]string{"Speed", it.Rate})
		}
		if d.Sent > 0 {
			facts = append(facts, [2]string{"Sent after compression", b(d.Sent)})
		}
		if it.Eta != "" {
			facts = append(facts, [2]string{"Estimated time left", it.Eta})
		}
		if byData && cover >= 0 {
			facts = append(facts, [2]string{"Resumed from", b(d.ResumedAt) + " of " + b(d.DiskSize) + " (" + b(d.WorkDone) + " of " + b(d.WorkTotal) + " left)"})
		}
		if meterV != nil {
			facts = append(facts[:1:1], meterV.Facts...)
			if meterV.Rate != "" {
				facts = append(facts, [2]string{"Read speed", meterV.Rate}, [2]string{"Network", meterV.Wire})
			}
			if meterV.Eta != "" {
				facts = append(facts, [2]string{"Time left", meterV.Eta})
			}
		}
		it.Live = &DriveLive{Title: "Current transfer", Facts: facts}
	}
	sw := it.Badge
	switch it.Tone {
	case "danger":
		sw = "Failed"
	case "good":
		sw = "Synced"
	case "active":
		sw = fmt.Sprintf("%d%%", dp)
	}
	it.Switch = "Disk " + d.Source + " · " + sw
	it.TechError = d.Error
	it.Running = syncing && d.Error == ""
	return it
}

// DriveDiag is driveDiagSummary for a disk: the inspector's first box.
func DriveDiag(it DriveItem) (tone, title, text string) {
	if it.Disk == nil {
		return "", it.Name, ""
	}
	d := it.Disk
	switch {
	case it.Held:
		return "", "Disk " + d.Source + " is paused", "A VM runs from this copy, so nothing is written into it. It goes on by itself when that ends."
	case d.Error != "":
		return "danger", "Disk " + d.Source + " needs attention", "The last replication round hit an error on this disk. Check the receiver connection below; rounds retry automatically."
	case it.Badge == "Paused":
		return "", "Disk " + d.Source + " is paused", "The copy stopped part way and keeps its place. It goes on from there with the next round."
	case it.Tone == "active":
		t := "Reading and sending changed disk blocks."
		if it.Amount != "" {
			t = it.Amount
			if it.Rate != "" && !it.RateMuted {
				t += " at " + it.Rate
			}
			t += "."
		}
		return "", "Copying disk " + d.Source, t
	case it.Tone == "good":
		return "good", "Disk " + d.Source + " is healthy and up to date", "All replicated blocks are current as of the latest recovery point."
	}
	return "", "Disk " + d.Source + " waiting to start", "The first round has not copied blocks for this disk yet."
}
