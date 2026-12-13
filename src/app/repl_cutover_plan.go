package main

import (
	"errors"
	"fmt"
	"net"
	"strings"
)

// Intent lives with this console's existing job DNS record. Never persist
// passwords, remote volume IDs or executable Task Scheduler XML in a plan.
type cutoverPlan struct {
	Network  string                  `json:"network"`
	Address  string                  `json:"address,omitempty"`
	Storage  string                  `json:"storage"`
	Drives   map[string]cutoverDrive `json:"drives,omitempty"`
	Checked  map[string]bool         `json:"checked,omitempty"`
	Target   string                  `json:"target,omitempty"`
	Revision uint64                  `json:"revision,omitempty"`
	// Name is the moved server's computer name after a live move (rule 273):
	// "" or "source" keeps the old server's name, "target" keeps the name the
	// running target had, "new" takes NewName. NewName holds the name for
	// "target" and "new".
	Name    string `json:"name,omitempty"`
	NewName string `json:"newName,omitempty"`
}

// cxComputerNameProblem checks a Windows computer name: 1 to 15 letters,
// digits and hyphens, not only digits, not starting or ending with a hyphen.
func cxComputerNameProblem(name string) string {
	switch {
	case name == "":
		return "type the computer name"
	case len(name) > 15:
		return "a Windows computer name has at most 15 characters"
	case name[0] == '-' || name[len(name)-1] == '-':
		return "a computer name cannot start or end with a hyphen"
	}
	digits := true
	for _, r := range name {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r == '-':
			digits = false
		default:
			return "a computer name may use only letters, digits and hyphens"
		}
	}
	if digits {
		return "a computer name cannot be only digits"
	}
	return ""
}

// renameTo is the name the moved server should end up with, or "" to keep
// the old server's name.
func (p *cutoverPlan) renameTo() string {
	if p == nil || (p.Name != "target" && p.Name != "new") {
		return ""
	}
	return p.NewName
}

type cutoverDrive struct {
	GB       float64 `json:"gb,omitempty"`
	Schedule bool    `json:"schedule,omitempty"`
}

func (p *cutoverPlan) validate(s jdSettings) error {
	if p.Network != "keep" && p.Network != "later" && p.Network != "change" {
		return errors.New("choose how the server will be addressed")
	}
	if p.Network != "change" {
		if s.Enabled {
			return errors.New("turn off DNS changes before keeping or deferring the address")
		}
		p.Address = ""
	} else {
		p.Address = strings.TrimSpace(p.Address)
		if s.Enabled {
			p.Address = s.NewAddress
		}
		if net.ParseIP(cxBareIP(p.Address)).To4() == nil {
			return errors.New("provide the new IPv4 address")
		}
	}
	switch p.Storage {
	case "review", "match", "skip", "later":
		p.Drives = nil
	case "custom":
		for letter, d := range p.Drives {
			if len(letter) != 1 || letter[0] < 'A' || letter[0] > 'Z' || d.GB < 0 || d.GB > 1<<24 || d.GB > 0 && d.GB < 0.32 {
				return fmt.Errorf("check the drive and shadow storage limit for %q", letter)
			}
		}
	default:
		return errors.New("choose how to review shadow copies")
	}
	switch p.Name {
	case "", "source":
		p.Name, p.NewName = "", ""
	case "target", "new":
		p.NewName = strings.ToUpper(strings.TrimSpace(p.NewName))
		if why := cxComputerNameProblem(p.NewName); why != "" {
			return errors.New(why)
		}
	default:
		return errors.New("choose which name the moved server keeps")
	}
	if len(p.Target) > 512 {
		return errors.New("target name is too long")
	}
	for k := range p.Checked {
		switch k {
		case "network", "services", "backup", "dfsr", "apps", "storage", "dns":
		default:
			return errors.New("unknown verification item")
		}
	}
	return nil
}
