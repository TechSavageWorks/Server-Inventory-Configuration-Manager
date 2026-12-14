package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

type mcTestAgent struct {
	asFakeAgent
	hello   replAgentHello
	offline bool
}

func (c *mcTestAgent) Hello(context.Context) (replAgentHello, error) {
	if c.offline {
		return replAgentHello{}, errors.New("disconnected")
	}
	return c.hello, nil
}
func (c *mcTestAgent) Jobs(context.Context) (replAgentJobs, error) {
	return replAgentJobs{Jobs: []replJobView{{Spec: replJobSpec{Name: "Saved", ID: "one", RPOMinutes: 12}}}}, nil
}

type mcTestTarget struct {
	replTargetAPI
	info    replTargetInfo
	offline bool
}

func (c *mcTestTarget) Info(context.Context) (replTargetInfo, error) {
	if c.offline {
		return replTargetInfo{}, errors.New("disconnected")
	}
	return c.info, nil
}

func TestMigrationCompatBeforeSave(t *testing.T) {
	ctx := context.Background()
	c := &mcTestAgent{}
	for _, tc := range []struct {
		version string
		caps    []string
		spec    replJobSpec
		want    string
	}{
		{"3.2.33", nil, replJobSpec{}, ""},
		{"3.2.35", nil, replJobSpec{Receiver: replReceiverLink{Alternates: []string{"second"}}}, "other receiver addresses"},
		{"3.2.38", nil, replJobSpec{Space: &replSpace{}}, "free-space reserve"},
		{"3.4.6", nil, replJobSpec{CompressLevel: "best"}, "compression level"},
		{"3.5.40", nil, replJobSpec{FilesOnly: true}, "all drives as files"},
		{"3.5.41", nil, replJobSpec{FilesOnly: true}, ""},
		{"3.5.41", nil, replJobSpec{Also: []replExtraTarget{{}}}, "additional receivers"},
		{"3.5.89", nil, replJobSpec{FixedDisks: true}, "3.5.90"},
		{"3.5.90", nil, replJobSpec{FixedDisks: true}, ""},
		{"3.5.97", nil, replJobSpec{NoStopFor: "A"}, "no-stop decision"},
		{"3.5.97", nil, replJobSpec{Disks: []replDiskMap{{TargetDevice: "id"}}}, "reviewed destination"},
		{"new", nil, replJobSpec{FilesOnly: true}, "did not confirm"},
		{"9.9.9", []string{"rounds"}, replJobSpec{FixedDisks: true}, "does not support"},
		{"3.2.33", mcAgentCapabilities(), replJobSpec{FilesOnly: true, FixedDisks: true, NoStopFor: "A", Space: &replSpace{}, Disks: []replDiskMap{{TargetDevice: "id"}}}, ""},
	} {
		c.hello = replAgentHello{Version: tc.version, Capabilities: tc.caps}
		err := mcBeforeSave(ctx, c, tc.spec)
		if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("agent %s: wanted %q, got %v", tc.version, tc.want, err)
		}
	}
	c.offline = true
	if err := mcBeforeSave(ctx, c, replJobSpec{FilesOnly: true}); err == nil || !strings.Contains(err.Error(), "did not answer") || strings.Contains(err.Error(), "does not support") {
		t.Fatal(err)
	}
	if len(c.saved) > 0 {
		t.Fatal("a capability check attempted to save settings")
	}
}

func TestMigrationCompatContactsAndFailedRefresh(t *testing.T) {
	ctx := context.Background()
	c := &mcTestAgent{hello: replAgentHello{Version: "3.5.97", Capabilities: mcAgentCapabilities()}}
	a, err := newReplConsole(filepath.Join(t.TempDir(), "console.json"), replTestSeal, replTestSeal)
	if err != nil {
		t.Fatal(err)
	}
	a.agents = []*replAgentRecord{{ID: "one", key: "fixture"}}
	a.newClient = func(*replAgentRecord) (replAgentAPI, error) { return c, nil }
	a.RefreshOne(ctx, "one")
	agents, _ := a.Rows()
	last := agents[0].Live.LastContact
	if last.IsZero() || len(agents[0].Features) == 0 {
		t.Fatal("missing source evidence")
	}
	c.offline = true
	a.RefreshOne(ctx, "one")
	agents, _ = a.Rows()
	l := agents[0].Live
	if l.Reachable || !l.LastContact.Equal(last) || l.Version != "3.5.97" || len(l.Capabilities) == 0 || len(l.Jobs) != 1 || l.Jobs[0].Spec.RPOMinutes != 12 {
		t.Fatalf("failed refresh replaced saved source: %+v", l)
	}
	tc, err := newReplTargetConsole(filepath.Join(t.TempDir(), "targets.json"), replTestSeal, replTestSeal)
	if err != nil {
		t.Fatal(err)
	}
	ts := &mcTestTarget{info: replTargetInfo{Version: "3.5.50", Capabilities: []string{"volsync"}}}
	tc.targets = []*replTargetRecord{{ID: "two", code: "fixture"}}
	tc.newClient = func(*replTargetRecord) (replTargetAPI, error) { return ts, nil }
	tc.RefreshOne(ctx, "two")
	last = tc.List()[0].Live.LastContact
	if last.IsZero() {
		t.Fatal("missing target contact")
	}
	if err := mcBeforeTargetSave(ctx, tc, "two", replJobSpec{}, true); err == nil || !strings.Contains(err.Error(), "live cutover") {
		t.Fatal(err)
	}
	ts.offline = true
	tc.RefreshOne(ctx, "two")
	target := tc.List()[0].Live
	if target.Reachable || !target.LastContact.Equal(last) || target.Info.Version != "3.5.50" {
		t.Fatalf("failed refresh replaced target: %+v", target)
	}
	if err := mcBeforeTargetSave(ctx, tc, "two", replJobSpec{FilesOnly: true}, false); err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatal(err)
	}
	if err := mcBeforeTargetSave(ctx, tc, "two", replJobSpec{}, false); err != nil {
		t.Fatal("a basic disk job cannot be saved offline", err)
	}
	ts.offline = false
	ts.info.Capabilities = append(ts.info.Capabilities, "livecut")
	if err := mcBeforeTargetSave(ctx, tc, "two", replJobSpec{FilesOnly: true}, false); err != nil {
		t.Fatal(err)
	}
}
