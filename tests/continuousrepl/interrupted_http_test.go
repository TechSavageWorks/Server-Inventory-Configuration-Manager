package continuousrepl_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Send one interrupted group three times through a private loopback
// connection. First close the response one byte short of its announced
// size, after applying the complete group. Even a valid receipt in the
// partial response must not free anything. Then cancel and Pause while
// returning the same reply. Reopen both endpoints before final delivery.
func interruptLedgerGroup(t *testing.T, m member, last bool, pause func()) ([]byte, uint64) {
	t.Helper()
	const limit = 64 << 10
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var group []cr.Record
		data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
		if err != nil || len(data) > limit || r.Method != http.MethodPost || json.Unmarshal(data, &group) != nil || len(group) < 1 || len(group) > 4 {
			http.Error(w, "unexpected fixture request", http.StatusBadRequest)
			return
		}
		ack, err := m.target.ApplyGroup(group)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		raw, err := ack.MarshalBinary()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if r.URL.Path == "/short" {
			w.Header().Set("Content-Length", strconv.Itoa(len(raw)+1))
		}
		w.Write(raw)
	}))
	defer srv.Close()
	var request, proof []byte
	var charge uint64
	for i, want := range []error{io.ErrUnexpectedEOF, context.Canceled, cr.ErrPaused} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var confirmed, priorBytes uint64
		stats, err := m.source.DrainGroupsPaced(ctx, ledgerRate, func(ctx context.Context, g []cr.Record) ([]byte, error) {
			// Alternate between a receiver missing later data and one
			// that already has every byte but lacks local confirmation.
			final := m.witness.Tip.Cursor - m.witness.Tip.Stream.Seed.Cursor
			if i == 0 && last && g[len(g)-1].Sequence != final {
				ack, err := m.target.ApplyGroup(g)
				check(t, err)
				confirmed += uint64(len(g))
				for _, r := range g {
					priorBytes += uint64(len(r.Payload))
				}
				return ack.MarshalBinary()
			}
			data, err := json.Marshal(g)
			check(t, err)
			if len(data) > limit {
				t.Fatal("group exceeds fixture budget")
			}
			if i == 0 {
				request = data
				for _, r := range g {
					charge += uint64(len(r.Payload))
				}
			} else if !bytes.Equal(request, data) {
				t.Fatal("changed interrupted request")
			}
			path := "/reply"
			if i == 0 {
				path = "/short"
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+path, bytes.NewReader(data))
			check(t, err)
			res, err := srv.Client().Do(req)
			check(t, err)
			defer res.Body.Close()
			raw, readErr := io.ReadAll(io.LimitReader(res.Body, 1024))
			if res.StatusCode != http.StatusOK {
				t.Fatalf("fixture status %d: %s", res.StatusCode, raw)
			}
			_, err = g[len(g)-1].VerifyReply(raw)
			check(t, err)
			if i == 0 {
				proof = bytes.Clone(raw)
				if !errors.Is(readErr, io.ErrUnexpectedEOF) {
					t.Fatalf("response was not interrupted: %v", readErr)
				}
				return raw, readErr
			}
			check(t, readErr)
			if !bytes.Equal(raw, proof) {
				t.Fatal("changed cumulative reply")
			}
			if i == 1 {
				cancel()
			} else {
				pause()
			}
			return raw, nil
		})
		cancel()
		if !errors.Is(err, want) || charge == 0 || stats.AttemptedBytes != charge+priorBytes ||
			stats.ConfirmedBytes != priorBytes || stats.ConfirmedRecords != confirmed || stats.InitialBacklog != stats.FinalBacklog+confirmed {
			t.Fatalf("interruption %d: %+v, %v", i, stats, err)
		}
	}
	return proof, charge
}
