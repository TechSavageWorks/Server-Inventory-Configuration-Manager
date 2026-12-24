package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Manual "Check for updates" asks for a fresh answer (rule 304). Field bug
// 2026-12-16: two minutes after 3.6.5 was published, a 3.6.4 install said
// "Up to date" twice (39 seconds apart) while a direct fetch of the feed
// already named 3.6.5. The feed is GitHub's releases/latest redirect, which
// GitHub and intermediaries may answer from a cache for a short time after a
// release, and the check sent the cached ETag, so a stale or revalidated
// answer looked like a real one. A manual press therefore sends no ETag and
// asks every cache to revalidate (Cache-Control/Pragma: no-cache); when the
// feed's version is not newer than this build it also asks the releases API
// for the latest release's tag, and when that tag is newer reads the tag's
// own manifest (releases/download/vX.Y.Z/update-manifest.json), which then
// passes the same validation as the feed. Automatic checks keep the ETag,
// interval, cooldown and backoff behaviour (rule 6); nothing installs by
// itself (rule 7).
const (
	// latestReleaseAPIURL is GitHub's latest stable release (drafts and
	// prereleases are never named). Unauthenticated; asked only on a
	// manual press whose feed answer was not newer.
	latestReleaseAPIURL = "https://api.github.com/repos/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest"

	// manualUpdateDebounce only absorbs a double click: a manual press
	// otherwise always checks (single flight and server backoff still apply).
	manualUpdateDebounce = 3 * time.Second

	// releaseAPIFailureWait is the shortest pause after the releases API
	// failed or refused; a longer Retry-After or rate-limit reset wins.
	releaseAPIFailureWait = 2 * time.Minute

	// confirmedReleaseGrace is how long a release the API confirmed (newer
	// than the feed's answer) is still offered by automatic checks while the
	// feed keeps naming the older version.
	confirmedReleaseGrace = 30 * time.Minute

	maximumManifestBytes = 1024 * 1024
)

var latestReleaseAPIRepositoryIDPath = regexp.MustCompile(`^/repositories/[0-9]{1,20}/releases/latest$`)

// isLatestReleaseAPIURL reports whether u is the latest-release question on
// api.github.com for this repository under an accepted owner, or the
// /repositories/<id>/releases/latest address GitHub redirects a moved
// repository to. HTTPS on the default port, no credentials, query or
// fragment.
func isLatestReleaseAPIURL(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.RawQuery != "" {
		return false
	}
	if port := u.Port(); port != "" && port != "443" {
		return false
	}
	if !strings.EqualFold(u.Hostname(), releasesAPIHost) {
		return false
	}
	path := u.EscapedPath()
	if latestReleaseAPIRepositoryIDPath.MatchString(path) {
		return true
	}
	for _, owner := range repositoryOwners {
		if path == "/repos/"+owner+"/"+repositoryName+"/releases/latest" {
			return true
		}
	}
	return false
}

// versionedManifestURL is a stable release's own manifest address.
func versionedManifestURL(tag string) string {
	return repositoryURL + "/releases/download/" + tag + "/" + testManifestName
}

// validateVersionedManifestURL accepts exactly
// https://github.com/<accepted owner>/Server-Inventory-Configuration-Manager/releases/download/v<version>/update-manifest.json
// for a stable version, on the allowlisted release host.
func validateVersionedManifestURL(rawURL, version string) error {
	if _, err := parseVersion(version); err != nil || isTestVersion(version) {
		return fmt.Errorf("%q is not a stable version", version)
	}
	if _, ok := repositoryURLOwner(rawURL, "/releases/download/"+releaseTagPrefix+version+"/"+testManifestName); !ok {
		return errors.New("the release manifest address does not match the expected repository/version")
	}
	return validateHTTPSURL(rawURL)
}

