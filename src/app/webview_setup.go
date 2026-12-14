package main

import (
	"net/url"
	"strings"
)

// When neither a private Edge/Chrome guest window nor the built-in WebView2
// window can open (Windows Server 2016 and 2019 ship without Edge, and a fresh
// server has no WebView2 Runtime), the application offers to install
// Microsoft's WebView2 Runtime instead of stopping. Only an installer that
// carries a valid Microsoft Corporation Authenticode signature is ever run, and
// only after the operator says yes. The download comes from Microsoft's own
// link, over HTTPS, and every redirect must stay on microsoft.com.

const (
	// Microsoft's Evergreen bootstrapper for the WebView2 Runtime (about 2 MB;
	// it downloads the rest from Microsoft).
	webViewBootstrapperURL = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"
	// Microsoft's Evergreen standalone installer (x64), named to the operator
	// for a server with no internet access.
	webViewStandaloneURL = "https://go.microsoft.com/fwlink/?linkid=2124701"
	webViewSignerOrg     = "Microsoft Corporation"
	// A bootstrapper is about 2 MB; anything near this size is not one.
	webViewDownloadLimit = 32 << 20
	// The standalone installer is about 180 MB.
	webViewInstallerLimit = 600 << 20
)

// webViewDownloadHostAllowed accepts only HTTPS addresses on microsoft.com
// (the link and Microsoft's download servers it redirects to), with no user
// information and the default port.
func webViewDownloadHostAllowed(u *url.URL) bool {
	if u == nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "microsoft.com" || strings.HasSuffix(host, ".microsoft.com")
}

// webViewInstallerFileName recognises Microsoft's WebView2 installer names
// (MicrosoftEdgeWebview2Setup.exe, MicrosoftEdgeWebView2RuntimeInstallerX64.exe),
// so an installer copied beside the application is offered first.
func webViewInstallerFileName(name string) bool {
	lower := strings.ToLower(name[strings.LastIndexAny(name, `\/`)+1:])
	return strings.HasPrefix(lower, "microsoftedgewebview2") && strings.HasSuffix(lower, ".exe")
}

// webViewSignerAllowed accepts only Microsoft's own signature.
func webViewSignerAllowed(organisation string) bool {
	return strings.TrimSpace(organisation) == webViewSignerOrg
}

// webViewSetupPrompt is the question asked when nothing can show the
// interface. found is an installer beside the application, or "".
func webViewSetupPrompt(reason, found string) string {
	var b strings.Builder
	b.WriteString("This server has nothing that can show the application's window: no Microsoft Edge, no Google Chrome and no Microsoft WebView2 Runtime.\r\n\r\n")
	b.WriteString("The fix is to install the Microsoft WebView2 Runtime. It is Microsoft's own signed component, needs no restart, and nothing else on the server changes.\r\n\r\n")
	if found != "" {
		b.WriteString("Yes: install it from " + found + ".\r\n")
	} else {
		b.WriteString("Yes: download it from Microsoft (about 2 MB, then it fetches the rest) and install it.\r\n")
	}
	b.WriteString("No: choose a WebView2 installer you copied here (for a server with no internet).\r\n")
	b.WriteString("Cancel: close.\r\n\r\n")
	b.WriteString("Details: " + reason + ".")
	return b.String()
}

// webViewSetupFailedText says what went wrong with an install and what to do.
func webViewSetupFailedText(step string, err error) string {
	return "The WebView2 Runtime was not installed: " + step + " (" + err.Error() + ").\r\n\r\n" +
		"What to do: on a computer with internet access, download Microsoft's standalone installer from " + webViewStandaloneURL +
		", copy it next to this application, then choose No and pick that file. Choose Retry to try again, or Cancel to close."
}

// webViewNoWindowText is the last message when the interface cannot open and
// installing WebView2 was not chosen or did not help.
func webViewNoWindowText(browserErr, hostErr string) string {
	return "The application's window could not open.\r\n\r\n" +
		"What to do: install the Microsoft WebView2 Runtime (" + webViewStandaloneURL + ") or Microsoft Edge, then start the application again. " +
		"Parts that need no window still work: --agent-install runs the replication agent, and --receiver receives disks.\r\n\r\n" +
		"Details:\r\nGuest browser window: " + strings.ReplaceAll(browserErr, "\r\n", " ") + "\r\nBuilt-in window: " + hostErr + "."
}
