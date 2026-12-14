package main

// One-time pairing media for new VMs on Scale HyperCore, Nutanix AHV and
// Proxmox VE (owner approved 2026-12-09). A migration plan makes each new VM
// boot the receiver media as before, plus a small second CD of its own that
// holds a certificate, its private key and a one-time pairing code made for
// that VM alone, and the addresses of the computer running the plan. The
// receiver started from the boot media finds the file on any CD drive and
// uses that identity instead of making one, so nobody reads a code off a
// console and types it: the plan already knows the thumbprint it pins and
// the code it sends. The receiver says hello (one UDP datagram naming its
// thumbprint and port, every few seconds) to the plan's computer, which then
// connects to the address the hello came from with that exact thumbprint
// pinned and the code; a hello on its own is never trusted. The media is
// removed from the platform once the VM is cut over.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// vmPairingFileName is the file on the pairing CD.
	vmPairingFileName = "receiver-pairing.json"
	vmPairingLabel    = "PAIRING"
	// vmPairHelloPort is where the plan's computer listens for hellos.
	vmPairHelloPort   = 44380
	vmPairHelloPrefix = "SIMM-HELLO/1 "
	// vmPairHelloEvery is how often a receiver repeats its hello.
	vmPairHelloEvery = 5 * time.Second
	// vmPairHelloKeep is how long the plan's computer remembers a hello.
	vmPairHelloKeep   = 10 * time.Minute
	vmPairMaxConsoles = 8
)

// vmPairingFile is the JSON on the pairing CD.
type vmPairingFile struct {
	Version     int      `json:"version"`
	Name        string   `json:"name"`
	Certificate []byte   `json:"certificate"`
	Key         []byte   `json:"key"`
	Code        string   `json:"code"`
	Consoles    []string `json:"consoles"`
}

// vmNewPairing makes a new identity for the VM named name and the bytes of
// its pairing ISO. consoles are the plan computer's addresses (host:port)
// the receiver says hello to.
func vmNewPairing(name string, consoles []string, at time.Time) (*vmReceiverIdentity, []byte, error) {
	identity, err := vmNewReceiverIdentity(name)
	if err != nil {
		return nil, nil, err
	}
	data, err := vmPairingISO(identity, name, consoles, at)
	if err != nil {
		return nil, nil, err
	}
	return identity, data, nil
}

func vmPairingISO(identity *vmReceiverIdentity, name string, consoles []string, at time.Time) ([]byte, error) {
	key, err := x509.MarshalPKCS8PrivateKey(identity.Certificate.PrivateKey)
	if err != nil {
		return nil, err
	}
	clean := []string{}
	for _, console := range consoles {
		if host, port, err := net.SplitHostPort(console); err == nil && net.ParseIP(host) != nil && port != "" && len(clean) < vmPairMaxConsoles {
			clean = append(clean, console)
		}
	}
	file, err := json.MarshalIndent(vmPairingFile{Version: 1, Name: name, Certificate: identity.Certificate.Certificate[0], Key: key, Code: identity.Code, Consoles: clean}, "", "  ")
	if err != nil {
		return nil, err
	}
	readme := "This disc pairs one new VM's receiver with the migration plan that made it.\r\n" +
		"It holds a private key and a one-time pairing code. The plan removes it from the platform once the VM is cut over.\r\n"
	var out bytes.Buffer
	if err := writeISO(&out, vmPairingLabel, []isoFile{{Path: vmPairingFileName, Data: file}, {Path: "README.txt", Data: []byte(readme)}}, at); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// vmParsePairing reads a pairing file back into the receiver's identity.
func vmParsePairing(data []byte) (*vmReceiverIdentity, *vmPairingFile, error) {
	var file vmPairingFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, nil, err
	}
	if file.Version != 1 || len(file.Certificate) == 0 || len(file.Key) == 0 {
		return nil, nil, errors.New("the pairing file is not one this version reads")
	}
	if len(vmNormalizePairingCode(file.Code)) != 20 {
		return nil, nil, errors.New("the pairing file's code is not valid")
	}
	certificate, err := tls.X509KeyPair(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: file.Certificate}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: file.Key}))
	if err != nil {
		return nil, nil, fmt.Errorf("the pairing file's key does not match its certificate: %w", err)
	}
	sum := sha256.Sum256(file.Certificate)
	file.Key = nil
	return &vmReceiverIdentity{Certificate: certificate, Thumbprint: vmNormalizeThumbprint(hex.EncodeToString(sum[:])), Code: file.Code}, &file, nil
}

