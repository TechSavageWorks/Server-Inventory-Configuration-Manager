package main

import (
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	restoreRemotePackagePattern    = regexp.MustCompile(`^[A-Za-z0-9.\-]{1,63}_ServerInventory_\d{8}_\d{6}$`)
	restoreRemotePackagePrefixRe   = regexp.MustCompile(`^([A-Za-z0-9.\-]{1,63}_ServerInventory_\d{8}_\d{6})(?:_.*)?$`)
	restoreRemoteInvalidServerName = "That is this server. Choose This server to restore onto it."
)

// restoreRemoteWorkName returns the remote Server-Move work folder name used
// when staging an offline inventory package onto target (must satisfy
// Invoke-ServerMoveRemote.ps1's ^[A-Za-z0-9._-]{1,120}$ check).
func restoreRemoteWorkName(computer, target string) string {
	_ = computer
	var b strings.Builder
	for _, r := range strings.ToUpper(smShortName(target)) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.' || r == '_' {
			b.WriteRune(r)
		}
	}
	clean := strings.Trim(b.String(), "._-")
	if clean == "" {
		clean = "TARGET"
	}
	name := "OfflineRestore_" + clean
	if len(name) > 80 {
		name = name[:80]
	}
	return name
}

// restoreRemotePackageName ensures the staged folder name under Server-Move
// matches Invoke-ServerMoveRemote.ps1's strict PackageName validation:
// ^[A-Za-z0-9.\-]{1,63}_ServerInventory_\d{8}_\d{6}$.
func restoreRemotePackageName(packagePath string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(packagePath), `\`, "/")
	normalized = strings.TrimRight(normalized, "/")
	base := filepath.Base(normalized)
	if restoreRemotePackagePattern.MatchString(base) {
		return base
	}
	if m := restoreRemotePackagePrefixRe.FindStringSubmatch(base); len(m) == 2 && restoreRemotePackagePattern.MatchString(m[1]) {
		return m[1]
	}
	var host strings.Builder
	rawPrefix := base
	if idx := strings.IndexByte(base, '_'); idx > 0 {
		rawPrefix = base[:idx]
	}
	for _, r := range strings.ToUpper(rawPrefix) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.' {
			host.WriteRune(r)
		}
	}
	prefix := strings.Trim(host.String(), ".-")
	if prefix == "" {
		prefix = "PACKAGE"
	}
	if len(prefix) > 63 {
		prefix = prefix[:63]
	}
	return fmt.Sprintf("%s_ServerInventory_%s", prefix, time.Now().Format("20060102_150405"))
}

// validateRestoreRemoteTarget validates the typed remote target server name
// for an offline package restore and rejects targeting this same server.
func validateRestoreRemoteTarget(target, localComputer string) (string, error) {
	clean, err := smCleanServer(target, "target")
	if err != nil {
		return "", err
	}
	if ip := net.ParseIP(clean); ip != nil && ip.IsLoopback() {
		return "", fmt.Errorf("%s", restoreRemoteInvalidServerName)
	}
	if strings.EqualFold(clean, "localhost") || strings.HasPrefix(strings.ToLower(clean), "localhost.") {
		return "", fmt.Errorf("%s", restoreRemoteInvalidServerName)
	}
	if strings.TrimSpace(localComputer) != "" && smSameServer(clean, localComputer) {
		return "", fmt.Errorf("%s", restoreRemoteInvalidServerName)
	}
	return clean, nil
}
