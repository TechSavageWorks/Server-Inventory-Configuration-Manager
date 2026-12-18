//go:build !driveextender

package main

const (
	driveOnly  = false
	windowName = displayName
	dataFolder = appName
)

func main() { runManager() }
