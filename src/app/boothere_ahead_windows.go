package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The preparation script is started while the old server still shuts down
// (rule 431). In the lab 31 of the 36 seconds of "Check the copy" passed
// before the script wrote its first line, with the old server already off.
// A script started ahead only loads and then waits for a line on its input:
// it opens nothing, checks nothing and changes nothing before that. Without
// that line, also when this application ends, it ends by itself.

const (
	bhReadyMark = "@@ready"
	// bhAheadWait is how long after its start a script may still become
	// ready before a new one is started the usual way.
	bhAheadWait = time.Minute
)

type bhAhead struct {
	key       string
	directory string
	started   time.Time
	command   *exec.Cmd
	stdin     io.WriteCloser
	ready     chan struct{}
	ended     chan struct{}
	waitErr   error // set before ended is closed

	mu  sync.Mutex
	log func(string) // nil until the script is used
}

func bhAheadKey(mode, image, entry, list string) string {
	return strings.ToLower(strings.Join([]string{mode, image, entry, list}, "|"))
}

func (h *bhAhead) line(text string) {
	if strings.HasPrefix(text, bhReadyMark) {
		select {
		case <-h.ready:
		default:
			close(h.ready)
		}
		return
	}
	h.mu.Lock()
	log := h.log
	h.mu.Unlock()
	if log != nil {
		log(text)
	}
}

// drop lets a script that is not needed end, and ends it when it does not.
func (h *bhAhead) drop() {
	_ = h.stdin.Close()
	select {
	case <-h.ended:
	case <-time.After(5 * time.Second):
		_ = h.command.Process.Kill()
		<-h.ended
	}
	_ = os.RemoveAll(h.directory)
}

// bhStartAhead starts the script for a step that comes soon. A failure is
// only logged: the step then starts the script itself.
func (a *application) bhStartAhead(mode, image, entry, list string, input bool) {
	key := bhAheadKey(mode, image, entry, list)
	a.boothere.mu.Lock()
	old := a.boothere.ahead[key]
	if old != nil {
		select {
		case <-old.ended: // it cannot be used any more
			delete(a.boothere.ahead, key)
		default:
			a.boothere.mu.Unlock()
			return
		}
	}
	a.boothere.mu.Unlock()
	if old != nil {
		old.drop()
	}
	directory, command, err := a.bhCommand(mode, image, entry, list, input, true)
	if err != nil {
		a.vmwareLog("Start from copy: the check could not be loaded ahead (%v).", err)
		return
	}
	h := &bhAhead{key: key, directory: directory, started: time.Now(), command: command, ready: make(chan struct{}), ended: make(chan struct{})}
	if h.stdin, err = command.StdinPipe(); err != nil {
		_ = os.RemoveAll(directory)
		return
	}
	started := make(chan struct{})
	go func() {
		h.waitErr = a.runEngineProcess(command, func(line string) { h.line(strings.TrimSpace(line)) }, func(*exec.Cmd) { close(started) })
		close(h.ended)
	}()
	select {
	case <-started:
	case <-h.ended:
		a.vmwareLog("Start from copy: the check could not be loaded ahead (%v).", h.waitErr)
		_ = os.RemoveAll(directory)
		return
	}
	a.boothere.mu.Lock()
	if a.boothere.ahead == nil {
		a.boothere.ahead = map[string]*bhAhead{}
	}
	a.boothere.ahead[key] = h
	a.boothere.mu.Unlock()
}

// bhTakeAhead hands over the script started ahead for this step once it is
// ready, or nil. It is handed over once.
func (a *application) bhTakeAhead(key string) *bhAhead {
	a.boothere.mu.Lock()
	h := a.boothere.ahead[key]
	delete(a.boothere.ahead, key)
	a.boothere.mu.Unlock()
	if h == nil {
		return nil
	}
	timer := time.NewTimer(time.Until(h.started.Add(bhAheadWait)))
	defer timer.Stop()
	select {
	case <-h.ready:
	case <-h.ended:
	case <-timer.C:
	}
	// Loaded long ago, it is ready and its time is over (rule 439).
	select {
	case <-h.ended:
	case <-h.ready:
		return h
	default:
	}
	a.vmwareLog("Start from copy: the check loaded ahead was not ready, so it starts again.")
	go h.drop()
	return nil
}

