package screens

import (
	"context"
	"net/url"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// MhOpts names what openMigHistoryDrawer shows: a history key, a
// replication job (agent and job) or a plan's VM.
type MhOpts struct {
	Key, Agent, Job, Plan, VM, Name string
	// OpenFull shows Migration history with this record picked; nil hides
	// Open Migration history.
	OpenFull func(key string)
}

// MhDrawer is the open drawer, for tests.
type MhDrawer struct {
	D      *ui.Drawer
	H      *HistoryView
	Body   *ui.Box
	Status *ui.Label
	Export *ui.Button
	M      *Migration
	Loaded bool
}

// OpenMigHistoryDrawer is openMigHistoryDrawer: one migration's history
// and cutover estimate in a right-side drawer.
func OpenMigHistoryDrawer(x *ui.Ctx, api API, post func(func()), o MhOpts) *MhDrawer {
	h := NewHistory(api)
	h.Post, h.ctx = post, x
	name := o.Name
	if name == "" {
		name = "Migration"
	}
	w := &MhDrawer{H: h}
	w.Body = ui.VBox(10, formHelp("Loading migration history…"))
	w.Status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.Status.Wrap = true
	w.Export = ui.SecondaryButton("Export report…", "", nil)
	w.Export.Tooltip = "Write this migration's history and cutover estimate as a web page, PDF, Word and Excel report"
	w.Export.OnClick = func() {
		if w.M == nil || w.M.ID == "" {
			h.say(w.Status, "There is no history for this item yet, so there is nothing to export.", true)
			return
		}
		h.exportReport(w.M.ID, w.Export, w.Status)
	}
	full := ui.SecondaryButton("Open Migration history", "", nil)
	full.Hidden = o.OpenFull == nil
	done := ui.PrimaryButton("Close", nil)
	w.D = ui.NewDrawer(name+" — History & Cutover", w.Body, w.Export, full, done)
	w.D.TitleSize, w.D.TitleMin = 16, 14
	w.D.Width = 680
	w.D.Cross(true).SetHead(nil, nil)
	w.D.SetSub("Loading migration runs and cutover estimate…")
	w.D.SetFootLead(ui.Spacer(), w.Status)
	closeFn := w.D.Open(x)
	done.OnClick = func() { closeFn() }
	full.OnClick = func() {
		key := ""
		if w.M != nil {
			key = w.M.ID
		}
		closeFn()
		o.OpenFull(key)
	}
	var qs []string
	if o.Key != "" {
		qs = append(qs, "key="+url.QueryEscape(o.Key))
	}
	if o.Agent != "" && o.Job != "" {
		qs = append(qs, "agent="+url.QueryEscape(o.Agent), "job="+url.QueryEscape(o.Job))
	}
	if o.Plan != "" && o.VM != "" {
		qs = append(qs, "plan="+url.QueryEscape(o.Plan), "vm="+url.QueryEscape(o.VM))
	}
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		var out struct {
			Migration *Migration `json:"migration"`
			Estimate  *Estimate  `json:"estimate"`
		}
		err := api.Get(ctx, "/api/history/migrations?"+strings.Join(qs, "&"), &out)
		h.post(func() {
			w.Loaded = true
			if err != nil || out.Migration == nil {
				w.D.SetSub(o.Name)
				msg := "No history record is stored yet for " + map[bool]string{true: o.Name, false: "this item"}[o.Name != ""] + "."
				if err != nil && !strings.Contains(err.Error(), "record was not found") {
					msg = "Could not load history: " + err.Error()
				}
				w.Body.Children = []ui.Widget{formHelp(msg)}
				h.relayout()
				return
			}
			m := out.Migration
			w.M = m
			st, _ := MhState(m.State)
			var route []string
			for _, s := range []string{m.Source, m.Target} {
				if s != "" {
					route = append(route, s)
				}
			}
			var sub []string
			for _, s := range []string{MhKind(m.Kind, m.Method), st, strings.Join(route, " → ")} {
				if s != "" {
					sub = append(sub, s)
				}
			}
			w.D.SetSub(strings.Join(sub, " · "))
			w.Body.Children = h.detailKids(m, out.Estimate, nil)
			h.relayout()
		})
	}()
	return w
}

// OpenHistoryAt opens Migration history over the Jobs list with key picked
// (mhDrawerOpenFull).
func (j *Jobs) OpenHistoryAt(key string) {
	h := j.openHistory()
	if h == nil || key == "" {
		return
	}
	h.list.Selected = key
	h.pick(key)
}
