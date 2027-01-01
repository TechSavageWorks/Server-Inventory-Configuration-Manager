package main

import (
	"errors"
	"strings"
	"testing"
)

func TestVSNamedSplit(t *testing.T) {
	files := []vsChange{{"hive", 1, false}, {"big.vhd", vsUsnDataOverwrite, false}, {"big.new", 0x100 | 2, false}, {"small", 1, false}}
	size := func(rel string) int64 {
		if rel == "small" {
			return 10
		}
		return vsNamedBig
	}
	small, big := vsNamedSplit(files, []string{"HIVE"}, size)
	if len(small) != 2 || small[0].Path != "big.new" || small[1].Path != "small" || len(big) != 1 || big[0].Path != "big.vhd" {
		t.Fatal(small, big)
	}
}

// Rule 703, lab finding 399 again: one file deleted or locked during a copy by
// name made the pass compare the whole Windows drive.
func TestVSNamedSettle(t *testing.T) {
	const source = `\\ELM\C$`
	line := func(code, path string) string {
		return `2027/01/01 15:00:00 ERROR ` + code + ` (0x00000000) Copying File ` + path + "\r\nwhy.\r\n"
	}
	states := map[string]vsNamedState{`Windows\gone.log`: {Gone: true}, `Windows\late.log`: {Gone: true}, `Windows\same.txt`: {Same: true}, `Windows\other.txt`: {}, `Windows\locked.db`: {Same: true}, `Windows\folder`: {Dir: true}}
	state := func(rel string) (vsNamedState, error) {
		st, ok := states[rel]
		if !ok {
			return st, errors.New("the network path was not found")
		}
		return st, nil
	}
	sum := func(copied, failed, dirs int64) (s vsRobocopySummary) {
		s.Found, s.Files[1], s.Files[4], s.Dirs[4] = true, copied, failed, dirs
		return s
	}
	for name, c := range map[string]struct {
		text       string
		sum        vsRobocopySummary
		rels       []string
		held, gone string
		err        string
	}{
		"gone and locked":       {text: line("2", source+`\Windows\gone.log`) + line("32", source+`\Windows\locked.db`), sum: sum(1, 2, 0), rels: []string{`Windows\same.txt`, `Windows\gone.log`, `Windows\locked.db`}, held: `Windows\locked.db`, gone: `Windows\gone.log`},
		"denied":                {text: line("5", source+`\Windows\locked.db`), sum: sum(0, 1, 0), rels: []string{`Windows\locked.db`}, held: `Windows\locked.db`},
		"gone without a word":   {sum: sum(1, 0, 0), rels: []string{`Windows\same.txt`, `Windows\late.log`}, gone: `Windows\late.log`},
		"missing but there":     {sum: sum(1, 0, 0), rels: []string{`Windows\same.txt`, `Windows\other.txt`}, held: `Windows\other.txt`},
		"in a folder":           {text: line("2", source+`\Windows\gone.log`), sum: sum(5, 1, 0), gone: `Windows\gone.log`},
		"a folder":              {text: line("5", source+`\Windows\folder`), sum: sum(5, 0, 1), err: `Windows\folder: `},
		"more than it names":    {text: line("2", source+`\Windows\gone.log`), sum: sum(5, 2, 0), err: "could not copy 2 files"},
		"on the new server":     {text: line("112", `D:\Received\same.txt`), sum: sum(0, 1, 0), err: "same.txt"},
		"the connection is out": {text: line("53", source+`\Windows\unknown.txt`), sum: sum(0, 1, 0), err: "could not be read"},
	} {
		held, gone, err := vsNamedSettle(c.text, source, c.sum, c.rels, state)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err != nil || strings.Join(held, ",") != c.held || strings.Join(gone, ",") != c.gone {
			t.Errorf("%s: held %q gone %q err %v", name, held, gone, err)
		}
	}
	changes, open, denied := vsNamedDenied([]vsChange{{"a", 1, false}, {"b", 1, false}, {"d", 1, true}}, []string{"b", "c"}, func(rel string) bool { return rel != "a" && rel != "c" })
	if len(changes) != 2 || changes[1].Path != "d" || len(open) != 1 || open[0] != "c" || len(denied) != 1 || denied[0] != "b" {
		t.Error(changes, open, denied)
	}
}