// bhDropAhead ends every script started ahead that no step used.
func (a *application) bhDropAhead() {
	a.boothere.mu.Lock()
	left := a.boothere.ahead
	a.boothere.ahead = nil
	a.boothere.mu.Unlock()
	for _, h := range left {
		h.drop()
	}
}

// run gives the script its go and its input and waits for its end. used is
// false when it had ended before it could take them.
func (h *bhAhead) run(data []byte, log func(string)) (used bool, err error) {
	h.mu.Lock()
	h.log = log
	h.mu.Unlock()
	text := "go\n"
	if data != nil {
		text += string(data) + "\n"
	}
	_, werr := io.WriteString(h.stdin, text)
	_ = h.stdin.Close()
	<-h.ended
	if werr != nil {
		return false, werr
	}
	return true, h.waitErr
}

// bhCommand writes the script into a new private folder and builds its
// command line. ahead has it wait for its go after loading.
func (a *application) bhCommand(mode, image, entry, list string, input, ahead bool) (string, *exec.Cmd, error) {
	runtimeRoot := filepath.Join(a.update.appDataRoot, "Runtime")
	if err := os.MkdirAll(runtimeRoot, 0700); err != nil {
		return "", nil, err
	}
	directory, err := os.MkdirTemp(runtimeRoot, "Switch-")
	if err != nil {
		return "", nil, err
	}
	script := filepath.Join(directory, bhScriptName)
	if err := os.WriteFile(script, bhScriptData, 0600); err != nil {
		_ = os.RemoveAll(directory)
		return "", nil, err
	}
	arguments := []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", script,
		"-Mode", mode, "-ImagePath", image, "-ResultPath", filepath.Join(directory, "Result.json"), "-WorkPath", a.bhWorkPath()}
	if entry != "" {
		arguments = append(arguments, "-EntryId", entry)
	}
	if list != "" {
		arguments = append(arguments, "-ImageList", list)
	}
	if input {
		arguments = append(arguments, "-FilesFromInput")
	}
	if ahead {
		arguments = append(arguments, "-WaitForGo")
	}
	return directory, exec.Command(a.powerShellPath, arguments...), nil
}

func (a *application) bhWorkPath() string {
	return filepath.Join(a.update.appDataRoot, "Replication", "Start-From-Copy")
}

// loadPrepareAhead starts the scripts of the Prepare step while the old
// server's services stop, or while it shuts down when a cutover goes on there.
func (o *lcWindowsOps) loadPrepareAhead() {
	if vsFilesSystem(o.plan) {
		if p := vsSystemPair(o.a.vsPlanCopy()); p != nil {
			stage := strings.TrimRight(p.Dest, `\`)
			o.a.bhStartAhead("CheckFiles", stage, "", "", false)
			o.a.bhStartAhead("PrepareFiles", stage, "", "", true)
		}
		return
	}
	image, list, err := o.a.bhPrepareImage(o.job)
	if err != nil {
		return // Prepare says what is wrong with the copies.
	}
	o.a.bhStartAhead("Prepare", image, "", list, true)
}

// bhPrepareImage is the copy of a job that Prepare opens, and the list of
// all its disks when there are several.
func (a *application) bhPrepareImage(job string) (image, list string, err error) {
	folder, copies, _, err := a.bhCopies()
	if err != nil {
		return "", "", err
	}
	name, m := bhJobCopy(copies, job)
	if m != nil {
		return "", "", errors.New(m.Text())
	}
	picks, m := bhPickCopies(copies, name)
	if m != nil {
		return "", "", errors.New(m.Text())
	}
	if len(picks) > 1 {
		list = bhImageList(folder, picks)
	}
	return filepath.Join(folder, picks[0].Name), list, nil
}
