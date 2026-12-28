//go:build packedpage

package main

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
)

// The native build holds the page compressed (scripts/pack_page.py), so that
// the program stays under the 64 MiB that versions up to 3.6.43 accept.
//
//go:embed index.html.gz
var embeddedPage []byte

// pageHTML is the interface's page.
func pageHTML() ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(embeddedPage))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}
