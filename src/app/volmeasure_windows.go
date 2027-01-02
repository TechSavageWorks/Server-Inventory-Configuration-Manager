package main

import (
	"context"
	"time"
)

// measureDrive asks the old server's agent how far its count is (rule 737);
// nil when the agent is older.
func (c *replAgentClient) measureDrive(ctx context.Context, drive string, system bool) (*vsMeasured, error) {
	reply, err := c.fileJournal(ctx, vsJournalRequest{Drive: drive, Measure: true, System: system})
	return reply.Measured, err
}

// vsMeasureBeside has the old server count a drive's files while the first
// copy of it runs, keeps the size for the progress shown, and stops the copy
// through stop when the rest can't fit. Without an answer the copy goes on and
// ends before the drive is full, as always (rule 226).
func (a *application) vsMeasureBeside(ctx context.Context, p vsPair, done <-chan struct{}, stop func(string)) {
	reader, _ := a.vsSnapReader()
	client, ok := reader.(interface {
		measureDrive(context.Context, string, bool) (*vsMeasured, error)
	})
	if !ok {
		return
	}
	for misses, asked := 0, 0; misses < 5; asked++ {
		got, err := client.measureDrive(ctx, p.Letter, p.System)
		switch {
		case err != nil:
			misses++
		case got == nil:
			return
		case got.Done:
			p.Measured, p.MeasuredAt = got.Bytes, time.Now().UTC()
			a.vsSetPair(p.Letter, func(q *vsPair) { q.Measured, q.MeasuredAt = p.Measured, p.MeasuredAt })
			a.vsLog("Data drives: %s the old server counted %d files, %s when copied one by one.", p.Letter+":", got.Files, vmFormatBytes(got.Bytes))
			if used, total, ok := vsSpace(p.Dest); ok {
				if why := vsTooLarge(p, vsLessBase(p, used), total-used, total); why != "" {
					a.vsLog("Data drives: %s %s", p.Letter+":", why)
					stop(why)
				}
			}
			return
		default:
			misses = 0
		}
		pause := 5 * time.Second
		if asked < 20 && misses == 0 {
			pause = 500 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-time.After(pause):
		}
	}
}
