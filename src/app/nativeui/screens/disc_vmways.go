package screens

import (
	"regexp"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The one-click ways out of what an inventory reports: a finding's tools
// (vmWaysOut), a cluster of which one node was read (hvReadClusterAgain) and
// a Hyper-V VM's disk in Convert disk images (vmConvertDiskLink).

// waysOut is vmWaysOut: buttons that open the tool that solves finding f.
func (s *VmPlatforms) waysOut(f, vm jv) ui.Widget {
	var row []ui.Widget
	add := func(text, tip string, fn func()) {
		b := ui.SecondaryButton(text, "", fn)
		b.Small, b.Tooltip = true, tip
		row = append(row, b)
	}
	code, id := f.s("code"), vm.s("id")
	if code == "encrypted" {
		if s.OpenReplicate != nil {
			add("Use Replicate servers instead", "An agent inside Windows reads the disks already decrypted", s.OpenReplicate)
		}
		if s.moving || s.PrepareVM != nil {
			add("Decrypt it: Prepare on VMware", "Save BitLocker keys, shut down, remove the virtual TPM and decrypt, one VM at a time", func() {
				if s.moving {
					s.GoPrepare(id)
				} else {
					s.PrepareVM(id)
				}
			})
		}
	}
	if (code == "vtpm" || code == "encrypted-home" || code == "encrypted") && s.GuestFor != nil {
		add("Save BitLocker keys", "Prepare and fix up: save the recovery keys and suspend BitLocker, from this computer or inside the VM", func() {
			computer := vm.s("guestHostName")
			if computer == "" {
				computer = vm.s("ipAddress")
			}
			if computer == "" {
				computer = vm.s("name")
			}
			s.GuestFor(vm.s("name"), computer)
		})
	}
	if row == nil {
		return nil
	}
	b := ui.HBox(8, row...)
	b.Wrap, b.RowGap = true, 6
	b.Style.Padding.Top = 6
	return b
}

var hvOneNodeRe = regexp.MustCompile(`Only its own VMs were read`)

// onlyOneNode is hvOnlyOneNode: a Hyper-V read of one node of a cluster.
func (m *vmModel) onlyOneNode() bool {
	if !m.hv() || m.inv == nil {
		return false
	}
	for _, w := range m.inv.sa("warnings") {
		if hvOneNodeRe.MatchString(w) {
			return true
		}
	}
	return false
}

// readClusterAgain is hvReadClusterAgain: the read's account, its password
// when it has one, and a read of every node.
func (s *VmPlatforms) readClusterAgain() ui.Widget {
	user := ""
	if s.read != nil && s.read.hvUser != nil {
		user = strings.TrimSpace(s.read.hvUser.Value)
	}
	why := discHelp("")
	var row []ui.Widget
	var pw *ui.TextField
	if user != "" {
		pw = ui.NewTextField("Password for "+user, nil)
		pw.Password, pw.Label = true, "Password for "+user
		pw.FixedW = 220
		row = append(row, pw)
	}
	say := func(t string, bad bool) {
		why.Tone = ui.ToneMuted
		if bad {
			why.Tone = ui.ToneBad
		}
		discSay(why, t)
		s.relayout()
	}
	var b *ui.Button
	run := func() {
		if s.busy || s.running() {
			say("A read is running.", false)
			return
		}
		pass := ""
		if pw != nil {
			if pass = pw.Value; pass == "" {
				say("Type the password for "+user+".", true)
				if s.ctx != nil {
					s.ctx.Focus(pw)
				}
				return
			}
		}
		server := s.m.inv.s("server")
		say("Reading "+server+" and every node of its cluster.", false)
		b.Disabled = true
		s.postTo("/api/vmware/hyperv", map[string]any{"host": server, "user": user, "password": pass, "onlyThisHost": false}, why, func(err error, _ jv) {
			b.Disabled = false
			if pw != nil {
				pw.SetValue("")
			}
			if err == nil {
				s.markRunning("hyperv", "connecting", "Reading Hyper-V host "+server+".")
			}
		})
	}
	b = ui.SecondaryButton("Read the cluster again", "", run)
	if pw != nil {
		pw.OnEnter = run
	}
	h := ui.HBox(8, append(row, b)...)
	h.Wrap, h.RowGap = true, 6
	return ui.VBox(6, h, why)
}

// convertLink is vmConvertDiskLink: the disk's file, and Convert for a
// Hyper-V VM's disk this computer reaches.
func (s *VmPlatforms) convertLink(d jv) ui.Widget {
	file, path := d.s("file"), d.s("localPath")
	if path == "" || s.OpenConvert == nil {
		return nil
	}
	l := ui.NewLinkButton("Convert", func() { s.OpenConvert(path) })
	l.Tooltip = "Open this disk in Convert disk images"
	if path != file {
		l.Tooltip += " (" + path + ")"
	}
	t := vmLine(file)
	t.Shrink = true
	return ui.HBox(4, t, l)
}