// pickLatestStableTag reads the releases API's latest release. It gives ""
// (no error) when the release cannot be offered yet: a draft or prerelease,
// a test or unreadable tag, or no update-manifest.json asset (GitHub
// publishes the release before every asset is uploaded).
func pickLatestStableTag(data []byte) (string, error) {
	var release struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name string `json:"name"`
		} `json:"assets"`
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if err := json.Unmarshal(data, &release); err != nil {
		return "", fmt.Errorf("GitHub's latest release could not be read: %w", err)
	}
	if release.Draft || release.Prerelease || !strings.HasPrefix(release.TagName, "v") {
		return "", nil
	}
	version := strings.TrimPrefix(release.TagName, "v")
	if _, err := parseVersion(version); err != nil || isTestVersion(version) {
		return "", nil
	}
	for _, asset := range release.Assets {
		if asset.Name == testManifestName {
			return release.TagName, nil
		}
	}
	return "", nil
}

// freshRequest is a GET that no cache may answer without revalidating;
// installed is the version named in the User-Agent.
func freshRequest(rawURL, accept, installed string) (*http.Request, error) {
	request, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", accept)
	request.Header.Set("User-Agent", applicationID+"/"+installed)
	request.Header.Set("Cache-Control", "no-cache")
	request.Header.Set("Pragma", "no-cache")
	return request, nil
}

