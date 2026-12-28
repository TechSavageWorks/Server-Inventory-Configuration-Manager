package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type replLayoutPlatform struct {
	*replFakePlatform
	reads int32
}

func (p *replLayoutPlatform) ListDisks() ([]replDiskInfo, error) {
	atomic.AddInt32(&p.reads, 1)
	return []replDiskInfo{{ID: "0", System: true, Size: 1 << 40, Serial: "disk-0", Identity: "table", Volumes: []replVolumeInfo{{Name: "os", Mounts: []string{`C:\`}, FileSystem: "NTFS", Length: 1 << 39, Kind: "simple"}}}}, nil
}

func TestEditorLayoutSkipsUsageButPreservesFullDiskReport(t *testing.T) {
	p := &replLayoutPlatform{replFakePlatform: &replFakePlatform{}}
	agent, err := newReplAgent(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	var metrics int32
	agent.spaceFree = func(string) (uint64, uint64, bool) { atomic.AddInt32(&metrics, 1); return 100, 500, true }
	agent.shadowStorage = func([]string) map[string]int64 { atomic.AddInt32(&metrics, 1); return map[string]int64{`C:\`: 150} }
	key := replNewAgentKey()
	cert, thumb, err := replAgentCertificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv, err := startReplAgentServer("127.0.0.1:0", agent, replAgentConfig{KeyHash: replKeyHash(key)}, cert, thumb, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	addr := "127.0.0.1:" + strconv.Itoa(srv.Port())
	client, err := newReplAgentClient(addr, thumb, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	disks, err := client.DiskLayout(ctx)
	if err != nil || len(disks) != 1 || len(disks[0].Volumes) != 1 {
		t.Fatalf("layout %+v %v", disks, err)
	}
	d, v := disks[0], disks[0].Volumes[0]
	if !d.System || d.ID != "0" || d.Size != 1<<40 || d.Serial != "disk-0" || d.Identity != "table" || v.Kind != "simple" || v.FileSystem != "NTFS" || v.Mounts[0] != `C:\` || v.Used != 0 || v.ShadowStorageBytes != 0 || atomic.LoadInt32(&metrics) != 0 {
		t.Fatalf("incomplete layout or expensive probes %+v", d)
	}
	full, err := client.Disks(ctx)
	if err != nil || len(full) != 1 || len(full[0].Volumes) != 1 || full[0].Volumes[0].Used != 400 || full[0].Volumes[0].ShadowStorageBytes != 150 || atomic.LoadInt32(&metrics) != 2 {
		t.Fatalf("lost volume usage %+v %v", full, err)
	}
	if client.client.Timeout != 30*time.Second || client.client.Transport.(*http.Transport).ResponseHeaderTimeout != 30*time.Second {
		t.Fatal("changed ordinary request deadlines")
	}
	bad, err := newReplAgentClient(addr, thumb, replNewAgentKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bad.DiskLayout(ctx); err == nil {
		t.Fatal("unauthorized layout request accepted")
	}
}

func TestEditorLayoutAllowsSlowOlderAgentAndCancels(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	var calls int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != replAgentPath+"disks" || r.URL.Query().Get("layout") != "1" {
			http.Error(w, "wrong request", 400)
			return
		}
		if atomic.AddInt32(&calls, 1) == 1 {
			// An older agent ignores the switch and replies with volume data.
			time.Sleep(60 * time.Millisecond)
			_, _ = w.Write([]byte(`{"disks":[{"id":"0","volumes":[{"used":9}]}]}`))
			return
		}
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer srv.Close()
	c := srv.Client()
	c.Timeout = 10 * time.Millisecond
	c.Transport.(*http.Transport).ResponseHeaderTimeout = 10 * time.Millisecond
	client := &replAgentClient{address: strings.TrimPrefix(srv.URL, "https://"), client: c, key: "fixture"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	answer, err := client.DiskLayout(ctx)
	if err != nil || len(answer) != 1 || answer[0].Volumes[0].Used != 9 {
		t.Fatalf("old agent %+v %v", answer, err)
	}
	done := make(chan error, 1)
	go func() { _, e := client.DiskLayout(ctx); done <- e }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("no second read")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("client ignored cancellation")
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("agent request still open")
	}
}

func TestEditorLayoutFileOnlySaveDoesNotProbePhysicalDisks(t *testing.T) {
	p := &replLayoutPlatform{replFakePlatform: &replFakePlatform{}}
	agent, err := newReplAgent(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := startVMReceiver("127.0.0.1:0", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Stop()
	spec := replTestSpec(receiver)
	spec.FilesOnly = true
	spec.Disks = nil
	job, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	spec.ID = job.Spec.ID
	spec.IntervalMinutes = 8
	if _, err := agent.SaveJob(spec); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&p.reads) != 0 {
		t.Fatal("file-only save waited for devices")
	}
	spec.FilesOnly = false
	spec.Disks = []replDiskMap{{Source: "0", Target: "app-disk.vhdx", Serial: "other-serial"}}
	if _, err := agent.SaveJob(spec); err == nil || atomic.LoadInt32(&p.reads) != 1 {
		t.Fatal("block mapping did not retain disk identity checks")
	}
}
