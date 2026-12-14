package main

import "testing"

func TestCopyHeldCountsOnlyDataChunks(t *testing.T) {
	st := &vmCopyState{Size: 10*4 - 1, ChunkSize: 4, Hashes: []string{"a", "", vmCopyZeroHash, "b", "", "", "", "", "", "c"}}
	held, covered := vmCopyHeld(st)
	if covered != 4 {
		t.Fatalf("covered %d, want 4", covered)
	}
	// a and b are whole chunks, c is the last chunk cut to 3 bytes.
	if held != 4+4+3 {
		t.Fatalf("held %d, want 11", held)
	}
}
