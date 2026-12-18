package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// freshFeed is an httptest server standing in for github.com, the release
// download host and api.github.com (rule 304). The client keeps the real
// redirect checks; its transport sends every request to the server with the
// original host in the Host header.
type freshFeed struct {
	t        *testing.T
	server   *httptest.Server
	mu       sync.Mutex
	requests []*http.Request
	handle   func(w http.ResponseWriter, r *http.Request)
}

func newFreshFeed(t *testing.T, handle func(w http.ResponseWriter, r *http.Request)) (*freshFeed, *http.Client) {
	t.Helper()
	f := &freshFeed{t: t, handle: handle}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Clone(r.Context()))
		f.mu.Unlock()
		f.handle(w, r)
	}))
	t.Cleanup(f.server.Close)
	target, _ := url.Parse(f.server.URL)
	base := http.DefaultTransport.(*http.Transport).Clone()
	client := newUpdateHTTPClient()
	client.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		out := r.Clone(r.Context())
		out.URL.Scheme, out.URL.Host = "http", target.Host
		out.Host = r.URL.Host
		return base.RoundTrip(out)
	})
	return f, client
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (f *freshFeed) seen() []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*http.Request(nil), f.requests...)
}

func freshTestManifest(version string) updateManifest {
	return updateManifest{SchemaVersion: 1, AppID: applicationID, Version: version,
		ReleaseURL: repositoryURL + "/releases/tag/v" + version,
		Asset: updateAsset{Name: stableExecutableName, URL: repositoryURL + "/releases/download/v" + version + "/" + stableExecutableName,
			SHA256: strings.Repeat("a", 64), Size: 2048}}
}

func writeJSONBody(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

const feedPath = "/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest/download/update-manifest.json"
const apiPath = "/repos/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest"

func releasePath(version string) string {
	return "/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/download/v" + version + "/update-manifest.json"
}

func latestRelease(version string) map[string]interface{} {
	return map[string]interface{}{"tag_name": "v" + version, "draft": false, "prerelease": false,
		"assets": []map[string]string{{"name": stableExecutableName}, {"name": "update-manifest.json"}}}
}

// The 2026-12-16 field bug: the feed still names the installed 3.6.4 (a
// cached redirect) while 3.6.5 is the latest release. A manual check reads
// 3.6.5's own manifest, validated, and sends no ETag and no-cache headers.
func TestManualCheckFindsANewerReleaseWhenTheFeedIsStale(t *testing.T) {
	feed, client := newFreshFeed(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Host == "github.com" && r.URL.Path == feedPath:
			// Like GitHub: a redirect to the asset host.
			http.Redirect(w, r, "https://release-assets.githubusercontent.com/github-production-release-asset/1/old-update-manifest.json", http.StatusFound)
		case r.Host == "release-assets.githubusercontent.com":
			w.Header().Set("ETag", `"old"`)
			writeJSONBody(w, freshTestManifest("3.6.4"))
		case r.Host == "api.github.com" && r.URL.Path == apiPath:
			writeJSONBody(w, latestRelease("3.6.5"))
		case r.Host == "github.com" && r.URL.Path == releasePath("3.6.5"):
			writeJSONBody(w, freshTestManifest("3.6.5"))
		default:
			t.Errorf("unexpected request %s %s", r.Host, r.URL)
			http.NotFound(w, r)
		}
	})
	stale := freshTestManifest("3.6.4")
	result, err := manualStableCheck(client, "3.6.4", &stale, time.Time{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !result.FromRelease || result.Manifest == nil || result.Manifest.Version != "3.6.5" || result.Feed.Version != "3.6.4" || result.FeedETag != `"old"` || !result.confirmed() {
		t.Fatalf("the newer release was not used: %+v", result)
	}
	if choice := chooseUpdate("3.6.4", updateChannelStable, result.Manifest, nil); !choice.Offer || choice.Manifest.Version != "3.6.5" {
		t.Fatalf("3.6.5 was not offered: %+v", choice)
	}
	for _, r := range feed.seen() {
		if r.Header.Get("If-None-Match") != "" {
			t.Errorf("%s%s sent an ETag on a manual check", r.Host, r.URL.Path)
		}
		if r.Header.Get("Cache-Control") != "no-cache" || r.Header.Get("Pragma") != "no-cache" {
			t.Errorf("%s%s did not ask caches to revalidate", r.Host, r.URL.Path)
		}
	}
	if n := len(feed.seen()); n != 4 {
		t.Fatalf("%d requests, want feed, redirect target, API and release manifest", n)
	}
}

// The feed already names a newer build: the API is not asked.
func TestManualCheckDoesNotAskTheAPIWhenTheFeedIsNewer(t *testing.T) {
	_, client := newFreshFeed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "api.github.com" {
			t.Error("the releases API was asked although the feed named a newer build")
		}
		writeJSONBody(w, freshTestManifest("3.6.5"))
	})
	result, err := manualStableCheck(client, "3.6.4", nil, time.Time{}, time.Now())
	if err != nil || result.Manifest.Version != "3.6.5" || result.FromRelease || result.APIAsked {
		t.Fatalf("%+v %v", result, err)
	}
}

