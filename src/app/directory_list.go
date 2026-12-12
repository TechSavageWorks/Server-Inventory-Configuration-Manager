package main

import (
	"bytes"
	"encoding/json"
)

// dxList is a list read from a PowerShell answer. Windows PowerShell's
// ConvertTo-Json writes a list of one item as that item alone, and an
// empty one as null or "", so every list a directory script returns is
// decoded through this type: an array, null, "" or one value all work
// (owner on 3.5.8: "json: cannot unmarshal string into Go struct field
// dxGPO.gpos.links of type []string" for a GPO linked to one place).
type dxList[T any] []T

func (l *dxList[T]) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	switch {
	case len(data) == 0 || bytes.Equal(data, []byte("null")) || bytes.Equal(data, []byte(`""`)):
		*l = nil
		return nil
	case data[0] == '[':
		var items []T
		if err := json.Unmarshal(data, &items); err != nil {
			return err
		}
		*l = items
		return nil
	}
	// Windows PowerShell 5.1 may write the list as
	// {"value":[...],"Count":n}; take the list inside. A real entry never
	// has only those keys, so check before reading the object as one entry.
	if data[0] == '{' {
		var m map[string]any
		if json.Unmarshal(data, &m) == nil {
			if plain, ok := dxPSWrapper(m); ok {
				inner, _ := json.Marshal(plain)
				return l.UnmarshalJSON(inner)
			}
		}
	}
	var one T
	if err := json.Unmarshal(data, &one); err != nil {
		return err
	}
	*l = dxList[T]{one}
	return nil
}
