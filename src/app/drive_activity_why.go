//go:build drivetoolkit

package main

// Says in plain words why a drive works (rule 466). Only what the name of a
// program or file really tells; otherwise the row says what is read or written.

import (
	"fmt"
	"strings"
)

const (
	acQuiet = 0.02 // below that a drive rests
	acSlow  = 50.0 // milliseconds for a request that a person notices
)

// acLevel is one word for how busy a drive is.
func acLevel(busy float64) string {
	switch {
	case busy < acQuiet:
		return "Resting"
	case busy < 0.3:
		return "A little busy"
	case busy < 0.8:
		return "Busy"
	}
	return "Very busy"
}

type acReason struct {
	names []string // starts of a program's file name, or a service's own name
	why   string
}

var acPrograms = []acReason{
	{[]string{"msmpeng.exe", "mpdefendercoreservice.exe", "nissrv.exe", "mpcmdrun.exe"}, "Microsoft Defender checks files for viruses"},
	{[]string{"sentinelagent.exe", "sentinelservicehost.exe", "sentinelstaticengine", "csfalconservice.exe", "ekrn.exe", "avp.exe", "avgsvc.exe", "avastsvc.exe", "bdservicehost.exe", "mbamservice.exe"}, "The virus protection checks files"},
	{[]string{"searchindexer.exe", "searchprotocolhost.exe", "searchfilterhost.exe"}, "Windows prepares its search"},
	{[]string{"tiworker.exe", "trustedinstaller.exe", "mousocoreworker.exe", "usoclient.exe", "wuauclt.exe", "setuphost.exe"}, "Windows looks for updates or installs them"},
	{[]string{"defrag.exe", "dfrgui.exe"}, "Windows optimizes a drive"},
	{[]string{"wbengine.exe", "vssvc.exe"}, "Windows makes a backup or a snapshot"},
	{[]string{"compattelrunner.exe"}, "Windows checks which programs fit its next version"},
	{[]string{"cleanmgr.exe", "dismhost.exe"}, "Windows cleans up or repairs its files"},
	{[]string{"vmwp.exe", "vmmem", "vmware-vmx.exe", "virtualboxvm.exe"}, "A virtual machine uses its disk"},
	{[]string{"onedrive.exe", "dropbox.exe", "googledrivefs.exe", "iclouddrive.exe"}, "Keeps files the same as in the cloud"},
	{[]string{"chrome.exe", "msedge.exe", "firefox.exe", "brave.exe", "opera.exe", "msedgewebview2.exe"}, "Keeps web pages and their data"},
	{[]string{"sqlservr.exe"}, "A database works with its files"},
	{[]string{"registry"}, "Windows keeps its settings"},
	{[]string{"memory compression"}, "Windows uses the drive as extra memory"},
}

// By the name a service is listed under inside Windows.
var acServices = map[string]string{
	"wuauserv":       "Windows looks for updates or installs them",
	"usosvc":         "Windows looks for updates or installs them",
	"dosvc":          "Windows downloads updates",
	"bits":           "Windows downloads something in the background",
	"sysmain":        "Windows gets programs ready that you often use",
	"defragsvc":      "Windows optimizes a drive",
	"eventlog":       "Windows writes its logs",
	"diagtrack":      "Windows collects diagnostic data",
	"wsearch":        "Windows prepares its search",
	"swprv":          "Windows makes a snapshot",
	"dps":            "Windows looks for problems",
	"windefend":      "Microsoft Defender checks files for viruses",
	"cryptsvc":       "Windows checks signatures of programs",
	"storsvc":        "Windows looks after the space on the drives",
	"appxsvc":        "Windows installs or updates apps",
	"installservice": "Windows installs or updates apps",
	"winmgmt":        "Windows answers questions of other programs about this computer",
	"vmms":           "Windows looks after virtual machines",
}