// Up to date: both agree, and the message says so with nothing hidden.
func TestManualCheckUpToDateWhenFeedAndAPIAgree(t *testing.T) {
	_, client := newFreshFeed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "api.github.com" {
			writeJSONBody(w, latestRelease("3.6.5"))
			return
		}
		writeJSONBody(w, freshTestManifest("3.6.5"))
	})
	result, err := manualStableCheck(client, "3.6.5", nil, time.Time{}, time.Now())
	if err != nil || !result.APIAsked || result.FromRelease || result.APIErr != nil {
		t.Fatalf("%+v %v", result, err)
	}
	if msg := manualCheckMessage("3.6.5", result); msg != "Installed 3.6.5. Checked just now: 3.6.5 is the newest." {
		t.Fatalf("message %q", msg)
	}
}

// A 304 to a manual press (no If-None-Match was sent, so a cache answered)
// is never trusted alone: the API decides, and without it the check fails.
func TestManualCheck304IsNotTrustedAlone(t *testing.T) {
	saved := freshTestManifest("3.6.4")
	apiUp := true
	_, client := newFreshFeed(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Host == "github.com" && r.URL.Path == feedPath:
			w.WriteHeader(http.StatusNotModified)
		case r.Host == "api.github.com":
			if !apiUp {
				w.Header().Set("Retry-After", "600")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			writeJSONBody(w, latestRelease("3.6.5"))
		case r.URL.Path == releasePath("3.6.5"):
			writeJSONBody(w, freshTestManifest("3.6.5"))
		default:
			t.Errorf("unexpected request %s %s", r.Host, r.URL)
		}
	})
	result, err := manualStableCheck(client, "3.6.4", &saved, time.Time{}, time.Now())
	if err != nil || !result.FeedCached || !result.FromRelease || result.Manifest.Version != "3.6.5" || !result.confirmed() {
		t.Fatalf("a 304 hid the newer release: %+v %v", result, err)
	}
	apiUp = false
	result, err = manualStableCheck(client, "3.6.4", &saved, time.Time{}, time.Now())
	if err != nil || result.confirmed() || result.APIRetry < 599*time.Second {
		t.Fatalf("a cached answer alone counted as fresh: %+v %v", result, err)
	}
	if _, err := manualStableCheck(client, "3.6.4", nil, time.Time{}, time.Now()); err == nil {
		t.Fatal("a 304 with nothing saved was accepted")
	}
}

