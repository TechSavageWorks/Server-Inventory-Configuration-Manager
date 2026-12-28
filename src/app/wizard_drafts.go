package main

// Unfinished New migrations (2026-12-13, migration review items 190 and 191:
// "save incomplete migration configurations" and "resume previously saved
// configurations"). The wizard keeps what was chosen in each step here so a
// migration started today can be finished tomorrow, from the same console,
// after a restart or an update. One slot ("last") always holds the wizard
// as it was left; Save for later adds a named copy. The page sends only the
// choices it shows (sources, VM ids, targets, folders, options, waves), never
// an account's password, a pairing code or a typed confirmation; the store
// strips such keys again so a page bug cannot write one to disk. The file is
// Settings\wizard-drafts.json, separate from settings.json, so rollback
// versions never see it.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	wizardDraftMax      = 30         // named drafts kept, plus the last slot
	wizardDraftLimit    = 256 * 1024 // one draft's choices
	wizardDraftFileMax  = 4 << 20    // the whole file
	wizardDraftLastID   = "last"
	wizardDraftNameMax  = 100
	wizardDraftStepLast = 4 // Review; Status (5) is never saved
)

type wizardDraft struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Saved   time.Time       `json:"saved"`
	Step    int             `json:"step"`
	Source  string          `json:"source"`
	Summary string          `json:"summary"`
	State   json.RawMessage `json:"state"`
}

type wizardDraftFile struct {
	Drafts []wizardDraft `json:"drafts"`
}

type wizardDraftStore struct {
	mu   sync.Mutex
	path string
}

func wizardDraftPath(settingsDir string) string {
	return filepath.Join(settingsDir, "wizard-drafts.json")
}

func newWizardDraftStore(settingsDir string) *wizardDraftStore {
	return &wizardDraftStore{path: wizardDraftPath(settingsDir)}
}

// wizardDraftSecret names keys that never reach the file, whatever the page
// sends: passwords, pairing codes, tokens and typed confirmations.
func wizardDraftSecret(key string) bool {
	k := strings.ToLower(key)
	for _, part := range []string{"password", "passwd", "secret", "token", "credential", "thumbprint"} {
		if strings.Contains(k, part) {
			return true
		}
	}
	switch k {
	case "code", "confirm", "pass", "pwd", "key":
		return true
	}
	return false
}

// wizardDraftScrub removes secret keys at any depth.
func wizardDraftScrub(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, inner := range t {
			if wizardDraftSecret(k) {
				delete(t, k)
				continue
			}
			t[k] = wizardDraftScrub(inner)
		}
		return t
	case []any:
		for i := range t {
			t[i] = wizardDraftScrub(t[i])
		}
		return t
	}
	return v
}

// wizardDraftClean accepts one JSON object no larger than wizardDraftLimit and
// returns it compacted without secret keys.
func wizardDraftClean(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, errors.New("there is nothing to save yet; choose what to move first")
	}
	if len(raw) > wizardDraftLimit {
		return nil, errors.New("this migration has too many choices to save; save it as a migration plan instead")
	}
	var probe map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&probe); err != nil || probe == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("the migration's choices could not be read")
	}
	out, err := json.Marshal(wizardDraftScrub(probe))
	if err != nil {
		return nil, errors.New("the migration's choices could not be read")
	}
	return out, nil
}

func wizardDraftCleanText(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > max {
		r := []rune(s)
		s = strings.TrimSpace(string(r[:max]))
	}
	return s
}

func (s *wizardDraftStore) loadLocked() wizardDraftFile {
	var f wizardDraftFile
	file, err := os.Open(s.path)
	if err != nil {
		return f
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, wizardDraftFileMax+1))
	if err != nil || len(raw) > wizardDraftFileMax {
		return wizardDraftFile{}
	}
	if json.Unmarshal(raw, &f) != nil {
		return wizardDraftFile{}
	}
	kept := f.Drafts[:0]
	for _, d := range f.Drafts {
		if d.ID == "" || len(d.State) == 0 {
			continue
		}
		kept = append(kept, d)
	}
	f.Drafts = kept
	return f
}

func (s *wizardDraftStore) saveLocked(f wizardDraftFile) error {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if len(raw) > wizardDraftFileMax {
		return errors.New("the saved migrations are too large; delete some you no longer need")
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	return replWriteFileAtomic(s.path, raw)
}

// List returns the drafts newest first, the last slot included.
func (s *wizardDraftStore) List() []wizardDraft {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.loadLocked()
	sort.SliceStable(f.Drafts, func(i, j int) bool { return f.Drafts[i].Saved.After(f.Drafts[j].Saved) })
	if f.Drafts == nil {
		return []wizardDraft{}
	}
	return f.Drafts
}

// Save stores d. An empty ID makes a new named draft; "last" replaces the
// slot that holds the wizard as it was left; any other ID replaces that
// draft (a draft continued and saved again keeps its place).
func (s *wizardDraftStore) Save(d wizardDraft, now time.Time) (wizardDraft, error) {
	state, err := wizardDraftClean(d.State)
	if err != nil {
		return wizardDraft{}, err
	}
	d.State = state
	d.Name = wizardDraftCleanText(d.Name, wizardDraftNameMax)
	d.Summary = wizardDraftCleanText(d.Summary, 300)
	d.Source = wizardDraftCleanText(d.Source, 40)
	if d.Step < 0 {
		d.Step = 0
	}
	if d.Step > wizardDraftStepLast {
		d.Step = wizardDraftStepLast
	}
	d.Saved = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.loadLocked()
	if d.ID == "" {
		if d.Name == "" {
			return wizardDraft{}, errors.New("type a name for the saved migration")
		}
		named := 0
		for _, x := range f.Drafts {
			if x.ID != wizardDraftLastID {
				named++
			}
		}
		if named >= wizardDraftMax {
			return wizardDraft{}, errors.New("this console already keeps 30 saved migrations; delete one you no longer need first")
		}
		var b [8]byte
		rand.Read(b[:])
		d.ID = "wd-" + hex.EncodeToString(b[:])
		f.Drafts = append(f.Drafts, d)
	} else {
		if d.ID == wizardDraftLastID && d.Name == "" {
			d.Name = "Left unfinished"
		}
		found := false
		for i := range f.Drafts {
			if f.Drafts[i].ID == d.ID {
				if d.Name == "" {
					d.Name = f.Drafts[i].Name
				}
				f.Drafts[i] = d
				found = true
				break
			}
		}
		if !found {
			if d.ID != wizardDraftLastID {
				return wizardDraft{}, errors.New("that saved migration was deleted; save it again")
			}
			f.Drafts = append(f.Drafts, d)
		}
	}
	if err := s.saveLocked(f); err != nil {
		return wizardDraft{}, err
	}
	return d, nil
}

// Delete removes the drafts with these IDs; unknown IDs are ignored.
func (s *wizardDraftStore) Delete(ids ...string) error {
	drop := map[string]bool{}
	for _, id := range ids {
		if id != "" {
			drop[id] = true
		}
	}
	if len(drop) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.loadLocked()
	kept := f.Drafts[:0]
	for _, d := range f.Drafts {
		if !drop[d.ID] {
			kept = append(kept, d)
		}
	}
	if len(kept) == len(f.Drafts) {
		return nil
	}
	f.Drafts = kept
	return s.saveLocked(f)
}

// wizardDraftSentence capitalizes a store error for display.
func wizardDraftSentence(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	out := string(r)
	if !strings.HasSuffix(out, ".") {
		out += "."
	}
	return out
}
