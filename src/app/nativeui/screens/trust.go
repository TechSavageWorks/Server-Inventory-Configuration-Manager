package screens

import (
	"context"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A server outside a domain (rule 547): Windows names it in its refusal, and
// a person can allow exactly that one.

// trustFixKind starts the fix of a refusal that names a server; the server's
// name follows it.
const trustFixKind = "trust:"

var (
	trustRe     = regexp.MustCompile(`(?i)TrustedHosts`)
	trustNameRe = []*regexp.Regexp{
		regexp.MustCompile(`(?i)Connecting to remote server ([^\s]+) failed`),
		regexp.MustCompile(`(?i)\[([^\]\s]+)\] (?:Connecting|The WinRM client)`),
	}
)

// trustHelp is trustFix: the refusal in plain words with its fix, or nil.
func trustHelp(text string) *ErrorHelp {
	if !trustRe.MatchString(text) {
		return nil
	}
	for _, re := range trustNameRe {
		if m := re.FindStringSubmatch(text); m != nil {
			return &ErrorHelp{Title: "This computer cannot sign in to " + m[1] + " yet",
				Text: "Outside one domain, Windows signs in to a server only after you allow it on this computer. If " + m[1] + " is in a domain, use its full DNS name and a computer of that domain instead.",
				Fix:  trustFixKind + m[1], FixText: "Allow the sign-in to " + m[1] + "…"}
		}
	}
	return nil
}

// catalogHelp is ErrorExplain without trustHelp, for a screen with its own way.
func catalogHelp(text string) *ErrorHelp {
	for i := range errorCatalog {
		if errorCatalog[i].Re.MatchString(text) {
			return &errorCatalog[i]
		}
	}
	return nil
}

// trustAllowed holds the answer for each server whose sign-in was allowed since
// the app started, by its name in lower case (UI thread). A failure drawn again
// says that in place of the refusal and its button (rule 576).
var trustAllowed = map[string]string{}

// trustSaid is the page's: the answer for a fix that has been allowed, or "".
func trustSaid(fix string) string {
	if server, ok := strings.CutPrefix(fix, trustFixKind); ok {
		return trustAllowed[strings.ToLower(server)]
	}
	return ""
}

// trustDone is .msg-ok, the answer that takes the refusal's place.
func trustDone(said string) *ui.Label {
	l := ui.Text(said, 12, ui.WeightSemibold, ui.ToneGood)
	l.Wrap, l.ColorFn = true, mvColor("#1d6b43")
	return l
}

// askTrust is trustAsk: it always asks, whatever the confirmation setting is,
// then allows that one server. done gets the answer's words.
func askTrust(x *ui.Ctx, api API, onUI func(func()), name string, done func(text string, bad bool)) {
	cfmAskAlways(x, "Allow the sign-in to "+name, []string{
		"Adds only " + name + " to the trusted computers of Windows Remote Management on this computer. Without a domain, Windows cannot prove that the server is the right one, so allow it only for a server in your own network.",
		"The entry is taken off again when the application closes. Other entries stay.",
		cfmNames([]string{name}),
	}, "Allow", func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			var out struct {
				Message string `json:"message"`
			}
			err := api.Post(ctx, "/api/trustserver", map[string]any{"server": name}, &out)
			onUI(func() {
				if err != nil {
					done(err.Error(), true)
					return
				}
				said := out.Message
				if said == "" {
					said = "This computer may sign in to " + name + " now. Try again."
				}
				trustAllowed[strings.ToLower(name)] = said
				done(said, false)
			})
		}()
	})
}

// saidLine is saidStatus: a status line that explains a failure the catalog
// knows and offers its fix. It is only built anew when its words change, so a
// poll keeps the button and its answer.
type saidLine struct {
	ui.Box
	label *ui.Label
	long  *ui.MsgLine
	text  string
	bad   bool
	ask   func(server string, done func(text string, bad bool))
}

func newSaidLine(label *ui.Label, ask func(server string, done func(text string, bad bool))) *saidLine {
	s := &saidLine{label: label, ask: ask}
	s.Axis, s.Align = ui.AxisColumn, ui.AlignStretch
	label.Wrap = true
	s.Children = []ui.Widget{label}
	s.Hidden = true
	return s
}

// Say shows text.
func (s *saidLine) Say(text string, bad bool) {
	s.Hidden = text == ""
	if text == s.text && bad == s.bad {
		return
	}
	s.text, s.bad = text, bad
	s.long, s.Children = nil, []ui.Widget{s.label}
	s.label.Text, s.label.Tone = text, ui.ToneMuted
	if !bad {
		return
	}
	s.label.Tone = ui.ToneBad
	e := ErrorExplain(text)
	if e == nil {
		return
	}
	if said := trustSaid(e.Fix); said != "" {
		s.Children = []ui.Widget{trustDone(said)}
		return
	}
	m := ui.UserMsg{Say: e.Title + ".", Do: e.Text, Details: strings.TrimSpace(text)}
	server, fixable := strings.CutPrefix(e.Fix, trustFixKind)
	if fixable {
		m.Fix = e.FixText
	}
	s.long = ui.NewMsgLine(m)
	s.long.OnFix = func(done func(string)) {
		done("") // the question can be closed without an answer
		s.ask(server, func(text string, bad bool) {
			if bad {
				done(text)
				return
			}
			s.long, s.Children = nil, []ui.Widget{trustDone(text)}
		})
	}
	s.Children = []ui.Widget{s.long}
}

// SayFailed is vmSetStatus with an error: a long one, or one that needs
// administrator rights, is explained; a short one stands as it is.
func (s *saidLine) SayFailed(text string) {
	if e := ErrorExplain(text); len([]rune(text)) > 140 || e != nil && e.Fix == "elevate" {
		s.Say(text, true)
		return
	}
	s.Say("", false)
	s.Hidden, s.text, s.bad = false, text, true
	s.label.Text, s.label.Tone = text, ui.ToneBad
}
