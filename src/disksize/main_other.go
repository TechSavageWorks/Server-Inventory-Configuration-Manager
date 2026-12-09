//go:build !windows

// The calculator window runs on Windows only; this keeps go build and go vet
// working on other systems (AGENTS rule 225).
package main

import (
	_ "embed"
	"fmt"
)

//go:embed calculator.html
var calculatorHTML string

func main() { fmt.Println("Disk Size Calculator runs on Windows.", len(calculatorHTML)) }
