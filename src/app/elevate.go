package main

import (
	"strconv"
	"strings"
)

// Restart as administrator (2026-12-08, owner: "if the app must be run as
// administrator at any time, it should specify that and allow opening as
// administrator from the app"). The application asks Windows for
// administrator rights when it starts; when that is refused, or it runs
// without them anyway, every step that needs them says so and offers
// Restart as administrator (/api/restart-admin), which starts this same
// program through Windows' own elevation prompt and closes this copy once
// the new one has been allowed.

// elevateWaitArg tells the copy started by Restart as administrator to
// wait for this copy to close first, so the two never hold the receiver
// port, the window or the settings files at once.
const elevateWaitArg = "--wait-for-pid"

// elevateWaitPID returns the process ID the new copy waits for, or 0.
func elevateWaitPID(args []string) uint32 {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == elevateWaitArg {
			n, err := strconv.ParseUint(strings.TrimSpace(args[i+1]), 10, 32)
			if err != nil || n == 0 {
				return 0
			}
			return uint32(n)
		}
	}
	return 0
}

// elevateTriedArg marks a copy that this program started through Windows'
// elevation prompt. Windows can accept that and still start it without
// administrator rights; without the mark, each such copy started the next one,
// without end (rule 514).
const elevateTriedArg = "--elevation-asked"

const elevateNoRightsText = "The application was started again, but still without administrator rights. The account that is signed in may not be an administrator of this computer."

func elevateTried(args []string) bool {
	for _, a := range args {
		if a == elevateTriedArg {
			return true
		}
	}
	return false
}

// elevateTryArgs is what the next copy gets: the same arguments and the mark,
// last, because some arguments count only in first place.
func elevateTryArgs(args []string) []string {
	out := append([]string{}, args...)
	if !elevateTried(out) {
		out = append(out, elevateTriedArg)
	}
	return out
}

// elevateStartupText is shown when Windows did not start the application
// with administrator rights. Retry asks Windows again.
func elevateStartupText(reason string) string {
	text := "Server Inventory and Migration Manager needs administrator rights on this computer.\r\n\r\n" +
		"It reads this server's configuration, restores, moves file shares, receives and sends disks, and changes boot and firewall settings, and Windows allows these only to an administrator.\r\n\r\n" +
		"Choose Retry, then Yes when Windows asks whether to allow it. If Windows asks for an account, use one that is an administrator of this computer."
	if strings.TrimSpace(reason) != "" {
		text += "\r\n\r\nWindows said: " + strings.TrimSpace(reason)
	}
	return text
}

// elevateRefusedText explains a refused or failed restart in plain words.
// ShellExecute answers 5 (access denied) or error 1223 when the person
// chose No at Windows' prompt.
func elevateRefusedText(code uintptr, err error) string {
	if code == 5 || (err != nil && strings.Contains(err.Error(), "1223")) || (err != nil && strings.Contains(strings.ToLower(err.Error()), "canceled by the user")) {
		return "Windows did not allow it: the prompt was answered No or closed. Choose Restart as administrator again and pick Yes, with an account that is an administrator of this computer."
	}
	if err != nil {
		return "Windows could not start the application as administrator: " + err.Error()
	}
	return "Windows could not start the application as administrator (code " + strconv.FormatUint(uint64(code), 10) + ")."
}

// adminFix is the button every refusal for missing administrator rights
// carries (the page's msgFixes.elevate).
func adminFix() *userFix { return &userFix{Label: "Restart as administrator", Action: "elevate"} }
