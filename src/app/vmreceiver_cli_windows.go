//go:build windows

package main

// The receiver command line. The same executable runs without its window
// from receiver boot media (WinPE) on a new HyperCore, Nutanix or Proxmox VM
// or a physical server, and writes copies straight onto that machine's disks:
//
//	Server-Inventory-Configuration-Manager.exe --receiver --list-disks
//	Server-Inventory-Configuration-Manager.exe --receiver --disks 1,2 [--overwrite-disks 2] [--port 8443] [--records D:\records]
//	Server-Inventory-Configuration-Manager.exe --receiver --folder D:\Incoming
//
// It prints the pairing code and certificate thumbprint for the sender to
// enter. The pairing code is shown on the console only and never written to
// the log file.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

var (
	procAttachConsole = kernel32.NewProc("AttachConsole")
	procAllocConsole  = kernel32.NewProc("AllocConsole")
)

const attachParentProcess = ^uintptr(0)

// vmReceiverConsole connects this GUI-subsystem program to the console it
// was started from, or opens one. Output already redirected to a file or
// pipe stays there.
func vmReceiverConsole() {
	if kind, err := windows.GetFileType(windows.Handle(os.Stdout.Fd())); err == nil && kind != windows.FILE_TYPE_UNKNOWN && kind != windows.FILE_TYPE_CHAR {
		return
	}
	if result, _, _ := procAttachConsole.Call(attachParentProcess); result == 0 {
		procAllocConsole.Call()
	}
	if out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		os.Stdout, os.Stderr = out, out
	}
	if in, err := os.OpenFile("CONIN$", os.O_RDWR, 0); err == nil {
		os.Stdin = in
	}
}

func vmParseDiskNumbers(text string) ([]int, error) {
	numbers := []int{}
	seen := map[int]bool{}
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		number, err := strconv.Atoi(part)
		if err != nil || number < 0 || number >= vmMaxPhysicalDisks {
			return nil, fmt.Errorf("%q is not a disk number", part)
		}
		if !seen[number] {
			seen[number] = true
			numbers = append(numbers, number)
		}
	}
	sort.Ints(numbers)
	return numbers, nil
}

func vmPrintDisks(out io.Writer, disks []vmWindowsDiskInfo) {
	fmt.Fprintln(out, "Disks on this computer:")
	for _, disk := range disks {
		state := "holds data"
		if disk.Blank {
			state = "blank"
		}
		if disk.Offline {
			state += ", offline"
		}
		if disk.Protected != "" {
			state += ", cannot be a target because " + disk.Protected
		}
		fmt.Fprintf(out, "  %-3d %10s  %s (%s)\n", disk.Number, vmFormatBytes(disk.Size), disk.Label(), state)
	}
}

