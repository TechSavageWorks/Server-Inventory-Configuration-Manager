//go:build !windows

// The calculator window runs on Windows only; this keeps go build, go vet and
// the tests working on other systems (AGENTS rule 228).
package main

import "fmt"

func main() { fmt.Println("Disk Size Calculator runs on Windows.", len(platforms)) }