// vmPairingMediaName is the platform name of a VM's pairing ISO: the VM's
// name made safe, with a random tail so a name is never reused.
func vmPairingMediaName(vm, tail string) string {
	safe := regexp.MustCompile(`[^A-Za-z0-9_.-]+`).ReplaceAllString(vm, "-")
	safe = strings.Trim(safe, "-.")
	if len(safe) > 40 {
		safe = safe[:40]
	}
	if safe == "" {
		safe = "vm"
	}
	return "pairing-" + safe + "-" + tail + ".iso"
}

// vmIsPairingMedia reports whether a platform name is one this application
// gave a pairing ISO; nothing else is ever removed from a platform.
func vmIsPairingMedia(name string) bool {
	base := name
	if i := strings.LastIndexAny(base, "/:"); i >= 0 {
		base = base[i+1:]
	}
	return regexp.MustCompile(`^pairing-[A-Za-z0-9_.-]{1,40}-[0-9a-f]{8,16}\.iso$`).MatchString(base)
}

// vmPairHello is the datagram a receiver sends.
func vmPairHello(thumbprint string, port int) []byte {
	return []byte(vmPairHelloPrefix + strings.ReplaceAll(vmNormalizeThumbprint(thumbprint), ":", "") + " " + strconv.Itoa(port))
}

// vmParsePairHello returns the thumbprint and port a hello names.
func vmParsePairHello(data []byte) (string, int, bool) {
	text := string(data)
	if len(text) > 128 || !strings.HasPrefix(text, vmPairHelloPrefix) {
		return "", 0, false
	}
	fields := strings.Fields(strings.TrimPrefix(text, vmPairHelloPrefix))
	if len(fields) != 2 {
		return "", 0, false
	}
	thumb := vmNormalizeThumbprint(fields[0])
	port, err := strconv.Atoi(fields[1])
	if thumb == "" || err != nil || port < 1 || port > 65535 {
		return "", 0, false
	}
	return thumb, port, true
}

// vmSayHello repeats the receiver's hello to each console until ctx ends.
func vmSayHello(ctx context.Context, consoles []string, thumbprint string, port int) {
	if len(consoles) == 0 {
		return
	}
	message := vmPairHello(thumbprint, port)
	send := func() {
		for _, console := range consoles {
			if conn, err := net.DialTimeout("udp", console, 2*time.Second); err == nil {
				conn.Write(message)
				conn.Close()
			}
		}
	}
	send()
	ticker := time.NewTicker(vmPairHelloEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			send()
		}
	}
}

// vmHelloBoard remembers the receivers that said hello, by thumbprint.
type vmHelloBoard struct {
	mu   sync.Mutex
	seen map[string]vmHelloSeen
	conn net.PacketConn
	now  func() time.Time
}

type vmHelloSeen struct {
	Address string
	At      time.Time
}

func newVMHelloBoard() *vmHelloBoard {
	return &vmHelloBoard{seen: map[string]vmHelloSeen{}, now: time.Now}
}

// Listen starts answering hellos on address (":44380"); it never replies.
func (b *vmHelloBoard) Listen(address string) error {
	conn, err := net.ListenPacket("udp", address)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.conn = conn
	b.mu.Unlock()
	go func() {
		buffer := make([]byte, 256)
		for {
			n, from, err := conn.ReadFrom(buffer)
			if err != nil {
				return
			}
			udp, ok := from.(*net.UDPAddr)
			if !ok {
				continue
			}
			b.Note(buffer[:n], udp.IP)
		}
	}()
	return nil
}

