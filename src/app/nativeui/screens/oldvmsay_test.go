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
