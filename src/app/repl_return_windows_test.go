//go:build windows

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// No media generation, remote inventory or real service operations.
type rvConsoleFixture struct {
	replAgentAPI
	jobs      []replJobView
	pauses    int
	approvals int
}

func (x *rvConsoleFixture) Hello(context.Context) (replAgentHello, error) {
	return replAgentHello{Version: appVersion, Computer: "BIRCH", Platform: "Windows", Capabilities: mcAgentCapabilities()}, nil
}
func (x *rvConsoleFixture) Jobs(context.Context) (replAgentJobs, error) {
	return replAgentJobs{Jobs: x.jobs}, nil
}
func (x *rvConsoleFixture) Disks(context.Context) ([]replDiskInfo, error) {
	return []replDiskInfo{{ID: "4", Identity: "mbr:00000ABC", Size: 4096, System: true}}, nil
}
func (x *rvConsoleFixture) Action(_ context.Context, id, action string) error {
	if id != "reverse" || action != "pause" {
		panic("unexpected job action")
	}
	x.pauses++
	x.jobs[0].Status.State = replStatePaused
	return nil
}
func (x *rvConsoleFixture) returnCutover(_ context.Context, id string, q rvCutoverApproval) error {
	if id != "reverse" || !q.matches(x.jobs[0].Spec, time.Now().UTC()) {
		panic("unexpected handoff")
	}
	x.approvals++
	return nil
}

