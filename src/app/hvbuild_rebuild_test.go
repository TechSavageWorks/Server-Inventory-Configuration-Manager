package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func hvRebuildItemOf(t *testing.T, st hvRebuildStatus, id string) hvRebuildItem {
	t.Helper()
	for _, item := range st.Items {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("no item %s", id)
	return hvRebuildItem{}
}

func TestRebuildChecklistIsDoneWhenTheHostAnswersAsWindowsAndJoined(t *testing.T) {
	now := time.Date(2026, 12, 7, 22, 0, 0, 0, time.UTC)
	f := hvRebuildFacts{
		ESXi: "VMHOST003", Name: "HV-HOST03", Address: "192.0.2.34", Domain: "example.com",
		Windows: "Windows Server 2025 (10.0.26100)", VCenter: "vc.example.com", VCenterChecked: true,
		VMs:      hvRebuildMoved([]string{"MIGRATED - DO NOT POWER ON - APP01", "DB01"}, map[string]bool{}, map[string]bool{"db01": true}),
		VMsKnown: true, LayoutAt: now.Add(-time.Hour), CheckpointsRead: true,
		Read: &hvRebuildReadFacts{Computer: "HV-HOST03", Domain: "example.com", PartOfDomain: true, At: now},
	}
	st := hvRebuildJudge(f, nil, now)
	if !st.Windows {
		t.Fatal("the host answers as Windows")
	}
	for _, item := range st.Items {
		if item.State != hvRebuildDone {
			t.Fatalf("%s is %s: %s", item.ID, item.State, item.Evidence)
		}
	}
	if e := hvRebuildItemOf(t, st, hvRebuildVCenter).Evidence; !strings.Contains(e, "answers as Windows") {
		t.Fatalf("vCenter evidence: %s", e)
	}
}

func TestRebuildChecklistSaysWhatIsLeft(t *testing.T) {
	now := time.Now()
	f := hvRebuildFacts{
		ESXi: "esx2", Name: "HV-HOST04", Address: "192.0.2.40", Domain: "example.com",
		WindowsErr: "WinRM does not answer", VCenter: "vc", VCenterChecked: true, VCenterUp: true, VCenterLists: true, VCenterReadAt: now,
		VMs:      hvRebuildMoved([]string{"APP02", "migrated-app03"}, map[string]bool{"app02": true}, nil),
		VMsKnown: true, CheckpointsRead: true, CheckpointsLeft: []string{"SQL01"},
	}
	st := hvRebuildJudge(f, nil, now)
	want := map[string]string{hvRebuildMove: "APP02", hvRebuildLayout: "Not saved", hvRebuildCheckpoints: "SQL01", hvRebuildVCenter: "still listed", hvRebuildWindows: "does not answer", hvRebuildDomain: "Waits for Windows", hvRebuildRead: "Not read"}
	for id, text := range want {
		item := hvRebuildItemOf(t, st, id)
		if item.State != hvRebuildTodo || !strings.Contains(item.Evidence, text) {
			t.Fatalf("%s: %s %q, want todo with %q", id, item.State, item.Evidence, text)
		}
	}
	if strings.Contains(hvRebuildItemOf(t, st, hvRebuildMove).Evidence, "app03") {
		t.Fatal("an off VM labelled migrated counts as moved")
	}
	// A retired vCenter means the host is out of it.
	f.VCenterUp = false
	if hvRebuildItemOf(t, hvRebuildJudge(f, nil, now), hvRebuildVCenter).State != hvRebuildDone {
		t.Fatal("a vCenter that does not answer no longer holds the host")
	}
}

func TestRebuildChecklistDomainNeedsTheRightDomainAndName(t *testing.T) {
	now := time.Now()
	base := hvRebuildFacts{Name: "HV-HOST03", Domain: "matchc.example", Windows: "Windows"}
	for _, c := range []struct {
		read  hvRebuildReadFacts
		state string
		text  string
	}{
		{hvRebuildReadFacts{Computer: "WIN-ABC123", Domain: "WORKGROUP"}, hvRebuildTodo, "workgroup"},
		{hvRebuildReadFacts{Computer: "HV-HOST03", Domain: "other.example", PartOfDomain: true}, hvRebuildTodo, "not matchc.example"},
		{hvRebuildReadFacts{Computer: "WIN-ABC123", Domain: "matchc.example", PartOfDomain: true}, hvRebuildTodo, "not HV-HOST03"},
		{hvRebuildReadFacts{Computer: "hv-host03.matchc.example", Domain: "MATCHC", PartOfDomain: true}, hvRebuildDone, "Joined"},
	} {
		f := base
		read := c.read
		f.Read = &read
		item := hvRebuildItemOf(t, hvRebuildJudge(f, nil, now), hvRebuildDomain)
		if item.State != c.state || !strings.Contains(item.Evidence, c.text) {
			t.Fatalf("%+v: %s %q", c.read, item.State, item.Evidence)
		}
	}
}

func TestRebuildMarksAreKeptAndAReadThatDisagreesIsShown(t *testing.T) {
	marks := &hvRebuildMarks{path: filepath.Join(t.TempDir(), "HyperV-Build", "rebuild-marks.json")}
	at := time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)
	if err := marks.Set("Plan", "VMHOST003", hvRebuildLayout, &hvRebuildMark{By: `EXAMPLE\ops`, At: at, Note: "saved on paper"}); err != nil {
		t.Fatal(err)
	}
	if err := marks.Set("Plan", "VMHOST003", "nonsense", &hvRebuildMark{By: "x"}); err == nil {
		t.Fatal("an unknown item is refused")
	}
	if err := marks.Set("Plan", "VMHOST003", hvRebuildMove, &hvRebuildMark{Note: strings.Repeat("x", 301)}); err == nil {
		t.Fatal("a long note is refused")
	}
	got := marks.For("plan", "vmhost003")
	if got[hvRebuildLayout].By != `EXAMPLE\ops` {
		t.Fatalf("marks: %+v", got)
	}
	item := hvRebuildItemOf(t, hvRebuildJudge(hvRebuildFacts{}, got, at), hvRebuildLayout)
	if item.State != hvRebuildMarked || item.Mark == nil || !strings.Contains(item.Evidence, "saved on paper") || !strings.Contains(item.Conflict, "Not saved") {
		t.Fatalf("marked item: %+v", item)
	}
	// A read that agrees keeps the item done with the mark beside it.
	done := hvRebuildItemOf(t, hvRebuildJudge(hvRebuildFacts{LayoutAt: at}, got, at), hvRebuildLayout)
	if done.State != hvRebuildDone || done.Conflict != "" || done.Mark == nil {
		t.Fatalf("done item: %+v", done)
	}
	if err := marks.Set("Plan", "VMHOST003", hvRebuildLayout, nil); err != nil {
		t.Fatal(err)
	}
	if len(marks.For("Plan", "VMHOST003")) != 0 {
		t.Fatal("undo removes the mark")
	}
}

