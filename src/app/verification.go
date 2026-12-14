package main

// The verification journal belongs to the console, not the source that will
// be replaced. A new run can supersede a result but never edit its history.
// Store each job separately to avoid copying other customers' evidence into
// a job response. No receiver links, agent keys or raw application output.
import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

type vrRecord struct {
	Findings    []vrFinding    `json:"findings,omitempty"`
	Acceptance  []vrStep       `json:"acceptance,omitempty"`
	LastScope   *vrScope       `json:"lastScope,omitempty"`
	ServicePlan *vrStartupPlan `json:"servicePlan,omitempty"`
	ServiceRuns []vrStartupRun `json:"serviceRuns,omitempty"`
	Apps        []vrApp        `json:"apps,omitempty"`
	RTO         int            `json:"rto,omitempty"`
	AppEpoch    uint64         `json:"appEpoch,omitempty"`
	AppResults  []vrAppResult  `json:"appResults,omitempty"`
	Agent       string         `json:"agent"`
	Job         string         `json:"job"`
	Sequence    uint64         `json:"sequence"`
	Tests       []vrTest       `json:"tests,omitempty"`
}

type vrTest struct {
	replTargetTest
	Cleanup string         `json:"cleanup"` // running, incomplete, removed
	Updated time.Time      `json:"updated"`
	Result  *vrObservation `json:"result,omitempty"`
}

type vrObservation struct {
	At     time.Time `json:"at"`
	Owner  string    `json:"owner"`
	Status string    `json:"status"`
	Note   string    `json:"note"`
}

