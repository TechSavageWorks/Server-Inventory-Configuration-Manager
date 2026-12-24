//go:build drivetoolkit

package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Each change by itself, and several one after the other (rule 458).
func TestMoveNamesEachChange(t *testing.T) {
	day := time.Date(2025, 7, 4, 9, 5, 6, 0, time.UTC)
	file := flItem{Path: `Trips\my_OLD.photo (1)  don't [x].JPG`, When: day, Born: day.AddDate(-1, 0, 0), Taken: day.AddDate(-2, 0, 0)}
	short := flItem{Path: `Trips\abcdef.txt`, When: day}
	dir := flItem{Path: `Trips\v1.2_files`, Dir: true, When: day}
	for _, c := range []struct {
		item flItem
		all  []flChange
		want string
	}{
		{short, []flChange{{Do: flcReplace, Find: "CD", Text: "$1"}}, "ab$1ef.txt"},
		{short, []flChange{{Do: flcReplace, Find: "CD", Exact: true}}, "abcdef.txt"},
		{short, []flChange{{Do: flcReplace, Find: "", Text: "x"}}, "abcdef.txt"},
		{short, []flChange{{Do: flcReplace, Find: `(b)(.)`, Text: "$2$1_", Pattern: true}}, "acb_def.txt"},
		{short, []flChange{{Do: flcAdd, Text: "x "}, {Do: flcAdd, Where: flBehind, Text: " y"}}, "x abcdef y.txt"},
		{short, []flChange{{Do: flcRemove, N: 2}}, "cdef.txt"},
		{short, []flChange{{Do: flcRemove, Where: flCutLast, N: 2}}, "abcd.txt"},
		{short, []flChange{{Do: flcRemove, Where: flCutFrom, Pos: 2, N: 3}}, "aef.txt"},
		{short, []flChange{{Do: flcRemove, Where: flCutFrom, Pos: 5, N: 999999999}}, "abcd.txt"},
		{short, []flChange{{Do: flcRemove, Where: flCutKeep, N: 2}}, "ab.txt"},
		{short, []flChange{{Do: flcRemove, Where: flCutLast, N: 99}, {Do: flcAdd, Text: "z"}}, "z.txt"},
		{file, []flChange{{Do: flcCase}}, "My_Old.Photo (1)  Don't [X].JPG"},
		{file, []flChange{{Do: flcCase, Where: flFirstLetter}}, "My_old.photo (1)  don't [x].JPG"},
		{short, []flChange{{Do: flcCase, Where: flUpper}, {Do: flcEnding, Where: flEndUpper}}, "ABCDEF.TXT"},
		{file, []flChange{{Do: flcTidy, Brackets: true}, {Do: flcEnding}}, "my OLD photo don't.jpg"},
		{flItem{Path: "50% off! #1.txt"}, []flChange{{Do: flcTidy, Symbols: true}}, "50 off 1.txt"},
		{flItem{Path: "(1).txt"}, []flChange{{Do: flcTidy, Brackets: true}}, "(1).txt"},
		{short, []flChange{{Do: flcNumber, Start: 7, Sep: 1}}, "007-abcdef.txt"},
		{short, []flChange{{Do: flcNumber, Start: 0, Digits: 1, Where: flInstead}}, "0.txt"},
		{file, []flChange{{Do: flcDate, Date: flShot, Where: flInstead}}, "2023-07-04.JPG"},
		{file, []flChange{{Do: flcDate, Date: flBorn, Form: 1, Where: flInstead}}, "2024-07-04 09.05.06.JPG"},
		{short, []flChange{{Do: flcDate, Form: 5, Sep: 3, Where: flBehind}}, "abcdef20250704.txt"},
		{short, []flChange{{Do: flcFolder, Sep: 2}}, "Trips_abcdef.txt"},
		{short, []flChange{{Do: flcEnding, Where: flEndOther, Text: ".md"}}, "abcdef.md"},
		{short, []flChange{{Do: flcEnding, Where: flEndOther}}, "abcdef.txt"},
		{dir, []flChange{{Do: flcTidy}, {Do: flcCase, Where: flUpper}, {Do: flcEnding, Where: flEndOther, Text: "x"}}, "V1.2 FILES"},
		{flItem{Path: ".gitignore"}, []flChange{{Do: flcAdd, Where: flBehind, Text: "x"}}, ".gitignorex"},
	} {
		p, err := flPlanRename(flLook{Root: `D:\P`, Items: []flItem{c.item}}, flTestGuard(), flRule{Deep: true, What: flBoth, Changes: c.all}, nil, flNow)
		got := c.item.name()
		if len(p.Steps) == 1 {
			got = flBase(p.Steps[0].To)
		}
		if err != nil || len(p.Skips) > 0 || got != c.want {
			t.Errorf("%+v of %s: %q instead of %q, %v %v", c.all, c.item.Path, got, c.want, p.Skips, err)
		}
	}
	if _, err := flPlanRename(flLook{Root: `D:\P`}, flTestGuard(), flRule{Changes: []flChange{{Find: "(", Pattern: true}}}, nil, flNow); err == nil {
		t.Error("a broken pattern")
	}
}