func TestWSManIdentifyAsksWithoutAnAccount(t *testing.T) {
	answer := ""
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("WSMANIDENTIFY") != "unauthenticated" || r.Header.Get("Authorization") != "" {
			t.Errorf("identify sends no account: %v", r.Header)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	old := wsmanIdentifyPort
	wsmanIdentifyPort = port
	defer func() { wsmanIdentifyPort = old }()
	ctx := context.Background()

	answer = `<s:Envelope><s:Body><wsmid:IdentifyResponse><wsmid:ProtocolVersion>x</wsmid:ProtocolVersion><wsmid:ProductVendor>Microsoft Corporation</wsmid:ProductVendor><wsmid:ProductVersion>OS: 10.0.26100 SP: 0.0 Stack: 3.0</wsmid:ProductVersion></wsmid:IdentifyResponse></s:Body></s:Envelope>`
	if got, err := wsmanIdentify(ctx, nil, host); err != nil || got != "Windows Server 2025 (10.0.26100)" {
		t.Fatalf("windows: %q %v", got, err)
	}
	answer = strings.Replace(answer, "Microsoft Corporation", "Openwsman Project", 1)
	if _, err := wsmanIdentify(ctx, nil, host); err == nil {
		t.Fatal("another WS-Management server is not Windows")
	}
	status, answer = http.StatusUnauthorized, ""
	if _, err := wsmanIdentify(ctx, nil, host); err == nil {
		t.Fatal("a refusal is not Windows")
	}
	if _, err := wsmanIdentify(ctx, nil, ""); err == nil {
		t.Fatal("no address")
	}
}

func TestRebuildGatherReadsAtOnceAndUsesWhatIsKnown(t *testing.T) {
	at := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)
	plan := hvBuildPlan{Name: "MCHC", Source: "vc.example.com",
		Layouts:   []hvBuildESXiLayout{{Host: "VMHOST003", ManagementIP: "192.0.2.34/23", SavedAt: at}},
		FirstBoot: []hvBuildFirstBoot{{Node: "HV-HOST03", JoinDomain: true, Domain: "corp.example"}}}
	node := hvBuildNode{Name: "HV-HOST03", ESXi: "VMHOST003", Later: true}
	archive := []hostArchiveRecord{{Kind: hostArchiveHost, Name: "VMHOST003", LastSeen: at, VMNames: []string{"MIGRATED - DO NOT POWER ON - SQL01", "APP01"}}}
	calls := make(chan string, 3)
	reads := hvRebuildReads{
		Identify: func(ctx context.Context, address string) (string, error) {
			calls <- "identify " + address
			return "Windows Server 2025 (10.0.26100)", nil
		},
		Answers:     func(ctx context.Context, server string) bool { calls <- "vcenter " + server; return false },
		Checkpoints: func(ctx context.Context) ([]string, error) { calls <- "checkpoints"; return nil, nil },
	}
	f := hvRebuildGather(context.Background(), hvRebuildInput{Plan: plan, Node: node, Archive: archive, CutOver: map[string]bool{"app01": true}}, reads)
	close(calls)
	got := []string{}
	for c := range calls {
		got = append(got, c)
	}
	if len(got) != 3 {
		t.Fatalf("reads: %v", got)
	}
	if f.Address != "192.0.2.34" || f.Domain != "corp.example" || f.VCenterUp || !f.VCenterChecked || !f.CheckpointsRead || f.LayoutAt != at {
		t.Fatalf("facts: %+v", f)
	}
	st := hvRebuildJudge(f, nil, at)
	for _, id := range []string{hvRebuildMove, hvRebuildLayout, hvRebuildCheckpoints, hvRebuildVCenter, hvRebuildWindows} {
		if item := hvRebuildItemOf(t, st, id); item.State != hvRebuildDone {
			t.Fatalf("%s: %+v", id, item)
		}
	}
	if item := hvRebuildItemOf(t, st, hvRebuildDomain); item.State != hvRebuildUnknown {
		t.Fatalf("domain before Read nodes: %+v", item)
	}
}

