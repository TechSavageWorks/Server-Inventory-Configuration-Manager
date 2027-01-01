//go:build windows && !driveextender

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows/registry"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/engine"
	"serverinventory/src/app/nativeui/screens"
	"serverinventory/src/app/nativeui/shell"
	"serverinventory/src/app/nativeui/win32"
)

// nativeWindowEnv opens the native window (docs/NATIVE_UI.md) instead of the
// guest browser or WebView2 window while the native interface is built on
// its development branch. Nothing else changes: the backend, its token and
// every /api/ route stay the same.
const nativeWindowEnv = "SIMM_NATIVE_WINDOW"

// nativeWindowDefault is "1" in a build whose interface is the native window
// (release.yml sets it), so a plain double-click opens it.
// SIMM_NATIVE_WINDOW=0 still opens the browser window.
var nativeWindowDefault string

// nativeTestBuild is "1" in a signed test build (signed_preview without
// as_release).
var nativeTestBuild string

// testBuild reports a signed test build. It says so, and it never offers a
// release: that would put the browser interface back without being asked.
func testBuild() bool { return nativeTestBuild == "1" }

// nativeBuild reports a build whose interface is the native window.
func nativeBuild() bool { return nativeWindowDefault == "1" }

func nativeWindowRequested(chosen string) bool {
	return nativeWindowOn(os.Getenv(nativeWindowEnv), chosen, nativeWindowDefault)
}

// nativeWindowOn lets the environment decide, then the choice in Settings,
// then the build.
func nativeWindowOn(env, chosen, build string) bool {
	v := strings.ToLower(strings.TrimSpace(env))
	if v == "" && chosen == windowBrowser {
		return false
	}
	if v == "" {
		v = build
	}
	return v == "1" || v == "true"
}

func nativeWindowTitle(test bool) string {
	if test {
		return windowName + " (test build " + appVersion + ")"
	}
	return windowName
}

