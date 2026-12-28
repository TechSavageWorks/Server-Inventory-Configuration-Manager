//go:build windows

package main

import "testing"

// TestUpdateSizeCapAcceptsLargerExe keeps room for a program file of about
// 70 MB (the coming native Windows window) in app and agent updates, while
// anything over 128 MiB is still refused.
func TestUpdateSizeCapAcceptsLargerExe(t *testing.T) {
	m := testManifest(feedVersion())
	m.Asset.Size = 72 * 1024 * 1024
	if err := validateManifest(&m); err != nil {
		t.Fatalf("a 72 MiB update was refused: %v", err)
	}
	m.Asset.Size = 128*1024*1024 + 1
	if validateManifest(&m) == nil {
		t.Fatal("an update over 128 MiB was accepted")
	}
	if replSelfUpdateMaxBytes != 128*1024*1024 || maximumUpdateBytes != replSelfUpdateMaxBytes {
		t.Fatalf("app cap %d and agent cap %d must both be 128 MiB", maximumUpdateBytes, replSelfUpdateMaxBytes)
	}
}
