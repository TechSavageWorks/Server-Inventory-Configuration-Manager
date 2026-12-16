package main

// Read-only Windows migration evidence. No credentials, raw writer XML,
// encryption keys or application data are returned.
import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type pfWriter struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type pfProtection struct {
	Drive  string `json:"drive"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type pfSource struct {
	Checked           time.Time      `json:"checked"`
	Firmware          string         `json:"firmware,omitempty"`
	Writers           []pfWriter     `json:"writers,omitempty"`
	WriterProblem     string         `json:"writerProblem,omitempty"`
	Protection        []pfProtection `json:"protection,omitempty"`
	ProtectionProblem string         `json:"protectionProblem,omitempty"`
}

func pfWriterEvidence(name string, state, failure uint32) pfWriter {
	w := pfWriter{Name: name, Status: rdyUnknown, Detail: "Writer state unavailable"}
	failedStage := state >= 6 && state <= 15
	if strings.TrimSpace(name) == "" {
		w.Name = "Unnamed writer"
		if failure == 0 && !failedStage {
			return w
		}
	}
	steps := []string{"Unknown", "Stable", "Waiting for freeze", "Waiting for thaw", "Waiting after snapshot", "Waiting for backup completion", "Failed to identify", "Failed preparing backup", "Failed preparing snapshot", "Failed at freeze", "Failed at thaw", "Failed after snapshot", "Failed at backup completion", "Failed before restore", "Failed after restore", "Failed at backup shutdown"}
	if state < uint32(len(steps)) && state > 0 {
		w.Detail = steps[state]
	}
	switch {
	case failure != 0:
		w.Status = rdyFail
		detail := vssProblem(failure, "Writer reported an error")
		if failedStage {
			detail = w.Detail + " · " + detail
		}
		w.Detail = detail
	case failedStage:
		w.Status = rdyFail
	case state == 1:
		w.Status = rdyPass
	case state >= 2 && state <= 5:
		w.Status = rdyWarn
	}
	return w
}

// Protection off alone does not mean a disk is unencrypted. A suspended
// protector and a volume mid-conversion both require an explicit review.
func pfProtectionEvidence(drive string, protection, conversion int) pfProtection {
	x := pfProtection{Drive: drive, Status: rdyUnknown, Detail: "BitLocker state unavailable"}
	switch {
	case protection == 1:
		x.Status, x.Detail = rdyWarn, "BitLocker protection on"
	case conversion >= 2 && conversion <= 5:
		x.Status, x.Detail = rdyWarn, "BitLocker conversion in progress or paused"
	case conversion == 1 && protection == 0:
		x.Status, x.Detail = rdyWarn, "Encrypted with protection off"
	case conversion == 1:
		x.Status, x.Detail = rdyWarn, "Encrypted, protection status unavailable"
	case protection == 0 && conversion == 0:
		x.Status, x.Detail = rdyPass, "Fully decrypted"
	}
	return x
}

type pfWindowsSource interface {
	migrationEvidence(context.Context) pfSource
}

func (c *replAgentClient) migrationEvidence(ctx context.Context) (pfSource, error) {
	var facts pfSource
	err := c.callWith(ctx, c.snapClient(), http.MethodGet, "migration-evidence", nil, nil, &facts)
	return facts, err
}

func pfDeviceID(serial, vendor, model string, size, sector int64) string {
	serial = strings.TrimSpace(serial)
	if serial == "" || strings.EqualFold(serial, "unknown") || strings.EqualFold(serial, "none") || strings.Trim(serial, "0 -") == "" || size <= 0 {
		return ""
	}
	return vrHash([]any{serial, strings.TrimSpace(vendor), strings.TrimSpace(model), size, sector})
}

func pfMatchDevices(spec replJobSpec, disks []vmReceiverDisk) error {
	for _, d := range spec.Disks {
		// A return must find the reviewed partition table on the
		// reviewed hardware. A forward copy may start on blank media.
		identity, valid := vmCleanDiskIdentity(d.ReturnIdentity)
		if spec.ReturnID != "" && (!valid || !recoveryDigest(d.TargetDevice)) {
			return errors.New("the return disk has no verified identity. Check the disk mapping")
		}
		if d.TargetDevice == "" {
			continue
		}
		matches := 0
		for _, current := range disks {
			target := strings.EqualFold(current.Name, d.Target)
			if spec.ReturnID != "" {
				id, _ := vmCleanDiskIdentity(current.Identity)
				if target != (identity == id) {
					return errors.New("the partition identity of a return disk changed or appears on another disk. Keep both copies and check the mapping")
				}
			}
			if !target {
				if current.Device == d.TargetDevice {
					return errors.New("the same destination hardware identity appears at another disk number. Check the receiver")
				}
				continue
			}
			if current.Size < d.Size || current.Device != d.TargetDevice {
				return fmt.Errorf("destination %s changed or its hardware identity is unavailable. Check the receiver and review this disk mapping", d.Target)
			}
			matches++
		}
		if matches != 1 {
			return fmt.Errorf("destination %s is missing or ambiguous. Review the disk mapping", d.Target)
		}
	}
	return nil
}

func (a *replAgent) pfVerifyDevices(ctx context.Context, spec replJobSpec) error {
	for _, d := range spec.Disks {
		if d.TargetDevice == "" {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(d.Target), "disk-") {
			return errors.New("a file target cannot carry a raw disk identity")
		}
		report, err := a.CheckReceiver(ctx, spec.Receiver)
		if err != nil {
			return errors.New("the receiver could not confirm the saved destination hardware. Check the connection and the disk mapping")
		}
		return pfMatchDevices(spec, report.Disks)
	}
	return nil
}
