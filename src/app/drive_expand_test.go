package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const growTestVM = "11111111-1111-1111-1111-111111111111"
const growTestDisk = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
const growTestSnap = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"

func growExample(move bool) growFacts {
	f := growFacts{Computer: "SAMPLE", Machine: growTestVM, Serial: "aaaaaaaa-aaaa-aaaa-a", MACs: []string{"00:01:02:03:04:05"}, Letter: "C", System: true, Disk: 2, Style: "GPT", DiskBytes: 252*growGiB + growMiB,
		Layout: "test layout", Part: 3, Bytes: 200 * growGiB, SizeMax: 251 * growGiB, ClusterBytes: 4096, Parts: []growPart{
			{1, growMiB, 128 * growMiB, "other", ""}, {3, growGiB, 200 * growGiB, "data", "C"},
		}}
	if move {
		f.SizeMax = f.Bytes
		f.Recovery = 5
		f.ImageBytes = 578 * growMiB
		f.Parts = append(f.Parts, growPart{5, 201 * growGiB, growGiB, "recovery", ""})
	}
	return f
}
func growVMFixture(f growFacts) growDomain {
	off := false
	return growDomain{UUID: growTestVM, Name: "SAMPLE", State: "RUNNING", NICs: []vmHyperCoreNetDevice{{MacAddress: "00-01-02-03-04-05"}}, Disks: []growDevice{{UUID: growTestDisk, Domain: growTestVM, Kind: "VIRTIO_DISK", Capacity: f.DiskBytes, ReadOnly: &off, NoSnapshots: &off}}}
}
func TestDriveGrowthPlans(t *testing.T) {
	for _, m := range []bool{false, true} {
		f := growExample(m)
		full, err := planGrowth(f, 0, nil)
		if err != nil || full.Bytes != f.SizeMax && !m || m && (full.RecoveryBytes != growGiB || full.Bytes != 250*growGiB) {
			t.Fatalf("max plan %+v %v", full, err)
		}
		p, err := planGrowth(f, 225*growGiB, nil)
		if err != nil || p.Bytes != 225*growGiB || p.DiskBytes != f.DiskBytes || (p.RecoveryBytes != 0) != m {
			t.Fatalf("partial %+v %v", p, err)
		}
		d, err := matchScaleDrive([]growDomain{growVMFixture(f)}, f, "")
		if err != nil {
			t.Fatal(err)
		}
		p, err = planGrowth(f, 500*growGiB, d)
		if err != nil || p.DiskBytes != 501*growGiB+p.RecoveryBytes+growMiB {
			t.Fatalf("Scale plan %+v %v", p, err)
		}
		a := growExample(m)
		a.Bytes, a.Parts[1].Bytes, a.DiskBytes = p.Bytes, p.Bytes, p.DiskBytes
		if m {
			a.Parts[2].Offset = 501 * growGiB
			a.Parts[2].Number = 6
			a.Recovery = 6
		}
		if err = growVerify(p, a); err != nil {
			t.Fatal(err)
		}
		a.Parts[0].Offset++
		if growVerify(p, a) == nil {
			t.Fatal("unrelated partition moved")
		}
		a.Parts[0].Offset--
		a.Bytes--
		if growVerify(p, a) == nil {
			t.Fatal("wrong final size accepted")
		}
		if _, err = planGrowth(f, 500*growGiB, nil); err == nil {
			t.Fatal("extra capacity promised without Scale")
		}
		copy := p
		copy.Facts.Layout = "new"
		if copy.revision() == p.revision() {
			t.Fatal("stale review accepted")
		}
	}
	f := growExample(true)
	if _, err := planGrowth(f, 16<<40, nil); err == nil || !strings.Contains(err.Error(), "NTFS") {
		t.Fatal("NTFS limit", err)
	}
	f.ImageBytes = 900 * growMiB
	large, err := planGrowth(f, 220*growGiB, nil)
	if err != nil || large.RecoveryBytes != 1284*growMiB {
		t.Fatalf("size the replacement to the image: %+v %v", large, err)
	}
	f = growExample(true)
	f.Letter, f.System, f.Parts[1].Letter = "D", false, "D"
	f.Parts[2].Offset += 10 * growGiB
	f.SizeMax += 10 * growGiB
	if p, err := planGrowth(f, 205*growGiB, nil); err != nil || p.RecoveryBytes != 0 {
		t.Fatalf("adjacent space on a data drive: %v", err)
	}
	f = growExample(true)
	f.Style = "MBR"
	if _, err := planGrowth(f, 220*growGiB, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := planGrowth(f, 2048*growGiB, nil); err == nil || !strings.Contains(err.Error(), "MBR") {
		t.Fatal("MBR limit", err)
	}
}
func TestDriveGrowthRefusals(t *testing.T) {
	for why, edit := range map[string]func(*growFacts){
		"other data":           func(f *growFacts) { f.Parts[2].Kind = "data"; f.Parts[2].Letter = "D" },
		"EFI":                  func(f *growFacts) { f.Parts[2].Kind = "other" },
		"wrong recovery":       func(f *growFacts) { f.Recovery = 4 },
		"additional partition": func(f *growFacts) { f.Parts = append(f.Parts, growPart{8, 224 * growGiB, growGiB, "other", ""}) },
		"overlap":              func(f *growFacts) { f.Parts[2].Offset-- },
		"multiple recovery":    func(f *growFacts) { f.Parts[0].Kind = "recovery" },
		"full MBR": func(f *growFacts) {
			f.Style = "MBR"
			f.Parts = append([]growPart{{4, 0, growMiB, "other", ""}}, f.Parts...)
		},
		"non-system":               func(f *growFacts) { f.System = false },
		"no WIM":                   func(f *growFacts) { f.ImageBytes = 0 },
		"low staging space":        func(f *growFacts) { f.RecoveryIssue = "backup cannot fit" },
		"encrypted":                func(f *growFacts) { f.Block = "BitLocker" },
		"dynamic":                  func(f *growFacts) { f.Style = "dynamic" },
		"unknown":                  func(f *growFacts) { f.Layout = "" },
		"no room for side by side": func(f *growFacts) { f.DiskBytes = 202*growGiB + 100*growMiB },
	} {
		t.Run(why, func(t *testing.T) {
			f := growExample(true)
			edit(&f)
			if p, err := planGrowth(f, 0, nil); err == nil {
				t.Fatalf("unsafe %+v", p)
			}
		})
	}
	for _, size := range []int64{-1, 1, 100 * growGiB, 200 * growGiB, 250*growGiB - 1, 1 << 62} {
		if _, err := planGrowth(growExample(false), size, nil); err == nil {
			t.Fatal(size)
		}
	}
}
func TestDriveGrowthScaleIdentity(t *testing.T) {
	f := growExample(false)
	vm := growVMFixture(f)
	check := func(ok bool, list ...growDomain) {
		t.Helper()
		_, err := matchScaleDrive(list, f, "")
		if (err == nil) != ok {
			t.Fatalf("want %v, got %v", ok, err)
		}
	}
	check(true, vm)
	check(false, vm, vm)
	if _, err := matchScaleDrive([]growDomain{vm}, f, growTestDisk); err == nil {
		t.Fatal("different selected VM")
	}
	f.Machine = "different"
	f.MACs = nil
	check(false, vm)
	f.MACs = []string{"00:01:02:03:04:05"}
	f.Serial = ""
	check(false, vm)
	vm.Disks[0].Mounts = []string{`C:\`}
	check(true, vm)
	f.Serial = growTestSnap
	check(false, vm)
	f.Serial = growTestDisk
	vm.Disks[0].Mounts = []string{"D:"}
	check(false, vm)
	vm.Disks[0].Mounts = nil
	yes := true
	vm.Disks[0].NoSnapshots = &yes
	check(false, vm)
	vm.Disks[0].NoSnapshots = nil
	check(false, vm)
	vm = growVMFixture(f)
	vm.Disks = append(vm.Disks, vm.Disks[0])
	check(false, vm)
	if strings.Contains(growAPIError(&vmTargetHTTPError{Status: 403, Message: "secret"}).Error(), "secret") {
		t.Fatal("reflected remote body")
	}
}
func TestDriveGrowthScaleTransaction(t *testing.T) {
	for _, why := range []string{"success", "already large enough", "wrong snapshot", "another disk only", "task failed", "wrong VM", "lost capacity", "stale disk"} {
		t.Run(why, func(t *testing.T) {
			f := growExample(false)
			vm := growVMFixture(f)
			d, err := matchScaleDrive([]growDomain{vm}, f, "")
			if err != nil {
				t.Fatal(err)
			}
			desired := int64(500 * growGiB)
			if why == "already large enough" {
				desired = 225 * growGiB
			}
			p, err := planGrowth(f, desired, d)
			if err != nil {
				t.Fatal(err)
			}
			label := ""
			patched := 0
			verified := false
			if why == "stale disk" {
				vm.Disks[0].Capacity++
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /VirDomain":
					vmJSON(w, []growDomain{vm})
				case "POST /VirDomainSnapshot":
					var data map[string]any
					if json.NewDecoder(r.Body).Decode(&data) != nil || data["domainUUID"] != growTestVM || data["type"] != "USER" || data["replication"] != false {
						t.Error("wrong snapshot request")
					}
					label, _ = data["label"].(string)
					vmJSON(w, map[string]string{"taskTag": "job1"})
				case "GET /TaskTag/job1":
					state := "COMPLETE"
					if why == "task failed" {
						state = "ERROR"
					}
					vmJSON(w, []map[string]string{{"state": state}})
				case "GET /VirDomainSnapshot":
					if label == "" || r.URL.Query().Get("label") != label {
						t.Error("snapshot not correlated")
					}
					snapVM := vm
					if why == "wrong snapshot" {
						snapVM.Disks = nil
					}
					covered := growTestDisk
					if why == "another disk only" {
						covered = growTestSnap
					}
					vmJSON(w, []any{map[string]any{"domainUUID": vm.UUID, "uuid": growTestSnap, "label": label, "domain": snapVM, "deviceSnapshots": []any{map[string]string{"uuid": covered}}}})
					verified = true
					if why == "wrong VM" {
						vm.UUID = growTestSnap
					}
				case "PATCH /VirDomainBlockDevice/" + growTestDisk:
					patched++
					var delta map[string]int64
					if !verified || json.NewDecoder(r.Body).Decode(&delta) != nil || len(delta) != 1 || delta["capacity"] != p.DiskBytes {
						t.Error("unsafe resize")
					}
					if why != "lost capacity" {
						vm.Disks[0].Capacity = p.DiskBytes
					}
					vmJSON(w, map[string]string{})
				default:
					t.Error(r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			base, _ := url.Parse(srv.URL)
			c := &vmHyperCore{http: &vmTargetHTTP{base: base, client: srv.Client()}}
			err = c.growDisk(context.Background(), p, func(string) {})
			if (err == nil) != (why == "success" || why == "already large enough") {
				t.Fatal("unexpected result", err)
			}
			if patched > 1 || (patched == 1) != (why == "success" || why == "lost capacity") {
				t.Fatalf("patch count %d", patched)
			}
			if why == "stale disk" && label != "" {
				t.Fatal("stale plan started snapshot")
			}
		})
	}
	if !strings.Contains(growAPIError(errors.New("private message")).Error(), "verify") {
		t.Fatal("unhelpful error")
	}
}
