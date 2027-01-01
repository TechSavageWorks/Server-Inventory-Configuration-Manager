package main

import (
	"errors"
	"fmt"
	"strings"
)

const vsNamedBig = 64 << 20

// vsNamedSplit takes the files that come from a shadow copy anyway off the
// plan, and the large ones, of which only the changed blocks are sent.
func vsNamedSplit(files []vsChange, held []string, size func(string) int64) (small, big []vsChange) {
	for _, c := range files {
		switch {
		case containsFold(held, c.Path):
		case vsDataOnly(c.Reason) && size(c.Path) >= vsNamedBig:
			big = append(big, c)
		default:
			small = append(small, c)
		}
	}
	return small, big
}

// vsNamedState is what the old drive and the copy say about one path after a
// run of robocopy.
type vsNamedState struct {
	Gone bool // no longer on the old server
	Dir  bool
	Same bool // the copy has the same size and time
}

// vsNamedSettle explains a run by name that did not copy every file (rule
// 703). A file that was deleted meanwhile is left out: its deletion comes
// after the journal position of this pass, so the next pass does it. A file
// that could not be read goes to the shadow copy. Anything else is an error,
// and the drive is compared whole. rels are the files the run was for, or
// nil for a whole folder.
func vsNamedSettle(text, source string, summary vsRobocopySummary, rels []string, state func(rel string) (vsNamedState, error)) (held, gone []string, err error) {
	root := strings.ToLower(strings.TrimRight(source, `\`)) + `\`
	settled := map[string]bool{}
	settle := func(rel, why string, failed bool) error {
		key := strings.ToLower(rel)
		if settled[key] {
			return nil
		}
		st, err := state(rel)
		if err != nil {
			return fmt.Errorf("%s could not be read: %v", rel, err)
		}
		switch {
		case st.Gone:
			gone = append(gone, rel)
		case st.Dir:
			return fmt.Errorf("%s: %s", rel, why)
		case failed || !st.Same:
			held = append(held, rel)
		}
		settled[key] = true
		return nil
	}
	details := vsFailedFileDetails(text, 0)
	for _, d := range details {
		if !strings.HasPrefix(strings.ToLower(d.Path), root) {
			return nil, nil, errors.New(vsFormatFailedFile(d))
		}
		if err := settle(strings.TrimRight(d.Path[len(root):], `\`), d.Reason, true); err != nil {
			return nil, nil, err
		}
	}
	if lost := summary.Files[4] + summary.Dirs[4]; lost > int64(len(settled)) {
		return nil, nil, fmt.Errorf("robocopy could not copy %d files", lost)
	}
	if len(rels) > 0 && summary.Files[1]+int64(len(held)) != int64(len(rels)) {
		for _, rel := range rels {
			if err := settle(rel, "could not be copied", false); err != nil {
				return nil, nil, err
			}
		}
	}
	return held, gone, nil
}

// vsNamedDenied takes the files that can't be read over the network off the
// plan: the pass's shadow copy takes them. A folder stays and fails the plan.
func vsNamedDenied(changes []vsChange, open []string, denied func(rel string) bool) (left []vsChange, leftOpen, held []string) {
	for _, c := range changes {
		if c.Directory || !denied(c.Path) {
			left = append(left, c)
		} else if !containsFold(held, c.Path) {
			held = append(held, c.Path)
		}
	}
	for _, rel := range open {
		if !denied(rel) {
			leftOpen = append(leftOpen, rel)
		} else if !containsFold(held, rel) {
			held = append(held, rel)
		}
	}
	return left, leftOpen, held
}
