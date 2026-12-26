package screens

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Create replication jobs drawer is #asFormJobs: where the copies go
// (this computer or another Hyper-V host running Receive), how often,
// alerts, services to stop, bandwidth and the cutover options. It posts
// {action: "createjob", keys, template} as the page's asJobRun does.

// svcSourceID and svcSourceName are the page's helpers of the same names.
func svcSourceID(r JobRow) string {
	if r.Agent != "" {
		return r.Agent
	}
	return strings.TrimPrefix(r.Key, "agent:")
}

func svcSourceName(r JobRow) string {
	if m, ok := r.Live.(map[string]any); ok {
		if c, _ := m["computer"].(string); c != "" {
			return c
		}
	}
	if r.Name != "" {
		return r.Name
	}
	if r.Agent != "" {
		return r.Agent
	}
	return "source server"
}

// svcNames splits a comma list into unique trimmed names (svcNames).
func svcNames(raw string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// shutdownLabel is svcShutdownLabel.
func shutdownLabel(rows []JobRow) string {
	if len(rows) == 1 {
		return "Shut down source server " + svcSourceName(rows[0]) + " after the final copy succeeds"
	}
	return "Shut down each source server after the final copy succeeds"
}

// Receiver is one answer of /api/receivers/find (vmReceiverAnnouncement).
type Receiver struct {
	Name        string   `json:"name"`
	Thumbprint  string   `json:"thumbprint"`
	Folder      bool     `json:"folder"`
	Disks       int      `json:"disks"`
	DiskBytes   int64    `json:"diskBytes"`
	FreeBytes   uint64   `json:"freeBytes"`
	Version     string   `json:"version"`
	Fingerprint string   `json:"fingerprint"`
	Seen        []string `json:"seen"`
	Addresses   []string `json:"addresses"`
	// Pairing says the receiver can approve a pairing request on its
	// Receive panel (receiver media has no screen to allow it on).
	Pairing bool `json:"pairing"`
}

func loopbackAddr(a string) bool {
	h := a
	if i := strings.LastIndex(h, ":"); i > 0 && !strings.HasSuffix(h, "]") && strings.Count(h, ":") == 1 {
		h = h[:i]
	}
	h = strings.Trim(h, "[]")
	return strings.HasPrefix(h, "127.") || h == "::1" || strings.EqualFold(h, "localhost")
}

// Address is vmFindAddress: the first address it was heard from that is not
// this computer's loopback.
func (a Receiver) Address() string {
	for _, s := range a.Seen {
		if !loopbackAddr(s) {
			return s
		}
	}
	if len(a.Seen) > 0 {
		return a.Seen[0]
	}
	return ""
}

// What is vmFindLabel.
func (a Receiver) What() string {
	what := "VHDX folder"
	if a.Disks > 0 {
		what = plural(a.Disks, "disk")
		if a.DiskBytes > 0 {
			what += " (" + bytesShort(float64(a.DiskBytes)) + ")"
		}
		if a.Folder {
			what += " and a VHDX folder"
		}
	}
	if a.FreeBytes > 0 {
		what += ", " + bytesShort(float64(a.FreeBytes)) + " free"
	}
	if a.Version != "" {
		what += ", version " + a.Version
	}
	return what
}

// bytesShort is formatBytesShort: 1024 steps, one decimal under 10.
func bytesShort(b float64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for b >= 1024 && i < len(units)-1 {
		b /= 1024
		i++
	}
	if i == 0 || b >= 10 {
		return fmt.Sprintf("%.0f %s", b, units[i])
	}
	return fmt.Sprintf("%.1f %s", b, units[i])
}

// createJobForm holds the drawer's inputs; tests read it.
type createJobForm struct {
	rows                       []JobRow
	target                     *ui.SegSwitch
	folder, address, thumb     *ui.TextField
	code, rpo, limit, bizLimit *ui.TextField
	services                   *ui.TextField
	findHost                   *ui.TextField
	interval, level            *ui.Select
	bizStart, bizEnd, source   *ui.Select
	noStops                    *ui.Checkbox
	compress, shutdown         *ui.Checkbox
	fullRead, live             *ui.Checkbox
	found                      *ui.Box
	findBtn                    *ui.Button
	run                        *ui.Button
	choices                    map[string]string
	decisions                  map[string]bool
	current                    int
	// blocked is mcBulk: an agent must be updated before saving.
	blocked bool
}

// local reports whether "This computer" is picked.
func (f *createJobForm) local() bool { return f.target.Active == 0 }

// template is asJobRun's template, or the message the page shows.
func (f *createJobForm) template() (map[string]any, string) {
	num := func(t *ui.TextField, min, max int, msg string) (int, bool) {
		v := strings.TrimSpace(t.Value)
		n, err := strconv.Atoi(v)
		if err != nil || strings.ContainsAny(v, "+-") || n < min || n > max {
			return 0, false
		}
		return n, true
	}
	rpo, ok := num(f.rpo, 1, 10080, "")
	if !ok {
		return nil, "Type the recovery point alert as a number of minutes from 1 to 10080."
	}
	limit, ok := num(f.limit, 0, 100000, "")
	if !ok {
		return nil, "Type the bandwidth limit in Mbps, or 0 for no limit."
	}
	biz, ok := num(f.bizLimit, 0, 100000, "")
	if !ok {
		return nil, "Type the business-hours limit in Mbps, or 0 for no limit."
	}
	interval, _ := strconv.Atoi(f.interval.Value)
	bs, _ := strconv.Atoi(f.bizStart.Value)
	be, _ := strconv.Atoi(f.bizEnd.Value)
	thumb := strings.NewReplacer(" ", "", "\t", "", ":", "").Replace(strings.TrimSpace(f.thumb.Value))
	t := map[string]any{
		"receiver":        map[string]any{"address": strings.TrimSpace(f.address.Value), "thumbprint": thumb, "code": strings.TrimSpace(f.code.Value)},
		"intervalMinutes": interval, "rpoMinutes": rpo,
		"compress": f.compress.Checked, "compressLevel": f.level.Value,
		"throttle":             map[string]any{"limitMbps": limit, "businessMbps": biz, "businessStart": bs, "businessEnd": be},
		"shutdownAfterCutover": f.shutdown.Checked, "fullReadAtCutover": f.fullRead.Checked, "allowLive": f.live.Checked,
	}
	if f.local() {
		t["local"] = true
		t["folder"] = strings.TrimSpace(f.folder.Value)
		t["receiver"] = map[string]any{"address": "", "thumbprint": "", "code": ""}
	} else if len(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(f.code.Value))) != 20 {
		return nil, "Type the 20-character pairing code the receiver shows."
	}
	// svcJobSettings
	f.keepServices()
	byAgent := map[string][]string{}
	for _, r := range f.rows {
		byAgent[svcSourceID(r)] = svcNames(f.choices[svcSourceID(r)])
	}
	if len(f.rows) == 1 {
		t["stopServices"] = byAgent[svcSourceID(f.rows[0])]
	} else {
		t["stopServices"] = []string{}
		t["servicesByAgent"] = byAgent
	}
	none := map[string]bool{}
	for _, r := range f.rows {
		id := svcSourceID(r)
		if id != "" && f.decisions[id] && len(byAgent[id]) == 0 {
			none[id] = true
		}
	}
	if len(none) > 0 {
		t["noStopsByAgent"] = none
	}
	return t, ""
}

