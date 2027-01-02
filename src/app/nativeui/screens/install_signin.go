package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// installSignIn is the Install agent form's Connect as (signInChoice with
// key asInstall): My current sign-in or A different account. Linux servers
// need their own account; a local account of this computer cannot reach
// other computers, so the form starts at A different account then.
type installSignIn struct {
	// key is the choice's kind of field, for the account name typed there
	// last; auto is the name filled in, until someone types.
	key, auto    string
	user, pass   *ui.TextField
	userF, passF ui.Widget
	platform     *ui.Select
	relayout     func()

	st      SignInState
	current bool
	picked  bool
	box     *ui.Box
	cur     *radioOpt
	oth     *radioOpt
	why     *ui.Label
	note    *ui.Label
	// admin is the note under My current sign-in; empty is the Install
	// agent form's "on each server".
	admin string
	// noAdmin leaves that note out where the page shows none.
	noAdmin bool
	// label is the choice's name ("Connect as" when empty).
	label string
	// nearby is a sign-in that is not for another computer of this
	// network (the page's signInChoice without remote): it keeps My current
	// sign-in for a local account and shows no note under it.
	nearby bool
	// cant, note and onCurrent are signInChoice's o.cant, o.note and
	// o.onCurrent; held (o.held) starts the choice at A different account
	// because an account the server already holds is never the sign-in.
	cant      func() string
	noteFn    func() string
	onCurrent func()
	held      bool
	// late fills in the account only once the person chose A different
	// account: New migration builds its form with an empty box.
	late bool
	// toPass puts the cursor in the password box when the user is known.
	toPass bool
}

func (s *installSignIn) build() {
	s.current = !s.held
	acctKeep(s.user, s.key)
	s.cur = &radioOpt{Text: s.st.SignInLabel()}
	s.oth = &radioOpt{Text: "A different account"}
	s.cur.OnPick = func() {
		if s.reason() != "" {
			return
		}
		s.current, s.picked = true, true
		s.apply()
		if s.onCurrent != nil {
			s.onCurrent()
		}
	}
	s.oth.OnPick = func() {
		s.current, s.picked = false, true
		s.apply()
	}
	s.oth.Then = func() ui.Widget {
		if s.toPass && s.user.Value != "" {
			return s.pass
		}
		return s.user
	}
	label := s.label
	if label == "" {
		label = "Connect as"
	}
	choice := ui.HBox(11.2, mgLabel(label), s.cur, s.oth)
	choice.Align, choice.Wrap, choice.RowGap = ui.AlignCenter, true, 4
	s.why = bodyText("", 12, ui.WeightNormal, "#8a4b08")
	s.why.Wrap = true
	s.note = formHelp("")
	s.box = ui.VBox(2.8, choice, s.why, s.note)
	s.apply()
}

// reason is o.cant: why the current sign-in can't be used.
func (s *installSignIn) reason() string {
	if s.cant != nil {
		return s.cant()
	}
	if s.platform != nil && s.platform.Value == "linux" {
		return "Linux servers are reached over SSH, which needs a Linux account (root or a sudo account) and its password."
	}
	return ""
}

// isCurrent is the choice as it stands.
func (s *installSignIn) isCurrent() bool { return s.current && s.reason() == "" }

// apply is signInChoice's apply.
func (s *installSignIn) apply() {
	if !s.nearby && !s.picked && s.current && s.st.LocalNote() != "" {
		s.current = false
	}
	r, c := s.reason(), s.isCurrent()
	s.cur.On, s.oth.On = c, !c
	s.cur.Disabled, s.cur.Dim = r != "", true
	s.cur.Text = s.st.SignInLabel()
	s.why.Text, s.why.Hidden = "", r == ""
	if r != "" {
		s.why.Text = "Your current sign-in cannot be used here: " + r
	}
	var notes []string
	if c && s.noteFn != nil {
		if n := s.noteFn(); n != "" {
			notes = append(notes, n)
		}
	} else if c && !s.nearby {
		if n := s.st.LocalNote(); n != "" {
			notes = append(notes, n)
		}
		admin := s.admin
		if admin == "" {
			admin = "Your account needs administrator rights on each server."
		}
		if !s.noAdmin {
			notes = append(notes, admin)
		}
	}
	s.note.Text = strings.Join(notes, " ")
	s.note.Hidden = s.note.Text == ""
	s.userF.Base().Hidden, s.passF.Base().Hidden = c, c
	if c {
		s.user.SetValue("")
		s.pass.SetValue("")
	} else if s.late && (s.current || !s.picked) {
		// The box stays as it is.
	} else if v, now := acctDefault(s.key, s.st.SignedInAccount), strings.TrimSpace(s.user.Value); v != "" && now != v && (now == "" || now == s.auto) {
		// acctFill: a typed name is never replaced.
		s.user.SetValue(v)
		s.auto = v
	}
	if s.relayout != nil {
		s.relayout()
	}
}

// read fills the sign-in's name from GET /api/state.
func (s *installSignIn) read(j *Jobs) { s.readFrom(j.api, j.onUI) }

// readFrom is read for any screen: api reads, onUI runs on the UI thread.
func (s *installSignIn) readFrom(api API, onUI func(func())) {
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 20*time.Second)
		defer c()
		var st SignInState
		if err := api.Get(ctx, "/api/state", &st); err != nil {
			return
		}
		onUI(func() {
			s.st = st
			s.apply()
		})
	}()
}
