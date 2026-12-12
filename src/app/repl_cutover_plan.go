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