// acKnown is why a file is used that Windows itself keeps, "" for others.
func acKnown(path string) string {
	p := strings.ToLower(path)
	name := p[strings.LastIndexByte(p, '\\')+1:]
	in := func(parts ...string) bool {
		for _, s := range parts {
			if strings.Contains(p, s) {
				return true
			}
		}
		return false
	}
	end := func(parts ...string) bool {
		for _, s := range parts {
			if strings.HasSuffix(name, s) {
				return true
			}
		}
		return false
	}
	switch {
	case name == "pagefile.sys" || name == "swapfile.sys":
		return "Windows uses the drive as extra memory. Closing programs helps"
	case name == "hiberfil.sys":
		return "Windows keeps what is open, for the next start"
	case in(`:\$`) || in(`\$extend\`):
		return "The drive's own list of files"
	case in(`\system volume information\`):
		return "Restore points and snapshots"
	case in(`\system32\config\`) || strings.HasPrefix(name, "ntuser.dat") || strings.HasPrefix(name, "usrclass.dat"):
		return "Settings of Windows and programs"
	case end(".vhdx", ".avhdx", ".vhd", ".vmdk", ".vdi"):
		return "The disk of a virtual machine"
	case in(`\softwaredistribution\`):
		return "Windows updates"
	case in(`\windows\prefetch\`):
		return "Helps programs start faster"
	case end(".evtx", ".etl"):
		return "A log of Windows"
	case in(`\search\data\applications\windows\`):
		return "The index of Windows' search"
	case end(".mdf", ".ndf", ".ldf"):
		return "A database"
	}
	return ""
}

func acFileName(path string) string { return path[strings.LastIndexByte(path, '\\')+1:] }

func acDoes(u acUse) string {
	switch {
	case u.Read > 4*u.Write:
		return "Reads"
	case u.Write > 4*u.Read:
		return "Writes"
	}
	return "Reads and writes"
}

// acWhyProgram explains a program by what it is, or else by the file it uses
// most.
func acWhyProgram(image, label, known, file string, u acUse) string {
	if known != "" {
		return known
	}
	image = strings.ToLower(image)
	for _, r := range acPrograms {
		for _, n := range r.names {
			if image != "" && strings.HasPrefix(image, n) {
				return r.why
			}
		}
	}
	if label == "Windows" {
		if why := acKnown(file); why != "" {
			return why
		}
	}
	if !strings.Contains(file, `\`) {
		return acDoes(u) + " many files"
	}
	return acDoes(u) + " " + acFileName(file)
}

// acServiceWhy explains the services one process runs, by the names Windows
// lists them under.
func acServiceWhy(names []string) string {
	for _, n := range names {
		n = strings.ToLower(n)
		if at := strings.IndexByte(n, '_'); at > 0 { // one for each person signed in
			n = n[:at]
		}
		if why := acServices[n]; why != "" {
			return why
		}
	}
	return ""
}

func acWhyFile(path, program string, u acUse) string {
	if why := acKnown(path); why != "" {
		return why
	}
	if !strings.Contains(path, `\`) {
		return "Used by " + program
	}
	does := map[string]string{"Reads": "Read by ", "Writes": "Written by ", "Reads and writes": "Read and written by "}[acDoes(u)]
	return does + program
}

func acRate(perSecond float64) string {
	switch {
	case perSecond >= 1e9:
		return fmt.Sprintf("%.1f GB/s", perSecond/1e9)
	case perSecond >= 10e6:
		return fmt.Sprintf("%.0f MB/s", perSecond/1e6)
	case perSecond >= 1e6:
		return fmt.Sprintf("%.1f MB/s", perSecond/1e6)
	case perSecond >= 1e3:
		return fmt.Sprintf("%.0f KB/s", perSecond/1e3)
	}
	return "0"
}

func (d *acDrive) title() string {
	if len(d.Letters) == 0 {
		return fmt.Sprintf("Drive %d", d.Number)
	}
	return strings.Join(d.Letters, ": ") + ":"
}

// acHeadline is the answer to "which drive is busy, and why".
func acHeadline(v acView, disk int) (title, text string) {
	var d *acDrive
	for i := range v.Drives {
		c := &v.Drives[i]
		if c.Gone || disk >= 0 && c.Number != disk {
			continue
		}
		if d == nil || acRecent(c.Past) > acRecent(d.Past) {
			d = c
		}
	}
	if d == nil || len(d.Past) == 0 {
		return "Watching the drives…", "The first numbers come in a moment."
	}
	busy := acRecent(d.Past)
	if busy < acQuiet {
		if disk >= 0 || len(v.Drives) == 1 {
			return d.title() + " is resting", "Hardly anything uses it now."
		}
		return "All drives are resting", "Hardly anything uses them now."
	}
	title = fmt.Sprintf("%s is busy %d%% of the time", d.title(), int(busy*100+0.5))
	if l, ok := v.Lead[d.Number]; ok {
		text = fmt.Sprintf("%s causes %s of it. %s.", l.Name, acPercent(l.Share), strings.TrimSuffix(l.Why, "."))
	}
	if wait := acRecent(d.Waits); wait >= acSlow && busy >= 0.5 {
		text = strings.TrimSpace(text + fmt.Sprintf(" Each request takes %d ms, so programs have to wait for this drive.", int(wait+0.5)))
	}
	return title, text
}

func acPercent(share float64) string {
	if share > 0 && share < 0.01 {
		return "< 1%"
	}
	return fmt.Sprintf("%d%%", int(share*100+0.5))
}
