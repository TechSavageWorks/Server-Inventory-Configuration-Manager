package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSpaceReserveStaysWithinItsBounds(t *testing.T) {
	gb := uint64(1 << 30)
	cases := []struct{ total, want uint64 }{
		{465 * gb, 465 * gb / 50},
		{100 * gb, 4 * gb},
		{4 * 1024 * gb, 20 * gb},
		{6 * gb, 3 * gb},
	}
	for _, c := range cases {
		if got := spaceReserve(c.total); got != c.want {
			t.Fatalf("reserve of %d GB is %d, want %d", c.total/gb, got, c.want)
		}
	}
	if !spaceLow(14<<20, 465*gb) || spaceLow(50*gb, 465*gb) {
		t.Fatal("spaceLow does not follow the reserve")
	}
	if text := spaceLowText("C:", 14<<20, 465*gb); !strings.Contains(text, "almost full") {
		t.Fatalf("plain text missing: %s", text)
	}
}

func TestReceiverWaitsInsteadOfFillingTheDrive(t *testing.T) {
	var free atomic.Uint64
	free.Store(1 << 20)
	total := uint64(100 << 30)
	receiver, err := startVMReceiverWith("127.0.0.1:0", vmReceiverConfig{
		Folder: t.TempDir(),
		Space:  func() (uint64, uint64, bool) { return free.Load(), total, true },
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Stop()
	address := "127.0.0.1:" + strconv.Itoa(receiver.Port())
	sink, err := newVMRemoteSink(context.Background(), address, receiver.Thumbprint(), receiver.Code(), "app01-disk0.vhdx")
	if err != nil {
		t.Fatal(err)
	}
	data := vmTestDiskBytes(40 << 20)
	_, err = vmCopyTo(context.Background(), &vmBytesSource{data: data, name: "disk0"}, sink, vmCopyOptions{ChunkSize: 1 << 20})
	if err == nil || !errors.Is(err, errVMReceiverFull) || !replReceiverFull(err) {
		t.Fatalf("a full drive gave %v, want the receiver-full error", err)
	}
	if !replReceiverFull(errors.New("agent said: " + errVMReceiverFull.Error() + " (2 GB free)")) {
		t.Fatal("the agent's text form is not recognised")
	}
}
