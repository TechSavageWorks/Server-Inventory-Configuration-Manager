package main

// Test failover when the copies are received by receiver media inside a VM
// on HyperCore, Nutanix AHV or Proxmox VE (phase 3 targets). The console
// pauses the job at a whole recovery point, has the platform clone the
// receiver VM (the clone gets its own disks), resumes replication at once,
// then isolates the clone, boots it from disk and starts it. Ending the
// test deletes only that clone. See vmtarget_testfailover.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// replTargetTest is a test VM, including one awaiting cleanup. It holds no password or token.
type replTargetTest struct {
	StartUnconfirmed bool      `json:"startUnconfirmed,omitempty"`
	Revision         string    `json:"revision,omitempty"`
	Seeded           time.Time `json:"seeded,omitempty"`
	ID               string    `json:"id"`
	Platform         string    `json:"platform"`
	Server           string    `json:"server"`
	Agent            string    `json:"agent"`
	Job              string    `json:"job"`
	JobName          string    `json:"jobName"`
	SourceVM         string    `json:"sourceVM"`
	SourceID         string    `json:"sourceID"`
	Name             string    `json:"name"`
	VMID             string    `json:"vmID"`
	RecoveryPoint    time.Time `json:"recoveryPoint"`
	Started          time.Time `json:"started"`
	// Remote is the paired Hyper-V host that runs this test
	// (verification_remote.go); empty for this computer and platforms.
	Remote string `json:"remote,omitempty"`
}

// End only the clone that was shown in the confirmation window. An edited
// job may point at a different receiver by the time the operator returns.
type replTargetTestKey struct {
	Agent    string `json:"agent"`
	Job      string `json:"job"`
	Platform string `json:"platform"`
	Server   string `json:"server"`
	SourceID string `json:"sourceID"`
	VMID     string `json:"vmID"`
}

func (t replTargetTest) key() replTargetTestKey {
	return replTargetTestKey{Agent: t.Agent, Job: t.Job, Platform: t.Platform, Server: t.Server, SourceID: t.SourceID, VMID: t.VMID}
}

func replReviewedTest(list []replTargetTest, id string, reviewed replTargetTestKey) (replTargetTest, error) {
	var match *replTargetTest
	for i := range list {
		if list[i].ID == id {
			if match != nil || id == "" || list[i].key() != reviewed {
				return replTargetTest{}, errors.New("the saved test changed or has more than one matching record. Reopen the job and check the test VM")
			}
			match = &list[i]
		}
	}
	if match == nil {
		return replTargetTest{}, errors.New("that test is no longer in the list")
	}
	source, clone := strings.TrimSpace(match.SourceID), strings.TrimSpace(match.VMID)
	if source == "" || clone == "" || strings.EqualFold(source, clone) || strings.TrimSpace(match.Name) == "" {
		return replTargetTest{}, errors.New("the test VM cannot be distinguished from the receiver. Check the platform before continuing")
	}
	return *match, nil
}

type replTargetTestStore struct{ path string }

func (s replTargetTestStore) Load() ([]replTargetTest, error) {
	raw, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return []replTargetTest{}, nil
	}
	if err != nil {
		return nil, err
	}
	list := []replTargetTest{}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	return list, nil
}

func (s replTargetTestStore) Save(list []replTargetTest) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return replWriteFileAtomic(s.path, raw)
}

// Only a startup receipt can promote an unfinished test. All other
// identity fields, including the platform and both VM IDs, are immutable.
func (t replTargetTest) sameClone(other replTargetTest) bool {
	t.StartUnconfirmed, other.StartUnconfirmed = false, false
	return vrHash(t) == vrHash(other)
}

// Keep the active list independently recoverable across restarts. A test
// still being created must remain discoverable by End test even if its
// application checks can never be confirmed.
func (s replTargetTestStore) update(t replTargetTest, remove bool) error {
	list, err := s.Load()
	if err != nil {
		return err
	}
	for i, old := range list {
		if old.ID != t.ID {
			continue
		}
		if !old.sameClone(t) || !old.StartUnconfirmed && t.StartUnconfirmed {
			return errors.New("the stored test VM changed")
		}
		if remove {
			list = append(list[:i], list[i+1:]...)
		} else {
			list[i] = t
		}
		return s.Save(list)
	}
	if remove {
		return nil
	}
	return s.Save(append(list, t))
}

// Keep End test available if a crash or an unavailable history interrupts
// cleanup. Save the identity before startup and retire it only after the
// final evidence was committed. The platform operation precedes retirement.
func (s replTargetTestStore) record(history *rdyStore, t replTargetTest, state string) error {
	if state != "removed" {
		if err := s.update(t, false); err != nil {
			return err
		}
	}
	if err := history.vrTrack(t, state, time.Now().UTC()); err != nil {
		if state == "removed" {
			return fmt.Errorf("the clone was removed but the record could not be saved. Check the replication folder and retry End test: %w", err)
		}
		return err
	}
	if state == "removed" {
		return s.update(t, true)
	}
	return nil
}

// replTargetTestPlatforms are the platforms whose VMs run receiver media.
var replTargetTestPlatforms = map[string]bool{vmTargetScale: true, vmTargetNutanix: true, vmTargetProxmox: true}

