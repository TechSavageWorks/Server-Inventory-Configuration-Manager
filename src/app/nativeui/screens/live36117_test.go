package screens

import (
	"encoding/json"
	"testing"
)

// What a screen says is true now (rule 601, 3.6.117).
func TestScreensSayWhatIsTrueNow(t *testing.T) {
	for body, want := range map[string]string{
		`{"state":"seeding","items":[{"unfinished":true,"status":"waiting"}]}`:                "Goes on by itself in a minute",
		`{"state":"seeding","activity":{"kind":"sync"},"items":[{"unfinished":true}]}`:        "",
		`{"state":"new","items":[{"status":"done"},{"unfinished":true,"status":"canceled"}]}`: "First copy stopped part way",
		`{"state":"new","items":[{}]}`: "Not copied yet",
	} {
		var j FfJob
		if err := json.Unmarshal([]byte(body), &j); err != nil {
			t.Fatal(err)
		}
		if got := ffHint(j, "FS02"); got != want {
			t.Errorf("%s: %q, want %q", body, got, want)
		}
	}

	off := false
	p := &PlanMore{ID: "p1"}
	p.Settings.FixUp = &off
	c := &acCtx{j: &Jobs{}, r: JobRow{Source: "hyperv"}, p: p, v: &PlanVMMore{}, name: "APP01", fixOff: true}
	if it := c.oldItem(); it == nil || !it.wait || it.text != "The old VM keeps its name until you mark the new VM as fixed up." {
		t.Error("no word on the old VM's name:", it)
	}
	p.Settings.KeepSourceName = true
	if it := c.oldItem(); it != nil {
		t.Error("the plan keeps the name:", it.text)
	}
	p.Settings.KeepSourceName = false
	c.fx = &FixupNow{VM: "APP01", State: "done"}
	if it := c.oldItem(); it != nil {
		t.Error("marked as fixed up:", it.text)
	}
}