func TestGuidedReturnConsole(t *testing.T) {
	a := &application{token: "local"}
	a.update.appDataRoot = t.TempDir()
	r, spec, e, _ := returnFixture(t)
	realTime := time.Now().UTC().Add(-time.Hour)
	v := returnView(spec, realTime, true)
	x := &rvConsoleFixture{jobs: []replJobView{v}}
	c := &replConsole{seen: map[string]*replSeenJob{}, agents: []*replAgentRecord{{ID: r.Agent, Thumbprint: returnPin("A"), key: "test"}}}
	c.newClient = func(record *replAgentRecord) (replAgentAPI, error) { return x, nil }
	a.repl.console = c
	replNoteSeenHost(c.seen, r.Agent, "OAK", x.jobs)
	type answer struct {
		Key      string     `json:"takeoverKey"`
		Record   rvRecord   `json:"record"`
		Template rvEvidence `json:"template"`
		Preview  rvPreview  `json:"preview"`
	}
	post := func(body any, want int) answer {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/repl/reverse", strings.NewReader(returnJSON(body)))
		req.Header.Set("X-App-Token", "local")
		w := httptest.NewRecorder()
		a.handleReplReverse(w, req)
		if w.Code != want {
			t.Fatalf("received %d instead of %d: %.220s", w.Code, want, w.Body.String())
		}
		var result answer
		if want == 200 {
			// Browser's sealed field is a Boolean, never the saved pairing bytes.
			var data map[string]any
			returnOK(t, json.Unmarshal(w.Body.Bytes(), &data))
			if rec, ok := data["record"].(map[string]any); ok {
				if _, ok := rec["sealed"].(bool); !ok {
					t.Fatal("pairing information exposed")
				}
				delete(rec, "sealed")
			}
			returnOK(t, json.Unmarshal([]byte(returnJSON(data)), &result))
		}
		return result
	}
	ask := map[string]any{"action": "plan", "agent": "agent", "job": "job-1"}
	a.serviceMode = true
	post(ask, 403)
	a.serviceMode = false
	post(map[string]any{"action": "inventory", "path": "supplied"}, 400)
	plan := post(ask, 200)
	if plan.Key == "" {
		t.Fatal("eligible return missing")
	}
	x.jobs[0].Spec.Name = "changed plan"
	post(ask, 409)
	ask["action"] = "media"
	post(ask, 409)
	x.jobs[0] = v
	boundary := c.seen["agent|job-1"].Boundary
	c.seen["agent|job-1"].Boundary = nil
	post(ask, 409)
	c.seen["agent|job-1"].Boundary = boundary
	ask["action"] = "media"
	post(ask, 409)
	ask["action"] = "takeover"
	ask["evidence"] = returnJSON(e.Common)
	ask["takeover"] = r.Return.Takeover
	ask["confirm"] = "BIRCH"
	ask["sole"] = true
	ask["protected"] = true
	post(ask, 409)
	ask["reviewed"] = plan.Key
	saved := post(ask, 200).Record
	post(ask, 409)
	if saved.Return == nil || saved.Return.Takeover == nil || saved.Return.Writer != "replacement" || saved.Media != "" {
		t.Fatal("takeover incomplete")
	}
	query := map[string]any{"id": saved.ID, "revision": saved.Return.Version, "action": "template"}
	tpl := post(query, 200).Template
	if tpl.Owner != e.Owner || tpl.OriginalID != e.OriginalID || tpl.Operation != saved.ID || tpl.Boundary == "" {
		t.Fatal("template does not identify saved takeover")
	}
	e.Operation, e.Boundary = saved.ID, tpl.Boundary
	query["action"] = "preview"
	query["evidence"] = returnJSON(e)
	proposal := post(query, 200).Preview
	if len(proposal.Problems) > 0 || proposal.Digest == "" || proposal.Changes.Renamed != 1 {
		t.Fatal("wrong comparison")
	}
	store := a.rvStoreGet()
	// A partially written ISO must never advance the wizard. Only its
	// recorded file may be removed while the operation is still open.
	partial := rvClone(saved)
	partial.Media = filepath.Join(t.TempDir(), rvMediaName(saved.ID))
	returnOK(t, os.WriteFile(partial.Media, []byte("incomplete"), 0600))
	returnOK(t, store.Put(partial))
	cleanup := map[string]any{"action": "deletemedia", "id": saved.ID, "revision": saved.Return.Version}
	post(cleanup, 400)
	partial.PartialMedia = true
	returnOK(t, store.Put(partial))
	post(map[string]any{"action": "connect", "id": saved.ID, "revision": saved.Return.Version}, 400)
	cleanup["revision"] = saved.Return.Version - 1
	post(cleanup, 400)
	if _, err := os.Stat(partial.Media); err != nil {
		t.Fatal("unapproved clean-up", err)
	}
	cleanup["revision"] = saved.Return.Version
	clean := post(cleanup, 200).Record
	if _, err := os.Stat(partial.Media); !os.IsNotExist(err) || clean.Media != "" || clean.PartialMedia || clean.Return.Version != saved.Return.Version || clean.Return.Takeover == nil {
		t.Fatal("incomplete media persisted or lost takeover")
	}
	post(cleanup, 400)
	saved.Disks, saved.Thumbprint, saved.Receiver = r.Disks, r.Thumbprint, r.Receiver
	reverse := rvReverseSpec(spec, saved.Disks, replReceiverLink{Address: r.Receiver, Thumbprint: r.Thumbprint})
	reverse.ID, reverse.ReturnID = "reverse", saved.ID
	reverse.Disks[0].Size, reverse.Disks[0].TargetDevice, reverse.Disks[0].ReturnIdentity = 4096, r.Disks[0].Device, r.Disks[0].Identity
	x.jobs = []replJobView{returnView(reverse, realTime, false)}
	returnOK(t, store.rvSeed(&saved, returnReview(t, saved, e), time.Now(), func() (replJobView, error) { return x.jobs[0], nil }))
	returnRefuse(t, a.rvReviewedCutover(context.Background(), x, r.Agent, x.jobs[0]))
	query = map[string]any{"action": "hold", "id": saved.ID, "revision": saved.Return.Version, "reference": "stop to investigate"}
	held := post(query, 200).Record
	if x.pauses != 1 || held.Return.Hold == "" {
		t.Fatal("agent was not paused")
	}
	returnRefuse(t, a.replCopyAction(context.Background(), x, r.Agent, "reverse", "resume"))
	post(query, 409)
	query["action"] = "resolve"
	query["revision"] = held.Return.Version
	query["reference"] = "resolution"
	query["confirm"] = "BIRCH"
	query["sole"] = true
	resolved := post(query, 200).Record
	query["revision"] = resolved.Return.Version
	query["action"] = "freeze"
	query["services"] = true
	post(query, 409)
	x.jobs[0].Status.State = replStateIdle
	frozen := post(query, 200).Record
	if frozen.Return.FrozenAt.IsZero() || frozen.rvCanCutover(r.Agent, x.jobs[0], "bulk") {
		t.Fatal("invalid write freeze")
	}
	returnOK(t, a.rvReviewedCutover(context.Background(), x, r.Agent, x.jobs[0]))
	if x.approvals != 1 {
		t.Fatal("reviewed return was not forwarded")
	}
}
