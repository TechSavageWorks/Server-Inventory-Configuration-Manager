//go:build windows

package continuousrepl

import (
	"encoding/binary"
	"errors"

	"golang.org/x/sys/windows"
)

const fsctlQueryUsnJournal = 0x000900F4

// JournalPosition is a volume's NTFS change journal as it is now.
type JournalPosition struct {
	Journal uint64
	Lowest  int64
	Next    int64
}

// QueryJournal reads the change journal of a volume device (`\\.\C:`) or a
// shadow copy device. Read inside a snapshot, Next is that snapshot's exact
// Boundary. Needs administrator rights; it never creates or changes the
// journal.
func QueryJournal(device string) (JournalPosition, error) {
	name, err := windows.UTF16PtrFromString(device)
	if err != nil {
		return JournalPosition{}, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return JournalPosition{}, err
	}
	defer windows.CloseHandle(h)
	out := make([]byte, 80)
	var n uint32
	if err = windows.DeviceIoControl(h, fsctlQueryUsnJournal, nil, 0, &out[0], uint32(len(out)), &n, nil); err != nil {
		return JournalPosition{}, err
	}
	if n < 32 {
		return JournalPosition{}, errors.New("short change journal reply")
	}
	return JournalPosition{
		Journal: binary.LittleEndian.Uint64(out),
		Next:    int64(binary.LittleEndian.Uint64(out[16:])),
		Lowest:  int64(binary.LittleEndian.Uint64(out[24:])),
	}, nil
}

// Continuous checks this position against a durable boundary of the same
// volume (CheckContinuity).
func (p JournalPosition) Continuous(since Boundary, volume string) error {
	return CheckContinuity(since, volume, p.Journal, p.Lowest, p.Next)
}
