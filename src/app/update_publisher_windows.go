//go:build windows

package main

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

// Azure Artifact Signing rotates the leaf certificate daily. Authorize the
// durable profile EKU beneath Microsoft's Identity Verification Root CA 2020,
// independently of names or checksums supplied by the update service.
const (
	updateSigningProfile = "1.3.6.1.4.1.311.97.830107151.675134192.587422183.839883491"
	updateSigningRoot    = "5367f20c7ade0e2bca790915056d086b720c33c1fa2a2661acf787e3292e1270"
)

func checkUpdatePublisherChain(leafDER, rootDER []byte) error {
	digest := sha256.Sum256(rootDER)
	if hex.EncodeToString(digest[:]) != updateSigningRoot {
		return errors.New("the update signature does not chain to the approved Microsoft root")
	}
	leaf, err := x509.ParseCertificate(leafDER)
	if err != nil {
		return fmt.Errorf("read the update signing certificate: %w", err)
	}
	signing, profile := false, false
	for _, usage := range leaf.ExtKeyUsage {
		signing = signing || usage == x509.ExtKeyUsageCodeSigning
	}
	for _, oid := range leaf.UnknownExtKeyUsage {
		profile = profile || oid.String() == updateSigningProfile
	}
	if !signing || !profile {
		return errors.New("the update was not signed by the approved publisher")
	}
	return nil
}

// Native wintrust.h structures. Only read the documented prefixes of the
// provider records, while the verified trust state still owns the chain.
type updateTrustFile struct {
	size    uint32
	path    *uint16
	handle  uintptr
	subject uintptr
}
type updateTrustData struct {
	size                   uint32
	policy, client         uintptr
	ui, revocation, choice uint32
	file                   *updateTrustFile
	action                 uint32
	state, reference       uintptr
	flags, context         uint32
	signature              uintptr
}
type updateSigner struct {
	size  uint32
	time  syscall.Filetime
	count uint32
}
type updateProviderCert struct {
	size uint32
	cert *syscall.CertContext
}

// updateRevocationUnavailable: Windows could not reach the list of withdrawn
// certificates (CERT_E_REVOCATION_FAILURE, CRYPT_E_REVOCATION_OFFLINE,
// CRYPT_E_NO_REVOCATION_CHECK). A withdrawn certificate is another code.
func updateRevocationUnavailable(code uint32) bool {
	return code == 0x800b010e || code == 0x80092013 || code == 0x80092012
}

// updateTrustError says what blocked the signature check and what to do.
func updateTrustError(code uint32) error {
	switch {
	case code == 0x800b0109 || code == 0x800b010a:
		return fmt.Errorf("Windows could not get Microsoft's certificates to check who signed the update. Allow this computer to reach ctldl.windowsupdate.com and www.microsoft.com, then try again. Windows code 0x%08x", code)
	case updateRevocationUnavailable(code):
		return fmt.Errorf("Windows could not check that the update's certificate is still valid. Allow this computer to reach www.microsoft.com, or turn off Stricter security in Settings, then try again. Windows code 0x%08x", code)
	}
	return fmt.Errorf("Windows could not verify the update signature. Download the update again. Windows code 0x%08x", code)
}

func updateTrustPointer(address uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&address))
}

// updatePublisherCheck is verifyUpdatePublisher. Only tests replace it, to take
// an unsigned test build through the rest of the download.
var updatePublisherCheck = verifyUpdatePublisher

// verifyUpdatePublisher requires a read handle held without write or delete
// sharing through validation and process creation. Only use the leaf from
// WinVerifyTrust's successful signature, never an unrelated embedded cert.
func verifyUpdatePublisher(file *os.File) error {
	var dir [syscall.MAX_PATH]uint16
	n, _, err := syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&dir[0])), uintptr(len(dir)))
	if n == 0 || n >= uintptr(len(dir)) {
		return fmt.Errorf("locate Windows trust services: %w", err)
	}
	dll, err := syscall.LoadDLL(filepath.Join(syscall.UTF16ToString(dir[:n]), "wintrust.dll"))
	if err != nil {
		return err
	}
	defer dll.Release()
	verify, err := dll.FindProc("WinVerifyTrust")
	if err != nil {
		return err
	}
	stateData, err := dll.FindProc("WTHelperProvDataFromStateData")
	if err != nil {
		return err
	}
	getSigner, err := dll.FindProc("WTHelperGetProvSignerFromChain")
	if err != nil {
		return err
	}
	getCert, err := dll.FindProc("WTHelperGetProvCertFromChain")
	if err != nil {
		return err
	}
	name, err := syscall.UTF16PtrFromString(file.Name())
	if err != nil {
		return err
	}
	// WINTRUST_ACTION_GENERIC_VERIFY_V2, UI_NONE, REVOKE_WHOLECHAIN,
	// CHOICE_FILE, STATEACTION_VERIFY, REVOCATION_CHECK_CHAIN_EXCLUDE_ROOT.
	policy := syscall.GUID{Data1: 0x00aac56b, Data2: 0xcd44, Data3: 0x11d0, Data4: [8]byte{0x8c, 0xc2, 0x00, 0xc0, 0x4f, 0xc2, 0x95, 0xee}}
	info := updateTrustFile{size: uint32(unsafe.Sizeof(updateTrustFile{})), path: name, handle: file.Fd()}
	const checkRevocation, revocationFlags, noRevocationFlags = 1, 0x80, 0x10
	data := updateTrustData{size: uint32(unsafe.Sizeof(updateTrustData{})), ui: 2, revocation: checkRevocation, choice: 1, file: &info, action: 1, flags: revocationFlags}
	run := func() uintptr {
		result, _, _ := verify.Call(^uintptr(0), uintptr(unsafe.Pointer(&policy)), uintptr(unsafe.Pointer(&data)))
		return result
	}
	defer func() {
		data.action = 2 // WTD_STATEACTION_CLOSE
		run()
		runtime.KeepAlive(file)
	}()
	result := uint32(run())
	if updateRevocationUnavailable(result) && !strictSecurity.Load() {
		// The list of withdrawn certificates could not be read, which many
		// server networks block. The publisher is still checked (rule 372).
		data.action = 2
		run()
		data.state, data.action, data.revocation, data.flags = 0, 1, 0, noRevocationFlags
		result = uint32(run())
	}
	if result != 0 {
		return updateTrustError(result)
	}
	provider, _, _ := stateData.Call(data.state)
	if provider == 0 {
		return errors.New("Windows did not return the update signature")
	}
	signer, _, _ := getSigner.Call(provider, 0, 0, 0)
	if signer == 0 {
		return errors.New("Windows did not identify the update signer")
	}
	chain := (*updateSigner)(updateTrustPointer(signer))
	if chain.size < uint32(unsafe.Sizeof(*chain)) || chain.count < 2 || chain.count > 32 {
		return errors.New("missing or invalid update certificate chain")
	}
	cert := func(index uint32) []byte {
		ptr, _, _ := getCert.Call(signer, uintptr(index))
		if ptr == 0 {
			return nil
		}
		entry := (*updateProviderCert)(updateTrustPointer(ptr))
		if entry.size < uint32(unsafe.Sizeof(*entry)) || entry.cert == nil || entry.cert.EncodedCert == nil || entry.cert.Length > 1<<20 {
			return nil
		}
		return unsafe.Slice(entry.cert.EncodedCert, entry.cert.Length)
	}
	return checkUpdatePublisherChain(cert(0), cert(chain.count-1))
}