func vrHash(x any) string {
	b, _ := json.Marshal(x)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (s *rdyStore) vrPath(agent, job string) string {
	return filepath.Join(filepath.Dir(s.path), "Verification", vrHash([]string{agent, job})+".json")
}

// Caller holds s.mu. Never overwrite a damaged record, even on cleanup.
func (s *rdyStore) vrLoad(agent, job string) (vrRecord, error) {
	v := vrRecord{Agent: agent, Job: job}
	if s.path == "" || agent == "" || job == "" {
		return v, errors.New("the job and source must be identified")
	}
	b, err := os.ReadFile(s.vrPath(agent, job))
	if os.IsNotExist(err) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	var saved vrRecord
	if json.Unmarshal(b, &saved) != nil || saved.Agent != agent || saved.Job != job || saved.Sequence == 0 {
		return v, errors.New("the verification history is unreadable or belongs to a different job")
	}
	return saved, nil
}

func (s *rdyStore) verification(agent, job string) (vrRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vrLoad(agent, job)
}

func (s *rdyStore) vrChange(agent, job string, seq *uint64, apply func(*vrRecord) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.vrLoad(agent, job)
	if err != nil {
		return err
	}
	if seq != nil && *seq != v.Sequence {
		return errors.New("the evidence changed while you were reviewing it. Reopen Verification and review the latest results")
	}
	if err = apply(&v); err != nil {
		return err
	}
	v.Sequence++
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	path := s.vrPath(agent, job)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return replWriteFileAtomic(path, b)
}

func vrValidText(text string, min, max int) bool {
	n := len([]rune(strings.TrimSpace(text)))
	return n >= min && n <= max && strings.IndexFunc(text, unicode.IsControl) < 0
}

func vrObserved(owner, status, note string, now time.Time) (*vrObservation, error) {
	owner, note = strings.TrimSpace(owner), strings.TrimSpace(note)
	if !vrValidText(owner, 1, 100) || !vrValidText(note, 4, 500) {
		return nil, errors.New("enter the person who checked and a short observation (4 to 500 characters on one line)")
	}
	if status != rdyPass && status != rdyFail {
		return nil, errors.New("choose passed or failed")
	}
	return &vrObservation{At: now.UTC(), Owner: owner, Status: status, Note: note}, nil
}

func (s *rdyStore) vrTrack(t replTargetTest, cleanup string, now time.Time) error {
	if t.ID == "" || t.VMID == "" || t.Name == "" || rdyZero(t.Started) {
		return errors.New("the test has no recorded copy identity")
	}
	return s.vrChange(t.Agent, t.Job, nil, func(v *vrRecord) error {
		var item *vrTest
		for i := range v.Tests {
			if v.Tests[i].ID == t.ID {
				item = &v.Tests[i]
				if !item.sameClone(t) || !item.StartUnconfirmed && t.StartUnconfirmed {
					return errors.New("test identity changed")
				}
				break
			}
		}
		if item == nil {
			v.Tests = append(v.Tests, vrTest{replTargetTest: t})
			item = &v.Tests[len(v.Tests)-1]
		}
		if cleanup != "running" && cleanup != "incomplete" && cleanup != "removed" || item.Cleanup == "removed" && cleanup != "removed" {
			return errors.New("unexpected test lifecycle")
		}
		if cleanup == "running" && t.StartUnconfirmed {
			return errors.New("the test VM has not finished starting")
		}
		item.StartUnconfirmed = t.StartUnconfirmed
		item.Cleanup, item.Updated = cleanup, now.UTC()
		return nil
	})
}

func (v *vrRecord) recordTest(id, owner, status, note string, confirmed bool, now time.Time) error {
	for i := range v.Tests {
		t := &v.Tests[i]
		if t.ID != id {
			continue
		}
		if t.StartUnconfirmed || t.Cleanup == "incomplete" {
			return errors.New("startup or cleanup of this test is unconfirmed. Finish cleanup before recording a result")
		}
		if t.Result != nil {
			return errors.New("this test already has a result. Start a new test to record a retest")
		}
		if !confirmed {
			return errors.New("confirm that this isolated copy is the intended receiver and recovery point")
		}
		if t.Revision == "" || rdyZero(t.RecoveryPoint) || now.Before(t.Started) {
			return errors.New("the settings or recovery point for this test could not be verified. Run a new test")
		}
		o, err := vrObserved(owner, status, note, now)
		if err != nil {
			return err
		}
		t.Result = o
		return nil
	}
	return errors.New("choose a recorded test copy for this job")
}

// Starting a test requires a whole copy. A previously completed test can
// still be relevant during a later sync, but a stale receipt cannot identify
// the disks being cloned now.
func vrWholeCopy(v replJobView) time.Time {
	point := replDiskCopyAt(v)
	if v.RecoveryTracking && (!v.Status.Consistent || !point.Equal(v.Status.RecoveryPoint) || rdyZero(v.Status.InitialCopyAt)) {
		return time.Time{}
	}
	return point
}

// Normal progress moves the latest point forward. Reset or replaced copies
// must be retested even when the disk names were reused.
func vrSameCopy(t vrTest, in rdyInput, rev string) bool {
	st := in.View.Status
	point := replDiskCopyAt(in.View)
	return t.Agent == in.Agent && t.Job == in.View.Spec.ID && t.Revision == rev && rev != "" && t.SourceID != "" && t.VMID != "" && t.Name != "" &&
		!rdyZero(t.RecoveryPoint) && !t.RecoveryPoint.After(t.Started) && !point.Before(t.RecoveryPoint) && !point.After(in.Now) &&
		t.Seeded.Equal(st.InitialCopyAt) && !t.Started.After(in.Now)
}

func vrTestCheck(in rdyInput, rev string) rdyCheck {
	c := rdyCheck{ID: "test-failover", Title: "Test failover", Source: "This console's test records", Status: rdyUnknown,
		Detail: "No completed test has a result for this job.", Fix: "Start an isolated test, record the outcome in Verification and end the test."}
	if in.TestError || in.VerificationError {
		c.Detail, c.Fix = "The test records could not be read.", "Check the console's replication records before relying on an earlier result."
		return c
	}
	for _, t := range in.Tests {
		if t.StartUnconfirmed {
			c.Status, c.ObservedAt, c.Detail, c.Fix = rdyWarn, t.Started.UTC(), "Startup was not confirmed for "+t.Name+". Cleanup is still required.", "Open Verification and review cleanup before starting a new test."
			return c
		}
		for _, old := range in.Verification.Tests {
			if t.ID != "" && old.ID == t.ID && old.Cleanup != "running" {
				c.Status, c.ObservedAt, c.Detail, c.Fix = rdyWarn, t.Started.UTC(), "Cleanup is unconfirmed for "+t.Name+".", "Check the test VM and its disks. Finish cleanup before relying on this result."
				return c
			}
		}
		if t.Running {
			c.Status, c.ObservedAt, c.Detail, c.Fix = rdyWarn, t.Started.UTC(), "A test VM from this copy is running. Cleanup is still required.", "Record the result in Verification and end the test."
			return c
		}
	}
	var latest *vrTest
	for i := range in.Verification.Tests {
		t := &in.Verification.Tests[i]
		if t.Agent != in.Agent || t.Job != in.View.Spec.ID {
			continue
		}
		if t.Cleanup != "removed" || t.Updated.Before(t.Started) || t.Updated.After(in.Now) {
			c.Status, c.ObservedAt, c.Detail, c.Fix = rdyWarn, t.Started, "Cleanup is unconfirmed for "+t.Name+".", "Check the test VM and its disks. Finish cleanup before relying on this result."
			return c
		}
		if latest == nil || !t.Started.Before(latest.Started) {
			latest = t
		}
	}
	if latest == nil {
		return c
	}
	t := *latest
	c.ObservedAt = t.Updated
	if !vrSameCopy(t, in, rev) {
		c.Status, c.Detail, c.Fix = rdyStale, "The last test is historical. Its settings or copy no longer match.", "Test the current destination and recovery point."
		return c
	}
	if t.StartUnconfirmed {
		c.Status, c.Detail, c.Fix = rdyWarn, "Startup was not confirmed for "+t.Name+".", "Run a new isolated test."
		return c
	}
	if t.Result == nil {
		c.Detail, c.Fix = t.Name+" was removed without a recorded result.", "Record the observed outcome in Verification or start a new test."
		return c
	}
	o := t.Result
	if o.At.Before(t.Started) || o.At.After(in.Now) || o.Owner == "" || (o.Status != rdyPass && o.Status != rdyFail) {
		return c
	}
	c.Status, c.ObservedAt, c.Source = o.Status, o.At, "Operator check by "+o.Owner
	c.Detail = fmt.Sprintf("%s on %s • %s from %s • cleanup confirmed.", t.Name, t.Server, t.SourceVM, t.RecoveryPoint.UTC().Format(time.RFC3339))
	if o.Status == rdyFail {
		c.Detail = "Test failed. " + c.Detail
		c.Fix = "Review the finding and test a new isolated copy."
	} else {
		c.Detail = "Test passed. " + c.Detail
		c.Fix = ""
	}
	return c
}

// Hyper-V tests can be credited only to a unique, fresh job with this
// complete set of copies, recovery point and receiver certificate.
func vrMatchCopies(job string, point time.Time, copies []string, thumb string, rows []replAgentRow, now time.Time) (string, replJobView) {
	var found replJobView
	id := ""
	for _, row := range rows {
		if !row.Live.Reachable || rdyZero(row.Live.Checked) || now.Sub(row.Live.Checked) > rdyFreshFor || row.Live.Checked.After(now) {
			continue
		}
		for _, j := range row.Live.Jobs {
			if j.Spec.ID != job || job == "" || j.Spec.FilesOnly || len(copies) == 0 || len(copies) != len(j.Spec.Disks) || rdyZero(point) ||
				point.After(now) || !point.Truncate(time.Second).Equal(vrWholeCopy(j).Truncate(time.Second)) || vmNormalizeThumbprint(thumb) == "" || !strings.EqualFold(vmNormalizeThumbprint(j.Spec.Receiver.Thumbprint), vmNormalizeThumbprint(thumb)) {
				continue
			}
			want := map[string]bool{}
			for _, d := range j.Spec.Disks {
				want[strings.ToLower(d.Target)] = true
			}
			if len(want) != len(copies) {
				continue
			}
			for _, c := range copies {
				delete(want, strings.ToLower(c))
			}
			if len(want) != 0 {
				continue
			}
			if id != "" {
				return "", replJobView{}
			}
			id, found = row.ID, j
		}
	}
	return id, found
}
