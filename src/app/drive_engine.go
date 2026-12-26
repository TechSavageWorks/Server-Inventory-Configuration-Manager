//go:build drivetoolkit

package main

import "io"

// mvEngine is everything the window asks of Windows.
type mvEngine interface {
	// Look reads the drives. show gets what is known so far, which may be
	// used for nothing but showing it. With again Windows looks for changes
	// first.
	Look(again bool, show func(mvFacts)) (mvFacts, error)
	Start(mvPlan) error
	Status() mvStatus
	Cancel()
	// CatchUp brings a finished copy on a drive up to date, or finishes one
	// that stopped. With whole it compares everything, otherwise only what may
	// have changed, when that is known. Status and Cancel are those of the copy.
	CatchUp(disk int, whole bool) error
	// Switch turns the computer off to swap the drives, or with keep
	// restarts it once from the drive with the finished copy.
	Switch(disk int, keep, off bool) error
	// Moved is the record when this Windows runs from a finished copy.
	Moved() *mvMoved
	// Settle finishes the first start; the notes say what is left.
	Settle() ([]string, error)
	StartHere() error
	// UseOld takes the old drive offline ("offline"), or connects it for
	// reading only ("read") or as a normal drive ("use").
	UseOld(how string) error

	// Shift moves a partition by so many bytes inside its drive; it can be
	// paused at any moment and continued later, also after a power cut.
	Shift(disk int, guid string, by int64) error
	ContinueShift() error
	PauseShift()
	ShiftStatus() mvStatus
	Shifting() (*shJob, error)

	// Part makes one reviewed change to a partition; Limits says how small
	// one can get, which takes a while.
	Part(ptChange) error
	PartStatus() ptStatus
	Limits(ptChange) (ptLimits, error)

	// The organizing tools: look, then carry a plan out or undo one.
	FilesLook(flAsk) error
	FilesRun(flPlan) error
	FilesUndo(journal string) error
	FilesStatus() flStatus
	FilesStop()
	FilesLast() (journal string, head flLine, steps int)
	FilesGuard() flGuard
	LinkSpot(at, to string) flSpot
	PathThere(path string) bool
	PickFile(title, at string) (string, error)
	FilesThere(root, dest string) flThere
	PickFolder(title, at string) (string, error)

	// Letters lists the drive letters without asking a drive. Volumes also
	// asks for names and sizes, which can wake one that sleeps.
	Letters() ([]spVolume, error)
	Volumes() ([]spVolume, error)
	// Scan finds what uses a volume's space; it only reads.
	Scan(letter string) error
	ScanStatus() spScan
	StopScan()
	Show(path string) error
	SaveTable(name string, write func(io.Writer) error) (path string, err error)
	// Measure finds what Windows can clean up on a volume and how much
	// that frees; Clean removes only the named ones.
	Measure(letter string) error
	Clean(letter string, keys []string) error
	StopClean()
	CleanStatus() spCleanStatus

	// WatchStart begins to watch what the drives do (rule 466), WatchStop
	// ends it. Watching reads nothing from a drive. Watch is what was seen.
	WatchStart() error
	WatchStop()
	Watch(acAsk) acView
}
