//go:build windows

package win32

import (
	"fmt"
	"os"
	"strings"
	"time"

	"serverinventory/src/app/nativeui"
)

// TraceEnv names a file the window writes its own times to: every click, every
// drawing and every message that held the window up. It is off unless somebody
// who looks for a slow spot sets it, and holds no text of the window.
const TraceEnv = "SIMM_NATIVE_TRACE"

// traceSlow is how long a message may hold the window before it is written.
const traceSlow = 4 * time.Millisecond

type tracer struct {
	file *os.File
	from time.Time
}

func newTracer(path string) *tracer {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	f, err := os.Create(path)
	if err != nil {
		return nil
	}
	t := &tracer{file: f, from: time.Now()}
	t.say("start %s", t.from.Format("15:04:05.000"))
	return t
}

// say writes one line with the milliseconds since the start.
func (t *tracer) say(format string, v ...any) {
	if t == nil {
		return
	}
	fmt.Fprintf(t.file, "%9.1f  "+format+"\n", append([]any{float64(time.Since(t.from).Microseconds()) / 1000}, v...)...)
}

func traceMS(d time.Duration) string {
	return fmt.Sprintf("%.1f ms", float64(d.Microseconds())/1000)
}

// message times one window message.
func (t *tracer) message(m uint32, from time.Time) {
	took := time.Since(from)
	switch m {
	case wmPaint: // onPaint writes its own line
		return
	case wmLButtonDown, wmLButtonUp:
	default:
		if took < traceSlow {
			return
		}
	}
	name := map[uint32]string{wmLButtonDown: "press", wmLButtonUp: "release", wmTimer: "timer", wmApp: "work handed to the window", wmGetObject: "automation root", wmMouseMove: "pointer", wmKeyDown: "key"}[m]
	if name == "" {
		name = fmt.Sprintf("message 0x%04x", m)
	}
	t.say("%s: %s", name, traceMS(took))
}

// traceStep says that a drawing was a step of an opening animation, or why
// this window shows none.
func (w *Window) traceStep() string {
	if w.trace == nil {
		return ""
	}
	if w.UI.Animating() {
		return " (animation)"
	}
	if !nativeui.Motion.Allowed() {
		return " (no animations: " + nativeui.Motion.Setting + " " + nativeui.Motion.Reason() + ")"
	}
	return ""
}

// traceCost says where a drawing's time went.
func (w *Window) traceCost() string {
	if w.trace == nil {
		return ""
	}
	k := w.UI.Cost
	return fmt.Sprintf(" [layout %s, compared %s, drawn %s, %d steps]", traceMS(k.Layout), traceMS(k.Note), traceMS(k.Draw), k.Steps)
}
