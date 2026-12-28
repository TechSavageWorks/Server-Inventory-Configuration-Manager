package main

import (
	"os"
	"strings"
	"testing"
)

func TestDropZeroTimeMembersLeavesUnsetTimesOut(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"a":"0001-01-01T00:00:00Z"}`, `{}`},
		{`{"a":"0001-01-01T00:00:00Z","b":1}`, `{"b":1}`},
		{`{"b":1,"a":"0001-01-01T00:00:00Z"}`, `{"b":1}`},
		{`{"b":1,"a":"0001-01-01T00:00:00Z","c":[1,2]}`, `{"b":1,"c":[1,2]}`},
		// Nested objects are cleaned too; array elements keep their places.
		{`{"x":{"cutOver":"0001-01-01T00:00:00Z","name":"vm1"},"list":["0001-01-01T00:00:00Z",{"at":"0001-01-01T00:00:00Z"}]}`,
			`{"x":{"name":"vm1"},"list":["0001-01-01T00:00:00Z",{}]}`},
		// Real times, strings that only mention the zero time, and escaped
		// quotes are left alone.
		{`{"a":"2026-12-21T10:00:00Z","n":"0001-01-01T00:00:00Z is zero","q":"say \"0001-01-01T00:00:00Z\"","z":"0001-01-01T00:00:00Z"}`,
			`{"a":"2026-12-21T10:00:00Z","n":"0001-01-01T00:00:00Z is zero","q":"say \"0001-01-01T00:00:00Z\""}`},
		// A key named like the zero time is a key, not a value.
		{`{"0001-01-01T00:00:00Z":true}`, `{"0001-01-01T00:00:00Z":true}`},
		{`[1,true,null,-2.5e3,"s"]`, `[1,true,null,-2.5e3,"s"]`},
		{"{\"a\":\"0001-01-01T00:00:00Z\"}\n", "{}\n"},
	}
	for _, c := range cases {
		if got := string(dropZeroTimeMembers([]byte(c.in))); got != c.want {
			t.Errorf("dropZeroTimeMembers(%s)\n got %s\nwant %s", c.in, got, c.want)
		}
	}
	// Anything it cannot follow comes back exactly as it was.
	for _, bad := range []string{`{"a":"0001-01-01T00:00:00Z"`, `{"a" "0001-01-01T00:00:00Z"}`, `{"a":"0001-01-01T00:00:00Z",`} {
		if got := string(dropZeroTimeMembers([]byte(bad))); got != bad {
			t.Errorf("broken input %q came back as %q", bad, got)
		}
	}
}

// The page decides "cut over" for a platform VM only from a real time, also
// when an older build still sends 0001-01-01.
func TestPagePlatformCutOverChecksNeedARealTime(t *testing.T) {
	raw, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	if !strings.Contains(page, "function vmMadeCutOver(m){return !!(m&&timeDate(m.cutOver));}") {
		t.Fatal("vmMadeCutOver is missing or no longer tests for a real time")
	}
	for _, bare := range []string{"made.cutOver", "created.cutOver", "!m.cutOver"} {
		if strings.Contains(page, bare) {
			t.Errorf("index.html still tests %q as a truth value; use vmMadeCutOver", bare)
		}
	}
	if n := strings.Count(page, "vmMadeCutOver("); n < 9 {
		t.Errorf("vmMadeCutOver used %d times, want the 8 platform checks plus its definition", n)
	}
}
