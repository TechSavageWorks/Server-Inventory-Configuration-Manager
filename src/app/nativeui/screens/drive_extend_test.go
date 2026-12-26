package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type growAPI struct {
	mu    sync.Mutex
	posts []map[string]any
}

const (
	gMiB = int64(1048576)
	gGiB = int64(1073741824)
)

func growFactsJSON() string {
	return fmt.Sprintf(`{"computer":"FS01-NEW","letters":["C","D"],"letter":"D","disk":1,"style":"GPT","diskBytes":%d,"layout":"L1","part":2,
	 "parts":[{"number":1,"offset":%d,"bytes":%d,"kind":"reserved"},{"number":2,"offset":%d,"bytes":%d,"kind":"basic","letter":"D"}],
	 "bytes":%d,"sizeMax":%d,"volumeBytes":%d,"freeBytes":%d}`,
		200*gGiB, gMiB, 16*gMiB, 17*gMiB, 100*gGiB, 100*gGiB, 200*gGiB-18*gMiB, 100*gGiB, 40*gGiB)
}

func (a *growAPI) Get(context.Context, string, any) error { return nil }
func (a *growAPI) Post(_ context.Context, path string, body, out any) error {
	m, _ := body.(map[string]any)
	a.mu.Lock()
	a.posts = append(a.posts, m)
	a.mu.Unlock()
	var ans string
	switch m["action"] {
	case "options":
		ans = `{"ok":true,"targets":[{"id":"_local","name":"HV01 (this computer)"},{"id":"t1","name":"FS01-NEW"}],"servers":[],"inline":""}`
	case "read":
		ans = fmt.Sprintf(`{"ok":true,"facts":%s,"available":%d}`, growFactsJSON(), 200*gGiB-18*gMiB)
	case "review":
		b, _ := m["bytes"].(int64)
		ans = fmt.Sprintf(`{"ok":true,"id":"r1","plan":{"facts":%s,"bytes":%d,"diskBytes":%d,"recoveryBytes":0}}`, growFactsJSON(), b, 200*gGiB)
	case "apply":
		ans = `{"ok":true}`
	case "status":
		ans = fmt.Sprintf(`{"ok":true,"activity":{"id":"r1","target":"t1","success":true,"steps":["Rescanned disks","Extended D: to 150 GiB","Verified NTFS size"],
		 "after":{"computer":"FS01-NEW","letter":"D","disk":1,"bytes":%d},"log":"C:\\ProgramData\\Example\\grow.log"}}`, 150*gGiB)
	default:
		return nil
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal([]byte(ans), out)
}

func (a *growAPI) last(action string) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.posts) - 1; i >= 0; i-- {
		if a.posts[i]["action"] == action {
			return a.posts[i]
		}
	}
	return nil
}

func TestGrowWindow(t *testing.T) {
	_, _, u, q := newRpTest(t)
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	api := &growAPI{}
	var done bool
	o := growLiveOpts("t1", &VSPlan{Job: "j1", Pairs: []VSPair{{Letter: "D:", Dest: "D:", UsedBytes: 120 * gGiB, DestTotal: 100 * gGiB}}}, "", "j1", "FS01 to FS01-NEW")
	o.OnDone = func(GrowActivity) { done = true }
	if o.Letter != "D" || o.Hints["D"] != 120*gGiB+6*gGiB+gGiB {
		t.Fatalf("live opts %+v", o)
	}
	w := OpenGrowWindow(&u.Ctx, api, q.post, u.Layout, o)
	q.drain(func() bool { return w.facts != nil && !w.busy })
	if w.target.Value != "t1" || w.letter.Value != "D" {
		t.Fatalf("picked %q %q", w.target.Value, w.letter.Value)
	}
	// The hint suggests 127 GiB for the drive's data with headroom.
	if w.suggested != 127*gGiB || w.requested != 127*gGiB || w.reviewBtn.Disabled {
		t.Fatalf("suggested %d requested %d review %v", w.suggested, w.requested, w.reviewBtn.Disabled)
	}
	w.presets[1].OnClick()
	if w.requested != 150*gGiB || w.size.Value != "150" {
		t.Fatalf("+50 %d %q", w.requested, w.size.Value)
	}
	if len(w.hint.Children) == 0 {
		t.Fatal("no hint")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "drive-extend")
	w.doReview()
	q.drain(func() bool { return w.step == "review" })
	if r := api.last("review"); r == nil || r["letter"] != "D" || r["job"] != "j1" {
		t.Fatalf("review %v", r)
	}
	if w.apply.Disabled || !strings.Contains(w.apply.Text, "150 GiB") || len(w.steps.Children[0].Base().Children) < 2 {
		t.Fatalf("apply %v %q %d", w.apply.Disabled, w.apply.Text, len(w.steps.Children[0].Base().Children))
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "drive-extend-review")
	w.doApply()
	q.drain(func() bool { return w.step == "result" })
	if !done || !strings.Contains(w.status.Text, "confirmed") {
		t.Fatalf("result %v %q", done, w.status.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "drive-extend-result")
	w.close()
}
