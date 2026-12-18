package main

// vmServiceKeepsReceiving reports whether a console opening as administrator
// must leave the local Target Service running instead of taking its
// receiver port (rule 316). A service with a drive copy, live cutover,
// boot-here move or saved drive-copy plan already stayed; one that holds an
// agent pairing for background startup and application checks stays too,
// because stopping it ends those checks and every isolation review then
// holds with "check the matching local Target Service".
func vmServiceKeepsReceiving(info replTargetInfo) bool {
	return info.VolSyncRunning || info.LiveCutRunning || info.BootHereRunning || info.VolSyncPlan != nil || info.StartupChecks
}

// serviceHoldsStartupChecks reports whether this Target Service publishes a
// pairing for background startup checks: the same pairs ready.json lists.
func serviceHoldsStartupChecks(c *replConsole) bool {
	return c != nil && len(c.bootPairs()) > 0
}
