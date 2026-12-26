package main

import (
	"errors"
	"fmt"
	"strings"
)

// An empty disk the application formats for a data drive has no letter until
// the cutover: it is mounted in the application's own folder, Volumes\D
// (rule 476). Such a folder is a safe place for a copy only while a volume
// is mounted in it. Without one, the same path is a plain folder on this
// computer's Windows drive.

// vsMountProbe is what the check asks Windows.
type vsMountProbe struct {
	// volume is the name, \\?\Volume{...}\, of the volume mounted exactly at
	// a drive root or folder; an error when none is.
	volume func(path string) (string, error)
	// fixed says that a volume is a local fixed one.
	fixed func(volume string) bool
	// plain refuses a path with a link anywhere in it.
	plain func(path string) error
}

// vsOwnMount is the folder without its closing backslash when dest is a
// folder right inside root, the application's Volumes folder.
func vsOwnMount(dest, root string) (string, bool) {
	folder, root := strings.TrimRight(dest, `\`), strings.TrimRight(root, `\`)
	if root == "" || len(folder) <= len(root)+1 || !strings.EqualFold(folder[:len(root)+1], root+`\`) {
		return "", false
	}
	name := folder[len(root)+1:]
	if name == "." || name == ".." || strings.ContainsAny(name, `\/:`) {
		return "", false
	}
	return folder, true
}

// vsCheckOwnMount proves that dest is a local fixed volume, other than the
// Windows one, mounted in the application's own folder.
func vsCheckOwnMount(dest, root, system string, ask vsMountProbe) error {
	folder, ok := vsOwnMount(dest, root)
	if !ok {
		return errors.New("cannot verify the receiving volume safely")
	}
	// The folder itself is a mount point, so only the way to it is checked.
	if err := ask.plain(strings.TrimRight(root, `\`)); err != nil {
		return err
	}
	volume, err := ask.volume(folder + `\`)
	if err != nil || volume == "" {
		return fmt.Errorf("no drive is mounted in %s, so the copy would land on this computer's Windows drive", folder)
	}
	windows, err := ask.volume(strings.TrimRight(system, `\`) + `\`)
	if err != nil || windows == "" {
		return errors.New("cannot tell this computer's Windows drive from the receiving drive")
	}
	if strings.EqualFold(volume, windows) {
		return fmt.Errorf("%s leads to this computer's Windows drive", folder)
	}
	if !ask.fixed(volume) {
		return errors.New("the receiving drive must be a local fixed volume")
	}
	return nil
}

// vsInside is the part of path below dest, which may end with a backslash;
// ok is false when path is not dest or below it.
func vsInside(path, dest string) (rel string, ok bool) {
	top := strings.TrimRight(dest, `\`)
	if top == "" || len(path) < len(top) || !strings.EqualFold(path[:len(top)], top) {
		return "", false
	}
	if rel = path[len(top):]; rel != "" && rel[0] != '\\' {
		return "", false
	}
	return strings.Trim(rel, `\`), true
}

// vsNoteDestProblems notes on each drive of a plan why its destination cannot
// be used now, for the readiness (rule 476).
func vsNoteDestProblems(plan *vsPlan, check func(vsPair) error) {
	if plan == nil {
		return
	}
	for i := range plan.Pairs {
		p := &plan.Pairs[i]
		p.DestProblem = ""
		// The Windows folder is made by the first pass.
		if strings.TrimSpace(p.Dest) == "" || p.System && (!vsFilesSystem(plan) || p.LastOK.IsZero()) {
			continue
		}
		if err := check(*p); err != nil {
			p.DestProblem = err.Error()
		}
	}
}

// rdyDestProblem is the first drive whose destination cannot be used.
func rdyDestProblem(plan *vsPlan) string {
	if plan == nil {
		return ""
	}
	for _, p := range plan.Pairs {
		if p.DestProblem != "" {
			return strings.ToUpper(p.Letter) + ": " + p.DestProblem
		}
	}
	return ""
}
