package main

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// mvFlushRegistry has Windows write out its settings, which it otherwise keeps
// in memory for up to a minute or more. The snapshot is taken without asking
// programs and services to get ready, so it would miss what was set just
// before (rules 459 and 483).
func mvFlushRegistry() (done, left []string) {
	list, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\hivelist`, registry.QUERY_VALUE)
	if err != nil {
		return nil, []string{err.Error()}
	}
	defer list.Close()
	names, err := list.ReadValueNames(-1)
	if err != nil {
		return nil, []string{err.Error()}
	}
	for _, name := range names {
		if file, _, err := list.GetStringValue(name); err != nil || file == "" {
			continue // only in memory
		}
		root, path := registry.LOCAL_MACHINE, ""
		if upper := strings.ToUpper(name); strings.HasPrefix(upper, `\REGISTRY\MACHINE\`) {
			path = name[len(`\REGISTRY\MACHINE\`):]
		} else if strings.HasPrefix(upper, `\REGISTRY\USER\`) {
			root, path = registry.USERS, name[len(`\REGISTRY\USER\`):]
		} else {
			continue // of an app from the store, which writes its own
		}
		if up := strings.ToUpper(path); root == registry.LOCAL_MACHINE && (up == "SAM" || up == "SECURITY") {
			continue // the accounts: opening these looks like stealing passwords to security software
		}
		key, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
		if err == nil {
			if code, _, _ := mvRegFlush.Call(uintptr(key)); code != 0 {
				err = windows.Errno(code)
			}
			key.Close()
		}
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			continue // the person signed out meanwhile
		}
		if err != nil {
			left = append(left, path+": "+err.Error())
		} else {
			done = append(done, path)
		}
	}
	return done, left
}

var mvRegFlush = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegFlushKey")

// snapSettingsWritten has Windows write out its settings before the shadow
// copy that a live server's files in use come from. A copied setting that is
// older than the last change to it is lost at the cutover without a word, so
// the shadow copy isn't taken when the server's own settings stay in memory.
func snapSettingsWritten(flush func() (done, left []string)) error {
	done, left := flush()
	for _, name := range []string{"SYSTEM", "SOFTWARE"} {
		if !containsFold(done, name) {
			return fmt.Errorf("Windows did not write its settings to disk (%s), so a copy could miss the last changes. Try again, and check the drive of this server if it stays: %s", name, strings.Join(left, "; "))
		}
	}
	return nil
}
