package screens

import (
	"context"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// How long Cut over waits for the servers' answers (rule 407), and how often
// it looks.
var (
	rpCutWaitFor  = 20 * time.Second
	rpCutWaitStep = 250 * time.Millisecond
)

// cutWait is rpCutWait: Cut over was pressed before the servers answered, so
// they are read again and the window opens by itself, or the note says what
// is still missing.
func (r *Replicate) cutWait(k string) {
	r.cutWaitSeq++
	seq, until := r.cutWaitSeq, time.Now().Add(rpCutWaitFor)
	r.setNote("Reading the servers again. The Cut over window opens by itself.", false)
	go func() {
		r.load()
		for n := 1; ; n++ {
			time.Sleep(rpCutWaitStep)
			more := make(chan bool, 1)
			r.onUI(func() {
				_, a, b := rpKeyParts(k)
				switch {
				case r.cutWaitSeq != seq:
					more <- false
				case r.list.Selected != k:
					r.note = ""
					more <- false
				case time.Now().Before(until) && rdyUnread(r.rdyFor(a, b)):
					more <- true
				default:
					r.note = ""
					more <- false
					r.rowActionNow(k, true)
				}
			})
			select {
			case again := <-more:
				if !again {
					return
				}
			case <-time.After(rpCutWaitFor):
				return // the window closed
			}
			if n%8 == 0 {
				r.load()
			}
		}
	}()
}

// leaveWhy says why Switch replacement back is gray (rule 405).
func (w *lmWin) leaveWhy(busy, reviewed bool) string {
	switch {
	case !w.leave.Disabled:
		return ""
	case w.sent == "leave":
		return "It was asked. The replacement restarts into its original Windows; Check now shows when it is done."
	case busy:
		return "The server is being checked."
	case !reviewed:
		return "Choose under Changes since cutover first."
	}
	return "Choose Check now: the replacement and its job have to be read first."
}

// rpSavedPass is what a paired target said about its remembered password.
type rpSavedPass struct {
	saved, asking bool
	at            time.Time
}

// passSaved reports whether the computer that copies the drives remembers
// their password. A target is asked in the background.
func (r *Replicate) passSaved(tid string) bool {
	if tid == "" {
		return r.vs != nil && r.vs.Plan != nil && r.vs.PasswordSaved
	}
	s := r.savedPass[tid]
	if s == nil {
		if r.savedPass == nil {
			r.savedPass = map[string]*rpSavedPass{}
		}
		s = &rpSavedPass{}
		r.savedPass[tid] = s
	}
	if !s.asking && time.Since(s.at) > 15*time.Second {
		s.asking = true
		api := r.api
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			var v VSState
			err := api.Get(ctx, vsURL(tid, ""), &v)
			r.onUI(func() {
				s.asking, s.at = false, time.Now()
				if saved := err == nil && v.Plan != nil && v.PasswordSaved; saved != s.saved {
					s.saved = saved
					r.showPane()
					r.relayout()
				}
			})
		}()
	}
	return s.saved
}

// savedPassRow is #rpLiveSaved: a remembered password can be forgotten here,
// for this server only (rule 405).
func (r *Replicate) savedPassRow(agentID, jobID string) []ui.Widget {
	_, j, ok := r.job(agentID, jobID)
	if !ok {
		return nil
	}
	pl := r.net.livePlanFor(agentID, j)
	if pl == nil || pl.User == "" {
		return nil
	}
	tid, user := r.cutTargetID(j), pl.User
	if !r.passSaved(tid) {
		return nil
	}
	b := ui.SecondaryButton("Forget password", "", nil)
	b.OnClick = func() {
		r.ask("Forget the password of "+user+"?", []string{
			"It is removed from the computer that copies the drives. What was copied stays.",
			"The drive copies wait until it is typed again, and so does a scheduled cutover.",
		}, "Forget password", false, func() {
			b.Disabled = true
			api := r.api
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				err := api.Post(ctx, vsURL(tid, ""), map[string]any{"action": "forget-password"}, nil)
				r.onUI(func() {
					b.Disabled = false
					if err != nil {
						r.setNote(err.Error(), true)
						return
					}
					delete(r.savedPass, tid)
					if tid == "" && r.vs != nil {
						r.vs.PasswordSaved = false
					}
					r.setNote("The password of "+user+" was forgotten.", false)
				})
				r.load()
			}()
		})
	}
	row := ui.HBox(10, grow(formHelp("The password of "+user+" is saved for the drive copies, encrypted by Windows.")), b)
	row.Align = ui.AlignCenter
	return []ui.Widget{row}
}
