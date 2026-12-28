package main

import (
	"context"
	"net"
	"strings"
	"testing"
)

// An address another server uses is refused before the plan is saved (lab,
// 2026-12-27, rule 500).
func TestDCSpareAddressInUseIsFound(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	name := func(context.Context, string) string { return "srv9.example.com" }
	got := dcReadSpare(context.Background(), "127.0.0.1", []string{port}, nil, name)
	if !strings.Contains(got.taken(), "127.0.0.1 is in use") || !strings.Contains(got.taken(), "srv9.example.com") {
		t.Fatalf("%+v %q", got, got.taken())
	}
	// Only its network card answers.
	if got = dcReadSpare(context.Background(), "192.0.2.9", nil, func(string) bool { return true }, nil); got.taken() == "" {
		t.Fatalf("%+v", got)
	}
	// A DNS record alone does not make it used.
	if got = dcReadSpare(context.Background(), "192.0.2.9", nil, func(string) bool { return false }, name); got.taken() != "" || got.Name == "" {
		t.Fatalf("%+v", got)
	}
}
