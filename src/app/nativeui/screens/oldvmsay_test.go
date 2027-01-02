package screens

import (
	"context"
	"errors"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type refuseAPI struct{ *fakeAPI }

func (refuseAPI) Post(context.Context, string, any, any) error {
	return errors.New("The guest refused to shut down (code 32768).")
}

// A refused action of the checklist says so in a notice, not at the top of
// details that may be scrolled away.
func TestRefusedActionShowsANotice(t *testing.T) {
	j := NewJobs(refuseAPI{&fakeAPI{rows: sampleRows()}})
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	said, stays := "", false
	u.Notice = func(text string, bad bool) { said, stays = text, bad }
	j.postThen("/api/plans", map[string]any{"action": "oldvm"})
	q.drain(func() bool { return said != "" })
	if !stays || j.actErr != "" || said != "The guest refused to shut down (code 32768)." {
		t.Fatal(said, stays, j.actErr)
	}
}

type refuseRp struct{ *rpAPI }

func (refuseRp) Post(context.Context, string, any, any) error {
	return errors.New("This computer is not prepared to start as the moved server any more.")
}

// A refused Restart of a prepared cutover says so in a notice too (fault 393).
func TestRefusedRestartShowsANotice(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.api, r.ctx = refuseRp{api}, &u.Ctx
	said, stays := "", false
	u.Notice = func(text string, bad bool) { said, stays = text, bad }
	r.lcPost("a1", "j1", map[string]any{"action": "restart-prepared"}, nil)
	q.drain(func() bool { return said != "" })
	if !stays || r.note != "" || said != "This computer is not prepared to start as the moved server any more." {
		t.Fatal(said, stays, r.note)
	}
}
