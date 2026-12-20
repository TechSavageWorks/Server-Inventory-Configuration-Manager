package main

import "testing"

// Rule 337: cutover rehearsal run 1 of 3.6.21. Prepare made the boot entry
// and wrote its result, and the application could not read it.

func TestBHParseResultReadsTheResultObject(t *testing.T) {
	r, err := bhParseResult([]byte("\ufeff{\"ok\":true,\"entry\":\"{8dc20341-fc2b-11f1-8fed-00155d010619}\",\"drivers\":1}"))
	if err != nil || !r.OK || r.Entry == "" || r.Drivers != 1 {
		t.Fatalf("a plain result must be read: %+v %v", r, err)
	}
}

func TestBHParseResultTakesTheLastObjectOfAnArray(t *testing.T) {
	// Stray pipeline output before the result object.
	data := []byte(`["True", 3, {"ok":true,"step":"done","entry":"{8dc20341-fc2b-11f1-8fed-00155d010619}","drivers":1}]`)
	r, err := bhParseResult(data)
	if err != nil || !r.OK || r.Step != "done" || r.Entry == "" {
		t.Fatalf("the result object at the end of an array must be read: %+v %v", r, err)
	}
}

func TestBHParseResultRefusesWhatIsNotAResult(t *testing.T) {
	for _, data := range []string{``, `not json`, `["a", 1]`, `[{"x":1}]`, `{"ok":"yes"}`} {
		if _, err := bhParseResult([]byte(data)); err == nil {
			t.Errorf("%q must not read as a result", data)
		}
	}
}
