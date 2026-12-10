package main

import "testing"

func TestSaveTextFileNameIsSafe(t *testing.T) {
	cases := map[string]string{"": "Log.log", "  ": "Log.log", "Log of APP01 on HV01": "Log of APP01 on HV01.log", "a/b:c": "a_b_c.log"}
	for in, want := range cases {
		if got := saveTextFileName(in); got != want {
			t.Errorf("saveTextFileName(%q) = %q, want %q", in, got, want)
		}
	}
}
