package main

import "time"

// A nil transfer means the agent has no measurement (including older
// agents). Report a fresh immutable value on each progress notification so
// concurrent job views never see half of one sample.
type replTransferStats struct {
	SampledAt     time.Time `json:"sampledAt"`
	Planned       int64     `json:"planned"`
	Confirmed     int64     `json:"confirmed"`
	Remaining     int64     `json:"remaining"`
	Written       int64     `json:"written"`
	ExtraRead     int64     `json:"extraRead,omitempty"`
	ReadRate      int64     `json:"readRate,omitempty"`
	SendRate      int64     `json:"sendRate,omitempty"`
	RateKnown     bool      `json:"rateKnown,omitempty"`
	VerifyBytes   int64     `json:"verifyBytes,omitempty"`
	VerifyTotal   int64     `json:"verifyTotal,omitempty"`
	Checkpoint    int64     `json:"checkpoint,omitempty"`
	TrackedResume bool      `json:"trackedResume,omitempty"`
	ResumeFailed  bool      `json:"resumeFailed,omitempty"`
	Complete      bool      `json:"complete,omitempty"`
}

type replTransferMeter struct {
	at                             time.Time
	read, sent, readRate, sendRate int64
	measured                       bool
}

func (m *replTransferMeter) sample(p vmCopyProgress, now time.Time, complete bool) *replTransferStats {
	if m.at.IsZero() || now.Before(m.at) || p.BytesRead < m.read || p.BytesSent < m.sent {
		*m = replTransferMeter{at: now, read: p.BytesRead, sent: p.BytesSent}
	} else if dt := now.Sub(m.at); dt >= time.Second {
		m.readRate = int64(float64(p.BytesRead-m.read) / dt.Seconds())
		m.sendRate = int64(float64(p.BytesSent-m.sent) / dt.Seconds())
		m.measured = true
		m.at, m.read, m.sent = now, p.BytesRead, p.BytesSent
	}
	left := p.PlannedRead - p.BytesRead
	if left < 0 {
		left = 0
	}
	stats := &replTransferStats{SampledAt: now, Planned: p.PlannedRead, Confirmed: p.SavedRead, Remaining: left, Written: p.BytesWritten, ExtraRead: p.ExtraRead,
		VerifyBytes: p.VerifyBytes, VerifyTotal: p.VerifyTotalBytes, TrackedResume: p.TrackedResume, ResumeFailed: p.ResumeFailed, Complete: complete}
	if p.ResumeSaved && !complete {
		stats.Checkpoint = p.SavedBytes
	}
	if m.measured && !complete && p.VerifyTotalBytes == 0 && left > 0 {
		stats.ReadRate, stats.SendRate, stats.RateKnown = m.readRate, m.sendRate, true
	}
	return stats
}

// A secondary might not have received any of a partial primary round.
// A full comparison still sends only differences.
func (o *replOpenedDisks) otherRanges() map[string][]vmCopyRange {
	if len(o.ResumeDisks) == 0 {
		return o.Ranges
	}
	out := make(map[string][]vmCopyRange, len(o.Ranges))
	for id, ranges := range o.Ranges {
		if !o.ResumeDisks[id] {
			out[id] = ranges
		}
	}
	return out
}
