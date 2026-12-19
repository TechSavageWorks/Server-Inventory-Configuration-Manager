package continuousrepl

import (
	"context"
	"crypto/ed25519"
	"os"
	"testing"
)

// Damage the actual temporary file while its journal is open. An earlier
// receipt and a matching in-memory checkpoint must not hide these changes.
func damageSeed(t *testing.T, p seedPairs, area, change string) {
	t.Helper()
	j := map[string]*journal{
		"queue": p.q[0].journal, "capture": p.q[1].input, "head": p.q[0].fence,
		"target": p.d[1].journal, "index": p.d[0].journal, "contents": p.d[1].journal,
	}[area]
	size := j.state.initialSize()
	if area == "head" {
		size = int64(len(p.q[0].head().Digest))
	}
	switch change {
	case "extend":
		requireOK(t, writeAt(j.file, []byte{1}, size))
	case "truncate":
		requireOK(t, j.file.(*os.File).Truncate(size-1))
	case "older":
		// A properly checksummed page for the same identity, before receipt.
		s := j.state
		page, err := initialState(s.ID, s.Role, s.Capacity).page()
		requireOK(t, err)
		requireOK(t, writeAt(j.file, page, 0))
	case "flip":
		var off int64
		if area == "contents" || area == "index" {
			off = headerSize
		}
		var b [1]byte
		_, err := j.file.ReadAt(b[:], off)
		requireOK(t, err)
		b[0] ^= 1
		requireOK(t, writeAt(j.file, b[:], off))
	default:
		t.Fatal(change)
	}
	requireOK(t, j.file.Sync())
}

func TestFileAuthorityStorageChange(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	first, _, _ := sampleFiles(t)
	check := matchFiles(first.views(first.images[1]))
	for _, phase := range []string{"before-stage", "before-publish", "in-publish", "in-inspect"} {
		for _, area := range []string{"queue", "capture", "head", "target", "index", "contents"} {
			changes := []string{"flip", "extend", "truncate"}
			if area == "index" || area == "contents" {
				if phase == "before-stage" {
					continue // uncommitted bytes may be overwritten
				}
				changes = []string{"flip"}
			}
			if phase != "before-stage" && (area == "queue" || area == "target") {
				changes = append(changes, "older")
			}
			for _, change := range changes {
				t.Run(phase+"/"+area+"/"+change, func(t *testing.T) {
					a, err := CreateFileAuthority(t.TempDir(), pub, first, ed25519.Sign(key, first.SigningBytes()))
					requireOK(t, err)
					keep(t, a)
					p := filePairs(t, t.TempDir(), first, true)
					ctx := context.Background()
					if phase == "before-stage" {
						damageSeed(t, p, area, change)
						requireError(t, a.Stage(ctx, first, p.q, p.d), ErrReconcile)
						if p.d[0].state.Phase != Seeding || p.d[1].state.Phase != Seeding {
							t.Fatal("advanced before checking every open file")
						}
						return
					}
					requireOK(t, a.Stage(ctx, first, p.q, p.d))
					if phase == "before-publish" {
						damageSeed(t, p, area, change)
					}
					seen := 0
					validate := func(f []FixtureFile) error {
						seen++
						if phase != "before-publish" {
							damageSeed(t, p, area, change)
						}
						return check(f)
					}
					if phase == "in-inspect" {
						requireOK(t, a.Publish(first, p.q, p.d, check))
						err = a.Inspect(first, p.q, p.d, validate)
					} else {
						err = a.Publish(first, p.q, p.d, validate)
					}
					requireError(t, err, ErrReconcile)
					if phase == "before-publish" && seen != 0 || phase != "before-publish" && seen != 1 {
						t.Fatalf("validator called %d times", seen)
					}
					if phase != "in-inspect" {
						requireError(t, a.Inspect(first, p.q, p.d, check), ErrWriterPin)
					}
				})
			}
		}
	}
}

func TestFileAuthorityChecksOriginalHandles(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	first, _, _ := sampleFiles(t)
	a, err := CreateFileAuthority(t.TempDir(), pub, first, ed25519.Sign(key, first.SigningBytes()))
	requireOK(t, err)
	keep(t, a)
	ctx := context.Background()
	p := filePairs(t, t.TempDir(), first, true)
	other := filePairs(t, t.TempDir(), first, true)
	requireOK(t, a.Stage(ctx, first, other.q, other.d))
	requireOK(t, a.Stage(ctx, first, p.q, p.d))
	check := matchFiles(first.views(first.images[1]))
	err = a.Publish(first, p.q, p.d, func(f []FixtureFile) error {
		damageSeed(t, p, "contents", "flip")
		p.d[1] = other.d[1]
		return check(f)
	})
	requireError(t, err, ErrReconcile)
	requireError(t, a.Inspect(first, other.q, other.d, check), ErrWriterPin)
}

// While copying the second seed, lose the previously confirmed first one.
func TestFileAuthorityStageRechecksFirst(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	first, _, _ := sampleFiles(t)
	a, err := CreateFileAuthority(t.TempDir(), pub, first, ed25519.Sign(key, first.SigningBytes()))
	requireOK(t, err)
	keep(t, a)
	p := filePairs(t, t.TempDir(), first, true)
	changed := false
	p.d[1].file = cancelOnSync{p.d[1].file, func() {
		if !changed {
			damageSeed(t, p, "index", "flip")
			changed = true
		}
	}}
	requireError(t, a.Stage(context.Background(), first, p.q, p.d), ErrReconcile)
	requireError(t, a.Publish(first, p.q, p.d, matchFiles(nil)), ErrReconcile)
}
