package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestVSSClassifySnapshotAttrsAndFiletime(t *testing.T) {
	cases := []struct {
		attrs int32
		want  string
	}{
		{vssVolSnapAttrClientAccessible | vssVolSnapAttrPersistent, vssCatPreviousVersions},
		{vssVolSnapAttrRollbackRecovery | vssVolSnapAttrPersistent, vssCatAppRollback},
		{vssVolSnapAttrFileShare | vssVolSnapAttrPersistent, vssCatFileShareBackup},
		{vssVolSnapAttrPersistent | vssVolSnapAttrNoAutoRelease, vssCatPersistentBackup},
		{0, vssCatTransient},
	}
	for _, tc := range cases {
		if got := vssClassifySnapshotAttrs(tc.attrs); got != tc.want {
			t.Errorf("vssClassifySnapshotAttrs(%#x) = %q, want %q", tc.attrs, got, tc.want)
		}
		if lbl := vssCategoryLabel(tc.want); lbl == "" {
			t.Errorf("vssCategoryLabel(%q) returned empty", tc.want)
		}
	}

	// 2026-12-11T12:00:00Z as Windows 100-ns FILETIME
	const unixEpochDiff int64 = 11644473600
	wantTime := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	ft := (wantTime.Unix() + unixEpochDiff) * 10000000
	if got := vssFiletimeToTime(ft); !got.Equal(wantTime) {
		t.Fatalf("vssFiletimeToTime(%d) = %v, want %v", ft, got, wantTime)
	}
	if got := vssFiletimeToTime(0); !got.IsZero() {
		t.Fatalf("vssFiletimeToTime(0) = %v, want zero time", got)
	}
}

func TestVSSScheduleXMLParseAndRebind(t *testing.T) {
	defer setUITimeFormat(timeFormat12)
	setUITimeFormat(timeFormat12)

	oldGUID := `\\?\Volume{aaaa1111-bbbb-2222-cccc-333344445555}\`
	newGUID := `{99991111-bbbb-2222-cccc-333344445555}`
	newCanon := `\\?\Volume{99991111-bbbb-2222-cccc-333344445555}\`

	srcXML := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <URI>\ShadowCopyVolume{aaaa1111-bbbb-2222-cccc-333344445555}</URI>
  </RegistrationInfo>
  <Triggers>
    <CalendarTrigger>
      <StartBoundary>2025-01-01T07:00:00</StartBoundary>
      <Enabled>true</Enabled>
      <ScheduleByWeek>
        <DaysOfWeek><Monday /><Tuesday /><Wednesday /><Thursday /><Friday /></DaysOfWeek>
        <WeeksInterval>1</WeeksInterval>
      </ScheduleByWeek>
    </CalendarTrigger>
    <CalendarTrigger>
      <StartBoundary>2025-01-01T18:30:00</StartBoundary>
      <Enabled>true</Enabled>
      <ScheduleByWeek>
        <DaysOfWeek><Monday /><Tuesday /><Wednesday /><Thursday /><Friday /></DaysOfWeek>
        <WeeksInterval>1</WeeksInterval>
      </ScheduleByWeek>
    </CalendarTrigger>
  </Triggers>
  <Settings>
    <Enabled>false</Enabled>
  </Settings>
  <Actions Context="LocalSystem">
    <Exec>
      <Command>%systemroot%\system32\vssadmin.exe</Command>
      <Arguments>Create Shadow /AutoRetry=15 /For=` + oldGUID + `</Arguments>
    </Exec>
  </Actions>
</Task>`

	parsed, ok := vssParseScheduleTaskXML("ShadowCopyVolume{aaaa1111-bbbb-2222-cccc-333344445555}", srcXML)
	if !ok {
		t.Fatal("vssParseScheduleTaskXML failed on valid Task Scheduler XML")
	}
	if parsed.Enabled {
		t.Error("expected disabled state from <Settings><Enabled>false</Enabled></Settings>")
	}
	if !strings.EqualFold(parsed.VolumeGUID, oldGUID) {
		t.Errorf("parsed.VolumeGUID = %q, want %q", parsed.VolumeGUID, oldGUID)
	}
	if len(parsed.Triggers) != 2 || parsed.Triggers[0].Time != "07:00" || parsed.Triggers[1].Time != "18:30" {
		t.Fatalf("unexpected triggers: %+v", parsed.Triggers)
	}

	rebound, err := vssBuildTaskXML(newGUID, srcXML)
	if err != nil {
		t.Fatalf("vssBuildTaskXML failed: %v", err)
	}
	if strings.Contains(strings.ToLower(rebound), "<uri>") {
		t.Error("rebound XML must strip original <URI>")
	}
	if !strings.Contains(rebound, "/For="+newCanon) {
		t.Errorf("rebound XML did not rewrite /For argument to %s:\n%s", newCanon, rebound)
	}
	reParsed, ok := vssParseScheduleTaskXML(vssTaskNameForVolumeGUID(newGUID), rebound)
	if !ok || !reParsed.Enabled {
		t.Fatalf("rebound XML should parse cleanly and enable <Settings><Enabled>true</Enabled></Settings>: %+v (ok=%v)", reParsed, ok)
	}
	if len(reParsed.Triggers) != 2 || reParsed.Triggers[1].Time != "18:30" {
		t.Fatalf("rebound XML lost source trigger schedule: %+v", reParsed.Triggers)
	}

	// Empty or malformed source XML falls back safely to default Mon-Fri 07:00/12:00 XML.
	fallback, err := vssBuildTaskXML(newGUID, "<not valid")
	if err != nil {
		t.Fatalf("fallback vssBuildTaskXML failed: %v", err)
	}
	fbParsed, ok := vssParseScheduleTaskXML(vssTaskNameForVolumeGUID(newGUID), fallback)
	if !ok || !fbParsed.Enabled || len(fbParsed.Triggers) != 2 {
		t.Fatalf("fallback XML invalid: %+v (ok=%v)", fbParsed, ok)
	}
}

