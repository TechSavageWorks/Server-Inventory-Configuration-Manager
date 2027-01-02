//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"strings"
)

// LookMarks has the change journal's position of every drive with a letter on
// the disks.
func (p replWindowsPlatform) LookMarks(disks []string) []replLookDrive {
	listed, err := p.ListDisks()
	if err != nil {
		return nil
	}
	system := strings.ToUpper(strings.TrimSuffix(os.Getenv("SystemDrive"), ":"))
	var out []replLookDrive
	for _, disk := range listed {
		if !containsFold(disks, disk.ID) {
			continue
		}
		for _, v := range disk.Volumes {
			for _, mount := range v.Mounts {
				letter := strings.ToUpper(strings.TrimRight(mount, `:\`))
				if len(letter) != 1 || letter[0] < 'A' || letter[0] > 'Z' {
					continue
				}
				out = append(out, replLookDrive{Letter: letter, System: letter == system, Mark: vsReadFinalChanges(context.Background(), vsJournalRequest{Drive: letter}).Cursor})
				break
			}
		}
	}
	return out
}

func (replWindowsPlatform) LookChanges(ctx context.Context, d replLookDrive) ([]vsChange, string) {
	if d.Mark.ID == "" {
		return nil, "Windows keeps no change journal for it"
	}
	reply := vsReadFinalChanges(ctx, vsJournalRequest{Drive: d.Letter, Since: d.Mark})
	if ok, why := vsFinalReplyCheck(d.Mark, reply); !ok {
		return nil, why
	}
	return reply.Changes, ""
}

// LookGone says whether a file of this computer's own drives no longer exists.
func (replWindowsPlatform) LookGone(path string) bool {
	_, err := os.Lstat(`\\?\` + path)
	return errors.Is(err, os.ErrNotExist)
}
