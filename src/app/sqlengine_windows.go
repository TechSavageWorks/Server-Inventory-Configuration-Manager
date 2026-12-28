//go:build windows

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// A cutover has about 20 steps, and each one started PowerShell anew. On a
// computer without internet every start waited up to 20 seconds, which was
// downtime (rule 522). An engine now stays open for the next step.

const (
	sqlEngineEnd  = "[END]"
	sqlEngineIdle = 2 * time.Minute
	sqlEngineKeep = 4
)

// sqlEngine is one PowerShell that runs Invoke-SqlMigration.ps1 in Serve
// mode. One request at a time.
type sqlEngine struct {
	directory string
	request   int
	stdin     io.WriteCloser
	command   *exec.Cmd
	answered  chan struct{}
	ended     chan struct{} // closed when the process has ended
	err       error         // why, valid once ended is closed

	mu    sync.Mutex
	log   func(string)
	timer *time.Timer
}

func (a *application) sqlStartEngine() (*sqlEngine, error) {
	runtimeRoot := filepath.Join(a.update.appDataRoot, "Runtime")
	if err := os.MkdirAll(runtimeRoot, 0700); err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp(runtimeRoot, "SQL-")
	if err != nil {
		return nil, err
	}
	script := filepath.Join(directory, sqlScriptName)
	if err := os.WriteFile(script, sqlScriptData, 0600); err != nil {
		os.RemoveAll(directory)
		return nil, err
	}
	e := &sqlEngine{directory: directory, answered: make(chan struct{}, 1), ended: make(chan struct{})}
	e.command = exec.Command(a.powerShellPath, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", script, "-Mode", "Serve")
	if e.stdin, err = e.command.StdinPipe(); err != nil {
		os.RemoveAll(directory)
		return nil, err
	}
	started := make(chan struct{})
	go func() {
		err := a.runEngineProcess(e.command, e.line, func(*exec.Cmd) { close(started) })
		if err == nil {
			err = errors.New("PowerShell ended")
		}
		e.err = err
		close(e.ended)
		os.RemoveAll(directory)
	}()
	select {
	case <-started:
		return e, nil
	case <-e.ended:
		select {
		case <-started:
			return e, nil // it started and ended at once; run says why
		default:
			return nil, e.err
		}
	}
}

func (e *sqlEngine) line(text string) {
	if text == sqlEngineEnd {
		select {
		case e.answered <- struct{}{}:
		default:
		}
		return
	}
	e.mu.Lock()
	log := e.log
	e.mu.Unlock()
	if log != nil {
		log(text)
	}
}

// run sends one request and waits for its end. sent is false when the engine
// had ended before the request reached it. A canceled request ends the engine.
func (e *sqlEngine) run(ctx context.Context, line []byte, log func(string)) (sent bool, err error) {
	select {
	case <-e.ended:
		return false, e.err
	default:
	}
	e.mu.Lock()
	e.log = log
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.log = nil
		e.mu.Unlock()
	}()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			select {
			case <-done: // answered; the caller only let go of its context
			default:
				e.command.Process.Kill()
			}
		case <-done:
		}
	}()
	if _, err := e.stdin.Write(line); err != nil {
		return false, err
	}
	select {
	case <-e.answered:
		return true, nil
	case <-e.ended:
		// Its answer may have come with its end.
		select {
		case <-e.answered:
			return true, nil
		default:
		}
		return true, e.err
	}
}

// close lets the engine end by itself, and ends it if it does not.
func (e *sqlEngine) close() {
	e.stdin.Close()
	go func() {
		select {
		case <-e.ended:
		case <-time.After(10 * time.Second):
			e.command.Process.Kill()
		}
	}()
}

// sqlTakeEngine returns a waiting engine, or nil.
func (a *application) sqlTakeEngine() (*sqlEngine, bool) {
	a.sqlmig.mu.Lock()
	defer a.sqlmig.mu.Unlock()
	for n := len(a.sqlmig.engines); n > 0; n = len(a.sqlmig.engines) {
		e := a.sqlmig.engines[n-1]
		a.sqlmig.engines = a.sqlmig.engines[:n-1]
		e.timer.Stop()
		select {
		case <-e.ended:
			continue
		default:
			return e, true
		}
	}
	return nil, false
}

// sqlSpareEngine starts one more engine when none waits, so that a cutover
// never waits for a start because a log copy of another database took its own.
func (a *application) sqlSpareEngine() {
	a.sqlmig.mu.Lock()
	need := len(a.sqlmig.engines) == 0 && !a.sqlmig.spare
	a.sqlmig.spare = a.sqlmig.spare || need
	a.sqlmig.mu.Unlock()
	if !need {
		return
	}
	go func() {
		e, err := a.sqlStartEngine()
		a.sqlmig.mu.Lock()
		a.sqlmig.spare = false
		a.sqlmig.mu.Unlock()
		if err == nil {
			a.sqlKeepEngine(e)
		}
	}()
}

// sqlKeepEngine keeps an engine for the next step, for a while.
func (a *application) sqlKeepEngine(e *sqlEngine) {
	a.sqlmig.mu.Lock()
	defer a.sqlmig.mu.Unlock()
	closing := false
	select {
	case <-a.shutdown:
		closing = a.shutdown != nil
	default:
	}
	if closing || len(a.sqlmig.engines) >= sqlEngineKeep {
		e.close()
		return
	}
	a.sqlmig.engines = append(a.sqlmig.engines, e)
	e.timer = time.AfterFunc(sqlEngineIdle, func() {
		a.sqlmig.mu.Lock()
		defer a.sqlmig.mu.Unlock()
		for i, kept := range a.sqlmig.engines {
			if kept == e {
				a.sqlmig.engines = append(a.sqlmig.engines[:i:i], a.sqlmig.engines[i+1:]...)
				e.close()
				return
			}
		}
	})
}

func (a *application) sqlCloseEngines() {
	a.sqlmig.mu.Lock()
	defer a.sqlmig.mu.Unlock()
	for _, e := range a.sqlmig.engines {
		e.timer.Stop()
		e.close()
	}
	a.sqlmig.engines = nil
}

// sqlSweepEngines removes the folders of engines that an application ended
// from outside left behind.
func (a *application) sqlSweepEngines() {
	folders, _ := filepath.Glob(filepath.Join(a.update.appDataRoot, "Runtime", "SQL-*"))
	for _, folder := range folders {
		if info, err := os.Stat(folder); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			os.RemoveAll(folder)
		}
	}
}
