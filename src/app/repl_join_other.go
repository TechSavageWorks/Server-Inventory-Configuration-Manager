//go:build !windows

package main

// Only Windows agents answer application checks on the server (rule 321).
func replJoinState() string { return "" }
