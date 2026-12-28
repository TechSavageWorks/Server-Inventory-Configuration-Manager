//go:build windows && driveextender

package main

// Drive Extender keeps its own small page and never opens the native
// window, so none of the manager's interface is linked into it
// (scripts/build_drive_extender.py checks the linked bytes).

const nativeWindowEnv = "SIMM_NATIVE_WINDOW"

func nativeWindowRequested(string) bool { return false }

func nativeBuild() bool { return false }

func testBuild() bool { return false }

func (app *application) openNativeWindow(string) bool { return false }
