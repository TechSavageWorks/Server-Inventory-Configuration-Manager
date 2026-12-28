//go:build windows

package main

import (
	"os"
	"testing"
)

func TestDNSRecordFilesNeverOverwriteAnotherJobs(t *testing.T) {
	folder := t.TempDir()
	a, err := jdNewRecordFile(folder, "APP01", "agent-a", "job1", []byte("a"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := jdNewRecordFile(folder, "APP01", "agent-b", "job1", []byte("b"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := jdNewRecordFile(folder, "APP01", "agent-a", "job1", []byte("c"))
	if err != nil {
		t.Fatal(err)
	}
	if a == b || a == c || b == c {
		t.Fatalf("names collide: %s %s %s", a, b, c)
	}
	if data, _ := os.ReadFile(a); string(data) != "a" {
		t.Fatalf("first record was overwritten: %q", data)
	}
}