// keepServices saves the services typed for the shown source.
func (f *createJobForm) keepServices() {
	if len(f.rows) > 0 {
		f.choices[svcSourceID(f.rows[f.current])] = f.services.Value
	}
}

// ready is asFormSync's createjob test.
func (f *createJobForm) ready() bool {
	if f.local() {
		return strings.TrimSpace(f.folder.Value) != ""
	}
	return strings.TrimSpace(f.address.Value) != "" && strings.TrimSpace(f.thumb.Value) != "" && strings.TrimSpace(f.code.Value) != ""
}

func numField(value string, w float64) *ui.TextField {
	t := ui.NewTextField("", nil)
	t.SetValue(value)
	t.Height = 28
	if w > 0 {
		t.FixedW = w
	}
	return t
}

func pageSelect(opts []ui.Option, value string) *ui.Select {
	s := ui.NewSelect(opts, value, nil)
	s.PageLook = true
	return s
}

// endRow is .as-three: inputs in a row line up at the bottom whatever
// their labels' heights.
func endRow(kids ...ui.Widget) *ui.Box {
	b := ui.HBox(12, kids...)
	b.Align = ui.AlignEnd
	return b
}

func grow(w ui.Widget) ui.Widget { w.Base().Grow = 1; return w }

func (j *Jobs) openCreateJob(x *ui.Ctx, rows []JobRow) *createJobForm {
	j.mu.Lock()
	var loc LocalReceiver
	if j.state != nil && j.state.Local != nil {
		loc = *j.state.Local
	}
	j.mu.Unlock()
	f := &createJobForm{rows: rows, choices: map[string]string{}, decisions: map[string]bool{}}
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	var d *ui.Drawer
	mc := ui.VBox(6)
	mc.Hidden = true
	sync := func() {
		level := ""
		if f.compress != nil && f.compress.Checked {
			level = f.level.Value
		}
		f.blocked = mcBox(mc, MCGroup(rows, f.decisions, level, j.Now()))
		f.run.Disabled = j.busy || !f.ready() || f.blocked
		j.relayout()
	}

	// Where the copies go.
	localText := "This computer"
	if loc.HyperV {
		localText = "This Hyper-V host"
	}
	f.target = ui.NewSegSwitch([]string{localText, "Another Hyper-V host running Receive"}, nil)
	name := loc.Computer
	if name == "" {
		name = "this computer"
	}
	localNote := formHelp(localText + " (" + name + "). The receiver here is started and paired for you; nothing to set up.")
	f.folder = ui.NewTextField("C:\\ClusterStorage\\Volume1\\Replicas", func(string) { sync() })
	f.folder.Height = 28
	browse := ui.SecondaryButton("Browse", "", nil)
	folderNote := formHelp("")
	folderField := formField("Destination folder on this computer", ui.HBox(8, grow(f.folder), browse))
	other := ui.SecondaryButton("Use another folder", "", nil)
	folderOpen := false
	showLocal := func() {
		f.folder.Disabled, browse.Disabled = loc.Running, loc.Running
		if loc.Running {
			f.folder.SetValue(loc.Folder)
			folderNote.Text = "The receiver here is running and saves every copy in this folder, each server's disks named after it. To use another folder, stop it in Receive and send disks while nothing is being received."
		} else {
			if strings.TrimSpace(f.folder.Value) == "" {
				f.folder.SetValue(loc.DefaultFolder)
			}
			folderNote.Text = "The receiver here starts when you save and keeps this folder for every job. Choose a Cluster Shared Volume folder if the new VMs will be highly available."
		}
		// rule 199: a computer that is not a Hyper-V host keeps the copies
		// on its Windows drive by itself.
		auto := !loc.HyperV && !folderOpen
		folderField.Base().Hidden = auto
		other.Hidden = !auto || loc.Running
		if auto {
			where := strings.TrimSpace(f.folder.Value)
			if where == "" {
				where = loc.DefaultFolder
			}
			verb := "The copies will be kept in "
			if loc.Running {
				verb = "The copies are kept in "
			}
			folderNote.Text = verb + where + ", on the drive Windows runs from."
		}
	}
	other.OnClick = func() { folderOpen = true; showLocal(); sync() }
	browse.OnClick = func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			var out struct {
				Selected bool   `json:"selected"`
				Path     string `json:"path"`
			}
			err := j.api.Post(ctx, "/api/repl/local", map[string]any{"action": "browse"}, &out)
			j.onUI(func() {
				if err != nil {
					status.Text = err.Error()
				} else if out.Selected {
					f.folder.SetValue(out.Path)
				}
				sync()
			})
		}()
	}
	localBox := ui.VBox(8, localNote, folderField, folderNote, other)

	f.address = ui.NewTextField("", func(string) { sync() })
	f.address.Height = 28
	f.thumb = ui.NewTextField("", func(string) { sync() })
	f.thumb.Height = 28
	f.code = ui.NewTextField("", func(string) { sync() })
	f.code.Height, f.code.Password = 28, true
	f.findHost = ui.NewTextField("Another subnet: one computer name or IP", nil)
	f.findHost.Height = 28
	findStatus := formHelp("")
	findStatus.Hidden = true
	f.found = ui.VBox(6)
	var find *ui.Button
	var showFound func(list []Receiver, chosen string)
	showFound = func(list []Receiver, chosen string) {
		f.found.Children = nil
		for _, a := range list {
			a := a
			addr := a.Address()
			nm := a.Name
			if nm == "" {
				nm = "Receiver"
			}
			head := ui.HBox(8, ui.Text(nm, 12, ui.WeightSemibold, ui.ToneText), &ui.Label{Text: addr, Size: 12, Mono: true, Tone: ui.ToneMuted})
			text := ui.VBox(2, head, formHelp(a.What()+". Fingerprint "+a.Fingerprint))
			var use *ui.Button
			if addr == chosen {
				use = ui.SecondaryButton("Chosen", "", nil)
			} else {
				use = ui.PrimaryButton("Use this receiver", nil)
			}
			use.OnClick = func() {
				f.address.SetValue(addr)
				f.thumb.SetValue(a.Thumbprint)
				f.code.SetValue("")
				showFound(list, addr)
				sync()
			}
			f.found.Children = append(f.found.Children, ui.HBox(12, grow(text), use))
		}
	}
	find = ui.SecondaryButton("Find receivers", "", func() {
		host := strings.TrimSpace(f.findHost.Value)
		find.Disabled = true
		findStatus.Hidden = false
		if host != "" {
			findStatus.Text = "Asking " + host + "…"
		} else {
			findStatus.Text = "Searching this network…"
		}
		j.relayout()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var out struct {
				Receivers []Receiver `json:"receivers"`
			}
			err := j.api.Post(ctx, "/api/receivers/find", map[string]any{"host": host}, &out)
			j.onUI(func() {
				find.Disabled = false
				var list []Receiver
				for _, a := range out.Receivers {
					if a.Disks > 0 || a.Folder { // options.disks
						list = append(list, a)
					}
				}
				switch {
				case err != nil:
					findStatus.Text = err.Error()
				case len(list) > 0:
					findStatus.Hidden = true
				case host != "":
					findStatus.Text = "No receiver answered on " + host + ". Check that its receiver is running and UDP port 44379 is open, or type the details."
				default:
					findStatus.Text = "No receiver answered on this network. Receivers on another subnet: type one computer name or IP and search again, or type the details."
				}
				showFound(list, "")
				sync()
			})
		}()
	})
	f.findBtn = find
	remoteBox := ui.VBox(8,
		formField("Receiver (name or address, with :port if not 44380)", f.address),
		ui.HBox(8, find, grow(f.findHost)), findStatus, f.found,
		ui.HBox(12, grow(formField("Receiver certificate thumbprint", f.thumb)), grow(formField("Receiver pairing code", f.code))))

	f.target.OnPick = func(i int) {
		localBox.Hidden, remoteBox.Hidden = i != 0, i == 0
		if i == 0 {
			showLocal()
		}
		sync()
	}

	// How often, alerts and services.
	f.interval = pageSelect([]ui.Option{{Value: "0", Text: "Continuously"}, {Value: "5", Text: "Every 5 minutes"}, {Value: "15", Text: "Every 15 minutes"}, {Value: "30", Text: "Every 30 minutes"}, {Value: "60", Text: "Every hour"}, {Value: "240", Text: "Every 4 hours"}, {Value: "1440", Text: "Once a day"}}, "15")
	f.rpo = numField("30", 0)
	f.services = ui.NewTextField("Service names, separated by commas", nil)
	f.services.Height = 28
	svcLabel := ui.Text("", 12, ui.WeightSemibold, ui.ToneText)
	f.noStops = ui.NewCheckbox("No services need to stop on this source", false, nil)
	pick := ui.SecondaryButton("Select services...", "", nil)
	syncNone := func() {
		if len(rows) == 0 {
			return
		}
		key := svcSourceID(rows[f.current])
		f.noStops.Disabled = key == "" || len(svcNames(f.services.Value)) > 0
		if f.noStops.Disabled {
			delete(f.decisions, key)
		}
		f.noStops.Checked = !f.noStops.Disabled && f.decisions[key]
	}
	showSource := func() {
		nm := "source server"
		if len(rows) > 0 {
			r := rows[f.current]
			nm = svcSourceName(r)
			f.services.SetValue(f.choices[svcSourceID(r)])
			f.services.Disabled = svcSourceID(r) == ""
			pick.Disabled = f.services.Disabled
		}
		svcLabel.Text = "Services to stop on " + nm + " at cutover"
		pick.Tooltip = "Read services from " + nm
		syncNone()
	}
	f.services.OnChange = func(string) { f.keepServices(); syncNone(); j.relayout() }
	pick.OnClick = func() {
		if len(rows) == 0 || svcSourceID(rows[f.current]) == "" {
			return
		}
		j.openServices(rows[f.current], f.services.Value, func(v string) {
			f.services.SetValue(v)
			f.keepServices()
			syncNone()
			j.relayout()
		})
	}
	f.noStops.OnChange = func(on bool) {
		if len(rows) > 0 {
			f.decisions[svcSourceID(rows[f.current])] = on
		}
		sync()
	}
	svcKids := []ui.Widget{}
	if len(rows) > 1 {
		var opts []ui.Option
		for _, r := range rows {
			opts = append(opts, ui.Option{Value: svcSourceID(r), Text: svcSourceName(r)})
		}
		f.source = pageSelect(opts, opts[0].Value)
		f.source.Label = "Source server for service choices"
		f.source.OnChange = func(v string) {
			f.keepServices()
			for i, r := range rows {
				if svcSourceID(r) == v {
					f.current = i
				}
			}
			showSource()
			j.relayout()
		}
		svcKids = append(svcKids, f.source)
	}
	svcLabel.Wrap = true
	svcKids = append(svcKids, svcLabel, f.services)
	svcField := ui.VBox(4, svcKids...)

	// Bandwidth.
	f.limit = numField("0", 0)
	f.bizLimit = numField("0", 0)
	var hours []ui.Option
	for h := 0; h <= 24; h++ {
		hours = append(hours, ui.Option{Value: strconv.Itoa(h), Text: fmt.Sprintf("%02d:00", h)})
	}
	f.bizStart = pageSelect(hours, "0")
	f.bizStart.Label = "Business hours start"
	f.bizEnd = pageSelect(hours, "0")
	f.bizEnd.Label = "Business hours end"

	// Cutover options.
	f.compress = ui.NewCheckbox("Compress data on the network", true, nil)
	f.level = pageSelect([]ui.Option{{Value: "", Text: "Fast: least processor time"}, {Value: "normal", Text: "Normal: smaller on slow links"}, {Value: "best", Text: "Best: smallest, for slow WAN links"}}, "")
	f.level.Label = "Compression level"
	f.compress.OnChange = func(bool) { sync() }
	f.level.OnChange = func(string) { sync() }
	f.shutdown = ui.NewCheckbox(shutdownLabel(rows), true, nil)
	f.fullRead = ui.NewCheckbox("Read every used block in the last round (safest, longer)", false, nil)
	f.live = ui.NewCheckbox("Copy volumes as they are if Volume Shadow Copy is unavailable", false, nil)

	help := formHelp("Each server gets one job named after it that copies every disk, system disk first, as SERVER-disk0.vhdx, SERVER-disk1.vhdx and so on, so the new VM boots from its first disk. The copies are written by a receiver, a small listener on the Hyper-V host that saves them in one folder.")
	body := ui.VBox(12, help,
		ui.HBox(0, f.target), localBox, remoteBox,
		endRow(grow(formField("Replicate", f.interval)), grow(formField("Alert when the copy is older than (minutes)", f.rpo)), grow(svcField)),
		ui.HBox(16, pick, f.noStops),
		endRow(grow(formField("Bandwidth limit, Mbps (0 for none)", f.limit)), grow(formField("During business hours, Mbps (0 for none)", f.bizLimit)),
			grow(formField("Business hours (source's time)", ui.HBox(8, grow(f.bizStart), grow(f.bizEnd))))),
		ui.VBox(8, ui.HBox(8, f.compress, f.level), f.shutdown, f.fullRead, f.live),
		mc, status)
	f.run = ui.PrimaryButton("Create jobs and start", nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d = ui.NewDrawer("Create replication jobs for the selected servers", body, f.run, cancel).Center(520)
	var closeFn func()
	cancel.OnClick = func() { f.code.SetValue(""); closeFn() }
	f.run.OnClick = func() {
		if f.blocked {
			return
		}
		t, msg := f.template()
		if msg != "" {
			status.Text = msg
			j.relayout()
			return
		}
		f.code.SetValue("")
		j.postForm(d, status, f.run, map[string]any{"action": "createjob", "keys": keysOf(rows), "template": t}, &closeFn)
	}
	// The page picks this computer when it is a Hyper-V host.
	if loc.HyperV {
		remoteBox.Hidden = true
		showLocal()
	} else {
		f.target.Active = 1
		localBox.Hidden = true
	}
	showSource()
	sync()
	closeFn = d.Open(x)
	return f
}

// onUI runs fn on the window's thread, or now without a window (tests).
func (j *Jobs) onUI(fn func()) {
	if j.Post != nil {
		j.Post(fn)
	} else {
		fn()
	}
}
