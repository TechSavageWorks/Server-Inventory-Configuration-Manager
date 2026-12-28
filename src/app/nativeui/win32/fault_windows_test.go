package win32

import "testing"

func TestAFaultInAScreenDoesNotEndTheProgram(t *testing.T) {
	var got any
	w := &Window{opts: Options{OnFault: func(f any, stack []byte) {
		got = f
		if len(stack) == 0 {
			t.Error("no stack")
		}
	}}}
	boom := func() { panic("boom") }

	// Before the first paint it still ends the program, so an update that
	// can't open is rolled back.
	func() {
		defer func() {
			if recover() == nil {
				t.Error("a fault before the first paint was hidden")
			}
		}()
		w.guarded(boom)
	}()
	if got != nil {
		t.Errorf("reported %v before the first paint", got)
	}

	w.painted = true
	w.guarded(boom)
	if got != "boom" {
		t.Errorf("reported %v", got)
	}
}