// A rate-limited API: the feed's fresh answer stands, the message says the
// API could not be asked, the reset is honoured, and a saved backoff means
// the API is not asked at all.
func TestManualCheckRateLimitedAPIFallsBackToTheFeed(t *testing.T) {
	var apiCalls int
	reset := time.Now().Add(20 * time.Minute)
	_, client := newFreshFeed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "api.github.com" {
			apiCalls++
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		writeJSONBody(w, freshTestManifest("3.6.4"))
	})
	result, err := manualStableCheck(client, "3.6.4", nil, time.Time{}, time.Now())
	if err != nil || result.APIAsked || result.APIErr == nil || result.APIRetry < 19*time.Minute || result.Manifest.Version != "3.6.4" || !result.confirmed() {
		t.Fatalf("%+v %v", result, err)
	}
	if msg := manualCheckMessage("3.6.4", result); !strings.Contains(msg, "3.6.4 is the newest") || !strings.Contains(msg, "could not be asked") {
		t.Fatalf("message %q", msg)
	}
	result, err = manualStableCheck(client, "3.6.4", nil, time.Now().Add(result.APIRetry), time.Now())
	if err != nil || apiCalls != 1 || result.APIErr == nil {
		t.Fatalf("the saved backoff was not honoured: calls=%d %+v %v", apiCalls, result, err)
	}
	// Any other failure still waits at least releaseAPIFailureWait.
	_, client = newFreshFeed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "api.github.com" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		writeJSONBody(w, freshTestManifest("3.6.4"))
	})
	result, _ = manualStableCheck(client, "3.6.4", nil, time.Time{}, time.Now())
	if result.APIRetry < releaseAPIFailureWait || result.APIErr == nil {
		t.Fatalf("%+v", result)
	}
}

// A newer tag whose manifest is not uploaded yet, or that does not match
// its release, is never offered.
func TestManualCheckNeverOffersAnUnverifiedRelease(t *testing.T) {
	for name, serve := range map[string]func(w http.ResponseWriter){
		"not uploaded":  func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) },
		"wrong version": func(w http.ResponseWriter) { writeJSONBody(w, freshTestManifest("3.6.6")) },
		"other repo": func(w http.ResponseWriter) {
			m := freshTestManifest("3.6.5")
			m.Asset.URL = "https://github.com/evil/Server-Inventory-Configuration-Manager/releases/download/v3.6.5/" + stableExecutableName
			writeJSONBody(w, m)
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, client := newFreshFeed(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Host == "api.github.com":
					writeJSONBody(w, latestRelease("3.6.5"))
				case r.URL.Path == releasePath("3.6.5"):
					serve(w)
				default:
					writeJSONBody(w, freshTestManifest("3.6.4"))
				}
			})
			result, err := manualStableCheck(client, "3.6.4", nil, time.Time{}, time.Now())
			if err != nil || result.FromRelease || result.Manifest.Version != "3.6.4" || result.APIErr == nil || !strings.Contains(result.APIErr.Error(), "3.6.5") {
				t.Fatalf("%+v %v", result, err)
			}
		})
	}
	// A release without its manifest asset yet, a draft, a prerelease and a
	// test tag name nothing.
	for _, body := range []string{
		`{"tag_name":"v3.6.5","assets":[{"name":"Server-Inventory-Configuration-Manager.exe"}]}`,
		`{"tag_name":"v3.6.5","draft":true,"assets":[{"name":"update-manifest.json"}]}`,
		`{"tag_name":"v3.6.5","prerelease":true,"assets":[{"name":"update-manifest.json"}]}`,
		`{"tag_name":"v3.6.5-test.1","assets":[{"name":"update-manifest.json"}]}`,
		`{"tag_name":"latest","assets":[{"name":"update-manifest.json"}]}`,
	} {
		if tag, err := pickLatestStableTag([]byte(body)); err != nil || tag != "" {
			t.Fatalf("%s gave %q %v", body, tag, err)
		}
	}
	if tag, err := pickLatestStableTag([]byte("\xef\xbb\xbf" + `{"tag_name":"v3.6.5","assets":[{"name":"update-manifest.json"}]}`)); err != nil || tag != "v3.6.5" {
		t.Fatalf("%q %v", tag, err)
	}
}

