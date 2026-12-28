//go:build !driveextender && !drivetoolkit

package main

const (
	driveOnly  = false
	windowName = displayName
	dataFolder = appName
)

func main() { runManager() }
