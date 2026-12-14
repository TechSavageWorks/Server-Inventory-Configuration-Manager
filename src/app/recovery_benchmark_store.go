package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type benchBook struct {
	JobKey   string         `json:"jobKey"`
	Series   []benchSeries  `json:"series"`
	Attempts []benchAttempt `json:"attempts"`
}
type benchFile struct {
	Book     benchBook `json:"book"`
	Checksum string    `json:"checksum"`
}

type benchDocument struct {
	Schema int        `json:"schema"`
	Runs   []benchRun `json:"runs"`
}
type benchRequest struct {
	Action   string     `json:"action"`
	Agent    string     `json:"agent"`
	Job      string     `json:"job"`
	Revision int        `json:"revision"`
	Key      string     `json:"planKey"`
	Plan     *benchPlan `json:"plan,omitempty"`
	Evidence string     `json:"evidence,omitempty"`
	Reviewed string     `json:"reviewed,omitempty"`
}
type benchView struct {
	Revision    int            `json:"revision"`
	Series      []benchSeries  `json:"series"`
	Active      string         `json:"active"`
	Summary     *benchSummary  `json:"summary,omitempty"`
	Template    *benchDocument `json:"template,omitempty"`
	Proposed    []string       `json:"proposed,omitempty"`
	Digest      string         `json:"digest,omitempty"`
	Example     bool           `json:"example,omitempty"`
	PeerVersion string         `json:"peerVersion"`
	PeerSHA     string         `json:"peerSHA256"`
}

func (s *rdyStore) benchRead(agent, job string) (benchBook, string, error) {
	key := nativeHash([]string{agent, job})
	name := filepath.Join(filepath.Dir(s.path), "RecoveryBenchmarks", key+".json")
	var b benchFile
	raw, err := vmReadRecordFile(name)
	if os.IsNotExist(err) {
		return benchBook{JobKey: key}, name, nil
	}
	if err != nil || recoveryDecode(raw, &b) != nil || b.Book.JobKey != key || b.Checksum == "" || nativeHash(b.Book) != b.Checksum {
		return benchBook{}, "", errors.New("the comparison history could not be verified. Keep the saved file and restore a known good copy")
	}
	return b.Book, name, nil
}

func (b *benchBook) selectSeries(key string) (benchSeries, bool) {
	if key == "" && len(b.Series) > 0 {
		return b.Series[len(b.Series)-1], true
	}
	for _, s := range b.Series {
		if s.Key == key {
			return s, true
		}
	}
	return benchSeries{}, false
}
func (b *benchBook) revision() int { return len(b.Series) + len(b.Attempts) }

func (b *benchBook) register(p benchPlan, now time.Time) (benchSeries, error) {
	if err := p.validate(); err != nil {
		return benchSeries{}, err
	}
	if len(b.Series) >= 100 {
		return benchSeries{}, errors.New("this job already has 100 comparison plans")
	}
	for _, s := range b.Series {
		if strings.EqualFold(s.Plan.ID, p.ID) {
			return benchSeries{}, errors.New("the plan is already registered. Use a new ID if the build, setup or agreement changes")
		}
	}
	s := benchSeries{Plan: p, Registered: now.UTC(), Key: nativeHash([]any{b.JobKey, p, now.UTC()})}
	b.Series = append(b.Series, s)
	return s, nil
}

func (b *benchBook) addAttempt(r benchAttempt) error {
	if len(b.Attempts) >= 1000 {
		return errors.New("this job already has 1,000 attempts. Keep the evidence and use a separate test job")
	}
	for _, old := range b.Attempts {
		if strings.EqualFold(old.ID, r.ID) {
			return errors.New("an attempt already has this run ID. Keep it and repeat with a new ID")
		}
		if old.Pair == r.Pair && (old.PlanKey != r.PlanKey || old.Order == r.Order || (old.Build.Product == "simm") == (r.Build.Product == "simm")) {
			return errors.New("a pair uses one plan, a unique order for each product and one attempt per product. Use a new pair ID for a repeat")
		}
	}
	b.Attempts = append(b.Attempts, r)
	return nil
}

func (b *benchBook) importSheet(q benchRequest, v *benchView, series benchSeries, now time.Time) error {
	var doc benchDocument
	if recoveryDecode([]byte(q.Evidence), &doc) != nil || doc.Schema != 1 || len(doc.Runs) < 1 || len(doc.Runs) > 2 {
		return errors.New("use the version 1 run sheet with one attempt or both attempts of the same pair")
	}
	for i, r := range doc.Runs {
		if r.Pair != doc.Runs[0].Pair {
			return errors.New("import one pair at a time")
		}
		a, err := benchAssess(series, r, now)
		if err != nil {
			return fmt.Errorf("attempt %d. %w", i+1, err)
		}
		if err = b.addAttempt(a); err != nil {
			return err
		}
		v.Proposed = append(v.Proposed, a.ID)
	}
	// Bind the actual bytes, job, saved plan and revision. Never accept
	// client-calculated counts, intervals or an edited preview.
	v.Digest = nativeHash([]any{b.JobKey, series.Key, q.Revision, q.Evidence})
	if q.Action == "save" {
		if v.Digest == "" || v.Digest != q.Reviewed {
			return errors.New("preview the current sheet for this plan before saving it")
		}
		v.Digest, v.Proposed = "", nil
	}
	return nil
}

func (s *rdyStore) benchAction(q benchRequest, now time.Time) (benchView, error) {
	v := benchView{PeerVersion: benchDoubleTakeVersion, PeerSHA: benchDoubleTakeSHA}
	if s == nil || s.path == "" || !benchStrings(q.Agent, q.Job) {
		return v, errors.New("choose a saved job for this comparison")
	}
	if q.Action == "example" {
		return benchExample()
	}
	// Separate from the switch approval lock. Reading large observer reports
	// cannot delay a live readiness check.
	s.benchMu.Lock()
	defer s.benchMu.Unlock()
	b, path, err := s.benchRead(q.Agent, q.Job)
	if err != nil {
		return v, err
	}
	v.Revision = b.revision()
	if q.Action != "history" && q.Revision != v.Revision {
		return v, errors.New("the comparison history changed. Reopen it to see saved attempts")
	}
	series, found := b.selectSeries(q.Key)
	switch q.Action {
	case "history":
		if !found && q.Key != "" {
			return v, errors.New("select a registered plan for this job")
		}
	case "register":
		if q.Plan == nil {
			return v, errors.New("enter the test agreement before recording attempts")
		}
		series, err = b.register(*q.Plan, now)
		if err != nil {
			return v, err
		}
		found = true
	case "template", "preview", "save":
		if !found || q.Key == "" {
			return v, errors.New("choose a saved agreement first")
		}
		if q.Action == "template" {
			doc := benchBlank(series)
			v.Template = &doc
		} else if err = b.importSheet(q, &v, series, now); err != nil {
			return v, err
		}
	default:
		return v, errors.New("choose a comparison action")
	}
	if q.Action == "register" || q.Action == "save" {
		if err := recoverySave(path, benchFile{Book: b, Checksum: nativeHash(b)}); err != nil {
			return v, errors.New("the comparison could not be saved. Keep the run sheet and check the console’s data folder")
		}
		v.Revision = b.revision()
	}
	v.Series = b.Series
	if found {
		v.Active = series.Key
		summary := benchSummarize(series, b.Attempts)
		v.Summary = &summary
	}
	return v, nil
}
