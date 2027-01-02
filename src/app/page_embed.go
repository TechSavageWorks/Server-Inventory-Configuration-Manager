//go:build !packedpage

package main

import _ "embed"

//go:embed index.html
var embeddedPage []byte

// pageHTML is the interface's page.
func pageHTML() ([]byte, error) { return embeddedPage, nil }
