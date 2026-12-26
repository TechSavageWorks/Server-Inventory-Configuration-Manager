//go:build simm_repl_lab

package main

// This file is excluded from ordinary test builds and every application
// build. The operator supplies the same fresh lab-only code over stdin on
// both consoles. Only the public certificate fingerprint is displayed.
import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"
)

const labPort = 49591

var (
	labRole        = flag.String("lab-role", "", "Disposable guest role (source or target)")
	labSender      = flag.String("lab-source", "", "Private IPv4 address of the source guest")
	labDestination = flag.String("lab-target", "", "Private IPv4 address of the target guest")
	labPin         = flag.String("lab-pin", "", "Public SHA-256 fingerprint printed by the target")
)

func TestContinuousReplicationGuestLab(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if os.Getenv(processChild) == "sender" {
		if err := labChild(ctx, true); err != nil {
			t.Fatal(err)
		}
		return
	}
	if *labRole == "" && *labSender == "" && *labDestination == "" && *labPin == "" {
		t.Skip("two disposable Windows guests required")
	}
	src, dst, code := labGuestSettings(t)
	var evidence string
	var err error
	if *labRole == "source" {
		peer := labPeer{testPeer{labPort, *labPin, code, false}, dst.String()}
		evidence, err = labSource(ctx, t.TempDir(), t.Name(), peer)
	} else {
		ln, identity := labListen(t, dst, code)
		evidence, err = labTarget(ctx, t.TempDir(), ln, src, identity)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Log(*labRole, evidence)
}

func labGuestSettings(t *testing.T) (netip.Addr, netip.Addr, string) {
	t.Helper()
	src, dst, err := labAddresses(*labSender, *labDestination)
	if err != nil {
		t.Fatal(err)
	}
	validTarget := *labRole == "target" && *labPin == ""
	validSource := *labRole == "source" && vmNormalizeThumbprint(*labPin) != ""
	if !validTarget && !validSource {
		t.Fatal("specify target without a pin or source with the target fingerprint")
	}
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal("pairing input must be piped")
	}
	code, err := labReadCode(os.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	return src, dst, code
}

func labListen(t *testing.T, dst netip.Addr, code string) (net.Listener, *vmReceiverIdentity) {
	t.Helper()
	identity, err := vmNewReceiverIdentity("synthetic-test")
	if err != nil {
		t.Fatal(err)
	}
	identity.Code = code
	ln, err := net.ListenTCP("tcp4", net.TCPAddrFromAddrPort(netip.AddrPortFrom(dst, labPort)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	fmt.Println("Lab target fingerprint", identity.Thumbprint)
	return ln, identity
}
