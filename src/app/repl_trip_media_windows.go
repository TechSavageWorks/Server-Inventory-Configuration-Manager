//go:build windows

package main

// Receiver media for an explicitly isolated, local generation-2 round trip.
// The administrator supplies matching x64 Windows installation media. The
// boot image contains this executable and no pairing. Each disposable DVD
// adds a short-lived receiver identity in its protected working directory.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type tripMedia struct {
	Version string
	Program string
	WIM     string
	Volume  string
	Boot    map[string]string
	Zone    string
}

type tripPE struct {
	Version, Address, Source, Client, Adapter, Disk, Device string
	Size                                                    int64
	Prefix                                                  int
	Port                                                    int
	NotAfter                                                time.Time
}

// PE reads the virtual hardware clock as local time. Keep its time zone
// aligned with the controller without changing the clock or any deadline.
func tripValidZone(zone string) bool {
	if len(zone) == 0 || len(zone) > 127 || zone != strings.TrimSpace(zone) || strings.Contains(zone, "  ") {
		return false
	}
	for i, r := range zone {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || i > 0 && (r >= '0' && r <= '9' || strings.ContainsRune(" .-+()", r)) {
			continue
		}
		return false
	}
	return true
}

func tripControllerZone() (string, error) {
	program := filepath.Join(os.Getenv("SystemRoot"), "System32", "tzutil.exe")
	raw, err := exec.Command(program, "/g").Output()
	zone := strings.TrimRight(string(raw), "\r\n")
	if err != nil || !tripValidZone(zone) {
		return "", errors.New("check the isolated controller time zone before preparing the receiver")
	}
	return zone, nil
}

func tripImageZone(s, zone string) bool {
	if !tripValidZone(zone) {
		return false
	}
	ok := false
	for _, line := range strings.Split(s, "\n") {
		k, v, sep := strings.Cut(line, ":")
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "time zone", "current time zone", "default time zone":
			if !sep || ok || strings.TrimSpace(v) != zone {
				return false
			}
			ok = true
		}
	}
	return ok
}

func tripDigest(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func tripWrite(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func tripSave(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return tripWrite(path, append(b, '\n'))
}

func tripVolume(root string, kind uint32) bool {
	if len(root) != 3 || !filepath.IsAbs(root) || len(filepath.VolumeName(root)) != 2 {
		return false
	}
	name, err := windows.UTF16PtrFromString(root)
	return err == nil && windows.GetDriveType(name) == kind
}

func tripBootFiles(dvd string) (map[string]string, error) {
	if !tripVolume(dvd, windows.DRIVE_CDROM) {
		return nil, errors.New("mount the local x64 Windows installation DVD")
	}
	names := []string{"boot/boot.sdi", "boot/bcd", "bootmgr.efi", "efi/boot/bootx64.efi", "efi/microsoft/boot/bcd", "efi/microsoft/boot/boot.stl", "efi/microsoft/boot/winsipolicy.p7b", "boot/etfsboot.com", "efi/microsoft/boot/efisys_noprompt.bin"}
	for _, dir := range []string{"efi/microsoft/boot/fonts", "efi/microsoft/boot/resources", "boot/fonts", "boot/resources"} {
		files, err := os.ReadDir(filepath.Join(dvd, dir))
		if err != nil {
			return nil, err
		}
		for _, item := range files {
			if item.Type().IsRegular() {
				names = append(names, dir+"/"+item.Name())
			}
		}
	}
	hashes := map[string]string{}
	for _, file := range names {
		digest, err := tripDigest(filepath.Join(dvd, file))
		if err != nil {
			return nil, err
		}
		hashes[file] = digest
	}
	return hashes, nil
}

// Windows Setup can omit the language resource from its base image.
// The exported image can omit the netsh firewall helper and its satellite.
// Without the matching MUI the helper can accept a command, then fail
// while reading its result. Require the complete English PE payload when
// preparing the image. Do not replace an existing different component.
func tripPEFirewall(system, sys string, copyNew func(string, string) error) error {
	if info, e := os.Lstat(filepath.Join(sys, "en-US", "netsh.exe.mui")); e != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("use matching English x64 Windows PE media with netsh resources")
	}
	deps := []string{"adhapi.dll", "authfwcfg.dll", filepath.Join("en-US", "authfwcfg.dll.mui")}
	expected := map[string]string{}
	var missing []string
	for _, name := range deps {
		src, dst := filepath.Join(system, name), filepath.Join(sys, name)
		info, e := os.Lstat(src)
		if e != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("missing matching Windows PE component %s", name)
		}
		expected[name], e = tripDigest(src)
		if e != nil {
			return e
		}
		info, e = os.Lstat(dst)
		if os.IsNotExist(e) {
			missing = append(missing, name)
			continue
		}
		if e != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("check Windows PE component %s", name)
		}
		got, e := tripDigest(dst)
		if e != nil || got != expected[name] {
			return fmt.Errorf("the existing Windows PE component %s does not match this installation", name)
		}
	}
	for _, name := range missing {
		if e := copyNew(filepath.Join(system, name), filepath.Join(sys, name)); e != nil {
			return e
		}
	}
	for _, name := range deps {
		got, e := tripDigest(filepath.Join(sys, name))
		if e != nil || got != expected[name] {
			return fmt.Errorf("Windows PE component verification failed for %s", name)
		}
	}
	return nil
}

