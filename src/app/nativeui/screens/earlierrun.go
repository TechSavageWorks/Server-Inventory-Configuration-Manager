package screens

import "sync"

// earlierRun is asRerun: a plan's earlier run of a one-off task that was
// opened from Jobs. When the task then starts, the run belongs to that plan
// and not to the plan that used the task last (rule 524).
var earlierRun earlierRunState

type earlierRunState struct {
	mu   sync.Mutex
	task string
	give func()
}

var earlierRunStarts = map[string]string{"/api/restore/start": "restore", "/api/convert/start": "convert", "/api/migrate/discover": "shares", "/api/servermove/discover": "servermove"}

func (e *earlierRunState) open(task string, give func()) {
	e.mu.Lock()
	e.task, e.give = task, give
	e.mu.Unlock()
}

// started is asRerunStarted: a request that went through.
func (e *earlierRunState) started(path string) {
	e.mu.Lock()
	give := e.give
	if give == nil || earlierRunStarts[path] != e.task {
		e.mu.Unlock()
		return
	}
	e.task, e.give = "", nil
	e.mu.Unlock()
	give()
}

// ForgetEarlierRun is showTool's part: another tool was opened.
func ForgetEarlierRun() { earlierRun.open("", nil) }
