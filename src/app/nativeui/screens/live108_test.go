package screens

import "testing"

// The Restore footer says which step is missing (rule 576).
func TestRestoreFooterSaysWhatIsMissing(t *testing.T) {
	r, _, _, _ := newRsTest(t, `{"status":"idle"}`, `{"status":"idle"}`)
	want := func(text string) {
		t.Helper()
		if r.selSummary.Text != text {
			t.Fatalf("%q, not %q", r.selSummary.Text, text)
		}
	}
	want("No items selected.")
	r.setCat("accounts", true)
	want("Choose a package to use what you ticked.")
	r.localPath = `D:\Package`
	r.render()
	want("Check the package again to use what you ticked.")
	r.setFrom(true)
	want("No items selected.")
	r.setFrom(false)
	want("Check the package again to use what you ticked.")
	r.setCat("accounts", false)
	want("No items selected.")
}