func TestVSSCapValidationAndRecommendations(t *testing.T) {
	total := int64(400) << 30 // 400 GB
	for _, bad := range []int64{0, -1, 100 << 20, 319 << 20, 350 << 30} {
		if _, err := vssNormalizeCapBytes(bad, total); err == nil {
			t.Errorf("vssNormalizeCapBytes(%d, %d) unexpectedly succeeded", bad, total)
		}
	}
	if got, err := vssNormalizeCapBytes(40<<30, total); err != nil || got != 40<<30 {
		t.Fatalf("valid 10%% cap failed: got (%d, %v)", got, err)
	}

	// Unbounded source defaults to 10% (min 512 MB).
	capB, pct, why := vssRecommendedCapBytes(total, &vssDiffAreaInfo{Unbounded: true})
	if capB != 40<<30 || pct != 10 || !strings.Contains(strings.ToLower(why), "unbounded") {
		t.Fatalf("unbounded 400 GB cap = (%d, %d, %q)", capB, pct, why)
	}
	// Small volume (<5 GB) floors at Windows minimum 320 MB.
	smallB, _, _ := vssRecommendedCapBytes(2<<30, &vssDiffAreaInfo{Unbounded: true})
	if smallB != vssMinDiffAreaBytes {
		t.Fatalf("small volume cap = %d, want %d", smallB, vssMinDiffAreaBytes)
	}
	// Existing bounded source cap under 50% is preserved.
	keptB, _, _ := vssRecommendedCapBytes(total, &vssDiffAreaInfo{MaxBytes: 60 << 30})
	if keptB != 60<<30 {
		t.Fatalf("existing bounded cap = %d, want %d", keptB, 60<<30)
	}
}

