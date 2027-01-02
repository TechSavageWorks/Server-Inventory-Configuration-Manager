package main

import (
	"bytes"
	"os"
	"testing"
)

// Holds with and without the tag packedpage.
func TestThePageComesOutWhole(t *testing.T) {
	want, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := pageHTML(); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%d bytes, want %d: %v", len(got), len(want), err)
	}
}
