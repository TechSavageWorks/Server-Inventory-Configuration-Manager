//go:build windows

package main

import (
	"runtime"
	"strings"
)

// Rule 514: an install that has to wait names the step it waits for. Many of
// these steps start by themselves (an agent update, a check after a restart),
// so "a step is running" left the person nothing to look for.

// criticalOperation is one running step that closing and installing wait for.
type criticalOperation struct {
	starter string // the function that began it
}

// criticalStep says what a function's critical operation is, as a sentence
// without its full stop. elsewhere marks one that another function ends.
type criticalStep struct {
	text      string
	elsewhere bool
}

var criticalSteps = map[string]criticalStep{
	"beginConvertTask":            {text: "A disk image is being repaired or sent", elsewhere: true},
	"bhCleanupPermanent":          {text: "Files left from moving a server onto this computer are being removed"},
	"bhStartPrepare":              {text: "The copy on this computer is being prepared", elsewhere: true},
	"bhStartPreparePermanent":     {text: "The copy on this computer is being made permanent", elsewhere: true},
	"bhUndoPermanent":             {text: "The change that makes the copy permanent is being undone"},
	"bootTick":                    {text: "A returned server is being checked after its restart"},
	"checkActivationLater":        {text: "Windows activation is being checked in a moved VM"},
	"cxRunAfter":                  {text: "The steps after a VM's cutover are running"},
	"fixHypervOldVM":              {text: "The old Hyper-V VM of a finished move is being shut down or kept from starting"},
	"fixPlanOldVM":                {text: "The old VM of a finished move is being renamed or disconnected"},
	"fmOpenPermanent":             {text: "A moved server is being set up to finish its move"},
	"handleAlerts":                {text: "A Save as box is open"},
	"handleAutomation":            {text: "A folder box is open"},
	"handleBrowse":                {text: "A folder box is open"},
	"handleBrowseReport":          {text: "A file box is open"},
	"handleConvertBrowse":         {text: "A file box is open"},
	"handleConvertStart":          {text: "A disk image is being converted"},
	"handleCutoverActions":        {text: "DNS changes or the script after a cutover are running"},
	"handleFileJobs":              {text: "A folder job is being failed over or put back", elsewhere: true},
	"handleHVBuildBMCApply":       {text: "A new host's management controller is being set up"},
	"handleHVBuildFirstBootBuild": {text: "A setup ISO for a new host is being made"},
	"handleLinuxFix":              {text: "A Linux VM is being fixed up"},
	"handleMigrateBrowse":         {text: "A file or folder box is open"},
	"handleNativeReplication":     {text: "A Hyper-V or storage replication change is running"},
	"handleNetconn":               {text: "A computer is being added to a storage array"},
	"handlePick":                  {text: "A file or folder box is open"},
	"handlePlans":                 {text: "A migration plan step is running"},
	"handleReplJobDNS":            {text: "DNS changes of a server job are running"},
	"handleReplLiveRollback":      {text: "A server's cutover is being rolled back"},
	"handleReplLocal":             {text: "A folder box is open"},
	"handleReplPush":              {text: "An agent is being installed or updated on a server"},
	"handleReplReceiverPush":      {text: "A Target Service is being installed or updated"},
	"handleReplSeed":              {text: "A first copy is being taken from a backup", elsewhere: true},
	"handleReplVSS":               {text: "A snapshot setting is being changed on a server"},
	"handleReportCopy":            {text: "A Save as box is open"},
	"handleRestoreBrowse":         {text: "A file or folder box is open"},
	"handleRestoreScan":           {text: "A backup is being read"},
	"handleRestoreStart":          {text: "A restore is running"},
	"handleRollback":              {text: "A cutover is being rolled back"},
	"handleSaveText":              {text: "A Save as box is open"},
	"handleServerMoveDiscover":    {text: "A server's roles are being read"},
	"handleServerMoveRead":        {text: "A server's roles are being read"},
	"handleServerMoveSites":       {text: "A server's websites are being read"},
	"handleServers":               {text: "A test failover is being started or ended"},
	"handleVMLog":                 {text: "A Save as box is open"},
	"handleVMwareCompareBrowse":   {text: "A folder box is open"},
	"holdGrowth":                  {text: "A drive on this computer is being extended for a copy", elsewhere: true},
	"jdAtCutover":                 {text: "DNS changes of a server job are running"},
	"lcRestartPrepared":           {text: "A moved server is being restarted"},
	"markSourceAfterFixup":        {text: "The old VM of a finished move is being renamed"},
	"profileFileDialog":           {text: "A file box is open"},
	"replRunDirectUpdateAsked":    {text: "An agent is being updated on a server"},
	"replRunPushOpt":              {text: "An agent is being updated, paired or started on a server"},
	"rmFailover":                  {text: "A failover is running"},
	"StartOld":                    {text: "The old VM of a stopped cutover is being started"},
	"runFileSync":                 {text: "A folder job is copying"},
	"rvInventoryDialog":           {text: "A file box is open"},
	"rvStartMedia":                {text: "The media to return a server is being written"},
	"sfPrepare":                   {text: "The Windows files of a moved server are being prepared"},
	"startAutoFixup":              {text: "A moved VM is being fixed up"},
	"startDCMig":                  {text: "A domain controller step is running", elsewhere: true},
	"startGrowth":                 {text: "A drive is being extended"},
	"startLinuxAfterCutover":      {text: "A Linux VM is being fixed up"},
	"startLiveCutover":            {text: "A server's cutover is running"},
	"startMigrateAction":          {text: "A VMware disk move is running", elsewhere: true},
	"startOfflineFixup":           {text: "A moved VM is being fixed up"},
	"startPlans":                  {text: "A migration plan step is running"},
	"startSQL":                    {text: "A SQL database move is running", elsewhere: true},
	"startServerMoveScan":         {text: "A server's roles are being read or moved"},
	"startVMwareActionWith":       {text: "A virtualization platform is being read, or one of its VM steps is running", elsewhere: true},
	"tcRestore":                   {text: "A checkpoint is being restored on a server"},
	"vsCreate":                    {text: "A new volume is being made on this computer"},
	"withPlanTestStepCtx":         {text: "A test failover step is running"},
}

