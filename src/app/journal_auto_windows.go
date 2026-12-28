package main

// The agent makes a small change journal larger by itself (rule 436): before
// the first full copy, and again when a round finds it too short.

import (
	"errors"
	"strings"
	"sync"
)

// journalAutoSaid keeps the last reason given for each job and volume, so a
// drive that stays too full is not in the log every round.
var journalAutoSaid sync.Map

func replGrowJournals(job string, marks map[string]replMark, log func(string)) {
	for name, mark := range marks {
		folder := strings.TrimSuffix(name, `\`) + `\`
		used, total, ok := vsSpace(folder)
		want := journalAutoWant(mark.Size, total)
		if !ok || want == 0 {
			continue
		}
		label := replVolumeLabel(folder)
		was, is, err := mark.Size, mark.Size, error(nil)
		if full := journalAutoRoom(label, want-mark.Size, total-used, total); full != "" {
			err = errors.New(full)
		} else {
			was, is, err = vsGrowJournalAt(strings.TrimSuffix(name, `\`), folder, label, want)
		}
		if err == nil && is <= was {
			continue
		}
		text := journalAutoText(label, was, is, err)
		if err != nil {
			if said, _ := journalAutoSaid.Load(job + name); said == err.Error() {
				continue
			}
			journalAutoSaid.Store(job+name, err.Error())
		} else {
			mark.Size = is
			marks[name] = mark
		}
		log(text)
	}
}

// replGrowShortJournals does it for the drives this round had to read whole.
// Where it cannot, the drive keeps its button.
func replGrowShortJournals(opened *replOpenedDisks, log func(string)) {
	for i := range opened.Short {
		s := &opened.Short[i]
		if !s.now || s.Want == 0 || s.Drive == "" {
			continue
		}
		label := s.Drive + ":"
		used, total, ok := vsSpace(label + `\`)
		if !ok {
			continue
		}
		was, is, err := s.Size, s.Size, error(nil)
		if full := journalAutoRoom(label, s.Want-s.Size, total-used, total); full != "" {
			err = errors.New(full)
		} else {
			was, is, err = vsGrowJournal(s.Drive, s.Want)
		}
		log(journalAutoText(label, was, is, err))
		if err == nil && is > s.Size {
			s.grown(is)
		}
	}
}

// replVolumeLabel is a volume's drive letter or folder, or what it is without
// one.
func replVolumeLabel(volume string) string {
	if mounts := vmVolumeMounts(volume); len(mounts) > 0 {
		return strings.TrimSuffix(mounts[0], `\`)
	}
	return "a volume without a drive letter"
}
