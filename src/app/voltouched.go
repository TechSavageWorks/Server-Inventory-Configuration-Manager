package main

import (
	"encoding/binary"
	"strings"
	"time"
)

// Files the moved server changed (rule 397). A compare goes by size and
// modified time, so a file it changed that kept both would stay as it left it.
// Before the first compare after a rollback, those files get a modified time
// that no source file has, and the compare copies them again.

// vsTouchedSlack covers a moved server whose clock ran a little behind.
const vsTouchedSlack = 15 * time.Minute

// vsTouchedTime is that modified time.
var vsTouchedTime = time.Date(1987, 6, 5, 4, 3, 21, 123456700, time.UTC)

// vsLateTimeExt are files that programs keep open and write in place, at a
// fixed size. Windows writes their times when they are closed, so after a hard
// power-off neither time says that they changed.
var vsLateTimeExt = map[string]bool{
	// SQL Server, Exchange, Active Directory and other ESE stores.
	".mdf": true, ".ndf": true, ".ldf": true, ".edb": true, ".stm": true, ".jrs": true, ".chk": true, ".dit": true, ".jfm": true, ".log": true, ".sdf": true,
	// Other databases.
	".ibd": true, ".dbf": true, ".ctl": true, ".fdb": true, ".gdb": true, ".mdb": true, ".accdb": true, ".db": true, ".sqlite": true, ".sqlite3": true, ".wal": true, ".nsf": true, ".btr": true, ".mkd": true, ".dat": true, ".idx": true,
	// Mailboxes and virtual disks.
	".pst": true, ".ost": true, ".vhd": true, ".vhdx": true, ".avhd": true, ".avhdx": true, ".vhds": true, ".vmdk": true, ".vdi": true, ".qcow2": true, ".img": true,
	// PostgreSQL and MySQL name theirs without one.
	"": true,
}

// vsFileTouched says whether a copied file has to be copied again after the
// moved server ran since ran: it changed there, or its times cannot tell.
func vsFileTouched(name string, changed, ran time.Time) bool {
	ext := ""
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		ext = strings.ToLower(name[i:])
	}
	return vsLateTimeExt[ext] || !changed.Before(ran.Add(-vsTouchedSlack))
}

// vsNeverCopied says whether the copy leaves a path out (vsRobocopyArgsFor).
// Such a file is the target's own; its page file cannot even be opened.
func vsNeverCopied(rel string, system bool) bool {
	switch strings.ToLower(rel[strings.LastIndexByte(rel, '\\')+1:]) {
	case "system volume information", "$recycle.bin", "pagefile.sys", "hiberfil.sys", "swapfile.sys":
		return true
	}
	return system && vsIsSystemExcludedPath(rel)
}

// vsNeedsTouchedLook says whether that look is still due for a drive; it is
// made once for each time the moved server ran, because a file copied again
// has a new change time too.
func vsNeedsTouchedLook(p vsPair, ran time.Time) bool {
	return p.Recompare && p.Dest != "" && !ran.IsZero() && !p.TouchedFor.Equal(ran)
}

// vsTouchedNote is a drive's progress while those files are copied again.
// done counts what robocopy wrote, so it also holds other changed files.
func vsTouchedNote(done, total int64) string {
	if total <= 0 {
		return ""
	}
	if done > total {
		done = total
	}
	return "Copying again what the moved server may have changed, in place: " + vmFormatBytes(done) + " of " + vmFormatBytes(total) + "."
}

// vsUsnWritten are the change journal's reasons that say a file's contents, or
// a named stream's, changed; and that it was created.
const vsUsnWritten = 0x1 | 0x2 | 0x4 | 0x10 | 0x20 | 0x40 | 0x100

// vsJournalLook collects from a change journal which files were written since
// Since. Windows notes the first write to an open file at once, so the journal
// also names a file that was still open at a hard power-off, whose own times
// say nothing (rule 401).
type vsJournalLook struct {
	Since time.Time
	Files map[uint64]bool
	// First is the oldest record's time: what happened before it is unknown.
	First time.Time
}

// vsJournalLookMax bounds the memory one look may take.
const vsJournalLookMax = 4 << 20

// Read takes the records of one journal answer, without its leading position.
// It answers false when they cannot be read or are too many.
func (l *vsJournalLook) Read(buf []byte) bool {
	le := binary.LittleEndian
	since := l.Since.Add(-vsTouchedSlack)
	for len(buf) > 0 {
		if len(buf) < 60 {
			return false
		}
		n := int(le.Uint32(buf))
		if n < 60 || n > len(buf) || le.Uint16(buf[4:]) != 2 {
			return false
		}
		at := time.Unix(0, (int64(le.Uint64(buf[32:]))-116444736000000000)*100)
		if l.First.IsZero() || at.Before(l.First) {
			l.First = at
		}
		if !at.Before(since) && le.Uint32(buf[40:])&vsUsnWritten != 0 {
			if l.Files == nil {
				l.Files = map[uint64]bool{}
			}
			l.Files[le.Uint64(buf[8:])] = true
			if len(l.Files) > vsJournalLookMax {
				return false
			}
		}
		buf = buf[n:]
	}
	return true
}

// Whole says whether the journal reaches back to when the moved server began.
func (l *vsJournalLook) Whole() bool { return !l.First.IsZero() && l.First.Before(l.Since) }
