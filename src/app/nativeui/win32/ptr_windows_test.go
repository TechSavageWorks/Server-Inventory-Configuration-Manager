package win32

import "unsafe"

// ptr is for tests that hand addresses to Go callbacks, never to Windows: a
// pointer bound for a Windows call is written inline in that call (see call).
func ptr[T any](v *T) uintptr { return uintptr(unsafe.Pointer(v)) }
