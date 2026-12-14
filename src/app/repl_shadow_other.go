//go:build !windows

package main

func replShadowStorageAllocated([]string) map[string]int64 { return nil }