func TestMoveNamesOfFolders(t *testing.T) {
	l := flLook{Root: `C:\Users\Jim`, Items: []flItem{{Path: "Documents", Dir: true}, {Path: "Old", Dir: true}, {Path: `Old\Old`, Dir: true}, flFile(`Old\Old\Old.txt`, 1, 0), flFile(`Old\Old.txt`, 1, 0),
		{Path: "Old app", Dir: true}, {Path: `Old app\bin`, Dir: true}, flFile(`Old app\bin\old.dll`, 1, 0), flFile(`Old app\bin\old.txt`, 1, 0), {Path: "AppData", Dir: true, Why: "Programs keep their settings here"},
		{Path: "Old photos", Dir: true}, {Path: "Old secret", Dir: true, Hidden: true}}}
	g := flTestGuard()
	g.Shell = []string{`C:\Users\Jim\Old photos\Pictures`} // the person put it there
	r := flRule{What: flBoth, Deep: true, Changes: []flChange{{Find: "Old", Text: "New"}, {Find: "Documents", Text: "Papers"}}}
	p, err := flPlanRename(l, g, r, nil, flNow)
	if err != nil {
		t.Fatal(err)
	}
	if got := flMoves(p); got != `Old\Old\Old.txt > Old\Old\New.txt, Old\Old > Old\New, Old\Old.txt > Old\New.txt, Old > New` {
		t.Error(got)
	}
	why := map[string]string{}
	for _, s := range p.Skips {
		why[s.Path] = s.Why
	}
	for path, part := range map[string]string{"Documents": "by its name", "Old app": "program", `Old app\bin`: "program", `Old app\bin\old.txt`: "program", "Old photos": "by its name", "AppData": "Programs keep"} {
		if !strings.Contains(why[path], part) {
			t.Errorf("%s: %q", path, why[path])
		}
	}
	if len(p.Shown) != 4 || p.Shown[0].From != `C:\Users\Jim\Old` {
		t.Errorf("%+v", p.Shown)
	}
	r.What = flOnlyFolders
	r.Deep = false
	if p, _ = flPlanRename(l, g, r, nil, flNow); flMoves(p) != "Old > New" || !p.Steps[0].Dir {
		t.Errorf("%+v", p)
	}
}