// Mount only our new PE image. Never modify the supplied Windows DVD.
func tripPreparePE(dvd, dir string) (err error) {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	dvd = filepath.Clean(dvd)
	boot, err := tripBootFiles(dvd)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(dir) || !tripVolume(filepath.VolumeName(dir)+`\`, windows.DRIVE_FIXED) {
		return errors.New("choose a new local build folder")
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if err = replProtectFolder(dir); err != nil {
		return err
	}
	wim := filepath.Join(dir, "boot.wim")
	mount := filepath.Join(dir, "mount")
	scratch := filepath.Join(dir, "scratch")
	if err = os.Mkdir(mount, 0700); err != nil {
		return err
	}
	if err = os.Mkdir(scratch, 0700); err != nil {
		return err
	}
	zone, err := tripControllerZone()
	if err != nil {
		return err
	}
	system := filepath.Join(os.Getenv("SystemRoot"), "System32")
	dism := func(stage string, args ...string) error {
		args = append(args, "/English", "/ScratchDir:"+scratch, "/LogPath:"+filepath.Join(dir, stage+".log"))
		cmd := exec.Command(filepath.Join(system, "dism.exe"), args...)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("Windows PE %s failed. Inspect %s.log before continuing: %w", stage, stage, err)
		}
		return nil
	}
	if err = dism("export", "/Export-Image", "/SourceImageFile:"+filepath.Join(dvd, "sources", "boot.wim"), "/SourceIndex:1", "/DestinationImageFile:"+wim, "/Bootable", "/Compress:max", "/CheckIntegrity"); err != nil {
		return err
	}
	if err = dism("mount", "/Mount-Image", "/ImageFile:"+wim, "/Index:1", "/MountDir:"+mount); err != nil {
		return err
	}
	unmount := false
	defer func() {
		if !unmount {
			if e := dism("discard", "/Unmount-Image", "/MountDir:"+mount, "/Discard"); e != nil {
				err = fmt.Errorf("%v. %w", err, e)
			}
		}
	}()
	if err = dism("timezone", "/Image:"+mount, "/Set-TimeZone:"+zone); err != nil {
		return err
	}
	proof, ze := exec.Command(filepath.Join(system, "dism.exe"), "/Image:"+mount, "/Get-Intl", "/English", "/ScratchDir:"+scratch, "/LogPath:"+filepath.Join(dir, "intl.log")).Output()
	if ze != nil || !tripImageZone(string(proof), zone) {
		return errors.New("could not confirm the controller time zone in the new isolated receiver image")
	}
	sys := filepath.Join(mount, "Windows", "System32")
	if _, err = os.Stat(filepath.Join(sys, "wpeinit.exe")); err != nil {
		return err
	}
	if _, err = os.Stat(filepath.Join(sys, "winpeshl.ini")); !os.IsNotExist(err) {
		return errors.New("use a clean Windows PE image")
	}
	// Some Windows Server setup images omit the two local firewall helpers.
	// Only source missing files from the matching Windows installation.
	copyNew := func(src, dst string) error {
		input, e := os.Open(src)
		if e != nil {
			return e
		}
		defer input.Close()
		f, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = io.Copy(f, input)
		end := f.Close()
		if e != nil {
			return e
		}
		return end
	}
	if err = tripPEFirewall(system, sys, copyNew); err != nil {
		return err
	}
	dest := filepath.Join(mount, "Receiver")
	if err = os.Mkdir(dest, 0700); err != nil {
		return err
	}
	program := filepath.Join(dest, "SIMM.exe")
	if err = copyNew(self, program); err != nil {
		return err
	}
	want, err := tripDigest(self)
	if err != nil {
		return err
	}
	actual, err := tripDigest(program)
	if err != nil || actual != want {
		return errors.New("receiver program mismatch")
	}
	shell := "[LaunchApps]\r\nX:\\Windows\\System32\\wpeinit.exe\r\nX:\\Receiver\\SIMM.exe, --isolated-receiver\r\n"
	if err = tripWrite(filepath.Join(sys, "winpeshl.ini"), []byte(shell)); err != nil {
		return err
	}
	unmount = true
	if err = dism("commit", "/Unmount-Image", "/MountDir:"+mount, "/Commit", "/CheckIntegrity"); err != nil {
		return err
	}
	sum, err := tripDigest(wim)
	if err != nil {
		return err
	}
	return tripSave(filepath.Join(dir, "media.json"), tripMedia{Version: appVersion, Program: want, WIM: sum, Volume: dvd, Boot: boot, Zone: zone})
}

func tripOpenMedia(dir string) (tripMedia, error) {
	var m tripMedia
	b, err := os.ReadFile(filepath.Join(dir, "media.json"))
	if err != nil || json.Unmarshal(b, &m) != nil || m.Version != appVersion {
		return m, errors.New("receiver media not prepared for this version")
	}
	zone, err := tripControllerZone()
	if err != nil || zone != m.Zone {
		return m, errors.New("prepare receiver media for the current controller time zone")
	}
	self, err := os.Executable()
	if err != nil {
		return m, err
	}
	program, err := tripDigest(self)
	if err != nil || program != m.Program {
		return m, errors.New("prepare receiver media using this exact build")
	}
	sum, err := tripDigest(filepath.Join(dir, "boot.wim"))
	if err != nil || sum != m.WIM {
		return m, errors.New("receiver image changed")
	}
	actual, err := tripBootFiles(m.Volume)
	if err != nil || nativeHash(actual) != nativeHash(m.Boot) {
		return m, errors.New("Windows installation media changed")
	}
	return m, nil
}

func tripRaw(b []byte) ([]byte, error) { return b, nil }

func tripImage(dir, path string, m tripMedia, pe tripPE, identity []byte) (string, error) {
	if !pe.valid(time.Now()) {
		return "", errors.New("invalid isolated receiver scope")
	}
	if _, e := vmParseReceiverIdentity(identity, tripRaw); e != nil {
		return "", errors.New("invalid isolated receiver identity")
	}
	b, err := json.Marshal(pe)
	if err != nil {
		return "", err
	}
	files := []isoFile{{Path: "SIMM/receiver.json", Data: b}, {Path: "SIMM/link.json", Data: identity}}
	boot := &isoBoot{}
	for path, digest := range m.Boot {
		data, e := os.ReadFile(filepath.Join(m.Volume, path))
		if e != nil {
			return "", e
		}
		h := sha256.Sum256(data)
		if hex.EncodeToString(h[:]) != digest {
			return "", errors.New("Windows boot files changed")
		}
		switch path {
		case "boot/etfsboot.com":
			boot.BIOS = data
		case "efi/microsoft/boot/efisys_noprompt.bin":
			boot.EFI = data
		default:
			files = append(files, isoFile{Path: path, Data: data})
		}
	}
	f, err := os.Open(filepath.Join(dir, "boot.wim"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	boot.Size, boot.WIM = info.Size(), io.TeeReader(f, h)
	output, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	err = writeISOImage(io.MultiWriter(output, digest), "SIMM-Receiver", files, time.Now(), boot)
	if err == nil {
		err = output.Sync()
	}
	last := output.Close()
	if err != nil {
		return "", err
	}
	if last != nil {
		return "", last
	}
	check, err := tripDigest(path)
	if err != nil || check != hex.EncodeToString(digest.Sum(nil)) || hex.EncodeToString(h.Sum(nil)) != m.WIM {
		return "", errors.New("receiver disc verification failed")
	}
	return check, nil
}

func (p tripPE) valid(now time.Time) bool {
	if p.Version != appVersion || !now.Before(p.NotAfter) || p.NotAfter.Sub(now) > bootWindow || p.Size <= 0 || !recoveryDigest(p.Device) || !recoveryDigest(p.Adapter) || p.Port < 1024 || p.Port > 65535 || p.Prefix < 16 || p.Prefix > 29 || !strings.HasPrefix(strings.ToLower(p.Disk), "gpt:") {
		return false
	}
	var scope netip.Prefix
	seen := map[netip.Addr]bool{}
	for _, s := range []string{p.Address, p.Source, p.Client} {
		ip, err := netip.ParseAddr(s)
		if err != nil || !ip.Is4() || !ip.IsPrivate() || seen[ip] {
			return false
		}
		if !scope.IsValid() {
			scope = netip.PrefixFrom(ip, p.Prefix).Masked()
		}
		if !scope.Contains(ip) || ip == scope.Addr() || !scope.Contains(ip.Next()) {
			return false
		}
		seen[ip] = true
	}
	return true
}

func tripReadPE() (tripPE, *vmReceiverIdentity, error) {
	var q tripPE
	refused := errors.New("expected a single current receiver disc in Windows PE")
	if !strings.EqualFold(os.Getenv("SystemRoot"), `X:\Windows`) {
		return q, nil, refused
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\MiniNT`, registry.READ)
	if err != nil {
		return q, nil, refused
	}
	k.Close()
	var identity *vmReceiverIdentity
	for _, path := range vmCDDriveRoots() {
		raw, err := os.ReadFile(filepath.Join(path, "SIMM", "receiver.json"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || identity != nil || json.Unmarshal(raw, &q) != nil || !q.valid(time.Now()) {
			return q, nil, refused
		}
		identity, err = vmLoadReceiverIdentity(filepath.Join(path, "SIMM", "link.json"), tripRaw)
		if err != nil {
			return q, nil, refused
		}
	}
	if identity == nil {
		return q, nil, refused
	}
	return q, identity, nil
}

// Only private addresses in the guest's temporary Windows PE session.
// Verify the physical connection and disk before configuring the adapter.
// No retry, default gateway, external resolver or general firewall exception.
// Observe address readiness separately from the one configuration call.
// net.Interface.Addrs may include a tentative address. Windows cannot
// reliably bind that address until duplicate-address detection finishes.
func tripAddressReady(u *windows.IpAdapterUnicastAddress, address string, prefix int) (bool, error) {
	if u == nil || int(u.OnLinkPrefixLength) != prefix || u.Address.IP().String() != address {
		return false, errors.New("unexpected receiver address")
	}
	switch u.DadState {
	case windows.IpDadStatePreferred:
		return true, nil
	case windows.IpDadStateTentative:
		return false, nil
	default:
		return false, errors.New("the temporary address is duplicate, invalid or deprecated")
	}
}
func (p tripPE) preferred(nic net.Interface) (bool, error) {
	var size uint32 = 65536
	for size <= 1<<20 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_INCLUDE_PREFIX, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW && int(size) > len(buf) {
			continue
		}
		if err != nil {
			return false, errors.New("cannot read IPv4 state")
		}
		for a := first; a != nil; a = a.Next {
			if int(a.IfIndex) != nic.Index {
				continue
			}
			if int(a.PhysicalAddressLength) != len(nic.HardwareAddr) || len(nic.HardwareAddr) > len(a.PhysicalAddress) || accessMAC(hex.EncodeToString(a.PhysicalAddress[:len(nic.HardwareAddr)])) != p.Adapter {
				return false, errors.New("the receiver adapter changed")
			}
			if a.OperStatus != windows.IfOperStatusUp {
				return false, nil
			}
			found := false
			for u := a.FirstUnicastAddress; u != nil; u = u.Next {
				if u.Address.IP().String() != p.Address {
					return false, errors.New("a foreign IPv4 address is present")
				}
				if found {
					return false, errors.New("ambiguous receiver address")
				}
				ready, e := tripAddressReady(u, p.Address, p.Prefix)
				if e != nil || !ready {
					return false, e
				}
				found = true
			}
			return found, nil
		}
		return false, nil
	}
	return false, errors.New("unexpected adapter inventory")
}
func (p tripPE) network() error {
	links, err := net.Interfaces()
	if err != nil {
		return err
	}
	var nic net.Interface
	for _, link := range links {
		if link.Flags&net.FlagLoopback != 0 || len(link.HardwareAddr) == 0 {
			continue
		}
		if nic.Index != 0 || accessMAC(hex.EncodeToString(link.HardwareAddr)) != p.Adapter {
			return errors.New("unexpected network adapter")
		}
		nic = link
	}
	if nic.Index == 0 {
		return errors.New("no matching adapter")
	}
	system := filepath.Join(os.Getenv("SystemRoot"), "System32")
	run := func(stage string, args ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(system, "netsh.exe"), args...)
		cmd.Dir = system
		if out, e := cmd.CombinedOutput(); e != nil {
			// Only the fixed PE network utility is invoked. Do not include
			// request data or any receiver identity in diagnostic messages.
			detail := strings.TrimSpace(string(out))
			if len(detail) > 240 {
				detail = detail[:240]
			}
			return fmt.Errorf("%s: %w %s", stage, e, detail)
		}
		return nil
	}
	mask := net.IP(net.CIDRMask(p.Prefix, 32)).String()
	if err = run("network inventory", "interface", "ipv4", "show", "interfaces"); err != nil {
		return err
	}
	if err = run("temporary address", "interface", "ipv4", "set", "address", "name="+nic.Name, "source=static", "address="+p.Address, "mask="+mask, "gateway=none"); err != nil {
		return err
	}
	ready := false
	for limit := time.Now().Add(45 * time.Second); time.Now().Before(limit); {
		if ready, err = p.preferred(nic); err != nil {
			return err
		}
		if ready {
			break
		}
		time.Sleep(time.Second)
	}
	if !ready {
		return errors.New("the temporary address did not become preferred")
	}
	if err = run("load Windows PE firewall support", "add", "helper", "authfwcfg.dll"); err != nil {
		return err
	}
	const name = "name=SIMM-Temporary-Receiver"
	if err = run("scoped receiver rule", "advfirewall", "firewall", "add", "rule", name, "dir=in", "action=allow", "protocol=TCP", "localip="+p.Address, "localport="+strconv.Itoa(p.Port), "remoteip="+p.Source+","+p.Client, "profile=public"); err != nil {
		return err
	}
	if err = run("verify scoped receiver rule", "advfirewall", "firewall", "show", "rule", name); err != nil {
		return err
	}
	ok, e := p.preferred(nic)
	if e != nil || !ok {
		return errors.New("temporary receiver address changed")
	}
	return nil
}
func tripServePE() error {
	p, identity, err := tripReadPE()
	if err != nil {
		return err
	}
	const records = `X:\SIMM-Records`
	if err = os.Mkdir(records, 0700); err != nil {
		return err
	}
	disks := vmListPhysicalDisks(records)
	if len(disks) != 1 || disks[0].Protected != "" || disks[0].Number != 0 || disks[0].Size != p.Size || disks[0].deviceID() != p.Device || !strings.EqualFold(disks[0].TableID, p.Disk) {
		return errors.New("the reviewed system disk is absent or changed")
	}
	offer, err := vmReceiverPhysicalDisks([]int{0}, map[int]bool{0: true}, records)
	if err != nil || len(offer) != 1 || offer[0].Device != p.Device || offer[0].Identity != disks[0].TableID {
		return errors.New("receiver disk changed")
	}
	if err = p.network(); err != nil {
		return err
	}
	// The host keeps disk boot disabled until BOTH machines are off. A
	// single authenticated power-off request ends PE. Only the approved host
	// may restore boot from the system disk after observing the power-off.
	// Reserve once, then allow the HTTPS acceptance to leave the guest.
	// It is not proof of shutdown. The caller must independently observe
	// the exact VM off before restoring its disk boot option.
	leaving := make(chan struct{})
	var requested atomic.Bool
	off := func() error {
		if !p.valid(time.Now()) || !requested.CompareAndSwap(false, true) {
			return errors.New("expired or consumed power request")
		}
		close(leaving)
		return nil
	}
	cfg := vmReceiverConfig{Records: records, Version: appVersion, Identity: identity, Disks: offer, LeavePE: off}
	receiver, err := startVMReceiverWith(net.JoinHostPort(p.Address, strconv.Itoa(p.Port)), cfg, func(string) {})
	if err != nil {
		return fmt.Errorf("receiver could not listen: %w", err)
	}
	defer receiver.Stop()
	fmt.Fprintln(os.Stdout, "The verified SIMM receiver is ready.")
	timer := time.NewTimer(time.Until(p.NotAfter))
	defer timer.Stop()
	select {
	case <-timer.C:
		return errors.New("isolated receiver approval expired")
	case <-leaving:
		time.Sleep(5 * time.Second)
		if !p.valid(time.Now()) {
			return errors.New("the power-off reservation expired")
		}
		if err := exec.Command(`X:\Windows\System32\wpeutil.exe`, "shutdown").Run(); err != nil {
			return errors.New("receiver shutdown failed")
		}
		<-timer.C
		return errors.New("receiver remained powered after the shutdown request")
	}
}

func runTripPE() int {
	vmReceiverConsole()
	if err := tripServePE(); err != nil {
		msg := "Receiver held. No new requests will be accepted.\r\n" + err.Error()
		fmt.Fprintln(os.Stderr, msg)
		if strings.EqualFold(os.Getenv("SystemRoot"), `X:\Windows`) {
			// A PE shell may have no visible console. Display the held stage only.
			title, _ := windows.UTF16PtrFromString("SIMM temporary receiver")
			detail, _ := windows.UTF16PtrFromString(strings.ReplaceAll(msg, "\x00", ""))
			_, _ = windows.MessageBox(0, detail, title, windows.MB_ICONERROR|windows.MB_TOPMOST)
		}
		// Do not exit the PE shell into another boot attempt.
		for {
			time.Sleep(time.Hour)
		}
	}
	return 0
}
