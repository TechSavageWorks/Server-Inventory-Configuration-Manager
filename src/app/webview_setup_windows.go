//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	mbYesNoCancel     = 0x00000003
	mbRetryCancel     = 0x00000005
	mbIconQuestion    = 0x00000020
	mbIconWarning     = 0x00000030
	idCancel          = 2
	idRetry           = 4
	idYes             = 6
	idNo              = 7
	webViewInstallFor = 20 * time.Minute
	webViewFileFilter = "WebView2 installer (MicrosoftEdgeWebView2*.exe)\x00MicrosoftEdgeWebView2*.exe\x00Programs (*.exe)\x00*.exe\x00\x00"
)

// offerWebViewSetup asks whether to install the WebView2 Runtime and does it
// when the operator says yes. It returns true once the runtime is installed,
// and cancelled when the operator chose to close.
func offerWebViewSetup(a *application, reason string) (installed, cancelled bool) {
	workDir := filepath.Join(a.update.appDataRoot, "Runtime", "WebView2-Setup")
	for {
		if a.isClosing() {
			return false, true
		}
		found := webViewInstallerBesideApp()
		answer := messageBox(webViewSetupPrompt(reason, found), windowName, mbYesNoCancel|mbIconQuestion)
		var installer string
		var step string
		var err error
		switch answer {
		case idYes:
			if found != "" {
				installer = found
			} else {
				step = "the download from Microsoft failed"
				installer, err = downloadWebViewBootstrapper(workDir)
			}
		case idNo:
			step = "no installer was chosen"
			var ok bool
			installer, ok, err = chooseFile("Choose the Microsoft WebView2 Runtime installer", webViewFileFilter, executableFolder())
			if err == nil && !ok {
				continue
			}
		default:
			return false, true
		}
		if err == nil {
			step = "the installer did not finish"
			err = runWebViewInstaller(a, installer)
		}
		if installer != "" && strings.HasPrefix(strings.ToLower(installer), strings.ToLower(workDir)) {
			_ = os.RemoveAll(workDir)
		}
		if err == nil {
			if left := webViewRuntimeUnavailable(); left != "" {
				step, err = "Windows still reports it missing after the installer finished", errors.New(left)
			}
		}
		if err == nil {
			a.logUpdate("Installed the Microsoft WebView2 Runtime from %s", installer)
			return true, false
		}
		a.logUpdate("WebView2 Runtime not installed: %s: %v", step, err)
		if messageBox(webViewSetupFailedText(step, err), windowName, mbRetryCancel|mbIconWarning) != idRetry {
			return false, true
		}
	}
}

func executableFolder() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return ""
}

// webViewInstallerBesideApp returns a WebView2 installer in the application's
// own folder, if one was copied there.
func webViewInstallerBesideApp() string {
	dir := executableFolder()
	if dir == "" {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && webViewInstallerFileName(entry.Name()) {
			return filepath.Join(dir, entry.Name())
		}
	}
	return ""
}

// downloadWebViewBootstrapper fetches Microsoft's bootstrapper into a fresh
// folder of the application's own and returns its path.
func downloadWebViewBootstrapper(workDir string) (string, error) {
	_ = os.RemoveAll(workDir)
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return "", err
	}
	client := &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 8 {
				return errors.New("too many redirects")
			}
			if !webViewDownloadHostAllowed(req.URL) {
				return fmt.Errorf("Microsoft's link led to %s, which is not a Microsoft download address", req.URL.Host)
			}
			return nil
		},
	}
	response, err := client.Get(webViewBootstrapperURL)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Microsoft answered %s", response.Status)
	}
	if !webViewDownloadHostAllowed(response.Request.URL) {
		return "", fmt.Errorf("the download came from %s, which is not a Microsoft download address", response.Request.URL.Host)
	}
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	path := filepath.Join(workDir, "MicrosoftEdgeWebview2Setup-"+hex.EncodeToString(suffix)+".exe")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	written, copyErr := io.Copy(file, io.LimitReader(response.Body, webViewDownloadLimit+1))
	closeErr := file.Close()
	if copyErr == nil && written > webViewDownloadLimit {
		copyErr = errors.New("the file is larger than Microsoft's installer")
	}
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		_ = os.Remove(path)
		return "", copyErr
	}
	return path, nil
}

// webViewInstallerSigner checks the installer's Authenticode signature (from
// its own bytes, then with Windows) and returns the signer's organisation.
func webViewInstallerSigner(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > webViewInstallerLimit {
		return "", errors.New("it is not a WebView2 installer")
	}
	return vddkFileSigner(path)
}

// runWebViewInstaller runs a Microsoft-signed WebView2 installer with its own
// progress window and waits for it.
func runWebViewInstaller(a *application, path string) error {
	signer, err := webViewInstallerSigner(path)
	if err != nil {
		return fmt.Errorf("its signature could not be checked: %v", err)
	}
	if !webViewSignerAllowed(signer) {
		return fmt.Errorf("it is signed by %q, not by Microsoft", signer)
	}
	a.logUpdate("Running the WebView2 Runtime installer %s (signed by %s)", path, signer)
	ctx, cancel := context.WithTimeout(context.Background(), webViewInstallFor)
	defer cancel()
	command := exec.CommandContext(ctx, path, "/install")
	command.Dir = filepath.Dir(path)
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("it did not finish within %d minutes", int(webViewInstallFor/time.Minute))
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Errorf("it ended with code 0x%X", uint32(exit.ExitCode()))
		}
		return err
	}
	return nil
}