func TestMoveNamesClashesFiltersAndTicks(t *testing.T) {
	l := flLook{Root: `D:\P`, Items: []flItem{flFile("a1.txt", 1, 3), flFile("a2.txt", 1, 1), flFile("a3.jpg", 1, 2), flFile("b.txt", 1, 0), flFile("b (2).txt", 1, 0)}}
	plan := func(r flRule, off map[string]bool) flPlan {
		t.Helper()
		p, err := flPlanRename(l, flTestGuard(), r, off, flNow)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	same := flRule{Twice: true, Filter: spFilter{Text: "a*"}, Changes: []flChange{{Do: flcName, Text: "b"}}}
	same.Filter.Text = "a"
	if got := flMoves(plan(same, nil)); got != "a1.txt > b (3).txt, a2.txt > b (4).txt, a3.jpg > b.jpg" {
		t.Error(got)
	}
	same.Twice = false
	if p := plan(same, nil); flMoves(p) != "a3.jpg > b.jpg" || len(p.Skips) != 2 {
		t.Errorf("%+v", p)
	}
	dated := flRule{Filter: spFilter{Text: "*.txt a"}, Changes: []flChange{{Do: flcNumber, Where: flInstead, Start: 10, Step: 5, Order: 1 + flChanged}}}
	if got := flMoves(plan(dated, nil)); got != "a1.txt > 010.txt, a2.txt > 015.txt" {
		t.Error(got)
	}
	// What is not ticked keeps its name, does not count, and stays in the list.
	p := plan(dated, map[string]bool{`D:\P\a1.txt`: true})
	if flMoves(p) != "a2.txt > 010.txt" || len(p.Shown) != 2 || p.Shown[0].To != "" {
		t.Errorf("%+v", p)
	}
	// Two that would have to change places are left alone.
	l = flLook{Root: `D:\P`, Items: []flItem{flFile("1.txt", 1, 0), flFile("2.txt", 1, 1)}}
	if p := plan(flRule{Changes: []flChange{{Do: flcNumber, Where: flInstead, Start: 1, Digits: 1, Order: 1 + flChanged}}}, nil); len(p.Steps) != 0 || len(p.Skips) != 2 {
		t.Errorf("%+v", p)
	}
	// Every folder counts by itself, and files and folders do not mix.
	l = flLook{Root: `D:\P`, Items: []flItem{{Path: "x", Dir: true}, {Path: "y", Dir: true}, flFile(`x\p.txt`, 1, 0), flFile(`x\q.txt`, 1, 0), flFile(`y\p.txt`, 1, 0)}}
	if got := flMoves(plan(flRule{Deep: true, What: flBoth, Changes: []flChange{{Do: flcNumber, Where: flInstead, Start: 1, Digits: 1, Again: true}}}, nil)); got != `x\p.txt > x\1.txt, x\q.txt > x\2.txt, y\p.txt > y\1.txt, x > 1, y > 2` {
		t.Error(got)
	}
	// A long row of names that move up by one is quick.
	l = flLook{Root: `D:\P`}
	for i := 1; i <= 60000; i++ {
		l.Items = append(l.Items, flFile(fmt.Sprintf("%06d.txt", i), 1, 0))
	}
	start := time.Now()
	if p := plan(flRule{Changes: []flChange{{Do: flcNumber, Where: flInstead, Start: 2, Digits: 6}}}, nil); len(p.Steps) != 60000 || p.Steps[0].From != `D:\P\060000.txt` {
		t.Error(len(p.Steps), p.Skips)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Error(took)
	}
}

// flPhoto is the beginning of a photo with a date in it.
func flPhoto(when string, order binary.ByteOrder, heic bool) []byte {
	b := make([]byte, 80)
	copy(b, "II*\x00")
	if order == binary.BigEndian {
		copy(b, "MM\x00*")
	}
	entry := func(at, tag, kind, n, value int) {
		order.PutUint16(b[at:], 1)
		order.PutUint16(b[at+2:], uint16(tag))
		order.PutUint16(b[at+4:], uint16(kind))
		order.PutUint32(b[at+6:], uint32(n))
		order.PutUint32(b[at+10:], uint32(value))
	}
	order.PutUint32(b[4:], 8)
	entry(8, 0x8769, 4, 1, 30)
	entry(30, 0x9003, 2, 20, 52)
	copy(b[52:], when)
	exif := append([]byte("Exif\x00\x00"), b...)
	if heic {
		return append([]byte("\x00\x00\x00\x18ftypheic and Exif\x00\x00 without one, then "), exif...)
	}
	out := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 4, 1, 2, 0xFF, 0xE1, 0, byte(len(exif) + 2)}
	return append(out, exif...)
}

func TestMoveNamesPhotoDates(t *testing.T) {
	const at = "2024:08:15 18:22:01"
	want := time.Date(2024, 8, 15, 18, 22, 1, 0, time.Local)
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		for _, heic := range []bool{false, true} {
			raw := flPhoto(at, order, heic)
			if got := flPhotoDate(raw); !got.Equal(want) {
				t.Errorf("%v %t: %s", order, heic, got)
			}
			// Whatever is cut off or damaged, it only finds nothing or something.
			for n := range raw {
				flPhotoDate(raw[:n])
				for _, v := range []byte{0, 0x7F, 0xFF} {
					bad := append([]byte{}, raw...)
					bad[n] = v
					flPhotoDate(bad)
				}
			}
		}
	}
	if !flPhotoDate(flPhoto("0000:00:00 00:00:00", binary.LittleEndian, false)).IsZero() {
		t.Error("a camera without a clock")
	}
	f := flStart(`D:\M\a.jpg=`+string(flPhoto(at, binary.LittleEndian, false)), `D:\M\b.jpg=none`, `D:\M\s\c.jpg=`+string(flPhoto(at, binary.LittleEndian, false)))
	for _, deep := range []bool{false, true} {
		r := flRule{Deep: deep, Changes: []flChange{{Do: flcDate, Date: flShot, Where: flInstead}}}
		j := &flJob{}
		ctx, _ := j.begin(flStatus{Looking: true})
		j.finish(ctx, j.look(context.Background(), f, flAsk{Root: `D:\M`, Do: flRename, Taken: r.wants()}))
		p, err := flPlanRename(*j.status().Look, flTestGuard(), r, nil, flNow)
		if n := map[bool]int{false: 1, true: 2}[deep]; err != nil || len(p.Steps) != n || len(p.Skips) != 1 || p.Skips[0].Why != flNoPhotoDate {
			t.Errorf("%t: %+v %v", deep, p, err)
		}
	}
}
