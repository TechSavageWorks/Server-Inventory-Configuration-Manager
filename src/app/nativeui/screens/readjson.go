package screens

import (
	"encoding/json"
	"errors"
	"sync/atomic"

	"serverinventory/src/app/nativeui/loose"
)

// onMismatch hears of a value in an answer that is not of the kind its
// screen expects. The window writes it to its log.
var onMismatch atomic.Value // func(error)

// SetOnMismatch sets who hears of such values.
func SetOnMismatch(f func(error)) { onMismatch.Store(f) }

// readJSON fills out from an answer that was kept as it came. One item stands
// for a list of one, as in the page's vmArr. A value of another wrong kind is
// reported, never passed over in silence, and the rest of the answer counts:
// one odd value must not leave a whole screen empty.
func readJSON(b []byte, out any) error {
	err := loose.Unmarshal(b, out)
	var kind *json.UnmarshalTypeError
	if errors.As(err, &kind) {
		if f, ok := onMismatch.Load().(func(error)); ok {
			f(err)
		}
		return nil
	}
	return err
}

// jvList is vmArr for a value that is kept as it came.
func jvList(v any) []any {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		if t == "" {
			return nil
		}
	case []any:
		return t
	}
	return []any{v}
}
