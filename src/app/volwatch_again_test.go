package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Rule 751 (lab, 2027-01-02): 80 small files of a batch that a failed cutover
// cut off waited more than ten minutes, while newer files were copied.
func TestQuickCopiesTakeAnUnconfirmedBatchAgain(t *testing.T) {
	var files []vsChange
	for i := 0; i < 150; i++ {
		files = append(files, vsChange{fmt.Sprintf(`Data\f%03d.txt`, i), 1, false})
	}
	batch, over := vsWatchBatch(nil, files)
	if len(batch) != vsWatchPaths || len(over) != 150-vsWatchPaths {
		t.Fatal(len(batch), len(over))
	}
	again := vsWatchKeep(nil, batch, over, nil, true)
	if len(again) != 150 || again[0].Tries != 1 || again[149].Tries != 0 {
		t.Fatal(len(again), again[0], again[149])
	}
	// The next one starts with them; a file written again is there once.
	batch, over = vsWatchBatch(again, []vsChange{{`data\F000.txt`, 2, false}, {`Data\new.txt`, 1, false}})
	if len(batch)+len(over) != 151 || batch[0].Path != `data\F000.txt` || batch[0].Reason != 3 {
		t.Fatal(len(batch), len(over), batch[0])
	}
	// One file stays busy: only that one is kept, and not for ever.
	again = []vsWatchAgain{{vsChange{"busy.log", 1, false}, 1}, {vsChange{"free.txt", 1, false}, 1}}
	for i := 2; i <= vsWatchAgainTries; i++ {
		batch, over = vsWatchBatch(again, nil)
		again = vsWatchKeep(again, batch, over, map[string]bool{"busy.log": true}, false)
		if want := map[bool]int{true: 1, false: 0}[i < vsWatchAgainTries]; len(again) != want {
			t.Fatal(i, again)
		}
	}
	if s := vsWatchAfterPass(&vsWatchStatus{Again: []vsWatchAgain{{}}}, time.Now(), false); len(s.Again) != 0 {
		t.Fatal("kept after a regular copy")
	}
}

func TestQuickCopyGoesOnAroundABusyFile(t *testing.T) {
	var names []string
	for i := 0; i < 80; i++ {
		names = append(names, fmt.Sprintf("f%02d.txt", i))
	}
	done, left, calls := 0, []string{}, 0
	run := func(part []string) error {
		calls++
		if strings.Contains(strings.Join(part, " "), "f33.txt") {
			return errors.New("in use")
		}
		done += len(part)
		return nil
	}
	skip := func(n string) bool { left = append(left, n); return true }
	budget := 24
	if err := vsQuickSplit(context.Background(), names, &budget, time.Now().Add(time.Minute), run, skip); err != nil || done != 79 || len(left) != 1 || left[0] != "f33.txt" || calls > 24 {
		t.Fatal(err, done, left, calls)
	}
	// Everything fails: it ends soon.
	calls, left, budget = 0, nil, 24
	if err := vsQuickSplit(context.Background(), names, &budget, time.Now().Add(time.Minute), func([]string) error { calls++; return errors.New("no") }, skip); err != nil || len(left) != 80 || calls > 40 {
		t.Fatal(err, len(left), calls)
	}
	if err := vsQuickSplit(context.Background(), names, &budget, time.Now(), func([]string) error { return context.Canceled }, skip); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