// Rule 8: the versioned manifest address is accepted for this repository
// and exact stable version only; the redirect checks allow the API only for
// the latest-release question.
func TestVersionedManifestURLValidation(t *testing.T) {
	if got := versionedManifestURL("v3.6.5"); got != "https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/download/v3.6.5/update-manifest.json" {
		t.Fatalf("versioned URL %s", got)
	}
	for raw, want := range map[string]bool{
		"https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/download/v3.6.5/update-manifest.json":   true,
		"https://github.com/TechSavage1989/Server-Inventory-Configuration-Manager/releases/download/v3.6.5/update-manifest.json":    true,
		"https://github.com/evil/Server-Inventory-Configuration-Manager/releases/download/v3.6.5/update-manifest.json":              false,
		"https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/download/v3.6.4/update-manifest.json":   false,
		"https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/download/v3.6.5/other.json":             false,
		"http://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/download/v3.6.5/update-manifest.json":    false,
		"https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/download/v3.6.5/update-manifest.json?x": false,
	} {
		if err := validateVersionedManifestURL(raw, "3.6.5"); (err == nil) != want {
			t.Errorf("%s: %v, want allowed=%v", raw, err, want)
		}
	}
	if validateVersionedManifestURL(versionedManifestURL("v3.6.5-test.1"), "3.6.5-test.1") == nil {
		t.Error("a test build's manifest was accepted as a stable release")
	}
	check := newUpdateHTTPClient().CheckRedirect
	get := func(raw string) *http.Request {
		req, _ := http.NewRequest(http.MethodGet, raw, nil)
		return req
	}
	api := []*http.Request{get(latestReleaseAPIURL)}
	feed := []*http.Request{get(updateFeedURL)}
	for _, c := range []struct {
		via  []*http.Request
		to   string
		want bool
	}{
		{api, "https://api.github.com/repositories/123456789/releases/latest", true},
		{api, "https://api.github.com/repos/TechSavage1989/Server-Inventory-Configuration-Manager/releases/latest", true},
		{api, "https://api.github.com/repos/evil/Server-Inventory-Configuration-Manager/releases/latest", false},
		{api, "https://api.github.com/repositories/123456789/releases/assets/1", false},
		{api, "https://api.github.com/repositories/123456789/releases/latest?x=1", false},
		{feed, "https://api.github.com/repositories/123456789/releases/latest", false},
		{nil, "https://api.github.com/repos/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest", false},
		{feed, versionedManifestURL("v3.6.5"), true},
	} {
		if err := check(get(c.to), c.via); (err == nil) != c.want {
			t.Errorf("redirect to %s: %v, want allowed=%v", c.to, err, c.want)
		}
	}
}

// Automatic checks keep a confirmed newer release while the feed is stale,
// for confirmedReleaseGrace only, and forget it once the feed catches up.
func TestConfirmedReleaseSurvivesAStaleFeedBriefly(t *testing.T) {
	now := time.Now().UTC()
	old, newer := freshTestManifest("3.6.4"), freshTestManifest("3.6.5")
	stamp := now.Add(-5 * time.Minute).Format(time.RFC3339)
	if use, keep := preferConfirmedRelease(&old, &newer, stamp, now); use != &newer || !keep {
		t.Fatal("a confirmed release was taken back by a stale feed")
	}
	if use, keep := preferConfirmedRelease(&newer, &newer, stamp, now); use != &newer || keep {
		t.Fatal("the confirmed release was kept after the feed caught up")
	}
	expired := now.Add(-confirmedReleaseGrace - time.Minute).Format(time.RFC3339)
	if use, keep := preferConfirmedRelease(&old, &newer, expired, now); use != &old || keep {
		t.Fatal("an expired confirmation was still used")
	}
	if use, keep := preferConfirmedRelease(&old, nil, "", now); use != &old || keep {
		t.Fatal("nothing confirmed changed the feed's answer")
	}
	bad := freshTestManifest("3.6.5")
	bad.AppID = "other"
	if use, _ := preferConfirmedRelease(&old, &bad, stamp, now); use != &old {
		t.Fatal("an invalid saved release was used")
	}
}