// runVMReceiverCommand runs the receiver until Ctrl+C and returns the exit code.
func runVMReceiverCommand(args []string) int {
	vmReceiverConsole()
	out := os.Stdout
	flags := flag.NewFlagSet("receiver", flag.ContinueOnError)
	flags.SetOutput(out)
	port := flags.Int("port", 8443, "TCP port to listen on")
	folder := flags.String("folder", "", "folder to receive VHDX files into")
	diskList := flags.String("disks", "", "comma-separated disk numbers to receive onto (see --list-disks), or \"blank\" for every blank disk that is not protected")
	overwriteList := flags.String("overwrite-disks", "", "disk numbers that hold data and may be overwritten")
	records := flags.String("records", vmReceiverRecordsFolder(), "folder for the raw disk copy records (keep it on storage that survives a restart to resume after one)")
	listOnly := flags.Bool("list-disks", false, "list this computer's disks and exit")
	identityFile := flags.String("identity-file", "", "failback media: the receiver identity the console made for this failback")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(out, "The receiver could not start: "+err.Error())
		return 1
	}
	if *listOnly {
		vmPrintDisks(out, vmListPhysicalDisks(*records))
		return 0
	}
	var numbers []int
	var err error
	matched := map[int]bool{}
	if text := strings.TrimSpace(*diskList); strings.HasPrefix(strings.ToLower(text), "match:") {
		// Failback media (rule 215): only the disks whose partition table
		// identity matches a disk the server was copied from, and those may
		// be overwritten because they are the original's own disks.
		candidates := []vmMatchCandidate{}
		for _, disk := range vmListPhysicalDisks(*records) {
			candidates = append(candidates, vmMatchCandidate{Number: disk.Number, Identity: disk.TableID, Protected: disk.Protected})
		}
		var missing []string
		numbers, missing, err = vmMatchDisksByIdentity(candidates, strings.Split(text[len("match:"):], ","))
		if err != nil {
			vmPrintDisks(out, vmListPhysicalDisks(*records))
			return fail(err)
		}
		for _, id := range missing {
			fmt.Fprintln(out, "No disk here has the identity "+id+"; that disk is not sent back.")
		}
		for _, number := range numbers {
			matched[number] = true
		}
	} else if strings.EqualFold(text, "blank") {
		// Receiver media on a new VM: its new disks are blank.
		for _, disk := range vmListPhysicalDisks(*records) {
			if disk.Blank && disk.Protected == "" && disk.Size > 0 {
				numbers = append(numbers, disk.Number)
			}
		}
		if len(numbers) == 0 {
			vmPrintDisks(out, vmListPhysicalDisks(*records))
			return fail(errors.New("no blank disk was found; choose disk numbers with --disks"))
		}
	} else if numbers, err = vmParseDiskNumbers(*diskList); err != nil {
		return fail(err)
	}
	overwriteNumbers, err := vmParseDiskNumbers(*overwriteList)
	if err != nil {
		return fail(err)
	}
	overwrite := map[int]bool{}
	for _, number := range overwriteNumbers {
		overwrite[number] = true
	}
	for number := range matched {
		overwrite[number] = true
	}
	for number := range overwrite {
		found := false
		for _, n := range numbers {
			found = found || n == number
		}
		if !found {
			return fail(fmt.Errorf("--overwrite-disks names disk %d, which is not in --disks", number))
		}
	}
	if *folder == "" && len(numbers) == 0 {
		vmPrintDisks(out, vmListPhysicalDisks(*records))
		return fail(errors.New("choose --disks (disk numbers from the list above) or --folder"))
	}
	// Senders on the same network find it; there is no screen to allow
	// pairing on, so the code is typed from this console.
	config := vmReceiverConfig{Folder: *folder, Records: *records, Discovery: fmt.Sprintf(":%d", vmDiscoveryPort), Version: appVersion}
	if *identityFile != "" {
		// The media holds the identity in plain form; it is deleted after
		// the failback (rule 215).
		identity, err := vmLoadReceiverIdentity(*identityFile, func(b []byte) ([]byte, error) { return b, nil })
		if err != nil {
			return fail(fmt.Errorf("the failback identity could not be read: %w", err))
		}
		config.Identity = identity
		// Failback media restarts into the computer's own disks when the
		// console says the failback finished. The media asks for a key
		// before it starts from the disc, so the restart starts Windows.
		config.Restart = vmRestartWindowsPE
	}
	if *folder != "" {
		dir := *folder
		config.Space = func() (uint64, uint64, bool) { return vmFreeSpace(dir) }
	}
	if len(numbers) > 0 {
		if config.Disks, err = vmReceiverPhysicalDisks(numbers, overwrite, *records); err != nil {
			return fail(err)
		}
	}
	// Media a migration plan made for this VM carries its identity and the
	// plan computer's addresses on a second CD: the plan pins that
	// certificate and already knows the code, so nothing is typed.
	pairing := (*vmPairingFile)(nil)
	if identity, file, path, err := vmLoadPairingFrom(vmCDDriveRoots(), os.ReadFile); identity != nil {
		config.Identity, pairing = identity, file
		fmt.Fprintf(out, "Paired with a migration plan by %s.\n", path)
	} else if err != nil {
		fmt.Fprintf(out, "A pairing disc was found but could not be read (%v); showing a new code instead.\n", err)
	}
	logFile := (*os.File)(nil)
	if *records != "" {
		if err := os.MkdirAll(*records, 0700); err == nil {
			logFile, _ = os.OpenFile(filepath.Join(*records, "receiver.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		}
	}
	log := func(message string) {
		line := uiLogStamp(time.Now()) + "  " + message
		fmt.Fprintln(out, line)
		if logFile != nil {
			fmt.Fprintln(logFile, line)
		}
	}
	receiver, err := startVMReceiverWith(fmt.Sprintf(":%d", *port), config, log)
	if err != nil {
		return fail(err)
	}
	for number := range overwrite {
		log(fmt.Sprintf("Disk %d may be overwritten: anything on it is destroyed by the first copy.", number))
	}
	if pairing != nil {
		helloCtx, stopHello := context.WithCancel(context.Background())
		defer stopHello()
		go vmSayHello(helloCtx, pairing.Consoles, receiver.Thumbprint(), receiver.Port())
		fmt.Fprintln(out)
		fmt.Fprintf(out, "This receiver belongs to the migration plan that made this VM (%s). The plan connects by itself; nothing needs typing here.\n", vmCleanLabel(pairing.Name, 64))
		for _, address := range vmLocalAddresses() {
			fmt.Fprintf(out, "  Receiver address:  %s:%d\n", address, receiver.Port())
		}
		fmt.Fprintf(out, "  Thumbprint:        %s\n", receiver.Thumbprint())
		fmt.Fprintf(out, "Allow TCP port %d through this computer's firewall. Press Ctrl+C to stop; copy records are kept so the next receiver resumes.\n", receiver.Port())
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		<-stop
		log("Stopping the receiver.")
		receiver.Stop()
		if logFile != nil {
			logFile.Close()
		}
		return 0
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Enter these in the sender:")
	for _, address := range vmLocalAddresses() {
		fmt.Fprintf(out, "  Receiver address:  %s:%d\n", address, receiver.Port())
	}
	fmt.Fprintf(out, "  Pairing code:      %s\n", receiver.Code())
	fmt.Fprintf(out, "  Thumbprint:        %s\n", receiver.Thumbprint())
	fmt.Fprintln(out)
	fmt.Fprintf(out, "Allow TCP port %d through this computer's firewall. Press Ctrl+C to stop; copy records are kept so the next receiver resumes.\n", receiver.Port())
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log("Stopping the receiver.")
	receiver.Stop()
	if logFile != nil {
		logFile.Close()
	}
	return 0
}

// vmCDDriveRoots lists this computer's CD and DVD drives ("D:\\").
func vmCDDriveRoots() []string {
	roots := []string{}
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return roots
	}
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		path, err := windows.UTF16PtrFromString(root)
		if err == nil && windows.GetDriveType(path) == windows.DRIVE_CDROM {
			roots = append(roots, root)
		}
	}
	return roots
}

// vmRestartWindowsPE restarts Windows PE with its own wpeutil.
func vmRestartWindowsPE() error {
	tool := filepath.Join(os.Getenv("SystemRoot"), "System32", "wpeutil.exe")
	if _, err := os.Stat(tool); err != nil {
		return errors.New("wpeutil.exe was not found; this is not Windows PE")
	}
	command := exec.Command(tool, "reboot")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return command.Run()
}
