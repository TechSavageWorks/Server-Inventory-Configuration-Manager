//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/screens"
)

// qkDrive is the volume of ntExample with a start that says where its table is.
func qkDrive() *ntMade {
	m, v := ntExample(false)
	copy(m.disk[3:], "NTFS    ")
	ntU16(m.disk, 11, 512)
	m.disk[13] = byte(v.Cluster / 512)
	ntU64(m.disk, 48, v.Table/v.Cluster)
	m.disk[64] = 0xF6 // records of 1 << 10 bytes
	list := make([]byte, 64)
	for i, e := range []struct{ record, from int64 }{{0, 0}, {30, 16}} {
		ntU32(list, 32*i, 0x80)
		ntU16(list, 32*i+4, 32)
		ntU64(list, 32*i+8, e.from)
		ntU64(list, 32*i+16, e.record|1<<48)
	}
	data := ntSpread(0x80, 0, 32*v.Cluster, -1, ntRunOf(16, 100))
	ntU64(data, 56, v.Length)
	m.put(0, ntFile, -1, ntNamed(5, 3, "$MFT"), ntHeld(0x20, list), data)
	return m
}

func qkTable(t *testing.T, m *ntMade) *mvTable {
	t.Helper()
	x, err := mvReadTable(context.Background(), &mvMemory{data: m.disk}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func qkStamp(when time.Time, usn int64) []byte {
	c := make([]byte, 72)
	ntU64(c, 8, (when.Unix()+11644473600)*1e7)
	ntU64(c, 64, usn)
	return ntHeld(0x10, c)
}

func TestMoveQuickFindsWhatChanged(t *testing.T) {
	const c = 4096
	when := time.Unix(1700000000, 0)
	base := func(m *ntMade) *mvBase {
		return &mvBase{Cluster: c, Clusters: 200, Marks: qkTable(t, m).marks, Bitmap: make([]byte, 25)}
	}
	all := []vmCopyRange{{Start: 0, Length: 200 * c}}
	one := func(at, n int64) []vmCopyRange { return []vmCopyRange{{Start: at * c, Length: n * c}} }
	dll := func(m *ntMade, at int, usn int64) {
		m.put(71, ntFile, -1, qkStamp(when, usn), ntNamed(70, 0, "shared.dll"), ntSpread(0x80, 0, 5*c, -1, ntRunOf(5, at)))
	}
	for name, x := range map[string]struct {
		src, dst func(*ntMade)
		base     func(*mvBase)
		named    map[int64]bool
		always   []replRun
		bitmap   func([]byte)
		want     []vmCopyRange
	}{
		"nothing": {},
		// Same time, same place, another number.
		"written to":           {src: func(m *ntMade) { dll(m, 150, 8) }, want: one(150, 5)},
		"moved":                {src: func(m *ntMade) { dll(m, 160, 7) }, want: one(160, 5)},
		"written on the copy":  {dst: func(m *ntMade) { dll(m, 150, 9) }, want: one(150, 5)},
		"deleted on the copy":  {dst: func(m *ntMade) { m.put(71, ntGone, -1) }, want: one(150, 5)},
		"deleted":              {src: func(m *ntMade) { m.put(71, ntGone, -1) }},
		"open during the copy": {base: func(b *mvBase) { b.Marks[71] = mvAlways }, want: one(150, 5)},
		"in the journal":       {named: map[int64]bool{71: true}, want: one(150, 5)},
		"without a trace":      {always: []replRun{{Start: 3, Count: 2}}, want: one(3, 2)},
		"new room":             {bitmap: func(b []byte) { b[3] = 6 }, want: one(25, 2)},
		"table was shorter":    {base: func(b *mvBase) { b.Marks = b.Marks[:71] }, want: append(one(1, 9), one(150, 5)...)},
		// Its content is told of in two other records; one of them counts for
		// both.
		"in several records": {src: func(m *ntMade) {
			m.put(84, ntFile, 73, ntSpread(0x80, 300, 0, -1, ntRunOf(9, 170)))
		}, want: append(one(1, 9), one(170, 9)...)},
	} {
		start := qkDrive()
		dll(start, 150, 7)
		b := base(start)
		if x.base != nil {
			x.base(b)
		}
		src, dst, bitmap := qkDrive(), qkDrive(), make([]byte, 25)
		dll(src, 150, 7)
		dll(dst, 150, 7)
		if x.src != nil {
			x.src(src)
		}
		if x.dst != nil {
			x.dst(dst)
		}
		if x.bitmap != nil {
			x.bitmap(bitmap)
		}
		got := mvMayDiffer(b, qkTable(t, src), qkTable(t, dst), x.named, x.always, bitmap, all)
		if name == "table was shorter" { // also the others behind it
			if len(mvWithout(x.want, got)) != 0 {
				t.Errorf("%s: %+v", name, got)
			}
			continue
		}
		if len(got)+len(x.want) > 0 && !reflect.DeepEqual(got, x.want) {
			t.Errorf("%s: %+v, not %+v", name, got, x.want)
		}
	}

	// Reading a file on the copy, as a virus scanner does, is no change.
	read := qkStamp(when, 7)
	ntU64(read, 24+24, 12345)
	m, n := qkDrive(), qkDrive()
	dll(m, 150, 7)
	n.put(71, ntFile, -1, read, ntNamed(70, 0, "shared.dll"), ntSpread(0x80, 0, 5*c, -1, ntRunOf(5, 150)))
	if got := mvMayDiffer(base(m), qkTable(t, m), qkTable(t, n), nil, nil, make([]byte, 25), all); len(got) != 0 {
		t.Error(got)
	}
}

func TestMoveQuickRefusesADamagedTable(t *testing.T) {
	for name, harm := range map[string]func(*ntMade){
		"no NTFS":        func(m *ntMade) { copy(m.disk[3:], "FAT32   ") },
		"torn record":    func(m *ntMade) { m.disk[m.where(71)+510] ^= 1 },
		"no first":       func(m *ntMade) { m.disk[m.where(0)] = 0 },
		"zero cluster":   func(m *ntMade) { m.disk[13] = 0 },
		"record size":    func(m *ntMade) { m.disk[64] = 0x81 },
		"table far away": func(m *ntMade) { ntU64(m.disk, 48, 199) },
	} {
		m := qkDrive()
		harm(m)
		if _, err := mvReadTable(context.Background(), &mvMemory{data: m.disk}, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMoveQuickListBelongsToItsCopy(t *testing.T) {
	in := mvBases{Parts: map[string]*mvBase{"a": {Journal: 5, Next: 9, Cluster: 4096, Clusters: 8, Marks: []uint64{0, 1, 1 << 63}, Bitmap: []byte{7}}}}
	raw, sum, err := in.pack()
	if err != nil {
		t.Fatal(err)
	}
	out, err := mvUnpack(raw, sum)
	if err != nil || !reflect.DeepEqual(out.Parts, in.Parts) {
		t.Fatalf("%v %+v", err, out)
	}
	bad := append([]byte(nil), raw...)
	bad[len(bad)-1] ^= 1
	for name, x := range map[string]struct {
		raw []byte
		sum string
	}{"damaged": {bad, sum}, "another copy": {raw, strings.Repeat("0", 64)}, "no sum": {raw, ""}, "empty": {nil, sum}} {
		if _, err := mvUnpack(x.raw, x.sum); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMoveQuickRanges(t *testing.T) {
	r := func(v ...int64) (out []vmCopyRange) {
		for i := 0; i < len(v); i += 2 {
			out = append(out, vmCopyRange{Start: v[i], Length: v[i+1]})
		}
		return out
	}
	a, b := r(0, 10, 20, 10, 50, 5), r(5, 20, 28, 1, 52, 100)
	if got := mvOverlap(a, b); !reflect.DeepEqual(got, r(5, 5, 20, 5, 28, 1, 52, 3)) {
		t.Error(got)
	}
	if got := mvWithout(a, b); !reflect.DeepEqual(got, r(0, 5, 25, 3, 29, 1, 50, 2)) {
		t.Error(got)
	}
	if got := mvWithout(nil, b); len(got) != 0 {
		t.Error(got)
	}
}

func TestMoveWindowQuickCatchUp(t *testing.T) {
	f := mvCopiedFacts()
	copied := func() *mvMoved {
		for i := range f.Disks {
			if f.Disks[i].Copy != nil {
				return f.Disks[i].Copy
			}
		}
		panic("no copy")
	}
	e := &mvFakeEngine{facts: f}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.press("Catch up…")
	m.shows("An older version of Drive Toolkit made this copy", "The next Catch up reads only what changed")
	if strings.Contains(m.text(), "Compare both drives completely") {
		t.Fatal("a choice that changes nothing")
	}
	m.shot("16-older")

	copied().Changes = "x"
	m.s.useCopy(m.s.target)
	m.shows("reads and copies only what changed", "Compare both drives completely", "when the new drive may be faulty")
	m.shot("16-quick")
	m.press("Catch up only")
	if e.whole {
		t.Fatal("it compares everything")
	}
	e.set(mvStatus{Catching: true, Done: true, Erased: true, Quick: true, Step: mvCatchBoot, Changed: 5 * growMiB})
	m.until("the end", func() bool { return !m.s.st.Running })
	m.shows("is up to date", "The rest was not read again", "Compare both drives completely")

	m.s.whole = true
	m.s.render()
	m.press("Catch up and turn off")
	if !e.whole {
		t.Fatal("it compares only what changed")
	}
	e.set(mvStatus{Running: true, Catching: true, Step: mvCatchCompare, Total: 100 * growGiB, Copied: growGiB, Why: "Both drives are read completely, because you chose to compare everything."})
	m.until("the reason", func() bool { return m.s.st.Why != "" })
	m.shows("Both drives are read completely, because you chose to compare everything.")
	// What the drive changed by itself is told before anything starts from it.
	e.set(mvStatus{Catching: true, Done: true, Erased: true, Step: mvCatchBoot, Changed: 5 * growMiB, Stray: 128 << 10})
	m.until("the end", func() bool { return !m.s.st.Running })
	m.shows("differed although nothing had changed it", "Drive health")
	if e.keep != nil || m.s.leaving || m.s.whole {
		t.Fatal("it went on with a drive that loses data")
	}
	m.shows("was not", "press "+mvIf(m.s.turnsOff(), "Turn off now")+mvIf(!m.s.turnsOff(), "Restart now"))
	m.shot("16-stray")
	m.press(mvIf(m.s.turnsOff(), "Turn off now") + mvIf(!m.s.turnsOff(), "Restart now"))
	if !m.s.leaving {
		t.Fatal("the button does nothing")
	}
}

// A warning that changes nothing about the start does not keep the computer
// on, and one that does says so (James, 2026-12-26: "catch up and turn off
// did not turn off my pc").
func TestMoveCatchUpHoldsOnlyForWhatMatters(t *testing.T) {
	for _, c := range []struct {
		st   mvStatus
		want bool
	}{
		{mvStatus{}, false},
		{mvStatus{Notes: []string{mvNoRecovery + "'s files were not found."}}, false},
		{mvStatus{Notes: []string{mvNoRecovery + " could not be copied.", "The new Windows could not be told to leave the old drive alone."}}, true},
		{mvStatus{Stray: 4096}, true},
	} {
		if got := mvWarns(c.st); got != c.want {
			t.Errorf("%+v: %t", c.st, got)
		}
	}
}

// A block that differs in one changed file holds others that do not: those
// are no sign of a drive that loses data.
func TestMoveQuickCatchUpNamesOnlyWhatReallyDiffers(t *testing.T) {
	src, dst := make([]byte, 4*mvCompare), make([]byte, 4*mvCompare)
	src[mvCompare+5*4096] = 1   // a file that changed
	src[3*mvCompare+2*4096] = 1 // nothing changed here
	all := []vmCopyRange{{Start: 0, Length: int64(len(src))}}
	may := []vmCopyRange{{Start: mvCompare + 5*4096, Length: 4096}}
	differ, err := mvDiffer(context.Background(), bytes.NewReader(src), bytes.NewReader(dst), all, func(string, int64) {})
	if err != nil || replRangeBytes(differ) != 2*mvCompare {
		t.Fatalf("%v %v", differ, err)
	}
	odd, err := mvExact(context.Background(), bytes.NewReader(src), bytes.NewReader(dst), mvWithout(differ, may), 4096)
	want := vmCopyRange{Start: 3*mvCompare + 2*4096, Length: 4096}
	if err != nil || len(odd) != 1 || odd[0] != want {
		t.Fatalf("%v %v", odd, err)
	}
}

// The recovery tools of a real computer were left out because of their size,
// although the partition for them had the room (James, 2026-12-26).
func TestMoveRecoveryToolsFit(t *testing.T) {
	if !mvRecoveryFits(930<<20, mvRecoveryBytes) || mvRecoveryFits(1020<<20, mvRecoveryBytes) || mvRecoveryFits(1<<20, mvRecoveryBytes) {
		t.Fatal("the wrong size is left out")
	}
	d := mvDisk{Parts: []mvPart{{Kind: "recovery", Bytes: 500 * growMiB}}}
	if got := mvRecoverySize(d); got != mvRecoveryBytes {
		t.Fatalf("%d", got)
	}
	d.Parts[0].Bytes = 1085276160
	if got := mvRecoverySize(d); got != 1035*growMiB {
		t.Fatalf("%d", got)
	}
}

// qkGrow also names this computer, as the real answer does.
type qkGrow struct{ evUpdates }

func (a qkGrow) Post(ctx context.Context, path string, body, out any) error {
	answer := map[string]any{}
	if err := a.evUpdates.Post(ctx, path, body, &answer); err != nil {
		return err
	}
	answer["targets"] = []map[string]string{{"id": "_local", "name": "PC (this computer)"}}
	delete(answer, "activity")
	raw, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// A computer that is no virtual machine is not asked for the host of its
// virtual disk (James, 2026-12-26: "what is connect to scale").
func TestMoveExtendOnAPhysicalComputer(t *testing.T) {
	for hardware, want := range map[string]bool{
		"ASUS | System Product Name | American Megatrends Inc. | 1803": true,
		"Dell Inc. | PowerEdge R740 | Dell Inc. | 2.19.1":              true,
		"Microsoft Corporation | Surface Laptop 5 | Microsoft | 10.1":  true,
		"Microsoft Corporation | Virtual Machine | Microsoft | v4.1":   false,
		"VMware, Inc. | VMware7,1 | VMware, Inc. | VMW71":              false,
		"QEMU | Standard PC | SeaBIOS | 1.16":                          false,
		"Scale Computing | HyperCore | EDK II | 0.0.0":                 false,
		"": false,
	} {
		if got := lkPhysical(hardware); got != want {
			t.Errorf("%q: %t", hardware, got)
		}
	}
	for _, physical := range []bool{true, false} {
		f := hpExampleFacts()
		f.Physical = physical
		m := mvUI(t, &mvFakeEngine{facts: f})
		m.until("the drives", func() bool { return m.s.facts != nil })
		w := screens.OpenGrowWindow(m.s.Ctx(), qkGrow{evUpdates{&evEngine{}}}, m.s.Post, m.s.Relay, screens.GrowOpts{Target: "_local", Letter: "C", Physical: m.s.facts.Physical})
		if w == nil {
			t.Fatal("no window")
		}
		over := func() string {
			var out []string
			for _, o := range m.u.Overlays() {
				mvWalk(o.Widget, func(w ui.Widget) {
					switch v := w.(type) {
					case *ui.Label:
						out = append(out, v.Text)
					case *ui.Button:
						out = append(out, "["+v.Text+"]")
					case *ui.TextField:
						out = append(out, "<"+v.Value+">")
					}
				})
			}
			return strings.Join(out, "\n")
		}
		m.until("the drive to extend", func() bool { return strings.Contains(over(), "[+1 TB]") && strings.Contains(over(), "PC · C:") })
		for _, text := range []string{"Connect to Scale", "Virtual disk"} {
			if strings.Contains(over(), text) == physical {
				t.Errorf("physical %t: %q in\n%s", physical, text, over())
			}
		}
		for _, o := range m.u.Overlays() {
			mvWalk(o.Widget, func(w ui.Widget) {
				if b, ok := w.(*ui.Button); ok && b.Text == "+100 GiB" {
					b.OnClick()
				}
			})
		}
		if text := over(); !strings.Contains(text, "<100>") || !strings.Contains(text, "<500>") || !strings.Contains(text, "300 GiB stays free after C:") {
			t.Errorf("the size: %s", text)
		}
		if physical {
			m.shot("17-extend-physical")
		}
	}
}

func TestMoveActivityIsInTheOrderOfTheLetters(t *testing.T) {
	track := &acTrack{}
	for i, l := range [][]string{{"E"}, {"D"}, nil, {"G", "C"}} {
		track.drives = append(track.drives, &acDrive{Number: i, Letters: l})
	}
	var got []string
	for _, d := range track.view(acAsk{Disk: -1}).Drives {
		got = append(got, d.title())
	}
	if text := strings.Join(got, " | "); text != "C: G: | D: | E: | Drive 2" {
		t.Fatal(text)
	}
}
