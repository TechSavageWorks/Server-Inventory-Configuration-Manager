package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"strings"
	"time"
)

// This report has no effect on readiness, release decisions or saved
// approvals. Do not echo raw input or parse errors containing input.
func cliMeasureRecovery(command string, input io.Reader) cliOutcome {
	const limit = 16 << 20
	if input == nil {
		return cliFail(cliExitUsage, command, "supply recovery observations on standard input")
	}
	data, err := io.ReadAll(io.LimitReader(input, limit+1))
	var evidence loadEvidence
	if err != nil || len(data) > limit || recoveryDecode(data, &evidence) != nil {
		return cliFail(cliExitFailed, command, "provide one complete recovery measurement in UTF-8 JSON up to 16 MiB")
	}
	report, err := evidence.measure()
	if err != nil {
		return cliFail(cliExitFailed, command, err.Error())
	}
	result := cliDone(command, map[string]any{"report": report})
	if len(report.Problems) > 0 {
		result.code = cliExitVerifyFail
		result.body["ok"] = false
	}
	return result
}

// Read-only evidence for one direction of a disposable recovery trial.
// All times are from one independent observer. Neither an agent clock
// nor a boot, cutover or service event establishes client availability.
type loadScope struct {
	Kind          string `json:"kind"`
	Trial         string `json:"trial"`
	Direction     string `json:"direction"`
	Job           string `json:"job"`
	From          string `json:"from"`
	To            string `json:"to"`
	Workload      string `json:"workload"`
	BytesPerWrite *int64 `json:"bytesPerWrite"`
}

type loadSuccess struct {
	recoveryWrite
	Owner string    `json:"owner"`
	At    time.Time `json:"at"`
}

