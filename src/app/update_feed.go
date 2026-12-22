package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The update feed, its validation and the HTTP client the updater uses. This
// file has no Windows build tag so its checks run in the Linux tests
// (update_feed_test.go); update.go drives it on Windows.
const (
	applicationID        = "Server-Inventory-Configuration-Manager"
	stableExecutableName = "Server-Inventory-Configuration-Manager.exe"
	updateFeedURL        = "https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest/download/update-manifest.json"
	// 128 MiB: the coming native Windows window makes the EXE about 70 MB
	// (this release is about 52 MB), so installs must accept it before a
	// release that carries it ships.
	maximumUpdateBytes int64 = 128 * 1024 * 1024
)

func isAllowedUpdateHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	allowed := []string{"github.com", "release-assets.githubusercontent.com", "github-releases.githubusercontent.com", "objects.githubusercontent.com"}
	for _, item := range allowed {
		if host == item {
			return true
		}
	}
	return false
}

func validateHTTPSURL(rawURL string) error {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if req.URL.Scheme != "https" || req.URL.User != nil || (req.URL.Port() != "" && req.URL.Port() != "443") || req.URL.Fragment != "" {
		return errors.New("update URLs must use HTTPS")
	}
	if !isAllowedUpdateHost(req.URL.Hostname()) {
		return fmt.Errorf("update host %q is not allowlisted", req.URL.Hostname())
	}
	return nil
}

func validateManifest(manifest *updateManifest) error {
	if manifest == nil {
		return errors.New("update manifest is empty")
	}
	if manifest.SchemaVersion != 1 {
		return fmt.Errorf("unsupported update manifest schema %d", manifest.SchemaVersion)
	}
	if manifest.AppID != applicationID {
		return fmt.Errorf("update manifest application identity %q does not match %q", manifest.AppID, applicationID)
	}
	if _, err := parseVersion(manifest.Version); err != nil {
		return err
	}
	if strings.TrimSpace(manifest.ReleaseURL) == "" {
		return errors.New("update manifest release URL is missing")
	}
	releaseOwner, ok := repositoryURLOwner(manifest.ReleaseURL, "/releases/tag/v"+manifest.Version)
	if !ok {
		return errors.New("release URL does not match the expected repository/version")
	}
	if err := validateHTTPSURL(manifest.ReleaseURL); err != nil {
		return fmt.Errorf("release URL validation failed: %w", err)
	}
	if manifest.Asset.Name != stableExecutableName {
		return fmt.Errorf("unexpected update asset %q", manifest.Asset.Name)
	}
	// Either accepted owner (repositoryOwners), but the same one as the
	// release URL: one manifest describes one release.
	if assetOwner, ok := repositoryURLOwner(manifest.Asset.URL, "/releases/download/v"+manifest.Version+"/"+stableExecutableName); !ok || assetOwner != releaseOwner {
		return errors.New("asset URL does not match the expected repository/version")
	}
	if err := validateHTTPSURL(manifest.Asset.URL); err != nil {
		return fmt.Errorf("asset URL validation failed: %w", err)
	}
	hash := strings.ToLower(strings.TrimSpace(manifest.Asset.SHA256))
	if len(hash) != 64 {
		return errors.New("update asset SHA-256 is invalid")
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return errors.New("update asset SHA-256 is invalid")
	}
	if manifest.Asset.Size <= 0 || manifest.Asset.Size > maximumUpdateBytes {
		return fmt.Errorf("update asset size %d is outside the allowed range", manifest.Asset.Size)
	}
	return nil
}

func newUpdateHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 8 {
				return errors.New("too many update redirects")
			}
			// The Test channel's release listing (api.github.com) may be
			// redirected only to the listing again: after the repository
			// moves, GitHub answers the old owner's address with a 301 to
			// /repositories/<id>/releases. api.github.com is never allowed
			// for any other request or path.
			if len(via) > 0 && isReleasesAPIURL(via[0].URL) && isReleasesAPIURL(req.URL) {
				return nil
			}
			// The same for a manual check's latest-release question
			// (latestReleaseAPIURL): only to the latest release again.
			if len(via) > 0 && isLatestReleaseAPIURL(via[0].URL) && isLatestReleaseAPIURL(req.URL) {
				return nil
			}
			if validateHTTPSURL(req.URL.String()) != nil {
				return fmt.Errorf("redirected to untrusted update URL %q", req.URL.String())
			}
			return nil
		},
	}
}

func parseRetryAfter(header string) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0
	}
	if seconds, err := strconv.ParseInt(header, 10, 64); err == nil && seconds > 0 && seconds < int64((1<<63-1)/time.Second) {
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(header); err == nil {
		if duration := time.Until(when); duration > 0 {
			return duration
		}
	}
	return 0
}

func decodeUpdateManifest(data []byte) (*updateManifest, error) {
	// v3.2.0's published manifest uses a UTF-8 BOM. Accept it without weakening JSON validation.
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	var parsed updateManifest
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}
	if err := validateManifest(&parsed); err != nil {
		return nil, err
	}
	return &parsed, nil
}

func serverRetryDelay(response *http.Response) time.Duration {
	retry := parseRetryAfter(response.Header.Get("Retry-After"))
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusForbidden {
		if seconds, err := strconv.ParseInt(response.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			if reset := time.Until(time.Unix(seconds, 0)); reset > retry {
				retry = reset
			}
		}
	}
	return retry
}
