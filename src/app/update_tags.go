package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// A program whose releases are not the repository's latest release finds its
// newest one by its tags: GitHub lists the tags that start with its prefix,
// and the newest one's own manifest says the rest. That manifest passes the
// same checks as any other.

const maximumTagListBytes = 4 * 1024 * 1024

// newestTag picks the highest stable version among the listed tags.
func newestTag(data []byte, prefix string) (string, error) {
	var refs []struct {
		Ref string `json:"ref"`
	}
	if err := json.Unmarshal(data, &refs); err != nil {
		return "", fmt.Errorf("GitHub's list of versions could not be read: %w", err)
	}
	best := ""
	for _, r := range refs {
		version := strings.TrimPrefix(r.Ref, "refs/tags/"+prefix)
		if version == r.Ref || isTestVersion(version) {
			continue
		}
		if _, err := parseVersion(version); err != nil {
			continue
		}
		if best != "" {
			if cmp, err := compareVersions(best, version); err != nil || cmp >= 0 {
				continue
			}
		}
		best = version
	}
	if best == "" {
		return "", errors.New("no released version was found")
	}
	return prefix + best, nil
}

// checkTags asks for the newest release. etag makes the question
// conditional; a cached manifest of the version GitHub names is used again.
func checkTags(client *http.Client, listURL, installed, etag string, cached *updateManifest) (*updateManifest, string, time.Duration, error) {
	request, err := freshRequest(listURL, "application/vnd.github+json", installed)
	if err != nil {
		return nil, "", 0, err
	}
	if cached != nil && validateManifest(cached) != nil {
		cached = nil
	}
	if etag != "" && cached != nil {
		request.Header.Set("If-None-Match", etag)
	}
	// This question goes to api.github.com, which no download may use. Its
	// answer names versions only; a moved repository redirects there again.
	ask := *client
	ask.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 4 || next.URL.Scheme != "https" || !strings.EqualFold(next.URL.Host, releasesAPIHost) {
			return errors.New("the list of versions was redirected to an untrusted address")
		}
		return nil
	}
	response, err := ask.Do(request)
	if err != nil {
		return nil, "", 0, err
	}
	defer response.Body.Close()
	retry := serverRetryDelay(response)
	if response.StatusCode == http.StatusNotModified && etag != "" && cached != nil {
		return cached, etag, 0, nil
	}
	if response.StatusCode != http.StatusOK {
		return nil, "", retry, fmt.Errorf("GitHub's list of versions returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maximumTagListBytes+1))
	if err != nil {
		return nil, "", 0, err
	}
	if len(data) > maximumTagListBytes {
		return nil, "", 0, errors.New("GitHub's list of versions exceeds 4 MiB")
	}
	tag, err := newestTag(data, releaseTagPrefix)
	if err != nil {
		return nil, "", 0, err
	}
	if cached != nil && releaseTagPrefix+cached.Version == tag {
		return cached, response.Header.Get("ETag"), 0, nil
	}
	manifest, err := fetchVersionedManifest(client, tag, installed)
	if err != nil {
		return nil, "", 0, err
	}
	return manifest, response.Header.Get("ETag"), 0, nil
}
