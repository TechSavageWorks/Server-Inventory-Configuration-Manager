//go:build windows

package main

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows/svc/mgr"
)

// SetServiceStartType sets a service's startup type through the local
// service manager (rule 291): only Automatic, Automatic (delayed) or Manual,
// never a protected service, and only on the computer the agent runs on.
func (replWindowsPlatform) SetServiceStartType(name, start string) error {
	if why := replServiceBlock(name); why != "" {
		return errors.New(why)
	}
	var kind uint32
	delayed := false
	switch start {
	case "Automatic":
		kind = mgr.StartAutomatic
	case "Automatic (delayed)":
		kind, delayed = mgr.StartAutomatic, true
	case "Manual":
		kind = mgr.StartManual
	default:
		return fmt.Errorf("%s is not a startup type the app sets", start)
	}
	manager, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer manager.Disconnect()
	service, err := manager.OpenService(name)
	if err != nil {
		return err
	}
	defer service.Close()
	cfg, err := service.Config()
	if err != nil {
		return err
	}
	if cfg.StartType == kind && cfg.DelayedAutoStart == delayed {
		return nil
	}
	cfg.StartType, cfg.DelayedAutoStart = kind, delayed
	return service.UpdateConfig(cfg)
}