// replTargetTestJob finds the job and checks that it sends to raw disks
// (receiver media), not VHDX files on a Hyper-V host.
func replTargetTestJob(jobs replAgentJobs, id string) (*replJobView, error) {
	for i := range jobs.Jobs {
		job := &jobs.Jobs[i]
		if job.Spec.ID != id {
			continue
		}
		if job.Status.State == replStateCutDone {
			return nil, errors.New("the job has been cut over")
		}
		if job.Spec.FilesOnly || len(job.Spec.Disks) == 0 {
			return nil, errors.New("this test needs a job that copies disks to the receiver VM")
		}
		for _, disk := range job.Spec.Disks {
			if !strings.HasPrefix(strings.ToLower(disk.Target), "disk-") {
				return nil, fmt.Errorf("the job sends %s, a VHDX file, so test it from Start VMs from copies on the Hyper-V host instead", disk.Target)
			}
		}
		return job, nil
	}
	return nil, errors.New("that job no longer exists")
}

type replTargetTestOptions struct {
	Record   func(replTargetTest, string) error
	Revision func(replJobView) string
	Agent    string
	Job      string
	SourceVM string
	Name     string
	Poll     time.Duration
	Log      func(string)
}

// replRunTargetTest pauses the job at a whole recovery point, clones the
// receiver VM, resumes the job (unless the operator had paused it) and
// starts the isolated clone.
func replRunTargetTest(ctx context.Context, client replAgentAPI, platform vmTargetPlatform, connection vmTargetConnection, o replTargetTestOptions) (*replTargetTest, error) {
	log := o.Log
	if log == nil {
		log = func(string) {}
	}
	if o.Poll <= 0 {
		o.Poll = 5 * time.Second
	}
	if !replTargetTestPlatforms[connection.Platform] {
		return nil, errors.New("test failover here is for HyperCore, Nutanix AHV and Proxmox VE")
	}
	jobs, err := client.Jobs(ctx)
	if err != nil {
		return nil, err
	}
	job, err := replTargetTestJob(jobs, o.Job)
	if err != nil {
		return nil, err
	}
	source, err := platform.FindVM(ctx, o.SourceVM)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, fmt.Errorf("%s has no VM named %s; name the VM that runs the receiver", connection.Server, o.SourceVM)
	}
	if existing, err := platform.FindVM(ctx, o.Name); err != nil {
		return nil, err
	} else if existing != nil {
		return nil, fmt.Errorf("a VM named %s already exists; choose another name. Nothing was changed", o.Name)
	}
	wasPaused := job.Status.State == replStatePaused && job.Status.Consistent
	resumed := wasPaused
	resume := func() {
		if resumed {
			return
		}
		resumed = true
		background, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := client.Action(background, o.Job, "resume"); err != nil {
			log("Replication could not be resumed; resume " + job.Spec.Name + " yourself: " + err.Error())
			return
		}
		log("Replication of " + job.Spec.Name + " resumed.")
	}
	defer resume()
	if !wasPaused {
		log("Pausing " + job.Spec.Name + " when its current round finishes, so the copy is one whole recovery point.")
		if err := client.Action(ctx, o.Job, "pause-consistent"); err != nil {
			return nil, err
		}
	}
	var point, seed time.Time
	var revision string
	for {
		jobs, err := client.Jobs(ctx)
		if err == nil {
			current, err := replTargetTestJob(jobs, o.Job)
			if err != nil {
				return nil, err
			}
			if current.Status.State == replStatePaused && current.Status.Consistent {
				point = vrWholeCopy(*current)
				if rdyZero(point) {
					return nil, errors.New("the agent could not confirm a complete copy for these disks. Finish a full round before testing again")
				}
				seed = current.Status.InitialCopyAt
				if o.Revision != nil {
					if rdyRevision(rdyInput{View: *job}) != rdyRevision(rdyInput{View: *current}) {
						return nil, errors.New("the receiver or disk map changed while waiting for the copy")
					}
					revision = o.Revision(*current)
				}
				break
			}
			if current.Status.State == replStatePaused && !current.Status.PauseAfterRound {
				return nil, errors.New("the job was paused in the middle of a round; resume it and try again")
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(o.Poll):
		}
	}
	log(fmt.Sprintf("Paused at the recovery point of %s.", uiWhenSec(point)))
	id, err := vmNewUUID()
	if err != nil {
		return nil, err
	}
	test := replTargetTest{
		ID: id, Revision: revision, Seeded: seed, Platform: connection.Platform, Server: connection.Server, Agent: o.Agent, Job: o.Job, JobName: job.Spec.Name,
		SourceVM: source.Name, SourceID: source.ID, Name: o.Name, RecoveryPoint: point, Started: time.Now().UTC(), StartUnconfirmed: true,
	}
	save := func(state string) error {
		if o.Record == nil {
			return nil
		}
		return o.Record(test, state)
	}
	clone, err := vmTargetTestStart(ctx, platform, source.ID, o.Name, func(c *vmTargetVM) error {
		test.VMID = c.ID
		if err := save("incomplete"); err != nil {
			return fmt.Errorf("could not save the test before startup: %w", err)
		}
		resume()
		return nil
	}, log)
	if err != nil {
		if test.VMID != "" {
			state := "incomplete"
			if clone == nil {
				state = "removed"
			}
			if saveErr := save(state); saveErr != nil {
				return nil, fmt.Errorf("%w. The cleanup record could not be updated: %v", err, saveErr)
			}
		}
		return nil, err
	}
	test.StartUnconfirmed = false
	if err = save("running"); err != nil {
		return nil, fmt.Errorf("%s started but its startup could not be confirmed. Use End test to clean up: %w", o.Name, err)
	}
	return &test, nil
}
