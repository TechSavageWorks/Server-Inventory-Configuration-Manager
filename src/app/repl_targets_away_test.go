package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Rule 378: a target that did not answer is left alone for a moment, so the
// page's reads end at once. A read the page dropped says nothing about it.
func TestATargetThatIsAwayIsLeftAloneForAMoment(t *testing.T) {
	c := &replTargetConsole{targets: []*replTargetRecord{{ID: "t1", Name: "NEWSRV"}}}
	if why := c.awayText("t1"); why != "" {
		t.Fatal(why)
	}
	c.noteAnswer("t1", context.Canceled)
	if why := c.awayText("t1"); why != "" {
		t.Fatalf("a dropped read counted: %s", why)
	}
	c.noteAnswer("t1", errors.New("no route to host"))
	if why := c.awayText("t1"); !strings.HasPrefix(why, "NEWSRV is not answering.") {
		t.Fatalf("got %q", why)
	}
	if view := c.FetchNetUse(context.Background(), "t2"); view.Error == "" {
		t.Fatal("an unlisted target has no reading")
	}
	c.away["t1"] = time.Now().Add(-time.Second)
	if why := c.awayText("t1"); why != "" {
		t.Fatalf("still away: %s", why)
	}
	c.noteAnswer("t1", errors.New("no route to host"))
	c.noteAnswer("t1", nil)
	if why := c.awayText("t1"); why != "" {
		t.Fatalf("it answered: %s", why)
	}
}
