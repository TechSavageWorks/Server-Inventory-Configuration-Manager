package screens

import (
	"context"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// PathPick is the page's pathBrowse options.
type PathPick struct {
	Kind, Filter, Title string // kind: folder (default) or file
	// Remote names the Hyper-V host whose drives are browsed (kind
	// remote, "Browse host…"); empty asks to connect first.
	Remote func() string
}

var drivePath = regexp.MustCompile(`^[A-Za-z]:\\`)

// PathBrowse is the page's pathBrowse: a Browse… button beside field that
// asks the app's own Windows picker (POST /api/pick) and fills the field,
// calling its OnChange. note shows a failure in plain words.
func PathBrowse(api API, post func(func()), field *ui.TextField, note *ui.Label, o PathPick) *ui.Button {
	if post == nil {
		post = func(f func()) { f() }
	}
	var b *ui.Button
	label := "Browse…"
	if o.Remote != nil {
		label = "Browse host…"
	}
	b = ui.SecondaryButton(label, "", func() {
		host := ""
		if o.Remote != nil {
			host = strings.TrimSpace(o.Remote())
			if host == "" {
				if note != nil {
					note.Text, note.Hidden = "Connect to the Hyper-V host first.", false
				}
				return
			}
		}
		current := strings.TrimSpace(field.Value)
		if current == "" && drivePath.MatchString(field.Placeholder) {
			current = field.Placeholder
		}
		kind := o.Kind
		if host != "" {
			kind = "remote"
		}
		if kind == "" {
			kind = "folder"
		}
		b.Disabled = true
		if note != nil {
			note.Text, note.Hidden = "", true
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			var out struct {
				Selected bool   `json:"selected"`
				Path     string `json:"path"`
			}
			err := api.Post(ctx, "/api/pick", map[string]any{"kind": kind, "filter": o.Filter, "title": o.Title, "current": current, "host": host}, &out)
			post(func() {
				b.Disabled = false
				switch {
				case err != nil:
					if note != nil {
						note.Text, note.Hidden = err.Error(), false
					}
				case out.Selected && out.Path != "":
					field.SetValue(out.Path)
					if field.OnChange != nil {
						field.OnChange(out.Path)
					}
				}
			})
		}()
	})
	b.Tooltip = "Browse for " + strings.ToLower(o.Title)
	if o.Remote != nil {
		b.Tooltip = "Opens the host's drives (C$, D$ ...) with your Windows account. Explorer on this computer cannot show the host's own disks any other way."
	}
	return b
}
