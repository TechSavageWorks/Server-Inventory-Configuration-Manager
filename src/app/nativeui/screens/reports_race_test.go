package screens

import (
	"context"
	"encoding/json"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// heldPreview holds a report preview until it is let go, then encodes what
// it was sent, as the client does.
type heldPreview struct {
	reportsAPI
	begun, let chan bool
	sent       chan string
}

func (a *heldPreview) Post(ctx context.Context, path string, body, out any) error {
	m, _ := body.(map[string]any)
	if m["preview"] == nil {
		return a.reportsAPI.Post(ctx, path, body, out)
	}
	a.begun <- true
	<-a.let
	b, _ := json.Marshal(m["options"])
	a.sent <- string(b)
	return nil
}

// Options changed while a preview is being built belong to the next one.
// Reading them in the background ended the window (a map read while it was
// written).
func TestPreviewKeepsItsOptions(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &heldPreview{reportsAPI: reportsAPI{placeAPI{fakeAPI: fakeAPI{rows: sampleRows()}}}, begun: make(chan bool, 1), let: make(chan bool), sent: make(chan string, 1)}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	r := j.openReports()
	q.drain(func() bool { return r.list != nil })
	r.picked["status"], r.preview = true, "status"
	r.opt["notes"] = "first"
	r.step = 3
	r.render()
	r.opt["notes"] = "second"
	<-api.begun
	r.opt["preparedBy"] = "IT team"
	api.let <- true
	if got := <-api.sent; got != `{"notes":"first"}` {
		t.Fatal(got)
	}
}
