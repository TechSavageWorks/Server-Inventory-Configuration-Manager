package main

import (
	"fmt"
	"unicode/utf16"
	"unicode/utf8"
)

// jsonASCII writes the letters outside ASCII of a JSON text as \u escapes.
// Windows PowerShell reads standard input in the code page of the console, so
// a database named "Prüfung" would arrive with another name.
func jsonASCII(data []byte) []byte {
	out := make([]byte, 0, len(data)+16)
	for len(data) > 0 {
		r, size := utf8.DecodeRune(data)
		switch {
		case r < utf8.RuneSelf:
			out = append(out, data[0])
		case r > 0xFFFF:
			high, low := utf16.EncodeRune(r)
			out = append(out, fmt.Sprintf(`\u%04x\u%04x`, high, low)...)
		default:
			out = append(out, fmt.Sprintf(`\u%04x`, r)...)
		}
		data = data[size:]
	}
	return out
}