// openNativeWindow starts the native window on its own locked thread and
// returns once it exists (or failed to). Closing it stops the application,
// as closing the browser window does.
func (app *application) openNativeWindow(address string) bool {
	parsed, err := url.Parse(address)
	if err != nil {
		return false
	}
	base := parsed.Scheme + "://" + parsed.Host
	client := engine.New(base, app.token)
	var mismatched sync.Map
	screens.SetOnMismatch(func(err error) { client.OnMismatch("the application", err) })
	client.OnMismatch = func(path string, err error) {
		path, _, _ = strings.Cut(path, "?")
		if _, seen := mismatched.LoadOrStore(path+err.Error(), true); !seen {
			app.logWindowFault(fmt.Sprintf("an answer of %s was not as expected: %v", path, err), nil)
		}
	}
	if index, err := pageHTML(); err == nil {
		_ = ui.LoadIcons(index)
		_ = screens.LoadErrorCatalog(index)
		_ = screens.LoadMigrationModes(index)
	}

	st := &shell.State{
		Area:      shell.AreaDiscovery,
		Tool:      map[shell.Area]string{shell.AreaDiscovery: "server", shell.AreaMigration: "wizard"},
		Connected: true,
		Computer:  hostNameOrEmpty(),
		NotAdmin:  !isAdministrator(),
	}
	var win *win32.Window
	relayout := func() {
		if win != nil {
			win.UI.Layout()
			win.Invalidate()
		}
	}
	// Empty until show() picks the first screen.
	content := ui.VBox(0, ui.Spacer())
	// Screens built so far (docs/NATIVE_UI.md).
	api := screens.WithRoles(client)
	jobs := screens.NewJobs(api)
	jobs.Places = screens.NewPlaces(api)
	jobs.Places.ServeTables()
	jobs.Relayout = relayout
	wizard := screens.NewNewMigration(api)
	wizard.Relayout = relayout
	wizard.SignIn = func(server, kind string, again, choose bool, done func()) {
		jobs.OpenSignIn(wizard.Ctx(), server, kind, again, choose, done)
	}
	rep := screens.NewReplicate(api)
	rep.Relayout = relayout
	rep.Jobs = jobs
	rep.Places = jobs.Places
	conv := screens.NewConvert(api)
	conv.Relayout = relayout
	dcs := screens.NewDomainControllers(api)
	dcs.Relayout = relayout
	sql := screens.NewSqlMove(api)
	sql.Relayout = relayout
	sql.Places = jobs.Places
	rst := screens.NewRestore(api)
	rst.Relayout = relayout
	reports := screens.NewReportsArea(api, jobs.Places)
	reports.Relayout = relayout
	// Compare before & after (screens/vmcompare.go) is Reports' third view.
	vc := screens.NewVmCompare(api)
	vc.Relayout = relayout
	reports.Compare = vc
	upd := screens.NewUpdater(api)
	upd.Relayout = relayout
	role := screens.NewRoleChip(api)
	role.OnReplicate = func() bool { return st.Area == shell.AreaMigration && st.Tool[shell.AreaMigration] == "replicate" }
	role.Changed = func(text, title, tone string) {
		st.Role, st.RoleTitle, st.RoleTone = text, title, tone
		relayout()
	}
	hvb := screens.NewHvBuild(api)
	hvb.Relayout = relayout
	hvb.Places = jobs.Places
	hvb.OpenCheckpoints = func() {
		if win != nil {
			jobs.OpenCheckpoints(&win.UI.Ctx)
		}
	}
	shares := screens.NewMoveShares(api)
	shares.Relayout = relayout
	folders := screens.NewReplicateFolders(api)
	folders.Relayout = relayout
	folders.Places = jobs.Places
	// Prepare and fix up (screens/guest*.go).
	gf := screens.NewGuestFix(api)
	gf.Relayout = relayout
	gf.Jobs = jobs
	// Receive and send disks (screens/diskcopy.go).
	dk := screens.NewDiskCopy(api)
	dk.Relayout = relayout
	dk.OpenLog = func(name string) { jobs.OpenVMLog(name) }
	rb := screens.NewRollback(api)
	rb.Relayout = relayout
	rb.Places = jobs.Places
	rb.Jobs = jobs
	fv := screens.NewCopiesFailover(api)
	fv.Relayout = relayout
	fv.Jobs = jobs
	vp := screens.NewVmPlan(api)
	vp.Relayout = relayout
	bk := screens.NewBackups(api)
	bk.Relayout = relayout
	bk.Places = jobs.Places
	disc := screens.NewDiscovery(api, jobs.Places)
	disc.SetPost(nil, relayout)
	rb.SourceConsole = disc.Vm.SourceConsole
	rb.Know = disc.Vm.Know
	rb.InventoryID = disc.Vm.InventoryID
	// Move VMs: Virtualization Platforms' inventory with a Move tab on every
	// VM and the source picker (screens/disc_vmmove*.go).
	mv := screens.NewMoveVMs(api)
	mv.Places = jobs.Places
	mv.Relayout = relayout
	mv.Jobs, disc.Vm.Jobs = jobs, jobs
	jobs.Loaded = func() {
		sig := jobs.MovedSig()
		disc.Vm.PlansMoved(sig)
		mv.PlansMoved(sig)
	}
	mv.SignIn = func(server, kind string, again, choose bool, done func()) {
		if win != nil {
			jobs.OpenSignIn(&win.UI.Ctx, server, kind, again, choose, done)
		}
	}
	var frame *shell.Frame
	var show func()
	conv.OpenJobs = func() {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.OpenFor("", "", "task:convert")
	}
	dcs.OpenJobs = func(key string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.OpenFor("", "", key)
	}
	sql.OpenJobs = func(key string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.OpenFor("", "", key)
	}
	rb.OpenJobs = func(key string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.OpenFor("", "", key)
	}
	rst.OpenJobs = func(key string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.OpenFor("", "", key)
	}
	jobs.CanGrow = func(agent, job string) bool {
		return rep.CanGrowJob(agent, job, func() { jobs.Refresh() })
	}
	jobs.GrowDrive = rep.GrowJobIn
	jobs.RestartOf = func(x *ui.Ctx, agent, job string) (string, func()) {
		return rep.RestartOf(x, agent, job, func() { jobs.Refresh() })
	}
	rep.OpenJobs = func(key string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.OpenFor("", "", key)
	}
	rep.OpenHistory = func(key string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.OpenHistoryAt(key)
	}
	jobs.OpenAgentSetup = func(host string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "replicate"
		show()
		rep.OpenAgentSetup(host)
	}
	jobs.OpenReplicateJob = func(agent, job string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "replicate"
		show()
		rep.OpenJob(agent, job)
	}
	jobs.OpenAgent = func(agent string, newJob bool) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "replicate"
		show()
		if newJob {
			rep.NewJobOn(agent)
		}
	}
	rep.OpenTool = func(tool string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, tool
		show()
		// "Set up as target receiver" opens the Receive card, as the
		// web's This computer role does (setVmDiskRole('receive')).
		if tool == "diskcopy" {
			dk.ShowReceive()
		}
	}
	rep.OpenFailover = func(target string) {
		rep.OpenTool("failover")
		fv.ShowTarget(target)
	}
	jobs.OpenFailover, wizard.OpenFailover = rep.OpenFailover, rep.OpenFailover
	rep.OpenPlan = func(id string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.OpenPlanAt(id)
	}
	rep.NewMigration = func() {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "wizard"
		show()
	}
	wizard.OpenPlan = func(id string) {
		st.Tool[shell.AreaMigration] = "servers"
		show()
		jobs.OpenPlanAt(id)
	}
	// The Status step draws its VMs with the parts of their Jobs rows.
	wizard.PlanVMState, wizard.PlanSig, wizard.PlanSaid = jobs.PlanVMState, jobs.PlanSig, jobs.StatusSaid
	wizard.ReadPlans, jobs.OnRead = jobs.Read, wizard.StatusRead
	wizard.OpenJobs = func(plan, planName, key string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.OpenFor(plan, planName, key)
	}
	wizard.OpenTool = func(tool string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, tool
		show()
	}
	// Move file shares and Replicate folders (screens/shares*.go,
	// folders*.go) switch between each other and open their Jobs rows.
	shares.OpenTool = wizard.OpenTool
	folders.OpenTool = wizard.OpenTool
	shares.OpenJobs = func(key string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.OpenFor("", "", key)
	}
	jobs.RestoreChoices, jobs.ConvertRow, jobs.ConvertPick = rst.ShowChoices, conv.OpenRow, conv.FillPick
	jobs.OpenTask = func(which string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, screens.TaskTool(which)
		show()
		if strings.HasPrefix(which, "files|") {
			folders.Pick(strings.TrimPrefix(which, "files|"))
		}
		// asListClick: task:restore opens a package, task:servermove the
		// live move (openRestoreFrom).
		if which = screens.TaskOf(which); which == "restore" || which == "servermove" {
			rst.OpenFrom(which == "servermove")
		}
		// asShowPlanCard: the SQL or domain controller plan of that row.
		if id := strings.TrimPrefix(which, "sql:"); id != which {
			sql.Pick(id)
		} else if id := strings.TrimPrefix(which, "dc:"); id != which {
			dcs.Pick(id)
		}
	}
	jobs.OpenGuest = func(vm, host string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "guest"
		show()
		gf.PresetNewVM(vm, host)
	}
	// Set up replication's Full Windows server and Start from a restored
	// copy open Replicate servers' editor, Add and restored-copy drawers;
	// leaving them unsaved comes back to New migration (nwReplicaOpen).
	toReplicate := func() {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "replicate"
		show()
	}
	backToWizard := func() bool {
		if st.Area == shell.AreaMigration && st.Tool[shell.AreaMigration] == "replicate" {
			st.Tool[shell.AreaMigration] = "wizard"
			show()
			return true
		}
		return false
	}
	wizard.NewServerJob = func(rs *screens.RpFull, agent, target string, _ func(bool)) {
		toReplicate()
		rep.NewJobFor(wizard.Ctx(), rs, agent, target, func(saved bool) {
			if !saved {
				backToWizard()
			}
		})
	}
	wizard.AddReplServer = func(rs *screens.RpFull, role string, done func()) {
		toReplicate()
		rep.OpenAddFor(wizard.Ctx(), rs, role, func() {
			if backToWizard() && done != nil {
				done()
			}
		})
	}
	wizard.SeedJob = func(rs *screens.RpFull, agent, job string) {
		toReplicate()
		rep.OpenSeedFor(wizard.Ctx(), rs, agent, job)
	}
	wizard.NewFolderJob = func() {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "files"
		show()
		folders.OpenWizard(nil, func(saved bool) {
			if !saved && st.Area == shell.AreaMigration && st.Tool[shell.AreaMigration] == "files" {
				st.Tool[shell.AreaMigration] = "wizard"
				show()
			}
		})
	}
	disc.OpenTool = func(tool string) {
		st.Area, st.Tool[shell.AreaDiscovery] = shell.AreaDiscovery, tool
		show()
	}
	disc.OpenArea = func(area, tool string) {
		st.Area, st.Tool[shell.Area(area)] = shell.Area(area), tool
		show()
	}
	// Build a Hyper-V host from it (haBuildFrom) and Open in Report Viewer.
	disc.BuildFrom = func(keys []string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "hvbuild"
		show()
		hvb.BuildFrom(keys)
	}
	// Migrate in New migration (nwStartWithVMs): the wizard on VMs with
	// the movable ones ticked.
	disc.MigrateVMs = func(ids []string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "wizard"
		show()
		wizard.StartWithVMs(ids)
	}
	// Virtualization Platforms' VM page: the console window, Open in Jobs
	// and the VM's log.
	disc.Consoles = jobs.Consoles
	disc.OpenJobs = func(plan, planName, key string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.OpenFor(plan, planName, key)
	}
	disc.OpenVMLog = func(name string) { jobs.OpenVMLog(name) }
	// Add to a migration plan: Plan settings over Jobs with a new plan, or
	// New migration on a computer that is no Hyper-V host.
	disc.ToPlans = func(ids []string, name string) {
		if win == nil {
			return
		}
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.NewPlan(&win.UI.Ctx, ids, name)
	}
	// Move VMs' VM page offers the same tasks, and its own steps.
	mv.MigrateVMs, mv.ToPlans = disc.MigrateVMs, disc.ToPlans
	mv.Consoles, mv.OpenJobs, mv.OpenVMLog = disc.Consoles, disc.OpenJobs, disc.OpenVMLog
	mv.ReadServers = func(names []string) {
		st.Area = shell.AreaDiscovery
		disc.Vm.ReadServers(names)
	}
	mv.OpenGuest = jobs.OpenGuest
	mv.OpenTool = func(tool string) {
		area := shell.AreaMigration
		switch tool {
		case "server":
			// "Open Servers" of a running collection is showTool('server').
			disc.Servers.Prefer("server")
			area = shell.AreaDiscovery
		case "environment":
			area = shell.AreaDiscovery
		case "compare":
			st.Area = shell.AreaReport
			reports.SetView("compare")
			show()
			return
		}
		st.Area, st.Tool[area] = area, tool
		show()
	}
	var toasts *screens.Toaster // made with the window, below
	restartAsAdmin := func() {
		toasts.Notice("Windows is asking whether to allow the application to run as administrator. Choose Yes; this window then closes and the application opens again.", false)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if err := client.Post(ctx, "/api/restart-admin", map[string]any{}, nil); err != nil {
				win.Post(func() { toasts.NoticeErr(err) })
			}
		}()
	}
	screens.FixTool, screens.FixElevate = mv.OpenTool, restartAsAdmin
	screens.FixHvAsk = func(host string) {
		mv.OpenTool("servers")
		jobs.AskHost(host)
	}
	// What's facts about this computer open the tool each names.
	wizard.OpenFact = func(id string, admin bool) {
		switch id {
		case "admin":
			if admin {
				toasts.Notice("This application is running as administrator", false)
			} else {
				restartAsAdmin()
			}
		case "diskcopy":
			rep.OpenTool(id)
		default:
			mv.OpenTool(id)
		}
	}
	toMove := func() {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "movevms"
		show()
	}
	wizard.OpenMoveVM = func(id string) {
		toMove()
		mv.OpenMove(id, "")
	}
	wizard.OpenConsole = func(x *ui.Ctx, t screens.ConsoleTarget) {
		if c := jobs.Consoles(); c != nil && x != nil {
			c.Open(x, t)
		}
	}
	wizard.OpenVMLog = func(name string) { jobs.OpenVMLog(name) }
	disc.OpenReport = func() {
		st.Area = shell.AreaReport
		reports.SetView("viewer")
		show()
	}
	// Plan and runbook (screens/vmplan*.go): Migration plans are the Jobs
	// tool here, a wave's VMs go to New migration's guided flow.
	vp.OpenVMLog = func(name string) { jobs.OpenVMLog(name) }
	vp.OpenTool = func(tool string) {
		if tool == "plans" {
			tool = "servers"
		}
		mv.OpenTool(tool)
	}
	// "Prepare or move these VMs" and the selection's Open Move VMs open
	// Move VMs with those VMs ticked and the Prepare panel; a VM page's
	// "Move this VM" opens its Move tab.
	vp.MoveVMs = func(ids []string) {
		toMove()
		mv.OpenPrepare(ids)
	}
	disc.MoveVMs = func(id string) {
		toMove()
		mv.OpenMove(id, "")
	}
	disc.PrepareVMs = vp.MoveVMs
	// A finding's ways out and a disk's Convert (screens/disc_vmways.go).
	for _, s := range []*screens.VmPlatforms{disc.Vm, mv} {
		s.OpenReplicate = func() { mv.OpenTool("replicate") }
		s.PrepareVM = func(id string) {
			toMove()
			mv.GoPrepare(id)
		}
		s.GuestFor = func(vm, computer string) {
			mv.OpenTool("guest")
			gf.PresetComputer(vm, computer)
		}
		s.OpenConvert = func(path string) {
			mv.OpenTool("convert")
			conv.OpenDisk(path)
		}
	}
	wizard.GuestFor = disc.Vm.GuestFor
	jobs.OpenMove = func(id, name string) {
		toMove()
		mv.OpenMove(id, name)
	}
	jobs.MigrateVMs, jobs.OpenTool, jobs.Elevate = disc.MigrateVMs, mv.OpenTool, restartAsAdmin
	// Jobs' VM tasks: Open in Roll back and Open in Discovery (vaFor).
	jobs.OpenRollback = func(id string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "rollback"
		show()
		rb.Open(id)
	}
	jobs.Consoles().OpenDiscovery = func() {
		st.Area, st.Tool[shell.AreaDiscovery] = shell.AreaDiscovery, "environment"
		show()
	}
	jobs.InventoryID = rb.InventoryID
	jobs.OpenInDiscovery = func(id, name string) {
		st.Area, st.Tool[shell.AreaDiscovery] = shell.AreaDiscovery, "environment"
		show()
		disc.Vm.OpenVMNamed(id, name)
	}
	jobs.CanReadServer = disc.Vm.CanReadVM
	jobs.SourceConsole = disc.Vm.SourceConsole
	jobs.ReadServer = func(id string) {
		st.Area, st.Tool[shell.AreaDiscovery] = shell.AreaDiscovery, "environment"
		show()
		disc.Vm.ReadVM(id)
	}
	jobs.OpenRunbook = func() {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "plan"
		show()
	}
	// "Set its wave" opens Plan and runbook on that VM.
	disc.SetWave = func(id string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "plan"
		show()
		vp.OpenVM(id)
	}
	mv.SetWave = disc.SetWave
	vp.AddToPlan = disc.ToPlans
	vp.BuildFromStages = func(cluster string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "hvbuild"
		show()
		hvb.BuildFromStages(cluster)
	}
	disc.Vm.OpenTool, disc.Servers.Setup.OpenTool = mv.OpenTool, mv.OpenTool
	fv.OpenTool, gf.OpenTool, dk.OpenTool, vc.OpenTool = mv.OpenTool, mv.OpenTool, mv.OpenTool, mv.OpenTool
	vc.OpenLog = func(name string) { jobs.OpenVMLog(name) }
	rb.OpenLive = func(agent, job string) {
		if win != nil {
			rep.OpenRollbackIn(&win.UI.Ctx, agent, job)
		}
	}
	shownAt, arrived := "", false
	// placed is whether the remembered places were read: from then on the
	// tab and tools shown are remembered.
	placed := false
	show = func() {
		// A tool's pane drawer (Plan settings) closes when the tab or tool
		// changes, as the page's pane does inside its tool's tab.
		if at := screens.PlaceKey(string(st.Area), st.Tool[st.Area]); at != shownAt {
			if shownAt != "" && win != nil {
				win.UI.CloseToolScoped()
				if b := frame.Body(); b != nil {
					jobs.Places.KeepScroll(shownAt, b)
				}
			}
			arrived = true
			shownAt = at
			screens.ForgetEarlierRun()
		}
		var want ui.Widget = content
		// Discovery's four tools (screens/disc*.go).
		if st.Area == shell.AreaDiscovery {
			if w := disc.Show(st.Tool[shell.AreaDiscovery]); w != nil {
				want = w
			}
		} else {
			disc.Hide()
		}
		tool := st.Tool[shell.AreaMigration]
		if st.Area == shell.AreaMigration && tool == "servers" {
			want = jobs
			jobs.Start()
			disc.Vm.Know()
		} else {
			// The status bar's Network now and the activity keep Jobs'
			// figures from a slower read, as the page's timer does.
			jobs.Background()
		}
		if st.Area == shell.AreaMigration && tool == "wizard" {
			want = wizard
			wizard.Start()
			disc.Vm.Know()
		} else {
			wizard.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "replicate" {
			want = rep
			rep.Start()
		} else {
			rep.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "convert" {
			want = conv
			conv.Start()
		} else {
			conv.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "dcmove" {
			want = dcs
			dcs.Start()
		} else {
			dcs.Stop()
		}
		// Move SQL databases (#tabSql): reached from New migration and
		// Replicate servers (showTool('sqlmove')), not the left bar.
		if st.Area == shell.AreaMigration && tool == "sqlmove" {
			want = sql
			sql.Start()
		} else {
			sql.Stop()
		}
		// Restore and move roles (#tabRestore): reached from New
		// migration's steps, Replicate servers and Jobs' task rows
		// (showTool('restore')), not the left bar.
		if st.Area == shell.AreaMigration && tool == "restore" {
			want = rst
			rst.Start()
		} else {
			rst.Stop()
		}
		if st.Area == shell.AreaReport {
			want = reports
			reports.Start()
		} else {
			reports.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "shares" {
			want = shares
			shares.Start()
		} else {
			shares.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "files" {
			want = folders
			folders.Start()
		} else {
			folders.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "plan" {
			want = vp
			vp.Start()
		} else {
			vp.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "movevms" {
			want = mv
			mv.Start()
		} else {
			mv.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "failover" {
			want = fv
			fv.Start()
		} else {
			fv.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "guest" {
			want = gf
			gf.Start()
		} else {
			gf.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "diskcopy" {
			want = dk
			dk.Start()
		} else {
			dk.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "backups" {
			want = bk
			bk.Start()
		} else {
			bk.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "rollback" {
			want = rb
			rb.Start()
		} else {
			rb.Stop()
		}
		if st.Area == shell.AreaMigration && tool == "hvbuild" {
			want = hvb
			hvb.Start()
		} else {
			hvb.Stop()
		}
		if placed {
			jobs.Places.SetShown(string(st.Area), map[string]string{"discovery": st.Tool[shell.AreaDiscovery], "migration": st.Tool[shell.AreaMigration]})
		}
		role.Refresh()
		if win != nil && frame.Content != want {
			frame.SetContent(&win.UI.Ctx, want)
		}
		relayout()
		if arrived && placed && win != nil {
			arrived = false
			key := shownAt
			jobs.Places.ArriveScroll(&win.UI.Ctx, key, frame.Body(), win.Post, func() bool { return shownAt == key })
			if frame.Content == ui.Widget(jobs) {
				jobs.ShowPicked()
				relayout()
			}
		}
	}
	appMenu := &screens.AppMenu{
		Area:     func() string { return string(st.Area) },
		Screen:   func() ui.Widget { return frame.Content },
		Reports:  reports,
		Consoles: jobs.Consoles,
		Go: func(area, tool string) {
			st.Area = shell.Area(area)
			if tool != "" {
				st.Tool[st.Area] = tool
			}
			show()
		},
		Act: map[string]func(){
			"mbRollback": func() {
				st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "rollback"
				show()
			},
			"mbGrow": func() {
				if win != nil {
					screens.OpenGrowWindow(&win.UI.Ctx, client, win.Post, relayout, screens.GrowOpts{})
				}
			},
		},
	}
	ctxOf := func() *ui.Ctx {
		if win == nil {
			return nil
		}
		return &win.UI.Ctx
	}
	setDark := func(dark bool) {
		st.Dark = dark
		if win != nil {
			win.SetDark(dark)
			win.UI.SetTheme(nativeTheme(dark))
			relayout()
		}
	}
	// Help > Settings > Appearance: Light and Dark set the window's theme,
	// Follow Windows the one Windows apps use now (the page's themeResolve).
	themeSaving := false
	setTheme := func(set string) {
		if set != "light" && set != "dark" {
			set = ""
		}
		st.ThemeSet = set
		if dark := set == "dark" || set == "" && windowsAppsDark(); dark != st.Dark {
			setDark(dark)
		} else {
			relayout()
		}
	}
	// Every time these screens show follows Settings > Show times as.
	screens.Clock24 = uiTime24.Load
	times24 := uiTime24.Load()
	applyTheme := func(u screens.SetUI) {
		if now := uiTime24.Load(); now != times24 {
			times24 = now
			if win != nil {
				screens.RefreshShown(win.UI.Root)
			}
		}
		if !themeSaving && u.Theme != st.ThemeSet {
			setTheme(u.Theme)
		}
	}
	// The "Needs you" drawer: fixes waiting on you, then Alerts (the bell,
	// Alerts… in the app menu and Settings' Open Alerts…).
	toasts = screens.NewToaster(ctxOf)
	toasts.API, toasts.Post = client, func(f func()) { win.Post(f) }
	var alerts *screens.Alerts
	showBell := func(v screens.AlView) {
		st.Bell, st.BellBad, st.BellTip = screens.BellProblems(v)
		relayout()
	}
	appMenu.Act["mbAlerts"] = func() {
		x := ctxOf()
		if x == nil {
			return
		}
		if alerts != nil {
			alerts.Close()
		}
		alerts = screens.OpenAlerts(x, client, win.Post, screens.AlertsOpts{
			Places: jobs.Places,
			Notice: toasts.Notice,
			Read:   func(v screens.AlView) { showBell(v) },
			Fixes: func() []screens.AlertFix {
				fixes := jobs.Fixes()
				for i := range fixes {
					open := fixes[i].Open
					fixes[i].Open = func() {
						st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
						show()
						open()
					}
				}
				return fixes
			},
		})
	}
	openSettings := func(tab string) {
		if x := ctxOf(); x != nil {
			screens.OpenSettings(x, client, win.Post, tab, screens.SettingsOpts{Updates: upd, Applied: applyTheme, StrictChanged: rep.RefreshTargets, OpenAlerts: appMenu.Act["mbAlerts"]})
		}
	}
	// The status bar's toggle keeps its choice in Settings, as the page's
	// does; a refused save puts the look back and says why.
	toggleTheme := func() {
		if win == nil || themeSaving {
			return
		}
		before, set := st.ThemeSet, "dark"
		if st.Dark {
			set = "light"
		}
		themeSaving = true
		setTheme(set)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			err := client.Post(ctx, "/api/ui-settings", map[string]any{"theme": set}, nil)
			win.Post(func() {
				themeSaving = false
				if err != nil {
					setTheme(before)
					toasts.NoticeErr(err)
				}
			})
		}()
	}
	jobs.OpenSettings, wizard.OpenSettings = openSettings, openSettings
	upd.Ctx = ctxOf
	// The page's short pop-up notices (#appNotice) as native toasts.
	upd.Notice = toasts.Notice
	jobs.StartElsewhere = func(ids []string) {
		if len(ids) > 0 {
			disc.MigrateVMs(ids)
		} else {
			st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "wizard"
			show()
			wizard.StartNewPlan()
		}
		next := "choose the VMs, then"
		if len(ids) > 0 {
			next = "check the VMs, then choose"
		}
		toasts.Notice("This computer is not a Hyper-V host, so the new plan starts here: "+next+" the Hyper-V host in Where.", false)
	}
	jobs.Notice = func(text string) { toasts.Notice(text, true) }
	upd.OpenSettings = openSettings
	upd.OnUI = applyTheme
	appMenu.Act["helpSettings"] = func() { openSettings("") }
	appMenu.Act["helpAbout"] = func() { upd.OpenAbout(appVersion, collectorVersion, false) }
	appMenu.Act["helpCheckUpdates"] = func() { upd.OpenAbout(appVersion, collectorVersion, true) }
	appMenu.Act["helpShortcuts"] = func() { screens.OpenShortcuts(ctxOf()) }
	appMenu.Act["helpSupport"] = func() {
		if x := ctxOf(); x != nil {
			screens.OpenSupportBundle(x, client, win.Post)
		}
	}
	// Ctrl+K and the top bar's Search open the command palette (#cmdDialog).
	appMenu.Act["toggleTheme"] = toggleTheme
	nav := &screens.CmdNav{API: api, Go: appMenu.Go, Act: appMenu.Act, Jobs: jobs, Reports: reports, Disc: disc, Now: time.Now, Ctx: ctxOf, Notice: toasts.Notice}
	var palette *screens.CmdPalette
	openPalette := func() { palette = nav.Open(ctxOf(), palette) }
	// The status bar's "N active" pill and popover (renderActivity).
	activity := screens.NewActivity(api)
	activity.Changed = func(text string, attention bool) {
		st.Activity, st.Attention = text, attention
		relayout()
	}
	// The short states after the tools' names in the open left bar.
	var appState map[string]any
	badges := func() {
		b := screens.RailBadges(appState, jobs, dcs)
		if conv.HidesLast() {
			delete(b, "convert")
		}
		if !reflect.DeepEqual(b, st.Badges) {
			st.Badges = b
			relayout()
		}
	}
	activity.OnBadges = func(state map[string]any) { appState = state; badges() }
	jobs.OnRows = func(rows []screens.JobRow) {
		activity.SetRows(rows)
		badges()
		// The top bar's "N fixes" and the status bar's agents (sdFixesRender).
		fixes, agents := screens.FixesAndAgents(rows)
		if fixes != st.Fixes || agents != st.Agents {
			st.Fixes, st.Agents = fixes, agents
			relayout()
		}
	}
	// Copies that wait to protect production, over the migration tools.
	pgBanner := screens.NewPgBanner(func() { openSettings("production") })
	activity.WatchProduction(pgBanner, relayout)
	// The left bar's width and whether it is open are remembered (sdRailSet).
	setRail := func(open bool, w float64) {
		st.RailOpen = open
		if w > 0 {
			st.RailWidth = w
		}
		jobs.Places.SetRaw("rail", railPlace{Open: st.RailOpen, W: st.RailWidth})
		relayout()
	}
	activity.OpenTool = func(tool string) {
		switch {
		case strings.HasPrefix(tool, "discovery:"):
			st.Area, st.Tool[shell.AreaDiscovery] = shell.AreaDiscovery, strings.TrimPrefix(tool, "discovery:")
		case tool == "compare":
			st.Area = shell.AreaReport
			reports.SetView("compare")
		default:
			st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, tool
		}
		show()
	}
	activity.OpenServer = func(key string) {
		st.Area, st.Tool[shell.AreaDiscovery] = shell.AreaDiscovery, "server"
		show()
		disc.Servers.Show("others")
		disc.Servers.List.Pick(key)
	}
	activity.OpenJobs = func(filter string) {
		st.Area, st.Tool[shell.AreaMigration] = shell.AreaMigration, "servers"
		show()
		jobs.ShowFilter(filter)
	}
	frame = shell.New(st, shell.Callbacks{
		OpenSearch: openPalette,
		OpenActivity: func() {
			if win != nil {
				activity.Open(&win.UI.Ctx, frame.ActivityAnchor())
			}
		},
		OpenSettings: func() {
			if win == nil {
				return
			}
			if r, ok := frame.SpotRect("settings"); ok {
				appMenu.Open(&win.UI.Ctx, r)
			}
		},
		OpenAlerts:    func() { appMenu.Act["mbAlerts"]() },
		OpenFixes:     func() { appMenu.Act["mbAlerts"]() },
		Elevate:       func() { restartAsAdmin() },
		OpenConsoles:  func() { jobs.Consoles().Reopen() },
		OpenShortcuts: func() { screens.OpenShortcuts(ctxOf()) },
		OpenRole: func() {
			if win != nil {
				rep.OpenHereIn(&win.UI.Ctx)
			}
		},
		TabOrder: func() []string { return jobs.Places.Order("top") },
		MoveTabs: func(ids func() []string, rects func() []ui.Rect) *ui.TabMover {
			return jobs.Places.TabMover("top", ids, rects)
		},
		SelectArea:  func(a shell.Area) { st.Area = a; show() },
		SelectTool:  func(a shell.Area, id string) { st.Tool[a] = id; show() },
		ToggleRail:  func() { setRail(!st.RailOpen, 0) },
		SetRail:     setRail,
		ToggleTheme: toggleTheme,
	}, content)
	frame.SetBanner(upd.Banner)
	frame.SetNotice(pgBanner)
	// Network now sits in the status bar (#asBwBox, moved there by the page).
	jobsNet := screens.NewJobsNet(jobs)
	frame.SetNet(jobsNet.W)

	ui.Motion.HostReason = nativeMotionHostReason()

	// The saved look is there from the first frame.
	app.mu.Lock()
	theme := app.uiSettings.Theme
	app.mu.Unlock()
	setTheme(theme)
	opened := make(chan bool, 1)
	// Closing during a live cutover on this computer asks first, as leaving
	// the page does; the updater's own close does not.
	var closeNow atomic.Bool
	asking := false
	var faultSaid time.Time
	go func() {
		win32.EnableDPIAwareness()
		err := win32.Run(win32.Options{
			Title:        nativeWindowTitle(testBuild()),
			Width:        1366,
			Height:       768,
			MinWidth:     800,
			MinHeight:    600,
			IconResource: 1,
			Placement:    app.loadNativePlacement(),
			OnPlacement:  app.saveNativePlacement,
			OnClose: func() bool {
				if closeNow.Load() || win == nil {
					return true
				}
				running, _ := app.livecut.Running()
				soon := ""
				if !running {
					if soon = jobs.CutSoon(time.Now()); soon == "" {
						return true
					}
				}
				if !asking {
					asking = true
					closed, leave := func() { asking = false }, func() {
						closeNow.Store(true)
						win.Close()
					}
					if running {
						screens.AskCloseDuringCutover(&win.UI.Ctx, closed, leave)
					} else {
						screens.AskCloseBeforeCutover(&win.UI.Ctx, soon, closed, leave)
					}
				}
				return false
			},
			Dark: st.Dark,
			// A fault in a screen is logged and said; the window and every
			// running copy carry on.
			OnFault: func(fault any, stack []byte) {
				go app.logWindowFault(fault, stack)
				if win == nil || time.Since(faultSaid) < 10*time.Second {
					return
				}
				faultSaid = time.Now()
				win.Post(func() {
					toasts.Notice("That action ran into a problem in this window. Running copies and jobs carry on. Try it again; if it keeps happening, use Export support bundle in the app menu.", true)
				})
			},
			OnSettingChange: func() {
				if st.ThemeSet == "" {
					setTheme("")
				}
			},
			Ready: func(w *win32.Window) {
				win = w
				go frontOpenedWindow(w.HWND())
				w.UI.Notice, w.UI.NoticeErr = toasts.Notice, toasts.NoticeErr
				jobs.Post = w.Post
				wizard.Post = w.Post
				rep.Post = w.Post
				conv.Post = w.Post
				dcs.Post = w.Post
				sql.Post = w.Post
				rst.Post = w.Post
				reports.Post = w.Post
				vc.Post = w.Post
				role.Post = w.Post
				role.Start()
				upd.Post = w.Post
				upd.Start()
				activity.Post = w.Post
				activity.Start()
				jobs.Consoles().OnHidden = func(n int) {
					st.Consoles = n
					relayout()
				}
				screens.WatchBell(client, w.Post, func() bool { return alerts != nil && !alerts.Closed() }, showBell)
				w.UI.Shortcut = func(x *ui.Ctx, e *ui.Event) bool {
					if e.Kind == ui.KeyDown && e.Ctrl() && !e.Alt() && e.Key == ui.Key('K') {
						openPalette()
						return true
					}
					return appMenu.Shortcut(x, e)
				}
				// Ctrl with the wheel, Plus, Minus or 0 zooms the window, as Edge
				// does the page.
				w.UI.ZoomKey = func(dir int) { w.SetZoom(ui.NextZoom(w.Zoom(), dir)) }
				w.UI.CtrlWheel = func(_ *ui.Ctx, e *ui.Event) {
					if e.Wheel > 0 {
						w.UI.ZoomKey(1)
					} else if e.Wheel < 0 {
						w.UI.ZoomKey(-1)
					}
				}
				hvb.Post = w.Post
				shares.Post = w.Post
				folders.Post = w.Post
				dk.Post = w.Post
				gf.Post = w.Post
				rb.Post = w.Post
				bk.Post = w.Post
				fv.Post = w.Post
				vp.Post = w.Post
				mv.Post = w.Post
				disc.SetPost(w.Post, relayout)
				// The tab and tool shown last open again (placeLoad); the first
				// area's tool (Discovery > Servers) shows until they are read.
				show()
				first := shownAt
				go func() {
					if jobs.Places.Load() != nil {
						return
					}
					w.Post(func() {
						// Someone who already chose a tab stays there.
						if area, tools := jobs.Places.Shown(); shownAt == first {
							for a, id := range tools {
								st.Tool[shell.Area(a)] = id
							}
							if v := jobs.Places.Pick("srv"); v != "" {
								disc.Servers.Prefer(v)
							}
							if area != "" {
								st.Area = shell.Area(area)
							}
						}
						var rail railPlace
						if json.Unmarshal(jobs.Places.Raw("rail"), &rail) == nil {
							st.RailOpen = rail.Open
							if rail.W > 0 {
								st.RailWidth = shell.RailW(rail.W)
							}
						}
						placed = true
						show()
					})
				}()
				jobs.Background()
				jobsNet.Start()
				app.mu.Lock()
				app.nativeWindowOpen = true
				app.nativeWindowHWND, app.nativeWindowClose = w.HWND(), func() { closeNow.Store(true); w.Close() }
				app.mu.Unlock()
				opened <- true
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = client.Post(ctx, "/api/ui/ready", map[string]any{}, nil)
				}()
			},
		}, nativeTheme(st.Dark), frame)
		app.mu.Lock()
		wasOpen := app.nativeWindowOpen
		app.nativeWindowOpen = false
		app.nativeWindowHWND, app.nativeWindowClose = 0, nil
		app.mu.Unlock()
		jobs.Places.Flush()
		if err != nil {
			app.logUpdate("The native window could not open: %v", err)
			select {
			case opened <- false:
			default:
			}
			if !wasOpen {
				// The browser window opens instead.
				return
			}
		}
		app.handleInterfaceClosed()
	}()
	return <-opened
}

func nativeTheme(dark bool) ui.Theme {
	if dark {
		return ui.Dark
	}
	return ui.Light
}

func hostNameOrEmpty() string {
	name, _ := os.Hostname()
	return name
}

var (
	nativeUser32           = syscall.NewLazyDLL("user32.dll")
	nativeGetSystemMetrics = nativeUser32.NewProc("GetSystemMetrics")
	nativeSPI              = nativeUser32.NewProc("SystemParametersInfoW")
)

// nativeMotionHostReason is why the native window should stay still on this
// computer under Automatic (rule 356): Windows set not to show animations,
// a Remote Desktop session, or two or fewer processors. PR 1197's
// ui_motion_windows.go adds the same verdict to the backend (with Server Core
// and memory); once main has it, read motionHost from the state instead.
func nativeMotionHostReason() string {
	const smRemoteSession = 0x1000
	const spiGetClientAreaAnimation = 0x1042
	var animate int32 = 1
	if r, _, _ := nativeSPI.Call(spiGetClientAreaAnimation, 0, uintptr(unsafe.Pointer(&animate)), 0); r != 0 && animate == 0 {
		return "Windows is set not to show animations."
	}
	if r, _, _ := nativeGetSystemMetrics.Call(smRemoteSession); r != 0 {
		return "This is a Remote Desktop session."
	}
	if runtime.NumCPU() <= 2 {
		return "This computer has two or fewer processors."
	}
	return ""
}

// nativePlacementPath keeps the native window's size and place apart from
// the browser window's window.json: that file holds workspace coordinates
// and Edge's frame, this one screen coordinates of the native frame.
func (app *application) nativePlacementPath() string {
	return filepath.Join(app.update.settingsDir, "native-window.json")
}

// loadNativePlacement returns where the window last was, fitted to the
// screens there are now, or an empty placement (first start).
func (app *application) loadNativePlacement() win32.Placement {
	data, err := os.ReadFile(app.nativePlacementPath())
	if err != nil || len(data) > 4096 {
		return win32.Placement{}
	}
	var p win32.Placement
	if json.Unmarshal(data, &p) != nil {
		return win32.Placement{}
	}
	if f, ok := win32.FitPlacement(p); ok {
		return f
	}
	return win32.Placement{}
}

// saveNativePlacement records the window's size and place when the user
// finishes moving or resizing it, and when it closes.
func (app *application) saveNativePlacement(p win32.Placement) {
	data, err := json.Marshal(p)
	if err != nil {
		return
	}
	path := app.nativePlacementPath()
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return
	}
	temp := path + ".tmp"
	if err = os.WriteFile(temp, data, 0600); err != nil {
		return
	}
	defer os.Remove(temp)
	if err = atomicReplaceFile(temp, path); err != nil {
		app.logUpdate("Native window placement could not be saved: %v", err)
	}
}

// windowsAppsDark reports whether Windows is set to dark for apps. Windows
// before 10 (Server 2012 and 2012 R2) has no such setting and is light.
func windowsAppsDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

// logWindowFault keeps a fault in the native window in the launcher log,
// which is on disk only during a Discovery read, and always in
// Logs\Native-Window.log, which the support bundle includes.
func (a *application) logWindowFault(fault any, stack []byte) {
	a.logLauncher("The native window had a fault: %v\n%s", fault, stack)
	path := filepath.Join(a.update.logsDir, "Native-Window.log")
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Stat(path); err == nil && info.Size() > 1<<20 {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s Version %s. The native window had a fault: %v\r\n%s\r\n", uiLogStamp(time.Now()), appVersion, fault, stack)
}

// railPlace is how the left bar was left: open or closed, and its width.
type railPlace struct {
	Open bool    `json:"open"`
	W    float64 `json:"w"`
}

// frontOpenedWindow brings the window that has just opened to the front. After
// an update the helper starts it, not a click, so Windows opened it behind
// what was in front and it looked as if nothing had started. Where Windows
// refuses that, the window is above the others and its taskbar button flashes.
// It runs beside the window's own thread, which must go on answering.
func frontOpenedWindow(hwnd uintptr) {
	if !forceWindowToFront(hwnd) {
		procFlashWindow.Call(hwnd, 1)
		return
	}
	// The active window can still stand behind another program's: active says
	// where the keys go, not what is on top.
	const noMoveNoSizeNoActivate = 0x0002 | 0x0001 | 0x0010
	procSetWindowPos.Call(hwnd, ^uintptr(0), 0, 0, 0, 0, noMoveNoSizeNoActivate) // HWND_TOPMOST
	procSetWindowPos.Call(hwnd, ^uintptr(1), 0, 0, 0, 0, noMoveNoSizeNoActivate) // HWND_NOTOPMOST
}
