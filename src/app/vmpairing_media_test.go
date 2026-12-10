package main

import (
	"bytes"
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPairingMediaCarriesTheIdentityTheReceiverUses(t *testing.T) {
	identity, iso, err := vmNewPairing("APP01", []string{"192.0.2.10:44380", "not an address", "example.com:1"}, time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	start := bytes.Index(iso, []byte(`{`))
	end := bytes.LastIndex(iso, []byte(`}`))
	if start < 0 || end < start {
		t.Fatal("the ISO holds no pairing file")
	}
	parsed, file, err := vmParsePairing(iso[start : end+1])
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Thumbprint != identity.Thumbprint || parsed.Code != identity.Code {
		t.Fatalf("parsed %s %s, made %s %s", parsed.Thumbprint, parsed.Code, identity.Thumbprint, identity.Code)
	}
	if len(file.Consoles) != 1 || file.Consoles[0] != "192.0.2.10:44380" {
		t.Fatalf("consoles %v: only plain addresses with a port belong there", file.Consoles)
	}
	if file.Key != nil {
		t.Fatal("the parsed file kept the private key")
	}
	if !bytes.Contains(iso, []byte(vmPairingLabel)) {
		t.Fatal("no volume label")
	}

	// The receiver started with that identity answers only the pinned
	// thumbprint and code the plan holds.
	receiver, err := startVMReceiverWith("127.0.0.1:0", vmReceiverConfig{Folder: t.TempDir(), Identity: parsed}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Stop()
	board := newVMHelloBoard()
	if err := board.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer board.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go vmSayHello(ctx, []string{"127.0.0.1:" + strconv.Itoa(board.Port())}, parsed.Thumbprint, receiver.Port())

	wait, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	address, _, err := vmFindPairedReceiver(wait, board, nil, vmReceiverListDisks, identity.Thumbprint, identity.Code, 100*time.Millisecond, nil)
	if err != nil {
		t.Fatal(err)
	}
	if address != "127.0.0.1:"+strconv.Itoa(receiver.Port()) {
		t.Fatalf("address %s", address)
	}

	// A wrong code is never accepted, whatever the hello said.
	short, cancelShort := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancelShort()
	if _, _, err := vmFindPairedReceiver(short, board, nil, vmReceiverListDisks, identity.Thumbprint, "AAAAA-AAAAA-AAAAA-AAAAA", 200*time.Millisecond, nil); err == nil {
		t.Fatal("a wrong pairing code was accepted")
	}
}

func TestPairingHelloIsStrictAndTrustsNothing(t *testing.T) {
	thumb := vmNormalizeThumbprint(strings.Repeat("ab", 32))
	got, port, ok := vmParsePairHello(vmPairHello(thumb, 8443))
	if !ok || got != thumb || port != 8443 {
		t.Fatalf("round trip %v %s %d", ok, got, port)
	}
	for _, bad := range []string{"", "SIMM-HELLO/1 ", "SIMM-HELLO/1 zz 1", "SIMM-HELLO/1 " + strings.Repeat("ab", 32) + " 70000", "SIMM-FIND/1 abc", "SIMM-HELLO/1 " + strings.Repeat("ab", 32) + " 1 extra"} {
		if _, _, ok := vmParsePairHello([]byte(bad)); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
	board := newVMHelloBoard()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	board.now = func() time.Time { return now }
	board.Note(vmPairHello(thumb, 8443), net.ParseIP("192.0.2.20"))
	if address, ok := board.Address(thumb); !ok || address != "192.0.2.20:8443" {
		t.Fatalf("address %s %v", address, ok)
	}
	now = now.Add(vmPairHelloKeep + time.Second)
	if _, ok := board.Address(thumb); ok {
		t.Fatal("an old hello is still used")
	}
}

func TestOnlyPairingMediaNamesAreEverRemoved(t *testing.T) {
	name := vmPairingMediaName("APP 01/../x", "0123abcd")
	if !vmIsPairingMedia(name) || !vmIsPairingMedia("local:iso/"+name) {
		t.Fatalf("%s is not recognised", name)
	}
	for _, other := range []string{"receiver.iso", "local:iso/Windows.iso", "pairing-.iso", "pairing-x-nothex.iso", "pairing-x-0123abcd.iso.bak"} {
		if vmIsPairingMedia(other) {
			t.Fatalf("%s would be removed", other)
		}
	}
}
