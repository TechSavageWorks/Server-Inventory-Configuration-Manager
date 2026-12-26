package screens

import (
	"bytes"
	"encoding/json"
)

// Truthy is a value the page only tests with if(x): the engine may send a
// text, an object or a number for it. It reads as JavaScript would judge it.
type Truthy bool

func (t *Truthy) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch string(b) {
	case "null", "false", `""`:
		*t = false
		return nil
	}
	var n float64
	*t = Truthy(json.Unmarshal(b, &n) != nil || n != 0)
	return nil
}
