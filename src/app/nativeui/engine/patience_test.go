package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A slow server's answer is waited for, whatever limit the screen set; only
// closing the screen (cancel) ends an action early, and a read has the
// page's own limit.
func TestClientWaitsForSlowAnswers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(150 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "t")
	if c.http.Timeout != 0 {
		t.Fatalf("the client gives up by itself after %v", c.http.Timeout)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		var out struct{ OK bool }
		if err := c.Do(ctx, method, "/api/x", nil, &out); err != nil || !out.OK {
			t.Errorf("%s gave up: %v", method, err)
		}
		cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if err := c.Post(ctx, "/api/x", nil, nil); err == nil {
		t.Error("a canceled action must end")
	}
	was := readLimit
	defer func() { readLimit = was }()
	readLimit = 30 * time.Millisecond
	if err := c.Get(context.Background(), "/api/x", nil); err == nil {
		t.Error("a read must end at the page's limit")
	}
	if err := c.Post(context.Background(), "/api/x", nil, nil); err != nil {
		t.Errorf("an action has no limit: %v", err)
	}
}
