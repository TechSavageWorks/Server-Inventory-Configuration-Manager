//go:build windows

package screens

import (
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
	"serverinventory/src/app/nativeui/win32"
)

// measuringHost measures text with the window's own canvas.
type measuringHost struct {
	ui.Host
	canvas ui.Canvas
}

func (h measuringHost) Measurer() ui.Canvas { return h.canvas }

// What a repaint of Jobs with Plan settings over it costs on the window's own
// canvas. It only writes the times: they say where a slow animation comes from.
func TestPaintCost(t *testing.T) {
	was := ui.Motion
	defer func() { ui.Motion = was }()
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	for _, size := range []ui.Size{{W: 1366, H: 768}, {W: 1920, H: 1080}} {
		b, err := win32.NewBitmap(int(size.W), int(size.H), 1)
		if err != nil {
			t.Skip(err)
		}
		api := &plansAPI{fakeAPI{rows: sampleRows()}}
		j := NewJobs(api)
		q := make(uiThread, 64)
		j.Post = q.post
		u := ui.NewUI(ui.Light, measuringHost{nativeuitest.NewHost(), b.Canvas()}, j)
		u.Resize(size)
		j.load()
		q.drain(func() bool { return len(j.keys) == 5 })
		paint := func() { b.Paint(func(c ui.Canvas) { u.Frame(c, true) }) }
		cost := func(what string, n int, f func()) {
			f()
			from := time.Now()
			for i := 0; i < n; i++ {
				f()
			}
			t.Logf("%vx%v %s: %v", size.W, size.H, what, (time.Since(from) / time.Duration(n)).Round(100*time.Microsecond))
		}
		cost("page layout", 20, u.Layout)
		cost("page frame", 20, paint)
		from := time.Now()
		s := j.openPlanSettings()
		t.Logf("%vx%v open Plan settings: %v", size.W, size.H, time.Since(from))
		q.drain(func() bool { return s.loaded })
		from = time.Now()
		paint()
		t.Logf("%vx%v first frame with the drawer: %v", size.W, size.H, time.Since(from))
		cost("drawer and page layout", 20, u.Layout)
		cost("drawer and page frame", 20, paint)
		s.Close()
		b.Close()
	}
}
