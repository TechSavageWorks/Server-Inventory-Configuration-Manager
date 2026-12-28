package main

import (
	"bufio"
	"io"
	"sync"
)

// engineLines hands every line of a script's outputs to apply, one at a time.
// The outputs are read apart from apply: apply writes logs and can wait for a
// lock, and a line that is still in the pipe when the script has ended would
// be lost (rule 376). The returned function waits until every line has been
// handed over.
func engineLines(apply func(string), outputs ...io.Reader) func() {
	var mu sync.Mutex
	more := sync.NewCond(&mu)
	lines, open := []string{}, len(outputs)
	for _, output := range outputs {
		go func(output io.Reader) {
			scanner := bufio.NewScanner(output)
			scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
			for scanner.Scan() {
				mu.Lock()
				lines = append(lines, scanner.Text())
				mu.Unlock()
				more.Signal()
			}
			mu.Lock()
			open--
			mu.Unlock()
			more.Signal()
		}(output)
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for {
			mu.Lock()
			for len(lines) == 0 && open > 0 {
				more.Wait()
			}
			batch := lines
			lines = nil
			mu.Unlock()
			if len(batch) == 0 {
				return
			}
			for _, line := range batch {
				apply(line)
			}
		}
	}()
	return func() { <-finished }
}