func (a *application) beginCriticalOperation() bool {
	starter := criticalCaller()
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.beginCriticalOperationAs(starter)
}

// beginCriticalOperationLocked is beginCriticalOperation for a caller that
// holds a.mu.
func (a *application) beginCriticalOperationLocked() bool {
	return a.beginCriticalOperationAs(criticalCaller())
}

func (a *application) beginCriticalOperationAs(starter string) bool {
	if a.installing {
		return false
	}
	a.criticalOperations++
	a.criticalRunning = append(a.criticalRunning, criticalOperation{starter: starter})
	return true
}

func (a *application) endCriticalOperation() {
	ender := criticalCaller()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.endCriticalOperationAs(ender)
}

// endCriticalOperationLocked is endCriticalOperation for a caller that holds
// a.mu.
func (a *application) endCriticalOperationLocked() { a.endCriticalOperationAs(criticalCaller()) }

// endCriticalOperationAs counts the step as ended. The count alone decides
// what waits; the list only gives the name. The step ended is the newest one
// the same function began, else the newest one that is ended elsewhere.
func (a *application) endCriticalOperationAs(ender string) {
	a.criticalOperations--
	if a.criticalOperations <= 0 {
		a.criticalRunning = nil
		return
	}
	at := -1
	for i, op := range a.criticalRunning {
		if op.starter == ender {
			at = i
		}
	}
	for i := len(a.criticalRunning) - 1; i >= 0 && at < 0; i-- {
		if criticalSteps[a.criticalRunning[i].starter].elsewhere {
			at = i
		}
	}
	if at >= 0 {
		a.criticalRunning = append(a.criticalRunning[:at:at], a.criticalRunning[at+1:]...)
	}
}

// criticalStepTextLocked says which step runs, the oldest first. Caller holds
// a.mu.
func (a *application) criticalStepTextLocked() string {
	for _, op := range a.criticalRunning {
		if step, known := criticalSteps[op.starter]; known {
			return step.text
		}
	}
	return "A migration, restore or other step is running"
}

// criticalCaller is the name of the function that called the function this is
// called from, without its receiver and closures.
func criticalCaller() string {
	var pcs [8]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs[:])])
	for {
		frame, more := frames.Next()
		if name := criticalFunctionName(frame.Function); name != "" {
			return name
		}
		if !more {
			return ""
		}
	}
}

// criticalFunctionName turns path/to/main.(*application).handlePick.func1
// into handlePick. The runtime's own functions, and the wrapper Go makes for
// a method passed as a value, have no name here.
func criticalFunctionName(full string) string {
	if strings.HasPrefix(full, "runtime.") || strings.HasSuffix(full, "-fm") {
		return ""
	}
	full = full[strings.LastIndex(full, "/")+1:]
	parts := strings.Split(full, ".")
	if len(parts) < 2 {
		return ""
	}
	parts = parts[1:]
	if strings.HasPrefix(parts[0], "(") && len(parts) > 1 {
		parts = parts[1:]
	}
	return parts[0]
}
