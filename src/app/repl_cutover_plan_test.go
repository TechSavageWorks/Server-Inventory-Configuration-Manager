package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestCutoverPlanPersistsAndIsolatesJobs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plans.json")
	st := newJDStore(path)
	dns := jdTestSettings()
	if _, err := st.SetSettings("one", "a", "first", dns); err != nil {
		t.Fatal(err)
	}
	if err := st.Approve("one", "a", "approved", time.Now()); err != nil {
		t.Fatal(err)
	}
	p := cutoverPlan{Network: "change", Storage: "custom", Drives: map[string]cutoverDrive{"D": {GB: 32, Schedule: true}}, Checked: map[string]bool{"backup": true}}
	e, err := st.saveCutover("one", "a", "first", dns, &p)
	if err != nil || e.Settings.Approved != "approved" || e.Plan.Revision != 1 {
		t.Fatal(e, err)
	}
	if _, err = st.saveCutover("one", "a", "first", dns, &p); err == nil {
		t.Fatal("accepted stale plan")
	}
	st = newJDStore(path)
	if st.Get("two", "a") != nil || st.Get("one", "b") != nil {
		t.Fatal("plan leaked across jobs")
	}
	got := st.Get("one", "a")
	if got.Plan.Drives["D"].GB != 32 || !got.Plan.Checked["backup"] {
		t.Fatal(got)
	}
	p = *got.Plan
	p.Network = "keep"
	if _, err = st.saveCutover("one", "a", "first", dns, &p); err == nil {
		t.Fatal("unintended DNS change")
	}
	dns.Enabled = false
	e, err = st.saveCutover("one", "a", "first", dns, &p)
	if err != nil || e.Settings.Approved != "" || e.Plan.Address != "" {
		t.Fatal(e, err)
	}
}

func TestCutoverPlanRejectsInvalidLimits(t *testing.T) {
	for _, d := range []cutoverDrive{{GB: -1}, {GB: 0.1}, {GB: 1 << 26}} {
		p := cutoverPlan{Network: "keep", Storage: "custom", Drives: map[string]cutoverDrive{"D": d}}
		if p.validate(jdSettings{}) == nil {
			t.Fatal(d)
		}
	}
}
