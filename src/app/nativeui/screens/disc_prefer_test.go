package screens

import "testing"

// Searching for one of the Servers tool's tabs switches to it, also while
// the tool is already open.
func TestSearchSwitchesTheOpenServersTab(t *testing.T) {
	s := NewServers(&fakeAPI{})
	s.SetPost(func(f func()) {}, func() {})
	s.Prefer("server")
	if s.Mode() != "server" || s.on {
		t.Fatal("before it opens")
	}
	s.Start()
	defer s.Stop()
	s.Prefer("collection")
	if s.Mode() != "collection" || s.Children[1] != s.view("collection") || s.sw.Active != 2 {
		t.Fatalf("mode %s, tab %d", s.Mode(), s.sw.Active)
	}
}
