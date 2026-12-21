package main

import (
	"bytes"
	"encoding/json"
	"io"
)

// zeroTimeJSON is how encoding/json writes time.Time{}. `omitempty` never
// leaves a time.Time out (it is a struct), so every unset time field used to
// reach the page as this string, and the page read the non-empty string as
// "it happened": a platform VM that was only created showed "Already cut
// over" (rule 365). The API helpers below drop these members so an unset time
// is simply absent, which every page check already treats as "not yet".
var zeroTimeJSON = []byte(`"0001-01-01T00:00:00Z"`)

// encodeAPIJSON writes value as JSON with every object member whose value is
// the zero time left out. Array elements are kept, so positions never shift.
func encodeAPIJSON(w io.Writer, value any) error {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(value); err != nil {
		return err
	}
	_, err := w.Write(dropZeroTimeMembers(buf.Bytes()))
	return err
}

// dropZeroTimeMembers returns raw without object members whose value is the
// zero time. raw must be valid JSON (encoding/json output); anything it cannot
// follow is returned unchanged, never half rewritten.
func dropZeroTimeMembers(raw []byte) []byte {
	if !bytes.Contains(raw, zeroTimeJSON) {
		return raw
	}
	z := zeroTimeCleaner{in: raw, out: make([]byte, 0, len(raw))}
	defer func() {
		if recover() != nil {
			z.failed = true
		}
	}()
	z.copyAll()
	if z.failed {
		return raw
	}
	return z.out
}

type zeroTimeCleaner struct {
	in     []byte
	out    []byte
	pos    int
	failed bool
}

func (z *zeroTimeCleaner) copyAll() {
	for z.pos < len(z.in) && !z.failed {
		z.copySpace()
		if z.pos >= len(z.in) {
			return
		}
		z.copyValue()
	}
}

func (z *zeroTimeCleaner) isSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t'
}

func (z *zeroTimeCleaner) skipSpace() {
	for z.pos < len(z.in) && z.isSpace(z.in[z.pos]) {
		z.pos++
	}
}

func (z *zeroTimeCleaner) copySpace() {
	start := z.pos
	z.skipSpace()
	z.out = append(z.out, z.in[start:z.pos]...)
}

// stringEnd returns the index just past the string that starts at z.pos.
func (z *zeroTimeCleaner) stringEnd() int {
	i := z.pos + 1
	for i < len(z.in) {
		switch z.in[i] {
		case '\\':
			i += 2
			continue
		case '"':
			return i + 1
		}
		i++
	}
	z.failed = true
	return len(z.in)
}

func (z *zeroTimeCleaner) copyValue() {
	if z.pos >= len(z.in) {
		z.failed = true
		return
	}
	switch z.in[z.pos] {
	case '{':
		z.copyObject()
	case '[':
		z.copyArray()
	case '"':
		end := z.stringEnd()
		z.out = append(z.out, z.in[z.pos:end]...)
		z.pos = end
	default:
		start := z.pos
		for z.pos < len(z.in) {
			c := z.in[z.pos]
			if c == ',' || c == '}' || c == ']' || z.isSpace(c) {
				break
			}
			z.pos++
		}
		if z.pos == start {
			z.failed = true
		}
		z.out = append(z.out, z.in[start:z.pos]...)
	}
}

func (z *zeroTimeCleaner) copyArray() {
	z.out = append(z.out, '[')
	z.pos++
	for !z.failed {
		z.copySpace()
		if z.pos >= len(z.in) {
			z.failed = true
			return
		}
		if z.in[z.pos] == ']' {
			z.out = append(z.out, ']')
			z.pos++
			return
		}
		if z.in[z.pos] == ',' {
			z.out = append(z.out, ',')
			z.pos++
			continue
		}
		z.copyValue()
	}
}

func (z *zeroTimeCleaner) copyObject() {
	z.out = append(z.out, '{')
	z.pos++
	wrote := false
	for !z.failed {
		z.skipSpace()
		if z.pos >= len(z.in) {
			z.failed = true
			return
		}
		switch z.in[z.pos] {
		case '}':
			z.out = append(z.out, '}')
			z.pos++
			return
		case ',':
			z.pos++
			continue
		case '"':
		default:
			z.failed = true
			return
		}
		keyStart := z.pos
		keyEnd := z.stringEnd()
		z.pos = keyEnd
		z.skipSpace()
		if z.pos >= len(z.in) || z.in[z.pos] != ':' {
			z.failed = true
			return
		}
		z.pos++
		z.skipSpace()
		if z.pos < len(z.in) && bytes.HasPrefix(z.in[z.pos:], zeroTimeJSON) {
			z.pos += len(zeroTimeJSON)
			continue
		}
		if wrote {
			z.out = append(z.out, ',')
		}
		z.out = append(z.out, z.in[keyStart:keyEnd]...)
		z.out = append(z.out, ':')
		z.copyValue()
		wrote = true
	}
}
