package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// A script's last line arrives although the application is busy with an
// earlier one when the script ends and its output is closed (rule 376).
func TestTheLastLineOfAScriptIsNotLost(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	busy := make(chan struct{})
	got := []string{}
	done := engineLines(func(line string) {
		if len(got) == 0 {
			<-busy
		}
		got = append(got, line)
	}, read, strings.NewReader("a warning\n"))
	if _, err := write.WriteString("installed and running\n"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := write.WriteString(replAgentAnswerPrefix + "{}\n"); err != nil {
		t.Fatal(err)
	}
	write.Close()
	time.Sleep(50 * time.Millisecond)
	read.Close()
	close(busy)
	done()
	if len(got) != 3 || got[2] != replAgentAnswerPrefix+"{}" {
		t.Fatalf("lines: %q", got)
	}
}
