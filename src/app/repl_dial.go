package main

import (
	"context"
	"net"
	"time"
)

// replDialAny connects to a server whose name has more than one address
// (rule 378). After a move, DNS often still lists an address nothing uses
// any more. Go tries addresses one after another and waits for each, so
// every request of the lab's rollback window took about 25 seconds. Here the
// next address starts after a short wait, or at once when one fails, and the
// first that connects is used. An address earlier in the list still wins
// when it answers in time.
func replDialAny(dial func(ctx context.Context, network, address string) (net.Conn, error), lookup func(ctx context.Context, host string) ([]net.IPAddr, error), stagger time.Duration) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || net.ParseIP(host) != nil {
			return dial(ctx, network, address)
		}
		ips, err := lookup(ctx, host)
		if err != nil || len(ips) < 2 {
			return dial(ctx, network, address)
		}
		type result struct {
			conn net.Conn
			err  error
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		results := make(chan result, len(ips))
		started, ended := 0, 0
		start := func() {
			target := net.JoinHostPort(ips[started].String(), port)
			started++
			go func() {
				conn, err := dial(ctx, network, target)
				results <- result{conn, err}
			}()
		}
		start()
		timer := time.NewTimer(stagger)
		defer timer.Stop()
		var first error
		for {
			select {
			case <-timer.C:
				if started < len(ips) {
					start()
					timer.Reset(stagger)
				}
			case r := <-results:
				ended++
				if r.err == nil {
					// The others are given up; one that connected anyway is closed.
					go func(left int) {
						for ; left > 0; left-- {
							if late := <-results; late.conn != nil {
								late.conn.Close()
							}
						}
					}(started - ended)
					return r.conn, nil
				}
				if first == nil {
					first = r.err
				}
				if started < len(ips) {
					start()
				} else if ended == started {
					return nil, first
				}
			}
		}
	}
}
