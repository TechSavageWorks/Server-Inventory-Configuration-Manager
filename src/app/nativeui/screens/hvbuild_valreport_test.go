package screens

import (
	"context"
	"io"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/htmlview"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// hbValAPI serves a fictional validation report (HV-HOST names, as the
// app's own hvbuild_validation_test.go fixture).
type hbValAPI struct{ *hbAPI }

const hbValReportHTML = `<html><head><title>Failover Cluster Validation Report</title></head><body>
<h1>Failover Cluster Validation Report</h1>
<table class="summary">
<tr><th>Name</th><th>Result</th></tr>
<tr><td><a href="#t1">Validate Active Directory Configuration</a></td><td><div class="success">Success</div></td></tr>
<tr><td><a href="#t2">Validate Software Update Levels</a></td><td><div class="warn">Warning</div></td></tr>
<tr><td><a href="#t3">Validate Hyper-V Processor Compatibility</a></td><td><div class="error">Failed</div></td></tr>
</table>
<a name="t1"></a><h2>Validate Active Directory Configuration</h2><div class="success">The nodes are in the same domain.</div>
<a name="t2"></a><h2>Validate Software Update Levels</h2>
<div class="warn">Node HV-HOST01 is waiting for a reboot to finish installing updates: KB5127690.</div>
<a name="t3"></a><h2>Validate Hyper-V Processor Compatibility</h2>
<div class="error">The processor of node HV-HOST03 has lower capabilities than the cluster.</div>
</body></html>`

func (a hbValAPI) Stream(_ context.Context, method, path string, _ any) (io.ReadCloser, error) {
	if method != "GET" || path != "/api/hvbuild/validationreport" {
		return nil, context.Canceled
	}
	return io.NopCloser(strings.NewReader(hbValReportHTML)), nil
}

// TestHvBuildValidationReport: Open its section reads the report natively
// and opens it on the test's section; Open full report opens the file.
func TestHvBuildValidationReport(t *testing.T) {
	h, api, u, q := newHbTest(t, "")
	h.api = hbValAPI{api}
	w := h.openValReport("t3", "Validate Hyper-V Processor Compatibility")
	if w == nil {
		t.Fatal("no window")
	}
	q.drain(func() bool { return w.reader != nil })
	r := w.reader
	u.Resize(ui.Size{W: 1366, H: 900})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "hvbuild-validation-report")
	at := func(v *htmlview.View, name string) float64 {
		for _, e := range v.Doc.Body.All("h2") {
			if e.TextContent() == name {
				b, ok := v.Rect(e)
				if !ok {
					t.Fatal("not shown", name)
				}
				return b.Y - v.Bounds.Y
			}
		}
		t.Fatal("no heading", name)
		return 0
	}
	if y := at(r, "Validate Hyper-V Processor Compatibility"); y < 0 || y > r.Bounds.H {
		t.Fatal("the test's section is at", y)
	}
	// Without a section it opens at the start.
	w2 := h.openValReport("", "")
	if !w.closed {
		t.Fatal("old window still open")
	}
	q.drain(func() bool { return w2.reader != nil })
	if y := w2.reader.Doc.Root.ScrollTop(); y != 0 {
		t.Fatal("opened at", y)
	}
	var full *ui.Button
	for _, o := range u.Overlays() {
		ui.Walk(o.Widget, func(x ui.Widget) bool {
			if b, ok := x.(*ui.Button); ok && b.Text == "Open full report" {
				full = b
			}
			return true
		})
	}
	full.OnClick()
	q.drain(func() bool { return api.last("/api/open") != nil })
	if p := api.last("/api/open"); p["kind"] != "hvbuildreport" {
		t.Fatal(p)
	}
	// An anchor not in the report falls back to the test's name.
	if r.Follow("nope") || !r.FindHeading("Validate Software Update Levels") {
		t.Fatal("test name fallback")
	}
}
