//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The two temporary fixed disks exist only inside the disposable receiver.
// Attach neither until the complete sealed pair and both files have passed
// independent verification. No guest scratch disk is used as a target.
func TestVolumePairLedgerMount(t *testing.T) {
	begin := time.Now()
	epoch := trial(t, "SIMM909-DST")
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		os.Getenv("SIMM_LEDGER_MOUNT") != "readonly" || os.Getenv("SIMM_JOINT_INPUTS") != "" ||
		os.Getenv("SIMM_MOUNT_DEBIT") != "" || os.Getenv("SIMM_MOUNT_CREDIT") != "" || os.Getenv("SIMM_INSPECT_MEMBER") != "" || os.Getenv("SIMM_MOUNT_SEED") != "" {
		t.Fatal("expected disposable paired mount supervisor")
	}
	exe := verifiedLedgerTool(t, os.Getenv("SIMM_LEDGER_INSPECTOR"), os.Getenv("SIMM_LEDGER_HASH"))
	proof := checkJointSeedReceipt(t, "SIMM909-DST", epoch, 2)
	if proof.Applications != "" {
		if !t.Run("inspection-results", checkInspectionFailures) {
			t.FailNow()
		}
		t.Cleanup(func() {
			elapsed := time.Since(begin)
			if elapsed > 180*time.Second {
				t.Error("local recovery exceeded the 180-second lab budget")
			}
			t.Logf("application local recovery elapsed_ns=%d", elapsed.Nanoseconds())
		})
	}
	var disks [2]string
	result := reconstructJointImages(t, epoch, func(i int, s PointSeal, image []byte) {
		if s.After != proof.Members[i].After || s.File != proof.Members[i].File {
			t.Fatal("changed recovery point")
		}
		disks[i] = fixedDiskFile(t, image, s.After)
	})
	if disks[0] == disks[1] || result.proof.Applications != proof.Applications || result.proof.Pair() != proof.Pair() {
		t.Fatal("unexpected disk identities")
	}
	check := func() {
		t.Helper()
		fail(t, result.current())
		fail(t, result.verify(filepath.Join(result.root, "verified"), len(result.files)))
	}
	check()
	start := time.Now()
	if proof.Applications != "" {
		// Use the actual received journal prefixes, never the supervisor's
		// transfer input or files copied from the source VSS exposure.
		var seedDisks [2]string
		initial := make([]byte, scratchBytes)
		for i, s := range proof.Members {
			_, seed := receivedFramesAt(t, filepath.Join(result.root, jointName(i)), s.Tip, 3)
			_, err := io.ReadFull(seed, initial)
			fail(t, err)
			fail(t, seed.Close())
			seedDisks[i] = fixedDiskFile(t, initial, s.Seed.Before)
		}
		inspectJointDisks(t, exe, seedDisks, proof, "applications", check)
	}
	inspectJointDisks(t, exe, disks, proof, "", check)
	t.Logf("both orders verified, both detached VHD files unchanged, inspection time %s", time.Since(start))
}

// Model the observed failure after output independently of guest load.
// These identities are synthetic, never passed to a file operation.
func checkInspectionFailures(t *testing.T) {
	checkIdleResults(t)
	const prefix = `\\?\Volume{00000000-0000-4000-8000-`
	a := prefix + strings.Repeat("a", 12) + `}\`
	b := prefix + strings.Repeat("b", 12) + `}\`
	pair := a + "\n" + b
	for i, value := range []string{a, pair} {
		roots, valid := inspectionRoots(i+1, value, "", nil, nil, time.Second)
		if valid != i+1 || len(roots) != i+1 || roots[0] != a || (i == 1 && roots[1] != b) {
			t.Fatal("clean inspection rejected or reordered")
		}
		if got, _ := inspectionRoots(i+1, value, "", syscall.Errno(1), nil, time.Second); got != nil {
			t.Fatal("accepted paths from a failed process")
		}
	}
	for i, tc := range []struct {
		out, diagnostic   string
		process, deadline error
		duration          time.Duration
	}{
		{a, "", syscall.Errno(1), nil, time.Second},
		{pair, "", nil, context.DeadlineExceeded, time.Second},
		{pair, "", nil, nil, inspectionLimit},
		{pair, "disk-1", nil, nil, time.Second},
		{a, "", nil, nil, time.Second},
		{a + "\n" + strings.ToUpper(a), "", nil, nil, time.Second},
		{pair + "\n" + a, "", nil, nil, time.Second},
		{a + "\n" + `C:\`, "", nil, nil, time.Second},
		{pair + "\n", "", nil, nil, time.Second},
	} {
		if got, _ := inspectionRoots(2, tc.out, tc.diagnostic, tc.process, tc.deadline, tc.duration); got != nil {
			t.Fatalf("accepted incomplete inspection case %d", i)
		}
	}
}

func inspectJointDisks(t *testing.T, exe string, disks [2]string, proof JointProof, stage string, check func()) {
	t.Helper()
	seed := stage != ""
	test := "TestVolumePairLedgerMounted"
	if stage == "earlier" {
		test = "TestVolumePairEarlierSeed"
	} else if seed && stage != "applications" {
		t.Fatal("unexpected inspection stage")
	}
	var expected, hashes [2][32]byte
	for i, path := range disks {
		expected[i] = proof.Members[i].After
		if seed {
			expected[i] = proof.Members[i].Seed.Before
		}
		hashes[i] = diskFileHash(t, path, expected[i])
	}
	if hashes[0] == hashes[1] || disks[0] == disks[1] {
		t.Fatal("duplicate VHDs")
	}
	orders := []int{0, 1}
	if stage == "applications" {
		orders = orders[:1]
	}
	for _, first := range orders {
		var attached [2]mountedDisk
		withAttachedDisk(t, disks[first], first, func(a mountedDisk) {
			attached[first] = a
			withAttachedDisk(t, disks[1-first], 1-first, func(b mountedDisk) {
				attached[1-first] = b
				roots := mountedRoots(t, attached[:])
				check()
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, exe, "-test.v", "-test.timeout=50s", "-test.run=^"+test+"$")
				cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
				cmd.Env = append(os.Environ(), "SIMM_MOUNT_DEBIT="+roots[0], "SIMM_MOUNT_CREDIT="+roots[1])
				if seed {
					cmd.Env = append(cmd.Env, "SIMM_MOUNT_SEED="+stage)
				}
				out, err := cmd.CombinedOutput()
				passed := bytes.Contains(out, []byte("read-only joined pair at 24")) && bytes.Contains(out, []byte("private pair advanced to 32"))
				if seed {
					passed = bytes.Contains(out, []byte("inventory archive verified at 8"))
					if stage == "earlier" {
						passed = passed && bytes.Contains(out, []byte("earlier boundary at 8 verified with five transfer inputs unavailable"))
					}
				} else if proof.Applications != "" {
					passed = passed && bytes.Contains(out, []byte("inventory archive verified at 24")) && bytes.Contains(out, []byte("private catalog and report continued to 32"))
				}
				if err != nil || !bytes.Contains(out, []byte("--- PASS: "+test+" ")) ||
					!passed || bytes.Contains(out, []byte("--- SKIP:")) {
					t.Fatalf("paired mounted inspection failed %v, %.1100s", err, out)
				}
				t.Logf("first mounted %s, %s", jointName(first), out)
				check()
				awaitMountedIdle(t, attached[:]...)
			})
		})
		for i, path := range disks {
			if diskFileHash(t, path, expected[i]) != hashes[i] {
				t.Fatal("VHD or partition changed after read-only inspection")
			}
		}
		check()
	}
}
