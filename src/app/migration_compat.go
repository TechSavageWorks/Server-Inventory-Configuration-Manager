package main

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"
)

// Old sources returned only a version. These are the earliest published
// agents that understood each choice. New agents advertise their features
// explicitly so a custom build or backport can describe what it really does.
// An empty minimum means the setting always requires an explicit capability.
type mcSourceSupport struct {
	Version     string      `json:"version"`
	LastContact time.Time   `json:"lastContact"`
	Reachable   bool        `json:"reachable"`
	Features    []mcFeature `json:"features"`
}

type mcFeature struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Minimum string `json:"minimum,omitempty"`
	Support string `json:"support"`
}

func mcAgentCapabilities() []string {
	features := []string{"rounds", "alternates", "space", "compression-level", "files-only", "fan-out", "fixed-disks", "no-stop", "disk-identity"}
	if runtime.GOOS == "windows" {
		features = append(features, "migration-evidence", "verify-moved-services", "guided-return", "background-startup", "return-recovery", lrCapability, replUpdateHoldCapability)
	}
	return features
}

func mcFeatureList(version string, caps []string, target bool) []mcFeature {
	var out []mcFeature
	add := func(key, name, min string) {
		state := "unknown"
		for _, c := range caps {
			if c == key {
				state = "yes"
				break
			}
		}
		if state == "unknown" {
			switch {
			case len(caps) > 0 && (!target || min == ""):
				state = "no"
			case min != "":
				if n, err := compareVersions(strings.TrimSpace(version), min); err == nil {
					if n >= 0 {
						state = "yes"
					} else {
						state = "no"
					}
				}
			case version != "":
				if _, err := parseAppVersion(strings.TrimSpace(version)); err == nil {
					state = "no"
				}
			}
		}
		out = append(out, mcFeature{key, name, min, state})
	}
	if target {
		// Existing Target Services advertise their file features. Only infer
		// old disk operations from the published release that added them.
		add("volsync", "drive file copies", "")
		add("livecut", "live cutover", "")
		add("fixed-disks", "fixed-size disks", "3.5.90")
		add("cascade", "forwarding copies", "3.5.42")
		add("disk-identity", "reviewed destination disk identity", "")
		return out
	}
	add("rounds", "replication schedule and cutover", "3.2.33")
	add("alternates", "other receiver addresses", "3.2.36")
	add("space", "free-space reserve", "3.2.39")
	add("compression-level", "selected compression level", "3.4.7")
	add("files-only", "all drives as files", "3.5.41")
	add("fan-out", "additional receivers or forwarding", "3.5.42")
	add("fixed-disks", "fixed-size disks", "3.5.90")
	add("no-stop", "reviewed no-stop decision", "")
	add("disk-identity", "reviewed destination disk identity", "")
	return out
}

func mcNeeds(spec replJobSpec, target, files bool) map[string]bool {
	required := map[string]bool{"fixed-disks": spec.FixedDisks}
	if target {
		required["volsync"] = files || spec.FilesOnly
		required["livecut"] = required["volsync"]
		required["cascade"] = spec.Receiver.Then != nil
	} else {
		required["rounds"] = true
		required["alternates"] = len(spec.Receiver.Alternates) > 0
		required["space"] = spec.Space != nil
		required["compression-level"] = spec.CompressLevel != ""
		required["files-only"] = spec.FilesOnly
		required["fan-out"] = len(spec.Also) > 0 || spec.Receiver.Then != nil
		required["no-stop"] = spec.NoStopFor != ""
	}
	for _, d := range spec.Disks {
		if d.TargetDevice != "" {
			required["disk-identity"] = true
		}
	}
	return required
}

// Existing basic disk jobs also work with receivers that predate version
// reporting. Never assume support for newer features from a missing version.
func mcCheck(role, version string, features []mcFeature, needed map[string]bool) error {
	var missing, unknown []string
	for _, f := range features {
		if !needed[f.Key] {
			continue
		}
		switch f.Support {
		case "no":
			name := f.Name
			if f.Minimum != "" {
				name += " (needs " + f.Minimum + " or later)"
			}
			missing = append(missing, name)
		case "unknown":
			if f.Key != "rounds" {
				unknown = append(unknown, f.Name)
			}
		}
	}
	if len(missing)+len(unknown) == 0 {
		return nil
	}
	if version != "" {
		role += " " + version
	}
	msg := ""
	if len(missing) > 0 {
		msg = " does not support " + strings.Join(missing, ", ")
	}
	if len(unknown) > 0 {
		if msg != "" {
			msg += " and"
		}
		msg += " did not confirm support for " + strings.Join(unknown, ", ")
	}
	return fmt.Errorf("%s%s. Update the service or review the choices and check again", role, msg)
}

func mcBeforeSave(ctx context.Context, client replAgentAPI, spec replJobSpec) error {
	hello, err := client.Hello(ctx)
	if err != nil {
		return fmt.Errorf("the source agent did not answer the version check. Check its connection and try again: %w", err)
	}
	return mcCheck("The source agent", hello.Version, mcFeatureList(hello.Version, hello.Capabilities, false), mcNeeds(spec, false, false))
}

func mcBeforeTargetSave(ctx context.Context, targets *replTargetConsole, id string, spec replJobSpec, files bool) error {
	needs := mcNeeds(spec, true, files)
	for _, required := range needs {
		if !required {
			continue
		}
		c, err := targets.Client(id)
		if err != nil {
			return err
		}
		info, err := c.Info(ctx)
		if err != nil {
			return fmt.Errorf("the Target Service did not answer the version check. Check its connection and try again: %w", err)
		}
		return mcCheck("The Target Service", info.Version, mcFeatureList(info.Version, info.Capabilities, true), needs)
	}
	return nil
}
