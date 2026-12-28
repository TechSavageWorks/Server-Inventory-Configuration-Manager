package main

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestWebViewDownloadStaysOnMicrosoft(t *testing.T) {
	for raw, want := range map[string]bool{
		webViewBootstrapperURL: true,
		"https://msedge.sf.dl.delivery.mp.microsoft.com/filestreamingservice/files/x/MicrosoftEdgeWebview2Setup.exe": true,
		"http://go.microsoft.com/fwlink/p/?LinkId=2124703":                                                           false,
		"https://go.microsoft.com:8443/x":                                                                            false,
		"https://user@go.microsoft.com/x":                                                                            false,
		"https://microsoft.com.example.net/x":                                                                        false,
		"https://evilmicrosoft.com/x":                                                                                false,
		"https://example.com/MicrosoftEdgeWebview2Setup.exe":                                                         false,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := webViewDownloadHostAllowed(u); got != want {
			t.Errorf("%s: allowed=%v, want %v", raw, got, want)
		}
	}
	if webViewDownloadHostAllowed(nil) {
		t.Error("a missing address was allowed")
	}
}

func TestWebViewInstallerNamesAndSigner(t *testing.T) {
	for name, want := range map[string]bool{
		"MicrosoftEdgeWebview2Setup.exe":                    true,
		`C:\x\MicrosoftEdgeWebView2RuntimeInstallerX64.exe`: true,
		"MicrosoftEdgeWebView2.msi":                         false,
		"setup.exe":                                         false,
	} {
		if webViewInstallerFileName(name) != want {
			t.Errorf("%s: want %v", name, want)
		}
	}
	if !webViewSignerAllowed("Microsoft Corporation") || webViewSignerAllowed("Microsoft Corporation Fake Ltd") || webViewSignerAllowed("") {
		t.Error("only Microsoft Corporation may sign the installer")
	}
}

func TestWebViewSetupTextsArePlain(t *testing.T) {
	prompt := webViewSetupPrompt("the Microsoft Edge WebView2 Runtime is not installed", "")
	for _, want := range []string{"Yes: download it from Microsoft", "No: choose a WebView2 installer", "Cancel: close", "Details: the Microsoft Edge WebView2 Runtime is not installed."} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	if !strings.Contains(webViewSetupPrompt("x", `C:\Tools\MicrosoftEdgeWebview2Setup.exe`), `Yes: install it from C:\Tools\MicrosoftEdgeWebview2Setup.exe`) {
		t.Error("an installer beside the application is not offered")
	}
	failed := webViewSetupFailedText("the download from Microsoft failed", errors.New("no route"))
	if !strings.Contains(failed, webViewStandaloneURL) || !strings.Contains(failed, "What to do") {
		t.Errorf("failure text does not say what to do: %s", failed)
	}
	last := webViewNoWindowText("Edge was not found\r\non this server", "not installed")
	if strings.Contains(last, "found\r\non") || !strings.Contains(last, "--agent-install") || !strings.Contains(last, "What to do") {
		t.Errorf("last message: %s", last)
	}
}