func TestVSSPostCutoverPlanAndApplyValidation(t *testing.T) {
	oldGUID := `\\?\Volume{aaaa1111-bbbb-2222-cccc-333344445555}\`
	newGUID := `\\?\Volume{99991111-bbbb-2222-cccc-333344445555}\`
	orphanGUID := `\\?\Volume{11111111-2222-3333-4444-555555555555}\`

	src := &vssAuditReport{
		Computer: "OLDSRV",
		Volumes: []vssVolumeAudit{{
			Letter:     "D",
			VolumeGUID: oldGUID,
			TotalBytes: 400 << 30,
			DiffArea:   &vssDiffAreaInfo{DiffVolume: "D:", UsedBytes: 120 << 30, Unbounded: true},
			Shadows: vssShadowSummary{
				Total:            7,
				PreviousVersions: 5,
				PersistentBackup: 2,
				Providers: []vssShadowCreator{
					{ProviderName: "Veeam VSS Provider", Category: vssCatPersistentBackup, Count: 2},
				},
			},
			Schedule:    &vssScheduleTask{TaskName: "ShadowCopyVolume{aaaa1111-bbbb-2222-cccc-333344445555}", VolumeGUID: oldGUID, Enabled: true, Summary: "Mon–Fri at 7:00 AM"},
			SVIFeatures: vssSVIFeatures{Dedup: true, DFSR: true, FSRM: true},
		}},
	}
	tgtUnfixed := &vssAuditReport{
		Computer: "NEWSRV",
		Volumes: []vssVolumeAudit{{
			Letter:     "D",
			VolumeGUID: newGUID,
			TotalBytes: 400 << 30,
			DiffArea:   &vssDiffAreaInfo{DiffVolume: "D:", Unbounded: true},
		}},
		OrphanTasks: []vssScheduleTask{{
			TaskName:   "ShadowCopyVolume{11111111-2222-3333-4444-555555555555}",
			VolumeGUID: orphanGUID,
			Enabled:    true,
			Summary:    "Mon–Fri at 7:00 AM",
		}},
	}

	plan := vssBuildPostCutoverPlan(src, tgtUnfixed)
	if !plan.Relevant || len(plan.Volumes) != 1 || plan.Volumes[0].Verified || !plan.Volumes[0].Recommended || !plan.Volumes[0].EnableSchedule {
		t.Fatalf("unexpected pre-fix plan: %+v", plan)
	}
	if len(plan.OrphanTasks) != 1 || len(plan.Reminders) != 4 {
		t.Fatalf("expected 1 orphan + 4 reminders (backup, dedup, dfsr, fsrm), got orphans=%d reminders=%d", len(plan.OrphanTasks), len(plan.Reminders))
	}

	// Validate request checks.
	if err := vssValidateApplyRequest(nil, "NEWSRV"); err == nil {
		t.Fatal("nil apply request accepted")
	}
	if err := vssValidateApplyRequest(&vssApplyRequest{}, "NEWSRV"); err == nil {
		t.Fatal("empty apply request accepted")
	}
	if err := vssValidateApplyRequest(&vssApplyRequest{SetCaps: []vssApplyCapSpec{{Letter: "D", MaxBytes: 40 << 30}}, ConfirmText: "WRONG"}, "NEWSRV"); err == nil {
		t.Fatal("mismatched confirmation accepted")
	}
	if err := vssValidateApplyRequest(&vssApplyRequest{DisableOrphans: []string{"NotShadowCopy"}, ConfirmText: "NEWSRV"}, "NEWSRV"); err == nil {
		t.Fatal("non-ShadowCopyVolume orphan task accepted")
	}
	validReq := &vssApplyRequest{
		SetCaps:        []vssApplyCapSpec{{Letter: "D", VolumeGUID: newGUID, MaxBytes: 40 << 30, VolumeTotal: 400 << 30}},
		CreateTasks:    []vssApplyTaskSpec{{Letter: "D", VolumeGUID: newGUID}},
		DisableOrphans: []string{"ShadowCopyVolume{11111111-2222-3333-4444-555555555555}"},
		ConfirmText:    "newsrv",
	}
	if err := vssValidateApplyRequest(validReq, "NEWSRV"); err != nil {
		t.Fatalf("valid apply request rejected: %v", err)
	}

	// After applying fixes on NEWSRV, plan flips to Verified.
	tgtFixed := &vssAuditReport{
		Computer: "NEWSRV",
		Volumes: []vssVolumeAudit{{
			Letter:     "D",
			VolumeGUID: newGUID,
			TotalBytes: 400 << 30,
			DiffArea:   &vssDiffAreaInfo{DiffVolume: "D:", MaxBytes: 40 << 30},
			Schedule:   &vssScheduleTask{TaskName: "ShadowCopyVolume{99991111-bbbb-2222-cccc-333344445555}", VolumeGUID: newGUID, Enabled: true, Summary: "Mon–Fri at 7:00 AM"},
		}},
		OrphanTasks: []vssScheduleTask{{
			TaskName:   "ShadowCopyVolume{11111111-2222-3333-4444-555555555555}",
			VolumeGUID: orphanGUID,
			Enabled:    false,
		}},
	}
	verifiedPlan := vssBuildPostCutoverPlan(src, tgtFixed)
	if !verifiedPlan.Volumes[0].Verified || !strings.HasPrefix(verifiedPlan.Summary, "Verified:") {
		t.Fatalf("post-fix plan should verify cleanly: %+v", verifiedPlan)
	}

	// Clean source produces zero reminders and Relevant=false.
	cleanPlan := vssBuildPostCutoverPlan(&vssAuditReport{
		Computer: "CLEAN",
		Volumes:  []vssVolumeAudit{{Letter: "C", TotalBytes: 80 << 30, DiffArea: &vssDiffAreaInfo{MaxBytes: 8 << 30}}},
	}, &vssAuditReport{
		Computer: "NEW",
		Volumes:  []vssVolumeAudit{{Letter: "C", TotalBytes: 80 << 30, DiffArea: &vssDiffAreaInfo{MaxBytes: 8 << 30}}},
	})
	if cleanPlan.Relevant || len(cleanPlan.Reminders) != 0 {
		t.Fatalf("clean servers unexpectedly flagged relevant: %+v", cleanPlan)
	}
}

func TestVSSProfileStoreAndAgentEndpoints(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "Replication", "vss-profiles.json")
	store := newVSSProfileStore(storePath)
	rep := &vssAuditReport{
		Computer:  "APP01",
		CheckedAt: time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC),
		Volumes:   []vssVolumeAudit{{Letter: "D", DiffArea: &vssDiffAreaInfo{Unbounded: true}}},
	}
	if err := store.Save("ag1", "app01.example.com", rep); err != nil {
		t.Fatalf("store.Save failed: %v", err)
	}
	reloaded := newVSSProfileStore(storePath)
	if rec := reloaded.Find("ag1", ""); rec == nil || rec.Report.Computer != "APP01" {
		t.Fatalf("Find by agentID failed: %+v", rec)
	}
	if rec := reloaded.Find("", "APP01"); rec == nil || rec.Report.Volumes[0].Letter != "D" {
		t.Fatalf("Find by short hostname failed: %+v", rec)
	}
	if rec := reloaded.Find("", "app01.example.com"); rec == nil {
		t.Fatal("Find by FQDN failed")
	}
	if len(reloaded.AllByServer()) == 0 {
		t.Fatal("AllByServer returned empty map")
	}

	// Test paired TLS /agent/v1/vss and /agent/v1/vsscap endpoints.
	dir := t.TempDir()
	key := replNewAgentKey()
	cfg := replAgentConfig{Port: 0, KeyHash: replKeyHash(key)}
	cert, thumb, err := replAgentCertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := newReplAgent(dir, &replFakePlatform{})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := startReplAgentServer("127.0.0.1:0", agent, cfg, cert, thumb, "3.5.59")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	origAudit := replAgentVSSAuditFn
	origSetCap := replAgentVSSSetCapFn
	defer func() {
		replAgentVSSAuditFn = origAudit
		replAgentVSSSetCapFn = origSetCap
	}()

	var currentCap int64
	unbounded := true
	replAgentVSSAuditFn = func() (*vssAuditReport, error) {
		return &vssAuditReport{
			Computer: "AGENT01",
			Volumes: []vssVolumeAudit{{
				Letter:   "D",
				DiffArea: &vssDiffAreaInfo{DiffVolume: "D:", MaxBytes: currentCap, Unbounded: unbounded},
			}},
		}, nil
	}
	replAgentVSSSetCapFn = func(volume string, maxBytes int64) error {
		unbounded = false
		currentCap = maxBytes
		return nil
	}

	client, err := newReplAgentClient(srv.listener.Addr().String(), thumb, key)
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.VSSAudit(context.Background())
	if err != nil || got == nil || got.Computer != "AGENT01" {
		t.Fatalf("client.VSSAudit = (%+v, %v)", got, err)
	}
	updated, err := client.VSSSetCap(context.Background(), "D", 40<<30)
	if err != nil || updated == nil || updated.Volumes[0].DiffArea.MaxBytes != 40<<30 {
		t.Fatalf("client.VSSSetCap = (%+v, %v)", updated, err)
	}
	// Refuse unbounded/zero cap on POST /agent/v1/vsscap.
	badBody, _ := json.Marshal(map[string]any{"volume": "D", "maxBytes": 0})
	badReq, _ := http.NewRequest(http.MethodPost, "https://"+srv.listener.Addr().String()+replAgentPath+"vsscap", strings.NewReader(string(badBody)))
	badReq.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.client.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("maxBytes=0 status = %d, want 400", resp.StatusCode)
	}

	// Simulate older agent returning 404 -> errReplAgentNoVSSAudit.
	replAgentVSSAuditFn = nil
	if _, err := client.VSSAudit(context.Background()); !errors.Is(err, errReplAgentNoVSSAudit) {
		t.Fatalf("nil audit hook err = %v, want errReplAgentNoVSSAudit", err)
	}
}

func TestAgentVSSAuditSingleFlightAndLongTimeout(t *testing.T) {
	dir := t.TempDir()
	key := replNewAgentKey()
	cfg := replAgentConfig{Port: 0, KeyHash: replKeyHash(key)}
	cert, thumb, err := replAgentCertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := newReplAgent(dir, &replFakePlatform{})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := startReplAgentServer("127.0.0.1:0", agent, cfg, cert, thumb, "3.5.63")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	origAudit := replAgentVSSAuditFn
	defer func() { replAgentVSSAuditFn = origAudit }()

	var calls int32
	entered := make(chan struct{})
	release := make(chan struct{})
	replAgentVSSAuditFn = func() (*vssAuditReport, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			close(entered)
		}
		<-release
		return &vssAuditReport{
			Computer: "PCRODBROCNEW",
			Volumes:  []vssVolumeAudit{{Letter: "E"}},
		}, nil
	}

	client, err := newReplAgentClient(srv.listener.Addr().String(), thumb, key)
	if err != nil {
		t.Fatal(err)
	}
	if sc := client.snapClient(); sc.Timeout != 0 {
		t.Fatalf("snapClient.Timeout = %v, want 0 (unbounded per-request beyond caller context)", sc.Timeout)
	}

	results := make([]*vssAuditReport, 3)
	errs := make([]error, 3)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		results[0], errs[0] = client.VSSAudit(context.Background())
	}()
	<-entered
	for i := 1; i < 3; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[idx], errs[idx] = client.VSSAudit(context.Background())
		}()
	}
	time.Sleep(30 * time.Millisecond)
	close(release)
	wg.Wait()

	for i := 0; i < 3; i++ {
		if errs[i] != nil || results[i] == nil || results[i].Computer != "PCRODBROCNEW" {
			t.Fatalf("caller %d got (%+v, %v)", i, results[i], errs[i])
		}
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("concurrent GET /vss calls ran audit %d times, want 1", got)
	}
	// Cached hit within 15s reuses single-flight cache without calling hook again.
	cached, err := client.VSSAudit(context.Background())
	if err != nil || cached == nil || cached.Computer != "PCRODBROCNEW" {
		t.Fatalf("cached VSSAudit = (%+v, %v)", cached, err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("cached GET /vss ran audit %d times, want 1", got)
	}
}

func TestVSSFriendlyFetchError(t *testing.T) {
	if got := vssFriendlyFetchError("pcrodbrocnew", nil); got != "" {
		t.Fatalf("nil err = %q, want empty", got)
	}
	refused := errors.New(`Get "https://172.16.2.20:44390/agent/v1/vss": dial tcp 172.16.2.20:44390: connectex: No connection could be made because the target machine actively refused it.`)
	gotRefused := vssFriendlyFetchError("pcrodbrocnew", refused)
	if !strings.Contains(gotRefused, "restarting or not reachable") || strings.Contains(gotRefused, "connectex") || strings.Contains(gotRefused, "https://") {
		t.Fatalf("unexpected refused message: %q", gotRefused)
	}
	timedOut := errors.New(`Get "https://pcrodbrocnew.pcrod.mass:44390/agent/v1/vss": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`)
	for _, err := range []error{context.DeadlineExceeded, timedOut} {
		gotTimeout := vssFriendlyFetchError("pcrodbrocnew", err)
		if !strings.Contains(gotTimeout, "many snapshots") || strings.Contains(gotTimeout, "Client.Timeout") || strings.Contains(gotTimeout, "https://") {
			t.Fatalf("unexpected timeout message for %v: %q", err, gotTimeout)
		}
	}
	generic := vssFriendlyFetchError("", errors.New("unexpected handshake failure"))
	if !strings.Contains(generic, "the old server") || !strings.Contains(generic, "Check now") {
		t.Fatalf("unexpected generic message: %q", generic)
	}
}
