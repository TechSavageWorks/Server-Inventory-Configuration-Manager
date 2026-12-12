package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

type vsSignalFake func(context.Context, vsJournalRequest) (vsJournalReply, error)

func (f vsSignalFake) fileJournal(c context.Context, q vsJournalRequest) (vsJournalReply, error) {
	return f(c, q)
}

func TestVSNotificationOnlyTriggersOnExplicitWake(t *testing.T) {
	reqs := []vsJournalRequest{{Drive: "D", Notify: true}, {Drive: "E", Notify: true}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, r := range []vsJournalReply{{}, {Cursor: vsCursor{Next: 300}, Incremental: true, Changes: []vsChange{{Path: "example"}}}} {
		if vsAwaitSignal(ctx, vsSignalFake(func(context.Context, vsJournalRequest) (vsJournalReply, error) { return r, nil }), reqs) {
			t.Fatal("legacy reader triggered a wake")
		}
	}
	failed := vsSignalFake(func(context.Context, vsJournalRequest) (vsJournalReply, error) {
		return vsJournalReply{Wake: true}, errors.New("lost connection")
	})
	if vsAwaitSignal(ctx, failed, reqs) {
		t.Fatal("transport failure triggered a wake")
	}
	drained := make(chan struct{})
	f := vsSignalFake(func(c context.Context, q vsJournalRequest) (vsJournalReply, error) {
		if q.Drive == "D" {
			return vsJournalReply{Wake: true}, nil
		}
		<-c.Done()
		close(drained)
		return vsJournalReply{}, c.Err()
	})
	if !vsAwaitSignal(ctx, f, reqs) {
		t.Fatal("no wake")
	}
	select {
	case <-drained:
	default:
		t.Fatal("sibling still running")
	}
	cancel()
	if vsAwaitSignal(ctx, f, reqs[:1]) {
		t.Fatal("canceled wake")
	}
}

func TestVSNotificationRejectsBadRequests(t *testing.T) {
	for _, q := range []vsJournalRequest{{Drive: "C:"}, {Drive: "C", Since: vsCursor{Next: 4, ID: "bad"}}, {Drive: "1", Since: vsCursor{Next: 4, ID: "00000000-0000000000000000"}}} {
		if _, err := vsNotifyChanges(context.Background(), q); err != errVSJournal {
			t.Fatal(q, err)
		}
	}
}