func readManifestBody(body io.Reader) (*updateManifest, error) {
	data, err := io.ReadAll(io.LimitReader(body, maximumManifestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maximumManifestBytes {
		return nil, errors.New("update manifest exceeds 1 MiB")
	}
	return decodeUpdateManifest(data)
}

// manualCheckResult is what a manual check found.
type manualCheckResult struct {
	Feed        *updateManifest // the latest-download feed's answer (validated)
	FeedETag    string          // its ETag, kept for automatic checks
	FeedCached  bool            // the feed answered 304 anyway: Feed is the saved answer
	Manifest    *updateManifest // the stable build to show: Feed, or the newer release's own manifest
	FromRelease bool            // Manifest came from the releases API's newer tag
	APIAsked    bool            // the releases API answered
	APITag      string          // its latest stable tag ("" when none can be offered yet)
	APIErr      error           // why the releases API was not asked or failed (non-fatal)
	APIRetry    time.Duration   // > 0: do not ask the releases API again before this has passed
	Retry       time.Duration   // the feed's own Retry-After / rate-limit reset
}

// confirmed reports whether the answer is fresh: the feed answered with
// content, or the releases API answered. A cached answer alone never means
// up to date (rule 6).
func (r manualCheckResult) confirmed() bool { return !r.FeedCached || r.APIAsked }

// manualStableCheck is a manual press's stable check. It returns an error
// only when no answer could be had from the feed (then nothing else is
// asked); a releases API failure is reported in APIErr/APIRetry. apiUntil is
// the saved releases API backoff (zero when none).
func manualStableCheck(client *http.Client, installed string, cached *updateManifest, apiUntil, now time.Time) (manualCheckResult, error) {
	var result manualCheckResult
	request, err := freshRequest(updateFeedURL, "application/json", installed)
	if err != nil {
		return result, err
	}
	response, err := client.Do(request)
	if err != nil {
		return result, err
	}
	result.Retry = serverRetryDelay(response)
	var feed *updateManifest
	switch response.StatusCode {
	case http.StatusOK:
		feed, err = readManifestBody(response.Body)
		result.FeedETag = response.Header.Get("ETag")
	case http.StatusNotModified:
		// No If-None-Match was sent, so a cache answered for GitHub. Use
		// the saved answer only as a starting point and ask the API.
		if err = validateManifest(cached); err == nil {
			feed = cached
			result.FeedCached = true
		} else {
			err = errors.New("the update feed answered \"not modified\" to a fresh check and no earlier answer is saved")
		}
	default:
		err = fmt.Errorf("update feed returned HTTP %d", response.StatusCode)
	}
	response.Body.Close()
	if err != nil {
		return result, err
	}
	if isTestVersion(feed.Version) {
		return result, errors.New("the stable update feed named a test build")
	}
	result.Feed, result.Manifest = feed, feed
	if cmp, err := compareVersions(installed, feed.Version); err == nil && cmp < 0 {
		return result, nil // the feed already names a newer build
	}
	if now.Before(apiUntil) {
		result.APIErr = fmt.Errorf("GitHub's release list asked to wait until %s", uiClockSec(apiUntil))
		return result, nil
	}
	tag, apiRetry, err := fetchLatestReleaseTag(client, installed)
	if err != nil {
		if apiRetry < releaseAPIFailureWait {
			apiRetry = releaseAPIFailureWait
		}
		result.APIErr, result.APIRetry = err, apiRetry
		return result, nil
	}
	result.APIAsked, result.APITag = true, tag
	if tag == "" {
		return result, nil
	}
	version := strings.TrimPrefix(tag, "v")
	if cmp, err := compareVersions(feed.Version, version); err != nil || cmp >= 0 {
		return result, nil
	}
	manifest, err := fetchVersionedManifest(client, tag, installed)
	if err != nil {
		result.APIErr = fmt.Errorf("version %s is published but its update details could not be read yet: %v", version, err)
		return result, nil
	}
	result.Manifest, result.FromRelease = manifest, true
	return result, nil
}

// fetchLatestReleaseTag asks the releases API for the latest stable tag.
// The returned delay is the server's Retry-After or rate-limit reset.
func fetchLatestReleaseTag(client *http.Client, installed string) (string, time.Duration, error) {
	request, err := freshRequest(latestReleaseAPIURL, "application/vnd.github+json", installed)
	if err != nil {
		return "", 0, err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", 0, err
	}
	defer response.Body.Close()
	retry := serverRetryDelay(response)
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", retry, nil // no stable release published
	case http.StatusForbidden, http.StatusTooManyRequests:
		return "", retry, fmt.Errorf("GitHub's release list is rate limited (HTTP %d)", response.StatusCode)
	default:
		return "", retry, fmt.Errorf("GitHub's release list returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 4*1024*1024+1))
	if err != nil {
		return "", retry, err
	}
	if len(data) > 4*1024*1024 {
		return "", retry, errors.New("GitHub's latest release exceeds 4 MiB")
	}
	tag, err := pickLatestStableTag(data)
	return tag, retry, err
}

// fetchVersionedManifest reads a stable tag's own manifest and checks that
// it describes that exact version.
func fetchVersionedManifest(client *http.Client, tag, installed string) (*updateManifest, error) {
	version := strings.TrimPrefix(tag, releaseTagPrefix)
	rawURL := versionedManifestURL(tag)
	if err := validateVersionedManifestURL(rawURL, version); err != nil {
		return nil, err
	}
	request, err := freshRequest(rawURL, "application/json", installed)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the release manifest returned HTTP %d", response.StatusCode)
	}
	manifest, err := readManifestBody(response.Body)
	if err != nil {
		return nil, err
	}
	if manifest.Version != version || isTestVersion(manifest.Version) {
		return nil, errors.New("the release manifest does not match its release")
	}
	return manifest, nil
}

// preferConfirmedRelease gives the release the API confirmed when it is
// newer than the feed's answer and was confirmed within
// confirmedReleaseGrace, so an automatic check soon after a manual one does
// not take the offer back while the feed is still stale. keep is false when
// the saved release should be forgotten (the feed caught up, it expired or
// it is not valid).
func preferConfirmedRelease(feed, release *updateManifest, confirmedUTC string, now time.Time) (use *updateManifest, keep bool) {
	if feed == nil || release == nil || validateManifest(release) != nil || isTestVersion(release.Version) {
		return feed, false
	}
	when, err := time.Parse(time.RFC3339, confirmedUTC)
	if err != nil || now.Sub(when) > confirmedReleaseGrace || when.After(now.Add(time.Minute)) {
		return feed, false
	}
	if cmp, err := compareVersions(feed.Version, release.Version); err != nil || cmp >= 0 {
		return feed, false
	}
	return release, true
}

// manualCheckMessage is the About text after a successful manual check that
// offers nothing: what is newest, and what could not be asked.
func manualCheckMessage(installed string, result manualCheckResult) string {
	message := fmt.Sprintf("Installed %s. Checked just now: %s is the newest.", installed, result.Manifest.Version)
	if cmp, err := compareVersions(installed, result.Manifest.Version); err == nil && cmp > 0 {
		message = fmt.Sprintf("Installed %s. Checked just now: the newest release is %s.", installed, result.Manifest.Version)
	}
	if result.APIErr != nil {
		message += " GitHub's release list could not be asked as well (" + result.APIErr.Error() + "), so this is the download feed's answer."
	}
	return message
}