func TestRebuildCheckpointsLeftCountsOnlyOurs(t *testing.T) {
	view := &tcScanView{Computers: []string{"HV1"}, Findings: []tcFinding{
		{VM: "SQL01", VMID: "a", CheckpointID: "1", Owned: true},
		{VM: "SQL01", VMID: "a", CheckpointID: "2", Owned: true},
		{VM: "Other", VMID: "b", CheckpointID: "3"},
		{VM: "Merging", VMID: "c", AVHDX: []string{"x.avhdx"}},
	}}
	left, err := hvRebuildCheckpointsLeft(view)
	if err != nil || len(left) != 1 || left[0] != "SQL01" {
		t.Fatalf("left %v %v", left, err)
	}
	if _, err := hvRebuildCheckpointsLeft(&tcScanView{Errors: map[string]string{"HV1": "access denied"}}); err == nil {
		t.Fatal("no node answered")
	}
	// One node answered with nothing of ours while another did not answer:
	// the step is not known to be done (Codex review of PR 634).
	partial := &tcScanView{Computers: []string{"HV1"}, Errors: map[string]string{"HV2": "timed out"}}
	if left, err := hvRebuildCheckpointsLeft(partial); err == nil || len(left) != 0 {
		t.Fatalf("partial scan counted as done: %v %v", left, err)
	}
	// A checkpoint found still says not done, whatever else failed.
	partial.Findings = []tcFinding{{VM: "SQL01", VMID: "a", CheckpointID: "1", Owned: true}}
	if left, err := hvRebuildCheckpointsLeft(partial); err != nil || len(left) != 1 {
		t.Fatalf("found checkpoint lost: %v %v", left, err)
	}
}

func TestRebuildCutOverCountsOnlyPlansOfTheSameServer(t *testing.T) {
	done := time.Now()
	views := []mbPlanView{
		{Server: "vcenter-a.example.com", VMs: []mbVMView{{mbVM: mbVM{Name: "APP01", CutOver: done}}}},
		{Server: "vcenter-b.example.com", VMs: []mbVMView{{mbVM: mbVM{Name: "SQL01", CutOver: done}}, {mbVM: mbVM{Name: "WEB01"}}}},
		{Server: "VCENTER-A.example.com", VMs: []mbVMView{{mbVM: mbVM{Name: "DC01", CutOver: done, RolledBack: &mbRollback{}}}}},
	}
	got := hvRebuildCutOverFrom(views, "vcenter-a.example.com")
	if !got["app01"] || got["sql01"] || got["dc01"] || len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	if all := hvRebuildCutOverFrom(views, ""); !all["app01"] || !all["sql01"] {
		t.Fatalf("no source keeps every plan: %v", all)
	}
}
