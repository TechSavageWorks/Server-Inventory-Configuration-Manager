//go:build windows

package main

import (
	"context"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func tripRegistrySet(names []string, expected []replShareLock) bool {
	if len(names) != len(expected) || len(names) == 0 {
		return false
	}
	left := make(map[string]bool, len(expected))
	for _, v := range expected {
		left[v.Name] = true
	}
	for _, name := range names {
		if !left[name] {
			return false
		}
		delete(left, name)
	}
	return len(left) == 0
}

// The service can report a removed share before the registry lazy writer
// has made that change durable. Commit the hive, without setting values,
// only for the exact share set saved by the isolated cutover.
func (p replWindowsPlatform) commitShareSettings(ctx context.Context, expected []replShareLock) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\LanmanServer\Shares`, registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	a, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\LanmanServer\Shares\Security`, registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer a.Close()
	proc := windows.NewLazySystemDLL("advapi32.dll").NewProc("RegFlushKey")
	if err = proc.Find(); err != nil {
		return err
	}
	read := func() error {
		if live, err := p.ShareLocks(); err != nil || !tripSameShares(live, expected) {
			return errCopiedLocks
		}
		for _, key := range []registry.Key{k, a} {
			names, e := key.ReadValueNames(-1)
			if e != nil {
				return e
			}
			if !tripRegistrySet(names, expected) {
				return errCopiedLocks
			}
		}
		return nil
	}
	return tripCommitSettings(ctx, read, func() error {
		status, _, _ := proc.Call(uintptr(k))
		if status != 0 {
			return fmt.Errorf("commit share settings: Windows error %d", status)
		}
		return nil
	})
}

func tripCommitSettings(ctx context.Context, read, flush func() error) error {
	for _, fn := range []func() error{read, flush, read} {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fn(); err != nil {
			return err
		}
	}
	return ctx.Err()
}
