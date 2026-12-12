package main

import (
	"strings"
	"testing"
)

// Two consoles holding one agent never take it from each other: pairing
// keeps the earlier consoles' keys, and an update over an installed agent
// keeps them too (James, 2026-12-09: the old server's console paired the
// agent back to itself and the target's console showed Pair again).
func TestPairingKeepsEarlierConsolesKeys(t *testing.T) {
	dir := t.TempDir()
	first := replNewAgentKey()
	if err := saveReplAgentConfig(dir, replAgentConfig{Port: 44390, KeyHash: replKeyHash(first)}); err != nil {
		t.Fatal(err)
	}
	keys := []string{first}
	for i := 0; i < replAgentKeepKeys+1; i++ {
		key, _, _, err := replPairAgent(dir, "console")
		if err != nil {
			if strings.Contains(err.Error(), "certificate") {
				t.Skip(err)
			}
			t.Fatal(err)
		}
		keys = append(keys, key)
	}
	config, err := loadReplAgentConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(config.KeyHashes) != replAgentKeepKeys {
		t.Fatalf("kept %d earlier keys, want %d", len(config.KeyHashes), replAgentKeepKeys)
	}
	for i, key := range keys {
		ok := replKeyMatches(replKeyHash(key), config.KeyHash, config.KeyHashes)
		want := i >= len(keys)-1-replAgentKeepKeys
		if ok != want {
			t.Fatalf("key %d accepted=%v, want %v", i, ok, want)
		}
	}
	if replKeyMatches(replKeyHash("not-a-key"), config.KeyHash, config.KeyHashes) {
		t.Fatal("an unknown key was accepted")
	}
	next := replKeyHash(replNewAgentKey())
	kept := replKeptKeys(dir, next)
	if len(kept) != replAgentKeepKeys || kept[0] != config.KeyHash {
		t.Fatalf("an update over the agent should keep the current key first: %v", kept)
	}
	if got := replKeptKeys(t.TempDir(), next); got != nil {
		t.Fatalf("a fresh install should keep no keys: %v", got)
	}
}
