package nativeui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Windows reads and writes through the addresses a program hands it. A Go
// wrapper that takes ...uintptr and forwards them to a system call must carry
// //go:uintptrescapes, and callers must convert with uintptr(unsafe.Pointer(&v))
// in the call itself. Otherwise v stays on the goroutine stack, Go may move
// that stack during the call, and Windows touches the old memory. That is what
// crashed GdiplusStartup at random when a native window opened (2026-12-17).
func TestSyscallWrappersKeepPointerArgumentsOnTheHeap(t *testing.T) {
	// The native window's own packages (src/app/nativeui and below).
	root := "."
	wrapper := regexp.MustCompile(`(?m)^func [^\n]*\.\.\.uintptr\) `)
	helper := regexp.MustCompile(`(?m)^func \w+(\[[^\]]*\])?\(\w+ \*\w+\) uintptr \{\s*return uintptr\(unsafe\.Pointer\(`)
	for _, dir := range []string{"."} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			src := string(data)
			for _, at := range wrapper.FindAllStringIndex(src, -1) {
				if !strings.HasSuffix(src[:at[0]], "//go:uintptrescapes\n") {
					line := strings.Count(src[:at[0]], "\n") + 1
					t.Errorf("%s:%d: a ...uintptr system call wrapper needs //go:uintptrescapes right above it", path, line)
				}
			}
			if loc := helper.FindStringIndex(src); loc != nil {
				line := strings.Count(src[:loc[0]], "\n") + 1
				t.Errorf("%s:%d: convert pointers inside the system call, not in a helper; the variable can stay on a stack Go may move", path, line)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