type loadRound struct {
	Job      string    `json:"job"`
	Sequence int       `json:"sequence"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Payload  *int64    `json:"payloadBytes"`
	Written  *int64    `json:"writtenBytes"`
	Applied  *int      `json:"applied"`
	Prefix   string    `json:"prefixSHA256"`
}

type loadEvidence struct {
	loadScope
	Started      time.Time       `json:"started"`
	Frozen       time.Time       `json:"frozen"`
	EmptyAtStart bool            `json:"emptyAtStart"`
	Acknowledged []loadSuccess   `json:"acknowledged"`
	Rounds       []loadRound     `json:"rounds"`
	First        *loadSuccess    `json:"firstSuccess"`
	Complete     bool            `json:"completeHistory"`
	Unconfirmed  []recoveryWrite `json:"unconfirmed"`
	Recovered    []recoveryWrite `json:"recovered"`
}

type loadSample struct {
	Sequence int       `json:"sequence"`
	Started  time.Time `json:"started"`
	At       time.Time `json:"at"`
	Payload  *int64    `json:"payloadBytes"`
	Written  *int64    `json:"writtenBytes"`
	Applied  *int      `json:"applied"`
	Before   *int      `json:"backlogWritesAtStart"`
	Backlog  *int      `json:"backlogWrites"`
}

type loadDifference struct {
	ID      string `json:"id"`
	Problem string `json:"problem"`
}

// JSON null is unknown. Zero requires a measurement, including for a
// no-change pass. The transfer counters include only the measured rounds.
type loadReport struct {
	loadScope
	Started     *time.Time       `json:"started"`
	Frozen      *time.Time       `json:"frozen"`
	Seconds     *float64         `json:"workloadSeconds"`
	Writes      *int             `json:"acknowledgedWrites"`
	WriteRate   *float64         `json:"writesPerSecond"`
	CopySeconds *float64         `json:"copySeconds"`
	Payload     *int64           `json:"payloadBytes"`
	Written     *int64           `json:"writtenBytes"`
	PayloadRate *float64         `json:"payloadBytesPerSecond"`
	WrittenRate *float64         `json:"writtenBytesPerSecond"`
	Samples     []loadSample     `json:"samples"`
	Peak        *int             `json:"peakSampledBacklogWrites"`
	AtFreeze    *int             `json:"backlogWritesAtFreeze"`
	Last        *time.Time       `json:"lastSuccessAt"`
	First       *time.Time       `json:"firstSuccessAt"`
	Downtime    *float64         `json:"downtimeSeconds"`
	Loss        *recoveryLoss    `json:"writesCompared"`
	Differences []loadDifference `json:"differences"`
	Problems    []string         `json:"problems"`
}

func (r *loadReport) problem(s string) { r.Problems = append(r.Problems, s) }

// Every ID and digest up to this point must match in order. A last ID
// or a transaction count cannot prove how many writes were applied.
func loadPrefixes(writes []recoveryWrite) []string {
	h := sha256.New()
	prefix := []string{hex.EncodeToString(h.Sum(nil))}
	for _, w := range writes {
		h.Write([]byte(w.ID + "\t" + strings.ToLower(w.SHA) + "\n"))
		prefix = append(prefix, hex.EncodeToString(h.Sum(nil)))
	}
	return prefix
}

func (e loadEvidence) measure() (loadReport, error) {
	r := loadReport{loadScope: e.loadScope, Problems: []string{}}
	if (e.Kind != "simulation" && e.Kind != "lab") || (e.Direction != "move" && e.Direction != "return") || strings.EqualFold(e.From, e.To) {
		return r, errors.New("specify the evidence kind, direction and two distinct owners")
	}
	for _, label := range []string{e.Trial, e.Job, e.From, e.To, e.Workload} {
		if !trialTag.MatchString(label) {
			return r, errors.New("use short synthetic labels for the trial, job, owners and workload")
		}
	}
	if len(e.Rounds) > 4096 || len(e.Acknowledged)+len(e.Unconfirmed) >= recoveryMaxWrites || len(e.Recovered) > recoveryMaxWrites {
		return r, errors.New("the trial exceeds the round or receipt limit")
	}
	if e.BytesPerWrite == nil || *e.BytesPerWrite <= 0 {
		r.BytesPerWrite = nil
		r.problem("Record the synthetic bytes per write.")
	}
	if !e.Complete || e.Acknowledged == nil || e.Unconfirmed == nil || e.Recovered == nil {
		r.problem("Supply the complete independent history, unconfirmed list and recovered inventory. Reconcile writes before continuing.")
		return r, nil
	}
	n := len(e.Acknowledged)
	r.Writes = &n
	ack := make([]recoveryWrite, 0, n+1)
	ordered := true
	for _, w := range e.Acknowledged {
		if w.Owner != e.From {
			return r, errors.New("a client transaction belongs to a different owner")
		}
		if w.At.IsZero() || w.At.Before(e.Started) || w.At.After(e.Frozen) || len(ack) > 0 && w.At.Before(e.Acknowledged[len(ack)-1].At) {
			ordered = false
		}
		ack = append(ack, w.recoveryWrite)
	}
	if e.First != nil {
		if e.First.Owner != e.To {
			return r, errors.New("the first new transaction belongs to a different owner")
		}
		ack = append(ack, e.First.recoveryWrite)
	}
	r.Differences = []loadDifference{}
	probeOK := e.First != nil
	note := func(problem, id string) {
		r.Differences = append(r.Differences, loadDifference{id, problem})
		if e.First != nil && e.First.ID == id {
			probeOK = false
		}
	}
	loss, err := recoveryCompareLedger(ack, e.Unconfirmed, e.Recovered, note)
	if err != nil {
		return r, err
	}
	r.Loss = &loss
	for _, w := range e.Unconfirmed {
		note("unconfirmed", w.ID)
	}
	if loss.clean() && len(e.Unconfirmed) == 0 {
		for i, w := range e.Recovered {
			if w.ID != ack[i].ID {
				note("reordered", w.ID)
			}
		}
	}
	if len(r.Differences) > 0 {
		r.problem("Reconcile the listed IDs. Keep ordinary clients blocked and never repeat an uncertain write.")
	}
	interval := e.Frozen.Sub(e.Started)
	if !ordered || n < 2 || e.Started.IsZero() || interval <= 0 || !e.Started.Add(interval).Equal(e.Frozen) {
		r.problem("Check the workload interval and ordered client timestamps from one observer.")
		return r, nil
	}
	seconds := interval.Seconds()
	rate := float64(n) / seconds
	r.Started, r.Frozen = &e.Started, &e.Frozen
	r.Seconds, r.WriteRate = &seconds, &rate
	last := e.Acknowledged[n-1].At
	r.Last = &last
	if probeOK && !e.First.At.Before(e.Frozen) && e.First.At.After(last) && last.Add(e.First.At.Sub(last)).Equal(e.First.At) && len(e.Unconfirmed) == 0 {
		gap := e.First.At.Sub(last).Seconds()
		r.First, r.Downtime = &e.First.At, &gap
	} else {
		r.problem("Client downtime is unknown. Verify both successful transactions and reconcile any uncertain writes.")
	}
	r.measureRounds(e, loadPrefixes(ack[:n]))
	return r, nil
}

func loadAdd(total int64, x *int64) int64 {
	if total < 0 || x == nil || *x < 0 || *x > math.MaxInt64-total {
		return -1
	}
	return total + *x
}

func (r *loadReport) measureRounds(e loadEvidence, prefix []string) {
	var seconds float64
	var sent, written int64
	committed, applied, peak := 0, 0, 0
	active := 0
	previous := e.Started
	known := e.EmptyAtStart
	for i, x := range e.Rounds {
		if x.Job != e.Job || x.Sequence < 1 || i > 0 && x.Sequence != e.Rounds[i-1].Sequence+1 || x.Started.Before(previous) || !x.Finished.After(x.Started) || x.Finished.After(e.Frozen) {
			r.problem("Check for missing, overlapping or unrelated replication rounds inside the workload interval.")
			return
		}
		previous = x.Finished
		seconds += x.Finished.Sub(x.Started).Seconds()
		sent, written = loadAdd(sent, x.Payload), loadAdd(written, x.Written)
		sample := loadSample{Sequence: x.Sequence, Started: x.Started, At: x.Finished}
		// Sampling only after each copy hides the queue accumulated
		// between rounds. Use only the last verified replica prefix.
		for committed < len(e.Acknowledged) && !e.Acknowledged[committed].At.After(x.Started) {
			committed++
		}
		if known {
			q := committed - applied
			sample.Before = &q
			if q > peak {
				peak = q
			}
		}
		atStart := committed
		for committed < len(e.Acknowledged) && !e.Acknowledged[committed].At.After(x.Finished) {
			committed++
		}
		if committed > atStart {
			active++
		}
		if x.Payload != nil && *x.Payload >= 0 {
			sample.Payload = x.Payload
		}
		if x.Written != nil && *x.Written >= 0 {
			sample.Written = x.Written
		}
		if x.Applied == nil || *x.Applied < applied || *x.Applied > committed || !strings.EqualFold(x.Prefix, prefix[*x.Applied]) {
			known = false
		} else {
			applied = *x.Applied
			sample.Applied = x.Applied
			q := committed - applied
			sample.Backlog = &q
			if q > peak {
				peak = q
			}
		}
		r.Samples = append(r.Samples, sample)
	}
	if active < 2 {
		r.problem("Record consecutive completed rounds with client writes during at least two rounds.")
		return
	}
	r.CopySeconds = &seconds
	if sent >= 0 {
		rate := float64(sent) / seconds
		r.Payload, r.PayloadRate = &sent, &rate
	}
	if written >= 0 {
		rate := float64(written) / seconds
		r.Written, r.WrittenRate = &written, &rate
	}
	if sent < 0 || written < 0 {
		r.problem("One or more transfer counters are missing or invalid. Check the receiver readings.")
	}
	if known {
		q := len(e.Acknowledged) - applied
		r.AtFreeze = &q
		if q > peak {
			peak = q
		}
		r.Peak = &peak
	} else {
		r.problem("Confirm an empty starting inventory for this trial and check every replica receipt in order before reporting backlog.")
	}
}
