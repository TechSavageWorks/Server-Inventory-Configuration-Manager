package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestBellProblems(t *testing.T) {
	read := func(s string) AlView {
		var v AlView
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		in  string
		n   int
		bad bool
		tip string
	}{
		{`{"settings":{"enabled":false,"channels":[{"id":"a","name":"Mail","enabled":true,"problem":"x"}]}}`, 0, false, "Alerts"},
		{`{"settings":{"enabled":true,"channels":[{"id":"a","name":"Mail","enabled":true}]},"history":[{"channel":"a","result":"sent"},{"channel":"a","result":"failed"}]}`, 0, false, "Alerts"},
		{`{"settings":{"enabled":true,"channels":[{"id":"a","name":"Mail","enabled":true}]},"history":[{"channel":"a","result":"held"},{"channel":"a","result":"failed"}]}`, 1, true, "Alerts (1 needs attention) - Mail delivery failed"},
		{`{"settings":{"enabled":true,"channels":[{"id":"a","name":"Mail","enabled":true},{"id":"b","name":"Hook","enabled":true,"problem":"no address"},{"id":"c","name":"Off","problem":"x"}]},"history":[{"channel":"a","result":"retrying"}]}`, 2, true, "Alerts (2 need attention) - Hook needs setup, Mail retrying delivery"},
	} {
		if n, bad, tip := BellProblems(read(c.in)); n != c.n || bad != c.bad || tip != c.tip {
			t.Errorf("%s: %d %v %q", c.in, n, bad, tip)
		}
	}
}

func TestFixesAndAgents(t *testing.T) {
	if n, a := FixesAndAgents(nil); n != 0 || a != "" {
		t.Fatalf("%d %q", n, a)
	}
	if n, a := FixesAndAgents([]JobRow{{Kind: "job", Agent: "a1"}, {Kind: "job", Agent: "a1"}, {Kind: "plan"}, {Key: "a2", Kind: "x", State: "agent"}}); n != 0 || a != "2 agents" {
		t.Fatalf("%d %q", n, a)
	}
}

func TestPgBanner(t *testing.T) {
	p := func(s string) jv { return jvParse(json.RawMessage(s)) }
	b := NewPgBanner(func() {})
	if b.Set(p(`{}`)) || !b.Hidden {
		t.Fatal("a banner without copies waiting")
	}
	if !b.Set(p(`{"holds":[{"kind":"space","owner":"APP01","reason":"D: has 5% free."},{"kind":"slot","owner":"SQL01"},{"kind":"slot","owner":"FS01"}]}`)) || b.Hidden {
		t.Fatal("no banner")
	}
	if want := "Protecting production: 1 copy waits for free space and 2 copies are queued for a copy slot. APP01: D: has 5% free."; b.text.Text != want {
		t.Fatalf("%q", b.text.Text)
	}
	if ProtectText(nil) != "This computer's production protection is set in Help > Settings." {
		t.Fatal(ProtectText(nil))
	}
	v := &PgView{Settings: PgSettings{ReservePercent: 10, ReserveGB: 50, StopPercent: 5, StopGB: 20, MaxCopies: 4, MaxPerDatastore: 2}}
	if got := ProtectText(v); !strings.Contains(got, "less than 10% or 50 GB free, stop below 5% or 20 GB, run at most 4 at once (2 per datastore), and use ") {
		t.Fatal(got)
	}
}

func TestAskCloseDuringCutover(t *testing.T) {
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1024, H: 768})
	closed, left := 0, 0
	ask := func() { AskCloseDuringCutover(&u.Ctx, func() { closed++ }, func() { left++ }) }
	ask()
	findButtonUI(u, "Keep it open").OnClick()
	if closed != 1 || left != 0 {
		t.Fatalf("keep: %d %d", closed, left)
	}
	ask()
	findButtonUI(u, "Close anyway").OnClick()
	if closed != 2 || left != 1 {
		t.Fatalf("close: %d %d", closed, left)
	}
}

// A finding offers the tools that solve it (vmWaysOut).
func TestFindingWaysOut(t *testing.T) {
	s := NewVmPlatforms(newDiscAPI())
	vm := jvParse(json.RawMessage(`{"id":"vm-1","name":"APP01","ipAddress":"192.0.2.20"}`))
	f := func(code string) jv { return jvParse(json.RawMessage(`{"code":"` + code + `"}`)) }
	var did []string
	s.OpenReplicate = func() { did = append(did, "replicate") }
	s.PrepareVM = func(id string) { did = append(did, "prepare "+id) }
	s.GuestFor = func(vm, computer string) { did = append(did, "guest "+vm+" "+computer) }
	if s.waysOut(f("rdm"), vm) != nil {
		t.Fatal("a way out for another finding")
	}
	press := func(code string) int {
		w := s.waysOut(f(code), vm).(*ui.Box)
		for _, c := range w.Children {
			c.(*ui.Button).OnClick()
		}
		return len(w.Children)
	}
	if n := press("encrypted"); n != 3 {
		t.Fatalf("%d buttons", n)
	}
	if n := press("vtpm"); n != 1 {
		t.Fatalf("%d buttons", n)
	}
	if got := strings.Join(did, ", "); got != "replicate, prepare vm-1, guest APP01 192.0.2.20, guest APP01 192.0.2.20" {
		t.Fatal(got)
	}
}

// One node of a Hyper-V cluster: Read the cluster again asks for the
// account's password and reads every node.
func TestReadClusterAgain(t *testing.T) {
	api := newDiscAPI()
	s := NewVmPlatforms(api)
	q := make(uiThread, 64)
	s.Post = q.post
	s.m.inv = jvParse(json.RawMessage(`{"source":"hyperv","serverType":"Hyper-V host","server":"HV01","warnings":["HV01 is a cluster node. Only its own VMs were read."]}`))
	if !s.m.onlyOneNode() {
		t.Fatal("not one node")
	}
	s.read.hvUser.SetValue(`EXAMPLE\admin`)
	w := s.readClusterAgain()
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), w)
	u.Resize(ui.Size{W: 900, H: 200})
	b := findButtonUI(u, "Read the cluster again")
	b.OnClick()
	if len(api.posts) != 0 {
		t.Fatal("read without the password")
	}
	pw := mvFindW(w, func(w ui.Widget) bool { f, ok := w.(*ui.TextField); return ok && f.Password }).(*ui.TextField)
	pw.SetValue("example")
	b.OnClick()
	q.drain(func() bool { return !b.Disabled })
	p := api.lastPost()
	if mvJSON(p) == "" || !strings.Contains(mvJSON(p), `"onlyThisHost":false`) || !strings.Contains(mvJSON(p), `"host":"HV01"`) || pw.Value != "" {
		t.Fatalf("%s %q", mvJSON(p), pw.Value)
	}
}
