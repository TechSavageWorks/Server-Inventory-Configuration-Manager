package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// blockingReader hands out its first chunk, then waits until released, like
// a large file whose chunks all match being hashed on the agent.
type blockingReader struct {
	first   []byte
	release chan struct{}
}

func (r *blockingReader) Read(p []byte) (int, error) {
	if len(r.first) > 0 {
		n := copy(p, r.first)
		r.first = r.first[n:]
		return n, nil
	}
	<-r.release
	return 0, io.EOF
}

func TestSnapFileHeadersArriveBeforeTheFileIsRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		replSnapStream(w, &blockingReader{release: release}, info, nil, true)
	}))
	// Release the reader before the server waits for its handler to end.
	defer server.Close()
	defer close(release)
	client := &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 2 * time.Second}}
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("headers did not arrive while the file was still being read: %v", err)
	}
	response.Body.Close()
	if response.Header.Get("X-Snap-Size") != "1" {
		t.Fatalf("size header = %q", response.Header.Get("X-Snap-Size"))
	}
}