// Port is the listener's UDP port (tests listen on port 0).
func (b *vmHelloBoard) Port() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn == nil {
		return 0
	}
	if udp, ok := b.conn.LocalAddr().(*net.UDPAddr); ok {
		return udp.Port
	}
	return 0
}

func (b *vmHelloBoard) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn != nil {
		b.conn.Close()
		b.conn = nil
	}
}

// Note records one hello heard from ip.
func (b *vmHelloBoard) Note(data []byte, ip net.IP) {
	thumb, port, ok := vmParsePairHello(data)
	if !ok || ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.seen) > 512 {
		for key, seen := range b.seen {
			if b.now().Sub(seen.At) > vmPairHelloKeep {
				delete(b.seen, key)
			}
		}
		if len(b.seen) > 512 {
			return
		}
	}
	b.seen[thumb] = vmHelloSeen{Address: net.JoinHostPort(ip.String(), strconv.Itoa(port)), At: b.now()}
}

// Address returns where the receiver with this thumbprint last said hello
// from, if recently.
func (b *vmHelloBoard) Address(thumbprint string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	seen, ok := b.seen[vmNormalizeThumbprint(thumbprint)]
	if !ok || b.now().Sub(seen.At) > vmPairHelloKeep {
		return "", false
	}
	return seen.Address, true
}

// vmFindPairedReceiver waits until a receiver with exactly this thumbprint
// is heard (a hello, else a find answer on this network) and answers its
// disk list with the code, then returns its address and disks. Nothing is
// trusted from the hello or find answer: the TLS pin and code decide.
func vmFindPairedReceiver(ctx context.Context, board *vmHelloBoard, find func(context.Context) []vmReceiverAnnouncement, list func(ctx context.Context, address, thumbprint, code string) ([]vmReceiverDisk, error), thumbprint, code string, poll time.Duration, status func(string)) (string, []vmReceiverDisk, error) {
	thumbprint = vmNormalizeThumbprint(thumbprint)
	if thumbprint == "" {
		return "", nil, errors.New("the new VM's pairing has no thumbprint")
	}
	lastErr := ""
	for {
		candidates := []string{}
		if board != nil {
			if address, ok := board.Address(thumbprint); ok {
				candidates = append(candidates, address)
			}
		}
		if find != nil {
			for _, answer := range find(ctx) {
				if vmNormalizeThumbprint(answer.Thumbprint) != thumbprint {
					continue
				}
				for _, seen := range answer.Seen {
					candidates = append(candidates, seen)
				}
				candidates = append(candidates, vmAnnouncedAddresses(answer.Addresses, answer.Port, "")...)
			}
		}
		tried := map[string]bool{}
		for _, address := range candidates {
			if tried[address] {
				continue
			}
			tried[address] = true
			callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			disks, err := list(callCtx, address, thumbprint, code)
			cancel()
			if err == nil {
				return address, disks, nil
			}
			lastErr = address + ": " + err.Error()
		}
		if status != nil {
			if lastErr != "" {
				status("Waiting for the new VM's receiver; the last try said " + lastErr)
			} else {
				status("Waiting for the new VM to start its receiver")
			}
		}
		select {
		case <-ctx.Done():
			if lastErr != "" {
				return "", nil, errors.New("the new VM's receiver did not answer: " + lastErr)
			}
			return "", nil, errors.New("the new VM's receiver was not heard from. Open the new VM's console: it should show the receiver running. The computer running the plan must allow UDP port " + strconv.Itoa(vmPairHelloPort) + " in, and reach the new VM on TCP port 8443")
		case <-time.After(poll):
		}
	}
}

// vmLoadPairingFrom reads the first pairing file found in roots (the CD
// drives of the computer the receiver media started).
func vmLoadPairingFrom(roots []string, read func(string) ([]byte, error)) (*vmReceiverIdentity, *vmPairingFile, string, error) {
	var firstErr error
	for _, root := range roots {
		path := strings.TrimRight(root, `\/`) + `\` + vmPairingFileName
		data, err := read(path)
		if err != nil {
			continue
		}
		identity, file, err := vmParsePairing(data)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", path, err)
			}
			continue
		}
		return identity, file, path, nil
	}
	return nil, nil, "", firstErr
}
