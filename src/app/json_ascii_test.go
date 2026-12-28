package main

import (
	"encoding/json"
	"testing"
)

func TestJSONForPowerShellIsPlainASCII(t *testing.T) {
	want := `Prüfung "日本" 😀 plain\path`
	data, _ := json.Marshal(want)
	data = jsonASCII(data)
	for _, b := range data {
		if b >= 0x80 {
			t.Fatalf("not ASCII: %s", data)
		}
	}
	var got string
	if err := json.Unmarshal(data, &got); err != nil || got != want {
		t.Fatalf("%q, %v", got, err)
	}
}
