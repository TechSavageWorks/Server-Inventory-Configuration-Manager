package screens

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// The free space on the new host, read while a cutover's window is open
// (rule 653), so a cutover that would be refused says so before the press.

// cutSpace is one VM's answer of the plans' cutoverSpace.
type cutSpace struct {
	VM    string `json:"vm"`
	Name  string `json:"name"`
	Text  string `json:"text"`
	Stops bool   `json:"stops"`
}

// cutSpaceEvery is how often an open window reads the space again.
var cutSpaceEvery = 30 * time.Second

// cutSpaceText is cutSpaceText's sentences: what would stop a cutover first,
// then the VMs that sync once more before it, three of each at most.
func cutSpaceText(all []cutSpace, many bool) string {
	var stops, first []string
	for _, n := range all {
		switch {
		case n.Stops:
			stops = append(stops, "The cutover of "+n.Name+" would not start now: "+n.Text)
		case many:
			first = append(first, n.Name+": "+n.Text)
		default:
			first = append(first, n.Text)
		}
	}
	three := func(l []string, more string) []string {
		if len(l) > 3 {
			return append(l[:3:3], fmt.Sprintf(more, len(l)-3))
		}
		return l
	}
	return strings.Join(append(three(stops, "And %d more would not start for the same reason."), three(first, "The same goes for %d more.")...), " ")
}

// readCutSpace asks every plan of the VMs for the space their cutover finds.
// A plan that can't say has nothing to say.
func readCutSpace(api API, plans []offPlan, ids []string) string {
	chosen := map[string]bool{}
	for _, id := range ids {
		chosen[id] = true
	}
	var all []cutSpace
	for _, p := range plans {
		var vms []string
		for _, v := range p.VMs {
			if chosen[v.ID] {
				vms = append(vms, v.ID)
			}
		}
		if p.ID == "" || len(vms) == 0 {
			continue
		}
		var out struct {
			Space []cutSpace `json:"space"`
		}
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		if api.Post(ctx, "/api/plans", map[string]any{"action": "cutoverSpace", "id": p.ID, "vmIds": vms}, &out) == nil {
			all = append(all, out.Space...)
		}
		c()
	}
	return cutSpaceText(all, len(ids) > 1)
}

// stillOpen asks on the window's own thread; a window that is gone and never
// answers counts as closed.
func stillOpen(onUI func(func()), open func() bool) bool {
	ans := make(chan bool, 1)
	onUI(func() { ans <- open() })
	select {
	case on := <-ans:
		return on
	case <-time.After(time.Minute):
		return false
	}
}
