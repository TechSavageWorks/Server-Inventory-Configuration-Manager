package main

// Gentle motion (rule 357, James 2026-12-21: "I'd like any of the side
// drawers or opening windows and tabs to be animated gently when they can be,
// and on lower performance systems avoid those animations. It must feel
// smooth and responsive."). The page animates drawers, windows, menus and
// tabs as they open, only while html has the ui-motion class. Help > Settings
// > Animations chooses Automatic (the default), On or Off. Automatic leaves
// them off where they would stutter or cost the most: a Remote Desktop
// session, Server Core, Windows set not to show animations, two or fewer
// processors or under 4 GB of memory. The page adds its own checks (Windows'
// reduced-motion setting, its frame rate) and turns them off for the session
// when an animation stutters.
const (
	motionAuto = ""
	motionOn   = "on"
	motionOff  = "off"
)

// motionHost is what the page is told about this computer.
type motionHost struct {
	// Low is true when Automatic should leave animations off here.
	Low bool `json:"low"`
	// Reason says why, in plain words, for the Settings hint.
	Reason string `json:"reason,omitempty"`
}

// motionMachine is what Windows reports; motionVerdict turns it into the
// answer, so the choice is tested on every platform.
type motionMachine struct {
	RemoteSession bool
	ServerCore    bool
	AnimationsOff bool
	Processors    int
	MemoryMB      int64
}

func motionVerdict(m motionMachine) motionHost {
	switch {
	case m.RemoteSession:
		return motionHost{Low: true, Reason: "This is a Remote Desktop session."}
	case m.AnimationsOff:
		return motionHost{Low: true, Reason: "Windows is set not to show animations."}
	case m.ServerCore:
		return motionHost{Low: true, Reason: "This computer runs Server Core."}
	case m.Processors > 0 && m.Processors <= 2:
		return motionHost{Low: true, Reason: "This computer has two or fewer processors."}
	case m.MemoryMB > 0 && m.MemoryMB < 4096:
		return motionHost{Low: true, Reason: "This computer has less than 4 GB of memory."}
	}
	return motionHost{}
}
