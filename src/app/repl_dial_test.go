package main

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestADeadAddressDoesNotHoldUpTheOthers(t *testing.T) {
	two := func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.1")}, {IP: net.ParseIP("192.0.2.2")}}, nil
	}
	gaveUp := make(chan bool, 1)
	dial := func(ctx context.Context, _, address string) (net.Conn, error) {
		if strings.HasPrefix(address, "192.0.2.1:") {
			<-ctx.Done() // nothing answers there
			gaveUp <- true
			return nil, ctx.Err()
		}
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}
	began := time.Now()
	conn, err := replDialAny(dial, two, 50*time.Millisecond)(context.Background(), "tcp", "oak.lab.example:44390")
	if err != nil || time.Since(began) > 5*time.Second {
		t.Fatal(err, time.Since(began))
	}
	conn.Close()
	select {
	case <-gaveUp:
	case <-time.After(5 * time.Second):
		t.Fatal("the other try goes on")
	}

	// The first address wins when it answers, so the choice stays the same.
	tried := make(chan string, 4)
	dial = func(_ context.Context, _, address string) (net.Conn, error) {
		tried <- address
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}
	if conn, err = replDialAny(dial, two, time.Minute)(context.Background(), "tcp", "oak.lab.example:44390"); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if len(tried) != 1 || <-tried != "192.0.2.1:44390" {
		t.Fatal("the first address was not used alone")
	}

	// When all fail, the first error is the answer, without waiting.
	dial = func(_ context.Context, _, address string) (net.Conn, error) {
		return nil, errors.New("refused by " + address)
	}
	if _, err = replDialAny(dial, two, time.Minute)(context.Background(), "tcp", "oak.lab.example:44390"); err == nil || !strings.Contains(err.Error(), "192.0.2.1") {
		t.Fatal(err)
	}
}
