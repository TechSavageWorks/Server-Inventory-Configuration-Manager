//go:build windows

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	updateCheckInterval  = 5 * time.Minute
	updateFocusInterval  = 2 * time.Minute
	updateParentExitWait = 3 * time.Minute
)

var binaryIdentityMarker = binaryIdentityPrefix + appVersion + "|"

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcess              = kernel32.NewProc("OpenProcess")
	procGetExitCodeProcess       = kernel32.NewProc("GetExitCodeProcess")
	procCloseHandle              = kernel32.NewProc("CloseHandle")
	procMoveFileExW              = kernel32.NewProc("MoveFileExW")
	procPostMessageWUpdate       = user32.NewProc("PostMessageW")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
)

const (
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259
	wmClose                        = 0x0010
	moveFileReplaceExisting        = 0x00000001
	moveFileWriteThrough           = 0x00000008
)

type updateCache struct {
	ETag            string          `json:"etag"`
	Manifest        *updateManifest `json:"manifest,omitempty"`
	FailureCount    int             `json:"failure_count"`
	BackoffUntilUTC string          `json:"backoff_until_utc,omitempty"`
	// ServerRetryUTC is the part of the wait that the server itself asked for.
	ServerRetryUTC string `json:"server_retry_utc,omitempty"`
	LastCheckedUTC string `json:"last_checked_utc,omitempty"`
	// Test channel: the releases listing's ETag, the newest test tag it named
	// and that tag's validated manifest.
	TestETag     string          `json:"test_etag,omitempty"`
	TestTag      string          `json:"test_tag,omitempty"`
	TestManifest *updateManifest `json:"test_manifest,omitempty"`
	// Manual checks (rule 304): a newer stable release the releases API
	// confirmed while the feed still named an older one, when, and how long
	// the releases API asked to be left alone. Older versions ignore these.
	ReleaseManifest           *updateManifest `json:"release_manifest,omitempty"`
	ReleaseConfirmedUTC       string          `json:"release_confirmed_utc,omitempty"`
	ReleaseAPIBackoffUntilUTC string          `json:"release_api_backoff_until_utc,omitempty"`
}

type updateStateResponse struct {
	// InstallBlocked says which running step keeps the update from
	// installing; it is empty when nothing does (rule 530).
	InstallBlocked   string   `json:"installBlocked,omitempty"`
	Status           string   `json:"status"`
	Title            string   `json:"title"`
	Message          string   `json:"message"`
	InstalledVersion string   `json:"installedVersion"`
	LatestVersion    string   `json:"latestVersion"`
	Available        bool     `json:"available"`
	Checking         bool     `json:"checking"`
	Downloading      bool     `json:"downloading"`
	Downloaded       bool     `json:"downloaded"`
	Progress         int      `json:"progress"`
	Notes            []string `json:"notes"`
	ReadMore         bool     `json:"readMore"`
	ReleaseURL       string   `json:"releaseUrl"`
	CanCheck         bool     `json:"canCheck"`
	CanDownload      bool     `json:"canDownload"`
	CanInstall       bool     `json:"canInstall"`
	LastCheckUnixMs  int64    `json:"lastCheckUnixMs"`
	Notice           string   `json:"notice,omitempty"`
	InstallFailed    bool     `json:"installFailed,omitempty"`
	Channel          string   `json:"channel"` // stable or test
	// TestChannelOffered is false while no test builds are offered: the
	// page then hides the Test option.
	TestChannelOffered bool   `json:"testChannelOffered"`
	TestVersion        string `json:"testVersion,omitempty"` // newest test build seen (Test channel)
	StableVersion      string `json:"stableVersion,omitempty"`
	ToStable           bool   `json:"toStable,omitempty"` // the offer returns a test build to stable
	// Network Toolkit-style updater (rule 332).
	Details           []string `json:"details,omitempty"`  // the release's other notes ("Also in this release")
	Phase             string   `json:"phase,omitempty"`    // download, verifying, ready
	Received          int64    `json:"received,omitempty"` // bytes downloaded so far
	Total             int64    `json:"total,omitempty"`    // bytes expected
	AutoCheck         bool     `json:"autoCheck"`          // scheduled and on-focus checks run
	NextCheckUnixMs   int64    `json:"nextCheckUnixMs,omitempty"`
	Remind            string   `json:"remind,omitempty"` // Remind me tomorrow: the hidden offer
	RemindUntilUnixMs int64    `json:"remindUntilUnixMs,omitempty"`
	JustUpdatedFrom   string   `json:"justUpdatedFrom,omitempty"` // this start follows an update from this version
	// Size is the offered download's size in bytes, shown before it downloads (NoCap-style window).
	Size int64 `json:"size,omitempty"`
	// TestBuild is a signed test build: it checks for and offers nothing.
	TestBuild bool `json:"testBuild,omitempty"`
	// PreviousVersion is the older version kept on this computer, which
	// Settings > Updates can put back; "" when there is none.
	PreviousVersion string `json:"previousVersion,omitempty"`
	// PreviousNote is what to do before going back to that version.
	PreviousNote string `json:"previousNote,omitempty"`
}

type updateRuntime struct {
	mu sync.Mutex

	appDataRoot      string
	settingsDir      string
	settingsPath     string
	logsDir          string
	cacheDir         string
	downloadsDir     string
	readyDir         string
	rollbackDir      string
	healthDir        string
	updateLogPath    string
	cachePath        string
	readyPath        string
	rollbackPath     string
	rollbackMetaPath string
	healthMarkerPath string

	currentManifest  *updateManifest
	state            updateStateResponse
	checkInFlight    bool
	downloadInFlight bool
	lastAttempt      time.Time
	lastManual       time.Time
	httpClient       *http.Client
	schedulerOnce    sync.Once
	readyVersion     string
	readySHA256      string

	channel        string          // update channel (update_channel.go)
	stableManifest *updateManifest // last stable feed answer
	testManifest   *updateManifest // last test prerelease (Test channel only)
	offered        bool            // currentManifest is offered for install
	prefs          updatePrefs     // Settings\update-prefs.json (update_prefs.go)
	exit           func()          // closes a program that has no local server, for the install
}

type healthMarker struct {
	AppID                  string `json:"app_id"`
	Version                string `json:"version"`
	PID                    int    `json:"pid"`
	ExecutablePath         string `json:"executable_path"`
	HealthToken            string `json:"health_token,omitempty"`
	StartedAtUTC           string `json:"started_at_utc"`
	VisibleWindowConfirmed bool   `json:"visible_window_confirmed"`
	UIReady                bool   `json:"ui_ready"`
	// AsksForWebView is set while the copy has no window yet because it asks
	// whether to install WebView2, on a computer without Edge or Chrome.
	AsksForWebView bool `json:"asks_for_webview,omitempty"`
}

// started says that the new version works as far as this computer allows: its
// window is up, or it runs and asks for the one thing it needs for a window.
// The previous version could not open one there either, so putting it back
// gains nothing (rule 631).
func (m healthMarker) started() bool {
	return m.VisibleWindowConfirmed && m.UIReady || m.AsksForWebView
}

type rollbackMetadata struct {
	Version      string `json:"version"`
	OriginalPath string `json:"original_path"`
	CreatedAtUTC string `json:"created_at_utc"`
	SHA256       string `json:"sha256"`
}

func (a *application) initializeUpdater() error {
	root := os.Getenv("LOCALAPPDATA")
	if strings.TrimSpace(root) == "" {
		return errors.New("LOCALAPPDATA is unavailable")
	}
	a.update.appDataRoot = filepath.Join(root, updateDataFolder)
	a.update.settingsDir = filepath.Join(a.update.appDataRoot, "Settings")
	a.update.logsDir = filepath.Join(a.update.appDataRoot, "Logs")
	updateRoot := filepath.Join(a.update.appDataRoot, "Updates")
	a.update.cacheDir = filepath.Join(updateRoot, "Cache")
	a.update.downloadsDir = filepath.Join(updateRoot, "Downloads")
	a.update.readyDir = filepath.Join(updateRoot, "Ready")
	a.update.rollbackDir = filepath.Join(a.update.appDataRoot, "Rollback")
	a.update.healthDir = filepath.Join(a.update.appDataRoot, "Health")
	if !driveOnly {
		a.lcAttach()
	}
	for _, dir := range []string{a.update.appDataRoot, a.update.settingsDir, a.update.logsDir, a.update.cacheDir, a.update.downloadsDir, a.update.readyDir, a.update.rollbackDir, a.update.healthDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("could not create application data directory %q: %w", dir, err)
		}
	}
	a.update.updateLogPath = filepath.Join(a.update.logsDir, "Updates.log")
	a.update.settingsPath = filepath.Join(a.update.settingsDir, "settings.json")
	a.update.cachePath = filepath.Join(a.update.cacheDir, "update-cache.json")
	a.update.readyPath = filepath.Join(a.update.readyDir, stableExecutableName)
	a.update.rollbackPath = filepath.Join(a.update.rollbackDir, "previous.exe")
	a.update.rollbackMetaPath = filepath.Join(a.update.rollbackDir, "previous.json")
	a.update.healthMarkerPath = filepath.Join(a.update.healthDir, "current.json")
	a.update.channel = loadUpdateChannel(a.update.settingsDir)
	a.update.prefs = loadUpdatePrefs(a.update.settingsDir)
	a.update.state = updateStateResponse{
		Status:           "idle",
		Title:            "Update status",
		Message:          "Installed " + appVersion + ". Update checks begin after startup.",
		InstalledVersion: appVersion,
		CanCheck:         true,
		Channel:          a.update.channel,
	}
	// A test build shares this folder with the installed version, so it
	// leaves the saved offer, the downloads and the last install alone too.
	if testBuild() {
		a.update.state = testBuildUpdateState()
		return nil
	}
	if cache, err := a.readUpdateCache(); err == nil && validateManifest(cache.Manifest) == nil {
		if when, err := time.Parse(time.RFC3339, cache.LastCheckedUTC); err == nil {
			a.update.lastAttempt = when
		}
		saved, _ := preferConfirmedRelease(cache.Manifest, cache.ReleaseManifest, cache.ReleaseConfirmedUTC, time.Now().UTC())
		a.applyManifestState(saved, cachedTestManifest(cache), false)
		a.update.mu.Lock()
		offer := a.update.currentManifest
		offered := a.update.offered
		a.update.mu.Unlock()
		if offered && offer != nil && verifyUpdateFile(a.update.readyPath, *offer) == nil {
			a.update.readyVersion = offer.Version
			a.update.readySHA256 = strings.ToLower(offer.Asset.SHA256)
			a.update.state.Downloaded = true
			a.update.state.CanInstall = true
			a.update.state.Phase = "ready"
			a.update.state.Status = "ready"
			a.update.state.Title = "Update ready"
			a.update.state.Message = fmt.Sprintf("Installed %s. Version %s is downloaded and verified.", appVersion, offer.Version)
		}
	}
	a.cleanupStaleUpdateFiles()
	a.update.state.PreviousVersion = a.previousVersion()
	a.update.state.PreviousNote = previousVersionNote(a.update.state.PreviousVersion)
	if data, err := os.ReadFile(filepath.Join(a.update.healthDir, "last-update.json")); err == nil {
		var record installRecord
		if json.Unmarshal(data, &record) == nil {
			executable, _ := os.Executable()
			// A test build replaced by an older stable build (Stable chosen
			// again) counts as not yet updated, so a failed return is reported.
			older := func(left, right string) bool {
				cmp, err := compareVersions(left, right)
				return err == nil && (cmp < 0 || (cmp != 0 && isTestVersion(left) && !isTestVersion(right)))
			}
			// Started by the update helper for this version: the page says
			// "Now running <version>" once (rule 332).
			if extractHealthToken(os.Args[1:]) != "" && record.Target == appVersion && record.From != "" && record.From != appVersion {
				a.update.state.JustUpdatedFrom = record.From
			}
			if notice := installOutcomeNotice(record, appVersion, executable, time.Now(), older); notice != "" {
				a.update.state.Notice = notice
				a.update.state.InstallFailed = record.Target != ""
				a.logUpdate("Last install did not take: status=%s target=%s code=%d", record.Status, record.Target, record.Code)
			}
		}
	}
	return nil
}

// testBuildUpdateState is all that a test build says about updates.
func testBuildUpdateState() updateStateResponse {
	return updateStateResponse{
		Status:           "idle",
		Title:            "This is a test build",
		Message:          "Version " + appVersion + " with the native Windows interface. It never offers or installs updates. To go back, close it and open your installed version.",
		InstalledVersion: appVersion,
		Channel:          updateChannelStable,
		TestBuild:        true,
	}
}

func (a *application) updateSnapshot() updateStateResponse {
	a.update.mu.Lock()
	defer a.update.mu.Unlock()
	state := a.update.state
	state.Notes = append([]string(nil), state.Notes...)
	state.Details = append([]string(nil), state.Details...)
	if state.TestBuild {
		return state
	}
	state.TestChannelOffered = testChannelOffered
	now := time.Now()
	state.AutoCheck = a.update.prefs.AutoCheck
	state.Remind, state.RemindUntilUnixMs = a.update.prefs.remindState(now)
	state.NextCheckUnixMs = 0
	if state.AutoCheck && !a.update.lastAttempt.IsZero() {
		next := a.update.lastAttempt.Add(updateCheckInterval)
		if next.Before(now) {
			next = now
		}
		state.NextCheckUnixMs = next.UnixMilli()
	}
	return state
}

func (a *application) logUpdate(format string, args ...any) {
	line := uiLogStamp(time.Now()) + "  " + fmt.Sprintf(format, args...) + "\r\n"
	_ = os.MkdirAll(a.update.logsDir, 0o755)
	file, err := os.OpenFile(a.update.updateLogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		_, _ = file.WriteString(line)
		_ = file.Close()
	}
}

// Only recognized application-owned download names are removed. Unknown files remain untouched.
func (a *application) cleanupStaleUpdateFiles() {
	entries, _ := os.ReadDir(a.update.downloadsDir)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := parseVersion(entry.Name()); err != nil {
			continue
		}
		dir := filepath.Join(a.update.downloadsDir, entry.Name())
		folder, err := holdLocalFolder(dir)
		if err != nil {
			continue
		}
		_ = os.Remove(filepath.Join(dir, stableExecutableName+".download"))
		_ = os.Remove(filepath.Join(dir, stableExecutableName+".download.exe"))
		folder.Close()
		_ = os.Remove(dir) // removes empty directories only
	}
	if info, err := os.Stat(a.update.readyPath); err == nil && !info.IsDir() {
		if validateDownloadedExecutable(a.update.readyPath, appVersion) == nil {
			_ = os.Remove(a.update.readyPath)
		}
	}
}

type applicationSettings struct {
	OutputRoot string `json:"output_root"`
}

func (a *application) loadSavedOutputRoot() string {
	data, err := os.ReadFile(a.update.settingsPath)
	if err != nil {
		return ""
	}
	var settings applicationSettings
	if json.Unmarshal(data, &settings) != nil {
		return ""
	}
	value := strings.TrimSpace(settings.OutputRoot)
	if value == "" || !filepath.IsAbs(value) {
		return ""
	}
	return filepath.Clean(value)
}

func (a *application) saveApplicationSettings(outputRoot string) {
	value := strings.TrimSpace(outputRoot)
	if value == "" || !filepath.IsAbs(value) {
		return
	}
	settings := applicationSettings{OutputRoot: filepath.Clean(value)}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return
	}
	temp := a.update.settingsPath + ".tmp"
	if os.WriteFile(temp, data, 0o644) == nil {
		_ = atomicReplaceFile(temp, a.update.settingsPath)
	}
}

func (a *application) readUpdateCache() (*updateCache, error) {
	data, err := os.ReadFile(a.update.cachePath)
	if err != nil {
		return nil, err
	}
	var cache updateCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}
	if cache.FailureCount < 0 {
		cache.FailureCount = 0
	}
	if cache.FailureCount > 8 {
		cache.FailureCount = 8
	}
	return &cache, nil
}

func (a *application) writeUpdateCache(cache *updateCache) {
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return
	}
	temp := a.update.cachePath + ".tmp"
	if err := os.WriteFile(temp, data, 0o644); err == nil {
		_ = atomicReplaceFile(temp, a.update.cachePath)
	}
}

func (a *application) updateClient() *http.Client {
	if a.update.httpClient != nil {
		return a.update.httpClient
	}
	return newUpdateHTTPClient()
}

func (a *application) beginUpdateCheck(manual bool, focus bool) error {
	if testBuild() {
		return nil
	}
	a.mu.Lock()
	if a.installing || (!manual && !a.uiReady) {
		a.mu.Unlock()
		return nil
	}
	a.update.mu.Lock()
	a.mu.Unlock()
	now := time.Now().UTC()
	defer a.update.mu.Unlock()
	if a.update.checkInFlight || a.update.downloadInFlight {
		return nil
	}
	// A manual press always checks again (rule 304); only a double click
	// within manualUpdateDebounce is absorbed.
	if manual && !a.update.lastManual.IsZero() && now.Sub(a.update.lastManual) < manualUpdateDebounce {
		return nil
	}
	cache, _ := a.readUpdateCache()
	// A press honors only a wait that the server asked for (Retry-After, shared
	// IP limits). The growing wait after failed checks, such as without
	// internet, is for automatic checks (rule 529).
	if cache != nil {
		wait := cache.BackoffUntilUTC
		if manual {
			wait = cache.ServerRetryUTC
		}
		if until, err := time.Parse(time.RFC3339, wait); err == nil && now.Before(until) {
			a.update.state.Status = "cooldown"
			a.update.state.Title = "Update checks paused"
			a.update.state.Message = fmt.Sprintf("Installed %s. Check unavailable; retry after %s.", appVersion, uiClockSec(until))
			return nil
		}
	}
	if !manual && !a.update.prefs.AutoCheck {
		return nil // automatic checks are turned off (rule 332); Check for updates still works
	}
	if !manual {
		minimum := updateCheckInterval
		if focus {
			minimum = updateFocusInterval
		}
		if !a.update.lastAttempt.IsZero() && now.Sub(a.update.lastAttempt) < minimum {
			return nil
		}
	}
	etag := ""
	// A manual press sends no ETag: it asks for a fresh answer (rule 304).
	if !manual && cache != nil && validateManifest(cache.Manifest) == nil {
		etag = cache.ETag
	}
	a.update.checkInFlight = true
	a.update.lastAttempt = now
	if manual {
		a.update.lastManual = now
	}
	a.update.state.Checking = true
	a.update.state.Status = "checking"
	a.update.state.Title = "Checking for updates"
	a.update.state.Message = "Installed " + appVersion
	a.update.state.CanCheck = false
	go a.performUpdateCheck(etag, manual)
	return nil
}

// automaticFeedCheck is the scheduled check's feed request: conditional on
// the saved ETag (rule 6). It updates resultCache's manifest and ETag.
func (a *application) automaticFeedCheck(etag string, resultCache *updateCache) (*updateManifest, time.Duration, error) {
	request, err := http.NewRequest(http.MethodGet, updateFeedURL, nil)
	if err == nil {
		request.Header.Set("Accept", "application/json")
		request.Header.Set("User-Agent", applicationID+"/"+appVersion)
		if etag != "" {
			request.Header.Set("If-None-Match", etag)
		}
	}
	var manifest *updateManifest
	var retryAfter time.Duration
	if err == nil {
		response, requestErr := a.updateClient().Do(request)
		if requestErr != nil {
			err = requestErr
		} else {
			defer response.Body.Close()
			retryAfter = serverRetryDelay(response)
			switch response.StatusCode {
			case http.StatusNotModified:
				manifest = resultCache.Manifest
				err = validateManifest(manifest)
				if err == nil && response.Header.Get("ETag") != "" {
					resultCache.ETag = response.Header.Get("ETag")
				}
			case http.StatusOK:
				data, readErr := io.ReadAll(io.LimitReader(response.Body, 1024*1024+1))
				if readErr != nil {
					err = readErr
				} else if len(data) > 1024*1024 {
					err = errors.New("update manifest exceeds 1 MiB")
				} else {
					manifest, err = decodeUpdateManifest(data)
					if err == nil {
						resultCache.Manifest = manifest
						resultCache.ETag = response.Header.Get("ETag")
					}
				}
			default:
				err = fmt.Errorf("update feed returned HTTP %d", response.StatusCode)
			}
		}
	}
	return manifest, retryAfter, err
}

func (a *application) performUpdateCheck(etag string, manual bool) {
	resultCache, _ := a.readUpdateCache()
	if resultCache == nil {
		resultCache = &updateCache{}
	}
	var manifest *updateManifest
	var retryAfter time.Duration
	var err error
	var fresh manualCheckResult
	if updateTagsURL != "" {
		manifest, etag, retryAfter, err = checkTags(a.updateClient(), updateTagsURL, appVersion, etag, resultCache.Manifest)
		if err == nil {
			resultCache.Manifest, resultCache.ETag = manifest, etag
		}
	} else if manual {
		// Rule 304: no ETag, no-cache, and the releases API when the feed
		// names nothing newer.
		apiUntil, _ := time.Parse(time.RFC3339, resultCache.ReleaseAPIBackoffUntilUTC)
		start := time.Now().UTC()
		fresh, err = manualStableCheck(a.updateClient(), appVersion, resultCache.Manifest, apiUntil, start)
		retryAfter = fresh.Retry
		if fresh.APIRetry > 0 {
			resultCache.ReleaseAPIBackoffUntilUTC = start.Add(fresh.APIRetry).Format(time.RFC3339)
		} else if fresh.APIAsked {
			resultCache.ReleaseAPIBackoffUntilUTC = ""
		}
		if err == nil && !fresh.confirmed() {
			// A cache answered for the feed and the API could not be
			// asked: a cached answer never means up to date (rule 6).
			err = fmt.Errorf("no fresh answer: the update feed answered from a cache and %v", fresh.APIErr)
			if fresh.APIRetry > retryAfter {
				retryAfter = fresh.APIRetry
			}
		}
		if err == nil {
			if !fresh.FeedCached {
				resultCache.Manifest, resultCache.ETag = fresh.Feed, fresh.FeedETag
			}
			manifest = fresh.Manifest
			if fresh.FromRelease {
				resultCache.ReleaseManifest, resultCache.ReleaseConfirmedUTC = fresh.Manifest, start.Format(time.RFC3339)
				a.logUpdate("Manual check: the download feed named %s but GitHub's latest release is %s; using that release's own manifest", fresh.Feed.Version, fresh.Manifest.Version)
			} else if fresh.APIAsked {
				resultCache.ReleaseManifest, resultCache.ReleaseConfirmedUTC = nil, ""
			}
			if fresh.APIErr != nil {
				a.logUpdate("Manual check: GitHub's release list not used: %v", fresh.APIErr)
			}
		}
	} else {
		manifest, retryAfter, err = a.automaticFeedCheck(etag, resultCache)
		if err == nil {
			use, keep := preferConfirmedRelease(manifest, resultCache.ReleaseManifest, resultCache.ReleaseConfirmedUTC, time.Now().UTC())
			if !keep {
				resultCache.ReleaseManifest, resultCache.ReleaseConfirmedUTC = nil, ""
			}
			manifest = use
		}
	}
	if err == nil && isTestVersion(manifest.Version) {
		err = errors.New("the stable update feed named a test build")
	}
	var testManifest *updateManifest
	a.update.mu.Lock()
	channel := a.update.channel
	a.update.mu.Unlock()
	if err == nil && channel == updateChannelTest {
		var testRetry time.Duration
		testManifest, testRetry, err = a.fetchTestManifest(resultCache)
		if testRetry > retryAfter {
			retryAfter = testRetry
		}
	}
	now := time.Now().UTC()
	if err != nil {
		resultCache.FailureCount = minInt(resultCache.FailureCount+1, 8)
		backoff := time.Duration(1<<minInt(resultCache.FailureCount, 6)) * time.Minute
		resultCache.ServerRetryUTC = ""
		if retryAfter > 0 {
			resultCache.ServerRetryUTC = now.Add(retryAfter).Format(time.RFC3339)
		}
		if retryAfter > backoff {
			backoff = retryAfter
		}
		resultCache.BackoffUntilUTC = now.Add(backoff).Format(time.RFC3339)
		resultCache.LastCheckedUTC = now.Format(time.RFC3339)
		a.writeUpdateCache(resultCache)
		a.update.mu.Lock()
		a.update.checkInFlight = false
		a.update.state.Checking = false
		a.update.state.Status = "error"
		a.update.state.Title = "Update check unavailable"
		var netErr net.Error
		if errors.As(err, &netErr) {
			a.update.state.Status = "offline"
			a.update.state.Title = "Offline or connection unavailable"
		}
		a.update.state.Message = "Installed " + appVersion + ". " + err.Error()
		a.update.state.CanCheck = true
		a.update.state.LastCheckUnixMs = now.UnixMilli()
		a.update.mu.Unlock()
		a.logUpdate("Update check failed: %v; next attempt after %s", err, resultCache.BackoffUntilUTC)
		return
	}
	resultCache.FailureCount = 0
	resultCache.BackoffUntilUTC, resultCache.ServerRetryUTC = "", ""
	resultCache.LastCheckedUTC = now.Format(time.RFC3339)
	a.writeUpdateCache(resultCache)
	// Retain single-flight ownership until the successful result is fully applied.
	a.applyManifestState(manifest, testManifest, true)
	a.update.mu.Lock()
	a.update.checkInFlight = false
	a.update.state.Checking = false
	a.update.state.CanCheck = true
	a.update.state.LastCheckUnixMs = now.UnixMilli()
	// A manual check that offers nothing says what is newest and whether
	// GitHub's release list agreed (rule 304); the page adds the time.
	if manual && a.update.state.Status == "current" && fresh.Manifest != nil && a.update.currentManifest == fresh.Manifest {
		a.update.state.Message = manualCheckMessage(appVersion, fresh)
	}
	a.update.mu.Unlock()
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// applyManifestState shows what the channel offers: stable is the stable
// feed's manifest and test the newest test prerelease (nil off the Test
// channel or when there is none).
func (a *application) applyManifestState(stable, test *updateManifest, logResult bool) {
	if err := validateManifest(stable); err != nil {
		a.update.mu.Lock()
		a.update.state.Status = "error"
		a.update.state.Title = "Update check unavailable"
		a.update.state.Message = err.Error()
		a.update.state.CanCheck = true
		a.update.mu.Unlock()
		return
	}
	if test != nil && (validateManifest(test) != nil || !isTestVersion(test.Version)) {
		test = nil
	}
	a.update.mu.Lock()
	channel := a.update.channel
	choice := chooseUpdate(appVersion, channel, stable, test)
	manifest := choice.Manifest
	if manifest == nil {
		manifest = stable
	}
	offer := choice.Offer
	a.update.stableManifest = stable
	a.update.testManifest = test
	a.update.currentManifest = manifest
	a.update.offered = offer
	a.update.state.Channel = channel
	a.update.state.StableVersion = stable.Version
	a.update.state.TestVersion = ""
	if channel == updateChannelTest && test != nil {
		a.update.state.TestVersion = test.Version
	}
	a.update.state.ToStable = choice.ToStable
	a.update.state.LatestVersion = manifest.Version
	a.update.state.ReleaseURL = manifest.ReleaseURL
	a.update.state.Available = offer
	if offer {
		a.update.state.Notes = updatePlainNotes(manifest.Notes)
		a.update.state.Details = updatePlainNotes(manifest.Details)
		a.update.state.ReadMore = manifest.ReadMore
		a.update.state.Size = manifest.Asset.Size
	} else {
		a.update.state.Size = 0
		a.update.state.Notes = nil
		a.update.state.Details = nil
		a.update.state.ReadMore = false
	}
	a.update.state.CanDownload = offer && !a.update.downloadInFlight
	a.update.state.CanInstall = offer && a.update.readyVersion == manifest.Version && existingFile(a.update.readyPath) != ""
	a.update.state.Downloaded = a.update.state.CanInstall
	a.update.state.Progress = 0
	if !a.update.downloadInFlight {
		a.update.state.Phase, a.update.state.Received, a.update.state.Total = "", 0, 0
		if a.update.state.CanInstall {
			a.update.state.Phase = "ready"
		}
	}
	if offer {
		a.update.state.Status = "available"
		a.update.state.Title = "Update available"
		a.update.state.Message = fmt.Sprintf("Installed %s. Latest %s.", appVersion, manifest.Version)
		if choice.ToStable {
			a.update.state.Title = "Stable version available"
			a.update.state.Message = fmt.Sprintf("Installed test build %s. You chose the Stable channel: install stable %s to return to it.", appVersion, manifest.Version)
		} else if isTestVersion(manifest.Version) {
			a.update.state.Title = "Test build available"
			a.update.state.Message = fmt.Sprintf("Installed %s. Test build %s is available (you chose the Test channel).", appVersion, manifest.Version)
		}
	} else {
		a.update.state.Status = "current"
		a.update.state.Title = "Up to date"
		a.update.state.Message = "Installed " + appVersion + "."
		if !logResult {
			a.update.state.Status = "idle"
			a.update.state.Title = "Update status not yet verified"
			a.update.state.Message = "Installed " + appVersion + ". Waiting for a successful online check."
		}
		a.update.state.CanDownload = false
		a.update.state.CanInstall = false
		a.update.state.Downloaded = false
	}
	a.update.mu.Unlock()
	if logResult {
		a.logUpdate("Update check completed. Channel=%s installed=%s stable=%s test=%s offered=%s", channel, appVersion, stable.Version, a.update.state.TestVersion, map[bool]string{true: manifest.Version, false: "none"}[offer])
	}
}

// cachedTestManifest gives the cached test manifest when it is valid.
func cachedTestManifest(cache *updateCache) *updateManifest {
	if cache == nil || cache.TestManifest == nil || validateManifest(cache.TestManifest) != nil || !isTestVersion(cache.TestManifest.Version) {
		return nil
	}
	return cache.TestManifest
}

// fetchTestManifest finds the newest test prerelease (Test channel only):
// one releases listing from api.github.com (conditional on its ETag), then
// that release's manifest from the release download host. No test release
// is not an error; a failed or unreadable answer is.
func (a *application) fetchTestManifest(cache *updateCache) (*updateManifest, time.Duration, error) {
	request, err := http.NewRequest(http.MethodGet, testReleasesURL, nil)
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", applicationID+"/"+appVersion)
	if cache.TestETag != "" && cachedTestManifest(cache) != nil {
		request.Header.Set("If-None-Match", cache.TestETag)
	}
	response, err := a.updateClient().Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	retry := serverRetryDelay(response)
	tag := ""
	switch response.StatusCode {
	case http.StatusNotModified:
		if cached := cachedTestManifest(cache); cached != nil {
			return cached, retry, nil
		}
		return nil, retry, errors.New("the test release list was not modified but no test build is cached")
	case http.StatusOK:
		data, readErr := io.ReadAll(io.LimitReader(response.Body, 4*1024*1024+1))
		if readErr != nil {
			return nil, retry, readErr
		}
		if len(data) > 4*1024*1024 {
			return nil, retry, errors.New("the test release list exceeds 4 MiB")
		}
		if tag, err = pickTestRelease(data); err != nil {
			return nil, retry, err
		}
	default:
		return nil, retry, fmt.Errorf("the test release list returned HTTP %d", response.StatusCode)
	}
	etag := response.Header.Get("ETag")
	if tag == "" {
		cache.TestETag, cache.TestTag, cache.TestManifest = etag, "", nil
		return nil, retry, nil
	}
	if tag == cache.TestTag {
		if cached := cachedTestManifest(cache); cached != nil && "v"+cached.Version == tag {
			cache.TestETag = etag
			return cached, retry, nil
		}
	}
	manifestRequest, err := http.NewRequest(http.MethodGet, testManifestURL(tag), nil)
	if err != nil {
		return nil, retry, err
	}
	manifestRequest.Header.Set("Accept", "application/json")
	manifestRequest.Header.Set("User-Agent", applicationID+"/"+appVersion)
	manifestResponse, err := a.updateClient().Do(manifestRequest)
	if err != nil {
		return nil, retry, err
	}
	defer manifestResponse.Body.Close()
	if manifestResponse.StatusCode != http.StatusOK {
		return nil, retry, fmt.Errorf("the test build manifest returned HTTP %d", manifestResponse.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(manifestResponse.Body, 1024*1024+1))
	if err != nil {
		return nil, retry, err
	}
	if len(data) > 1024*1024 {
		return nil, retry, errors.New("the test build manifest exceeds 1 MiB")
	}
	manifest, err := decodeUpdateManifest(data)
	if err != nil {
		return nil, retry, fmt.Errorf("the test build manifest is not valid: %w", err)
	}
	if "v"+manifest.Version != tag || !isTestVersion(manifest.Version) {
		return nil, retry, errors.New("the test build manifest does not match its release")
	}
	cache.TestETag, cache.TestTag, cache.TestManifest = etag, tag, manifest
	return manifest, retry, nil
}

// setUpdateChannel saves the channel and checks again at once. It is refused
// while an update downloads or installs.
func (a *application) setUpdateChannel(channel string) error {
	if testBuild() {
		return errors.New("This is a test build. Change the update channel in your installed version.")
	}
	if !validUpdateChannel(channel) {
		return errors.New("Choose the Stable or Test update channel.")
	}
	if channel == updateChannelTest && !testChannelOffered {
		return errors.New("Test builds are not offered at this time. Only stable releases are checked and offered.")
	}
	a.mu.Lock()
	installing := a.installing
	a.mu.Unlock()
	if installing {
		return errors.New("An update is being installed. Change the channel after it restarts.")
	}
	a.update.mu.Lock()
	if a.update.downloadInFlight {
		a.update.mu.Unlock()
		return errors.New("An update is downloading. Change the channel when it finishes.")
	}
	if err := saveUpdateChannel(a.update.settingsDir, channel); err != nil {
		a.update.mu.Unlock()
		return errors.New("The update channel could not be saved. Check access to the application settings folder.")
	}
	previous := a.update.channel
	a.update.channel = channel
	a.update.state.Channel = channel
	stable, test := a.update.stableManifest, a.update.testManifest
	a.update.lastManual = time.Time{}
	a.update.mu.Unlock()
	a.logUpdate("Update channel changed from %s to %s", previous, channel)
	if stable != nil {
		// Show what is already known straight away; the check below confirms it.
		a.applyManifestState(stable, test, false)
	}
	return a.beginUpdateCheck(true, false)
}

func (a *application) beginUpdateDownload() error {
	if testBuild() {
		return errors.New("This is a test build. It doesn't download updates.")
	}
	a.mu.Lock()
	if a.installing {
		a.mu.Unlock()
		return errors.New("An update is already being installed")
	}
	a.update.mu.Lock()
	a.mu.Unlock()
	if a.update.downloadInFlight || a.update.checkInFlight {
		a.update.mu.Unlock()
		return nil
	}
	manifest := a.update.currentManifest
	if manifest == nil {
		a.update.mu.Unlock()
		return errors.New("no update manifest is loaded")
	}
	if err := validateManifest(manifest); err != nil {
		a.update.mu.Unlock()
		return err
	}
	if !a.update.offered || manifest.Version == appVersion {
		a.update.mu.Unlock()
		return errors.New("no newer update is available")
	}
	a.update.downloadInFlight = true
	a.update.state.Downloading = true
	a.update.state.CanDownload = false
	a.update.state.CanInstall = false
	a.update.state.Status = "downloading"
	a.update.state.Title = "Downloading " + manifest.Version
	a.update.state.Message = "The update will not install or restart until you choose Install and restart."
	a.update.state.Progress = 0
	a.update.state.Phase = "download"
	a.update.state.Received = 0
	a.update.state.Total = manifest.Asset.Size
	a.update.mu.Unlock()
	go a.performUpdateDownload(*manifest)
	return nil
}

func (a *application) performUpdateDownload(manifest updateManifest) {
	downloads, err := holdLocalFolder(a.update.downloadsDir)
	if err != nil {
		a.finishUpdateDownloadError(err)
		return
	}
	defer downloads.Close()
	versionDir := filepath.Join(a.update.downloadsDir, manifest.Version)
	if err := os.Mkdir(versionDir, 0o700); err != nil && !os.IsExist(err) {
		a.finishUpdateDownloadError(err)
		return
	}
	versionFolder, err := holdLocalFolder(versionDir)
	if err != nil {
		a.finishUpdateDownloadError(err)
		return
	}
	defer func() { versionFolder.Close(); _ = os.Remove(versionDir) }()
	downloadPath := filepath.Join(versionDir, stableExecutableName+".download.exe")
	client := a.updateClient()
	downloadClient := *client
	downloadClient.Timeout = 5 * time.Minute
	client = &downloadClient
	request, _ := http.NewRequest(http.MethodGet, manifest.Asset.URL, nil)
	request.Header.Set("User-Agent", applicationID+"/"+appVersion)
	response, err := client.Do(request)
	if err != nil {
		a.finishUpdateDownloadError(err)
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		a.finishUpdateDownloadError(fmt.Errorf("update download returned HTTP %d %s", response.StatusCode, response.Status))
		return
	}
	if response.ContentLength > maximumUpdateBytes {
		a.finishUpdateDownloadError(errors.New("update download exceeded the maximum allowed size"))
		return
	}
	output, err := createUpdateFile(versionFolder, downloadPath, false)
	if err != nil {
		a.finishUpdateDownloadError(err)
		return
	}
	defer os.Remove(downloadPath)
	hasher := sha256.New()
	var written int64
	buffer := make([]byte, 128*1024)
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			written += int64(n)
			if written > maximumUpdateBytes {
				_ = output.Close()
				_ = os.Remove(downloadPath)
				a.finishUpdateDownloadError(errors.New("update download exceeded the maximum allowed size"))
				return
			}
			if _, err := output.Write(buffer[:n]); err != nil {
				_ = output.Close()
				a.finishUpdateDownloadError(err)
				return
			}
			_, _ = hasher.Write(buffer[:n])
			progress := 0
			if manifest.Asset.Size > 0 {
				progress = int((written * 100) / manifest.Asset.Size)
				if progress > 100 {
					progress = 100
				}
			}
			a.update.mu.Lock()
			a.update.state.Progress = progress
			a.update.state.Received = written
			a.update.mu.Unlock()
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				_ = output.Close()
				a.finishUpdateDownloadError(readErr)
				return
			}
			break
		}
	}
	if err := output.Close(); err != nil {
		a.finishUpdateDownloadError(err)
		return
	}
	a.update.mu.Lock()
	a.update.state.Phase = "verifying"
	a.update.mu.Unlock()
	if written != manifest.Asset.Size {
		a.finishUpdateDownloadError(fmt.Errorf("downloaded size %d did not match expected size %d", written, manifest.Asset.Size))
		return
	}
	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualHash, manifest.Asset.SHA256) {
		a.finishUpdateDownloadError(errors.New("downloaded SHA-256 did not match the trusted manifest"))
		return
	}
	source, err := lockUpdateFile(downloadPath, manifest.Version, manifest.Asset.SHA256, manifest.Asset.Size)
	if err != nil {
		a.finishUpdateDownloadError(err)
		return
	}
	defer source.Close()
	if isAdministrator() {
		ready, err := a.protectUpdateReady(a.update.readyDir)
		if err != nil {
			a.finishUpdateDownloadError(err)
			return
		}
		defer ready.Close()
	}
	if err := writeUpdateCopy(source, a.update.readyPath, false); err != nil {
		a.finishUpdateDownloadError(err)
		return
	}
	if err := verifyUpdateFile(a.update.readyPath, manifest); err != nil {
		a.finishUpdateDownloadError(err)
		return
	}
	a.update.mu.Lock()
	a.update.downloadInFlight = false
	a.update.readyVersion = manifest.Version
	a.update.readySHA256 = strings.ToLower(manifest.Asset.SHA256)
	a.update.state.Downloading = false
	a.update.state.Downloaded = true
	a.update.state.CanInstall = true
	a.update.state.CanDownload = true
	a.update.state.Progress = 100
	a.update.state.Phase = "ready"
	a.update.state.Status = "ready"
	a.update.state.Title = "Update ready"
	a.update.state.Message = manifest.Version + " is downloaded and verified."
	a.update.mu.Unlock()
	a.logUpdate("Update %s downloaded and verified. SHA-256=%s", manifest.Version, actualHash)
}

func (a *application) finishUpdateDownloadError(err error) {
	a.update.mu.Lock()
	a.update.downloadInFlight = false
	a.update.state.Downloading = false
	a.update.state.Phase, a.update.state.Received, a.update.state.Total = "", 0, 0
	a.update.state.Status = "error"
	a.update.state.Title = "Update download failed"
	a.update.state.Message = err.Error()
	a.update.state.CanDownload = a.update.currentManifest != nil
	a.update.state.CanInstall = false
	a.update.mu.Unlock()
	a.logUpdate("Update download failed: %v", err)
}

func verifyUpdateFile(path string, manifest updateManifest) error {
	if len(manifest.Asset.SHA256) != 64 || manifest.Asset.Size <= 0 {
		return errors.New("missing update checksum or size")
	}
	image, err := lockUpdateFile(path, manifest.Version, manifest.Asset.SHA256, manifest.Asset.Size)
	if err != nil {
		return err
	}
	image.Close()
	return nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func randomToken(bytesCount int) (string, error) {
	data := make([]byte, bytesCount)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return hex.EncodeToString(data), nil
}

// installCopiesError says only migration plan copy rounds keep an update
// from installing: the page offers Stop copies and install.
type installCopiesError struct{ names []string }

func (e installCopiesError) Error() string {
	return mbStopCopiesText(e.names)
}

// installStopCopiesWait is how long Stop copies and install waits for the
// rounds to stop (each removes its own snapshot or checkpoint first).
const installStopCopiesWait = 10 * time.Minute

// installBlockReason says what keeps an update from installing now, or "".
// Caller holds a.mu.
func (a *application) installBlockReasonLocked() string {
	switch {
	case a.installing:
		return "An update is already being installed."
	case a.state.Running:
		return "A collection is running; finish or cancel it before installing an update."
	case a.criticalOperations > 0:
		if a.plans.copying != nil {
			return vmPlanCopyText(a.plans.copying) + "; install when it ends."
		}
		return a.criticalStepTextLocked() + "; install when it ends."
	}
	return ""
}

// installCutoverText refuses an update while a server or VM is cut over.
const installCutoverText = "A cutover is running; install the update when it has finished."

// installServerReason says which server cutover keeps an update from
// installing now, or "" (rule 686): one this application runs, one it takes
// part in, and one a server's agent runs. The plans of VMs are counted by
// installBlockReasonLocked. Takes a.mu itself.
func (a *application) installServerReason() string {
	if running, _ := a.livecut.Running(); running {
		return installCutoverText
	}
	a.mu.Lock()
	console := a.repl.console // only when already open
	a.mu.Unlock()
	if console != nil && console.CuttingOver() {
		return installCutoverText
	}
	return ""
}

// installRunnerReason is the same for the runners that keep their own
// state, asked only when someone presses Install and restart.
func (a *application) installRunnerReason() string {
	switch {
	case a.sqlBusy():
		return "A SQL Server cutover, test or roll back is running; install the update when it has finished."
	case a.fileJobsBusy():
		return "A file server failover or its undo is running; install the update when it has finished."
	case a.dcBusy():
		return "A domain controller step is running; install the update when it has finished."
	case a.bhBusy():
		return "This computer is being switched to or from a copy; install the update when that has finished."
	}
	return a.installServerReason()
}

// updateSnapshotLocked is the update state for the window, with the step that
// is in the way of an installation. Copies of migration plans alone are not:
// the window offers to stop those. Caller holds a.mu.
func (a *application) updateSnapshotLocked(serverCutover string) updateStateResponse {
	state := a.updateSnapshot()
	copiesOnly := a.plans.copying != nil && !a.plans.copying.Cutover && !a.state.Running && a.criticalOperations == 1
	if !a.installing && !copiesOnly {
		state.InstallBlocked = a.installBlockReasonLocked()
	}
	if !a.installing && state.InstallBlocked == "" {
		state.InstallBlocked = serverCutover
	}
	return state
}

// stopPlanCopiesForInstall stops the running copy rounds of migration plans
// and waits until they have stopped. It refuses while a cutover runs or
// anything other than plan copies keeps the update from installing; with
// stop false it only says so (installCopiesError). The runner is held so no
// new round starts until the install begins or this fails.
func (a *application) stopPlanCopiesForInstall(stop bool) (func(), error) {
	none := func() {}
	runner := a.plans.runner
	a.mu.Lock()
	copying := a.plans.copying != nil
	only := copying && !a.state.Running && !a.installing && a.criticalOperations == 1
	reason := a.installBlockReasonLocked()
	a.mu.Unlock()
	if reason == "" {
		return none, nil
	}
	if !only || runner == nil {
		return none, errors.New(reason)
	}
	rounds, cutovers := runner.CopyActivity()
	if cutovers > 0 {
		return none, errors.New(installCutoverText)
	}
	if rounds == 0 {
		return none, errors.New(reason)
	}
	if !stop {
		names := []string{}
		for _, v := range runner.ActiveNames() {
			names = append(names, v)
		}
		return none, installCopiesError{names: names}
	}
	runner.Hold("Copies are stopped while an update is installed.")
	release := func() { runner.Unhold() }
	stopped, cutting := runner.StopCopyRounds()
	if len(cutting) > 0 {
		release()
		return none, errors.New(installCutoverText)
	}
	a.vmwareLog("Stopping copy rounds of %s to install the update; they carry on after the restart.", strings.Join(stopped, ", "))
	deadline := time.Now().Add(installStopCopiesWait)
	for {
		a.mu.Lock()
		busy := a.plans.copying != nil || a.criticalOperations > 0 || a.state.Running
		a.mu.Unlock()
		if !busy {
			return release, nil
		}
		if time.Now().After(deadline) {
			release()
			return none, errors.New("The copy rounds did not stop in time; try again in a few minutes.")
		}
		time.Sleep(time.Second)
	}
}

func (a *application) installReadyUpdate() error {
	return a.installReadyUpdateWith(false)
}

// installReadyUpdateWith installs the ready update; with stopCopies it
// first stops running migration plan copy rounds (they resume after the
// restart, rule 132).
func (a *application) installReadyUpdateWith(stopCopies bool) error {
	return a.installWith(stopCopies, func() (installCandidate, error) {
		a.update.mu.Lock()
		manifest, version, hash := a.update.currentManifest, a.update.readyVersion, a.update.readySHA256
		a.update.mu.Unlock()
		if manifest == nil || validateManifest(manifest) != nil || version == "" || version != manifest.Version {
			return installCandidate{}, errors.New("no verified update is ready to install")
		}
		if !strings.EqualFold(hash, manifest.Asset.SHA256) {
			return installCandidate{}, errors.New("the update offer changed after download")
		}
		return installCandidate{version: version, hash: hash, size: manifest.Asset.Size}, nil
	})
}

// installCandidate is the checked version in the Ready folder.
type installCandidate struct {
	version, hash string
	size          int64
}

// installWith installs what prepare leaves in the Ready folder: the
// downloaded update, or the version kept for going back.
func (a *application) installWith(stopCopies bool, prepare func() (installCandidate, error)) error {
	if reason := a.installRunnerReason(); reason != "" {
		return errors.New(reason)
	}
	release, err := a.stopPlanCopiesForInstall(stopCopies)
	if err != nil {
		return err
	}
	// Stopping the copies can take minutes: a cutover may have begun since.
	late := a.installServerReason()
	a.mu.Lock()
	reason := a.installBlockReasonLocked()
	if reason == "" {
		reason = late
	}
	if reason == "" {
		a.installing = true
	}
	a.mu.Unlock()
	if reason != "" {
		release()
		return errors.New(reason)
	}
	started := false
	defer func() {
		if !started {
			a.mu.Lock()
			a.installing = false
			a.mu.Unlock()
			release()
		}
	}()
	a.update.mu.Lock()
	busy := a.update.downloadInFlight || a.update.checkInFlight
	readyPath := a.update.readyPath
	healthPath := a.update.healthMarkerPath
	rollbackPath := a.update.rollbackPath
	rollbackMeta := a.update.rollbackMetaPath
	logPath := a.update.updateLogPath
	a.update.mu.Unlock()
	if busy {
		return errors.New("Wait for the current update check or download to finish")
	}
	ready, err := prepare()
	if err != nil {
		return err
	}
	readyVersion, readyHash := ready.version, ready.hash
	readyDir, err := a.protectUpdateReady(filepath.Dir(readyPath))
	if err != nil {
		return err
	}
	defer readyDir.Close()
	candidate, err := lockUpdateFile(readyPath, readyVersion, readyHash, ready.size)
	if err != nil {
		return err
	}
	defer candidate.Close()
	currentPath, err := os.Executable()
	if err != nil {
		return err
	}
	currentPath, err = filepath.Abs(currentPath)
	if err != nil {
		return err
	}
	original, err := lockUpdateFile(currentPath, appVersion, "", 0)
	if err != nil {
		return fmt.Errorf("verify the installed application for rollback: %w", err)
	}
	defer original.Close()
	token, err := randomToken(16)
	if err != nil {
		return err
	}
	args := []string{
		"--update-helper",
		"--parent-pid", strconv.Itoa(os.Getpid()),
		"--target", currentPath,
		"--expected-version", readyVersion,
		"--expected-sha256", strings.ToLower(readyHash),
		"--old-version", appVersion,
		"--old-sha256", original.hash,
		"--health-marker", healthPath,
		"--health-token", token,
		"--rollback", rollbackPath,
		"--rollback-meta", rollbackMeta,
		"--log", logPath,
	}
	a.saveCurrentWindowGeometry()
	command, err := candidate.start(filepath.Dir(currentPath), args...)
	if err != nil {
		return fmt.Errorf("could not start the update installer: %w", err)
	}
	started = true
	a.update.mu.Lock()
	a.update.state.CanInstall = false
	a.update.state.CanDownload = false
	a.update.state.CanCheck = false
	a.update.state.Status = "installing"
	a.update.state.Title = "Installing update"
	a.update.state.Message = "Installing " + readyVersion + " and restarting..."
	a.update.mu.Unlock()
	a.logUpdate("Started update installer PID=%d target=%s version=%s", command.Process.Pid, currentPath, readyVersion)
	go func() {
		time.Sleep(800 * time.Millisecond)
		if a.update.exit != nil {
			a.update.exit()
			return
		}
		a.stopServer()
	}()
	return nil
}

// updateQuestionGrace is how long the closing copy gets to close by itself
// before the installer answers its open question with Cancel.
const updateQuestionGrace = 3 * time.Second

var (
	questionWindowsMu       sync.Mutex
	questionWindowsOnce     sync.Once
	questionWindowsCallback uintptr
	questionWindowsFound    func(hwnd uintptr)
)

// closeQuestionsOf closes the open Windows message and file boxes of one
// process, as Cancel does, and returns how many it asked to close. Only for a
// copy that is closing for an update.
func closeQuestionsOf(processID int) int {
	if processID <= 0 {
		return 0
	}
	var questions []uintptr
	questionWindowsMu.Lock()
	questionWindowsFound = func(hwnd uintptr) {
		var pid uint32
		procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		visible, _, _ := procIsWindowVisible.Call(hwnd)
		if visible != 0 && int(pid) == processID && windowClass(hwnd) == "#32770" {
			questions = append(questions, hwnd)
		}
	}
	questionWindowsOnce.Do(func() {
		questionWindowsCallback = syscall.NewCallback(func(hwnd, lparam uintptr) uintptr {
			questionWindowsFound(hwnd)
			return 1
		})
	})
	procEnumWindows.Call(questionWindowsCallback, 0)
	questionWindowsMu.Unlock()
	for _, hwnd := range questions {
		procPostMessageWUpdate.Call(hwnd, wmClose, 0, 0)
	}
	return len(questions)
}

func closeApplicationWindow() {
	hwnd := findApplicationWindow()
	if hwnd != 0 {
		procPostMessageWUpdate.Call(hwnd, wmClose, 0, 0)
	}
}

func processStillRunning(pid int) bool {
	handle, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if handle == 0 {
		return false
	}
	defer procCloseHandle.Call(handle)
	var code uint32
	ok, _, _ := procGetExitCodeProcess.Call(handle, uintptr(unsafePointer(&code)))
	if ok == 0 {
		return false
	}
	return code == stillActive
}

// unsafePointer is kept tiny and local so the rest of the updater does not rely on unsafe.
func unsafePointer(value *uint32) uintptr {
	return uintptr(unsafe.Pointer(value))
}

func helperLog(path, format string, args ...any) {
	line := uiLogStamp(time.Now()) + "  " + fmt.Sprintf(format, args...) + "\r\n"
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		_, _ = file.WriteString(line)
		_ = file.Close()
	}
}

func atomicReplaceFile(source, target string) error {
	sourcePtr, err := syscall.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	targetPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	result, _, callErr := procMoveFileExW.Call(
		uintptr(unsafe.Pointer(sourcePtr)),
		uintptr(unsafe.Pointer(targetPtr)),
		moveFileReplaceExisting|moveFileWriteThrough,
	)
	if result == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return callErr
		}
		return errors.New("MoveFileExW failed")
	}
	return nil
}

// Keep the expected rollback identity in this process. The metadata beside
// the backup is for diagnostics only and cannot authorize an executable.
func restoreRollbackExecutable(rollbackPath, target string, expected rollbackMetadata) error {
	if len(expected.SHA256) != 64 || !strings.EqualFold(expected.OriginalPath, target) {
		return errors.New("rollback identity is missing or does not match the target")
	}
	backup, err := lockUpdateFile(rollbackPath, expected.Version, expected.SHA256, 0)
	if err != nil {
		return fmt.Errorf("verify the rollback executable: %w", err)
	}
	defer backup.Close()
	temp := updateTempName(target, "rollback", os.Getpid())
	replacement, err := stageUpdateCopy(backup, temp, true)
	if err != nil {
		return err
	}
	defer notifyShellReplaced(temp, target)
	defer replacement.close()
	return replacement.replace(target)
}

func runUpdateHelper(args []string) int {
	loadStrictSecurity()
	values := map[string]string{}
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "--") && i+1 < len(args) {
			values[args[i]] = args[i+1]
			i++
		}
	}
	parentPID, _ := strconv.Atoi(values["--parent-pid"])
	target := values["--target"]
	expectedVersion := values["--expected-version"]
	expectedHash := strings.ToLower(values["--expected-sha256"])
	oldVersion := values["--old-version"]
	oldHash := values["--old-sha256"]
	healthMarkerPath := values["--health-marker"]
	healthToken := values["--health-token"]
	rollbackPath := values["--rollback"]
	rollbackMetaPath := values["--rollback-meta"]
	logPath := values["--log"]

	if healthToken == "" || !filepath.IsAbs(target) || oldVersion == "" || expectedVersion == "" || len(expectedHash) != 64 || healthMarkerPath == "" || rollbackPath == "" || rollbackMetaPath == "" || logPath == "" {
		return 2
	}
	stagedPath, err := os.Executable()
	if err != nil {
		helperLog(logPath, "Installer could not determine staged path: %v", err)
		return 3
	}
	helperLog(logPath, "Installer started. ParentPID=%d target=%s staged=%s version=%s", parentPID, target, stagedPath, expectedVersion)
	record := installRecord{Target: expectedVersion, From: oldVersion, Path: target, Log: logPath, Ready: stagedPath}
	writeInstallRecord(healthMarkerPath, record, "started", oldVersion, "Installing "+expectedVersion, 0)
	// fail records why nothing (or the previous version) is installed, so the
	// version that starts next shows the reason and a manual fallback instead
	// of offering the same update again with no explanation.
	fail := func(code int, kept string, detail string, format string, args ...any) int {
		helperLog(logPath, format, args...)
		status := "failed"
		if code == 12 || code >= 13 {
			status = "rollback"
		}
		writeInstallRecord(healthMarkerPath, record, status, kept, installFailureReason(code, detail), code)
		helperLog(logPath, "Install result: %s (code %d)", status, code)
		return code
	}
	// The old copy is already closing, so a refused update still waits for
	// it below and opens it again.
	staged, stagedErr := lockUpdateFile(stagedPath, expectedVersion, expectedHash, 0)
	if stagedErr == nil {
		defer staged.Close()
	}
	// The native progress window stays up until the new version's window
	// is confirmed (or the old one is back), like Network Toolkit's updater.
	progress := startUpdateProgressWindow(expectedVersion)
	defer progress.Close()
	priorProfile := ""
	if !driveOnly {
		priorProfile = previousBrowserProfile(parentPID, target)
	}
	if priorProfile != "" {
		time.Sleep(150 * time.Millisecond) // allow the install POST response to finish
		if err := closeScopedBrowser(priorProfile); err != nil {
			helperLog(logPath, "Previous browser close: %v", err)
		} else {
			helperLog(logPath, "Previous app browser session closed")
		}
	}
	// The old copy saves its work and hands receiving to the service as it
	// closes, which took longer than the earlier 45-second wait on a busy
	// receiver (3.5.33 to 3.5.34: the update restarted the old version).
	deadline := time.Now().Add(updateParentExitWait)
	nextNote := time.Now().Add(30 * time.Second)
	nextQuestion := time.Now().Add(updateQuestionGrace)
	for parentPID > 0 && processStillRunning(parentPID) && time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		if time.Now().After(nextNote) {
			helperLog(logPath, "Waiting for the previous copy (PID %d) to close", parentPID)
			nextNote = time.Now().Add(30 * time.Second)
		}
		// The versions released before this one wait for an answer to their own question
		// (install WebView2?) before they close, however long that takes.
		if time.Now().After(nextQuestion) {
			if closed := closeQuestionsOf(parentPID); closed > 0 {
				helperLog(logPath, "Closed %d open question(s) of the previous copy (PID %d)", closed, parentPID)
			}
			nextQuestion = time.Now().Add(time.Second)
		}
	}
	if parentPID > 0 && processStillRunning(parentPID) {
		return fail(4, oldVersion, "", "The previous copy did not close within 3 minutes.")
	}
	// From here the old copy has exited, so every early return starts it
	// again: the person is never left with no application.
	restartOriginal := true
	defer func() {
		if restartOriginal && parentPID > 0 {
			if _, err := reopenPreviousApplication(target, oldVersion, oldHash); err != nil {
				helperLog(logPath, "Could not restart the previous version: %v", err)
			}
		}
	}()
	if parentPID > 0 && !driveOnly {
		closeOrphanedApplicationBrowsers()
	}
	progress.Set("Checking the update...")
	if stagedErr != nil {
		return fail(5, oldVersion, stagedErr.Error(), "Staged update validation failed: %v", stagedErr)
	}
	// Legacy helpers did not receive the old digest. Derive it only from
	// an authenticated, version-matched application on the first read.
	original, err := lockUpdateFile(target, oldVersion, oldHash, 0)
	if err != nil {
		return fail(10, oldVersion, err.Error(), "Could not verify the original for rollback: %v", err)
	}
	oldHash = original.hash
	defer original.Close()
	if err := os.MkdirAll(filepath.Dir(rollbackPath), 0700); err != nil {
		return fail(9, oldVersion, err.Error(), "Could not create rollback directory: %v", err)
	}
	if err := writeUpdateCopy(original, rollbackPath, false); err != nil {
		return fail(10, oldVersion, err.Error(), "Could not save the original for rollback: %v", err)
	}
	meta := rollbackMetadata{Version: oldVersion, OriginalPath: target, CreatedAtUTC: time.Now().UTC().Format(time.RFC3339), SHA256: oldHash}
	if err := saveRollbackMetadata(rollbackMetaPath, meta); err != nil {
		return fail(10, oldVersion, err.Error(), "Could not record rollback metadata: %v", err)
	}

	tempTarget := updateTempName(target, "update", os.Getpid())
	sleep := func(d time.Duration) { time.Sleep(d) }
	progress.Set("Installing the verified update...")
	var replacement *stagedUpdateFile
	if tries, err := retryFileOperation(func() error {
		var e error
		replacement, e = stageUpdateCopy(staged, tempTarget, true)
		return e
	}, fileLockBudget, sleep); err != nil {
		return fail(7, oldVersion, err.Error(), "Could not stage the verified update after %d tries: %v", tries, err)
	}
	defer func() {
		if replacement != nil {
			replacement.close()
			notifyShellReplaced(tempTarget, target)
		}
	}()
	original.Close() // Only now allow Windows to replace this target.

	_ = os.Remove(healthMarkerPath)
	// Endpoint protection can hold the old executable (or the new file it is
	// scanning) open for a few seconds after the old copy exits.
	if tries, err := retryFileOperation(func() error { return replacement.replace(target) }, fileLockBudget, sleep); err != nil {
		return fail(11, oldVersion, err.Error(), "Could not atomically replace application after %d tries: %v", tries, err)
	} else if tries > 1 {
		helperLog(logPath, "Replaced the application after %d tries (the file was briefly held open)", tries)
	}
	// Reacquire the installed file without write/delete sharing. Verify
	// it again under that lock and hold it through process creation.
	replacement.close()
	replacement = nil
	notifyShellReplaced(tempTarget, target)
	progress.Set("Starting the updated app...")
	installed, err := lockUpdateFile(target, expectedVersion, expectedHash, staged.size)
	if err != nil {
		helperLog(logPath, "Installed update verification failed: %v", err)
		if restoreErr := restoreRollbackExecutable(rollbackPath, target, meta); restoreErr != nil {
			return fail(13, oldVersion, restoreErr.Error(), "Installed file mismatch and rollback failed")
		}
		return fail(14, oldVersion, err.Error(), "Installed file mismatch; previous version restored")
	}
	restartOriginal = false
	launch, err := installed.start(filepath.Dir(target), "--health-token", healthToken)
	installed.Close()
	if err != nil {
		helperLog(logPath, "Could not relaunch updated application: %v", err)
		if restoreErr := restoreRollbackExecutable(rollbackPath, target, meta); restoreErr != nil {
			return fail(13, oldVersion, restoreErr.Error(), "Rollback restore after launch failure also failed: %v", restoreErr)
		}
		if _, restoreErr := reopenPreviousApplication(target, oldVersion, oldHash); restoreErr != nil {
			return fail(16, oldVersion, restoreErr.Error(), "Rollback relaunch failed: %v", restoreErr)
		}
		return fail(12, oldVersion, err.Error(), "Updated application could not start")
	}
	helperLog(logPath, "Updated application launched. PID=%d", launch.Process.Pid)
	progress.Set("Waiting for the updated window to open...")
	healthDeadline := time.Now().Add(helperHealthTimeout)
	healthy := false
	var healthySince time.Time
	for time.Now().Before(healthDeadline) {
		data, err := os.ReadFile(healthMarkerPath)
		if err == nil {
			var marker healthMarker
			if json.Unmarshal(data, &marker) == nil && marker.AppID == applicationID && marker.Version == expectedVersion && marker.HealthToken == healthToken {
				if marker.started() && marker.PID == launch.Process.Pid && strings.EqualFold(filepath.Clean(marker.ExecutablePath), filepath.Clean(target)) && processStillRunning(marker.PID) {
					if healthySince.IsZero() {
						healthySince = time.Now()
					}
					if time.Since(healthySince) < 2*time.Second {
						time.Sleep(250 * time.Millisecond)
						continue
					}
					healthy = true
					helperLog(logPath, "Healthy startup confirmed: version %s, PID %d, VisibleWindowConfirmed=%t, AsksForWebView=%t", marker.Version, marker.PID, marker.VisibleWindowConfirmed, marker.AsksForWebView)
					break
				}
			}
		}
		if !processStillRunning(launch.Process.Pid) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if healthy {
		helperLog(logPath, "Update installed successfully.")
		writeInstallRecord(healthMarkerPath, record, "installed", expectedVersion, "Update installed successfully", 0)

		return 0
	}
	helperLog(logPath, "Healthy startup was not confirmed within %s; rolling back.", helperHealthTimeout)
	progress.Set("The new version did not open in time. Putting the previous version back...")
	terminateProcessTree(launch.Process.Pid)
	time.Sleep(500 * time.Millisecond)
	if _, err := retryFileOperation(func() error { return restoreRollbackExecutable(rollbackPath, target, meta) }, fileLockBudget, sleep); err != nil {
		return fail(13, oldVersion, err.Error(), "Rollback restore failed: %v", err)
	}
	rollbackLaunch, err := reopenPreviousApplication(target, oldVersion, oldHash)
	if err != nil {
		return fail(16, oldVersion, err.Error(), "Rollback relaunch failed: %v", err)
	}
	helperLog(logPath, "Previous version restored and relaunched. PID=%d", rollbackLaunch.Process.Pid)
	return fail(17, oldVersion, "", "Rollback complete")
}

func extractHealthToken(args []string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--health-token" {
			return args[i+1]
		}
	}
	return ""
}

func hasArgument(args []string, name string) bool {
	for _, arg := range args {
		if arg == name {
			return true
		}
	}
	return false
}

func (a *application) writeHealthMarker(token string, visible bool) {
	if strings.TrimSpace(a.update.healthMarkerPath) == "" {
		return
	}
	executable, _ := os.Executable()
	a.mu.Lock()
	uiReady, asking := a.uiReady, a.webViewSetupRunning
	a.mu.Unlock()
	marker := healthMarker{
		AppID:                  applicationID,
		Version:                appVersion,
		PID:                    os.Getpid(),
		ExecutablePath:         executable,
		HealthToken:            token,
		StartedAtUTC:           time.Now().UTC().Format(time.RFC3339),
		VisibleWindowConfirmed: visible,
		UIReady:                uiReady,
		AsksForWebView:         asking,
	}
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return
	}
	temp := a.update.healthMarkerPath + ".tmp"
	if os.WriteFile(temp, data, 0o644) == nil {
		_ = atomicReplaceFile(temp, a.update.healthMarkerPath)
	}
}

func (a *application) ownApplicationWindow() uintptr {
	if host := a.builtInWindow(); host != nil {
		return host.visibleWindow()
	}
	a.mu.Lock()
	profile := a.browserProfileDirectory
	native := a.nativeWindowHWND
	a.mu.Unlock()
	// The native window (docs/NATIVE_UI.md) is the application's own window.
	if native != 0 {
		if visible, _, _ := procIsWindowVisible.Call(native); visible != 0 {
			return native
		}
		return 0
	}
	if profile == "" {
		return 0
	}
	for _, window := range scopedBrowserWindows(profile) {
		if isApplicationTitle(windowText(window)) {
			return window
		}
	}
	return 0
}
func (a *application) closeOwnApplicationWindow() {
	if host := a.builtInWindow(); host != nil {
		host.close(10 * time.Second)
		return
	}
	a.mu.Lock()
	profile := a.browserProfileDirectory
	closeNative := a.nativeWindowClose
	a.mu.Unlock()
	if closeNative != nil {
		closeNative()
		return
	}
	if profile != "" {
		_ = closeScopedBrowser(profile)
	}
}

func (a *application) confirmHealthyWindowAndMark(token string) {
	deadline := time.Now().Add(appHealthTimeout)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		ready := a.uiReady
		a.mu.Unlock()
		if hwnd := a.ownApplicationWindow(); ready && hwnd != 0 {
			a.startWindowPersistence(hwnd)
			a.writeHealthMarker(token, true)
			a.logUpdate("Healthy startup confirmed: visible owned window and rendered interface")
			go a.cleanupAfterHealthyUpdate()
			return
		}
		select {
		case <-a.shutdown:
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
	a.logUpdate("Healthy startup was not confirmed")
}

func (a *application) handleUIReady(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	if request.Method != http.MethodPost {
		writeJSON(response, http.StatusMethodNotAllowed, map[string]any{"error": "POST is required"})
		return
	}
	a.mu.Lock()
	firstPaint := !a.uiReady
	a.uiReady = true
	a.mu.Unlock()
	a.startUpdateScheduler()
	if firstPaint {
		go a.refreshDesktopIcons()
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true})
}

func (a *application) startUpdateScheduler() {
	a.update.schedulerOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			a.runUpdateScheduler(ticker.C)
		}()
	})
}

func (a *application) runUpdateScheduler(ticks <-chan time.Time) {
	a.update.mu.Lock()
	a.update.lastAttempt = time.Time{}
	a.update.mu.Unlock()
	// Called only after the authenticated UI has painted; network work runs separately.
	_ = a.beginUpdateCheck(false, false)
	for {
		select {
		case <-ticks:
			_ = a.beginUpdateCheck(false, false)
		case <-a.shutdown:
			return
		}
	}
}

// writeInstallRecord writes Health\last-update.json with the result of this
// install attempt. version is the version left installed.
// The helper waits helperHealthTimeout for the new version to confirm a
// visible, rendered window; the new version looks for its window for
// appHealthTimeout. Both allow the built-in window's first start
// (webViewStartTimeout) plus time for security software to scan a new
// executable: a 45-second limit rolled back healthy updates that were slow
// to open their first window, and the person then saw the same update again.
const (
	appHealthTimeout    = webViewStartTimeout + 30*time.Second
	helperHealthTimeout = appHealthTimeout + 30*time.Second
	fileLockBudget      = 20 * time.Second
)

func writeInstallRecord(healthPath string, record installRecord, status, version, message string, code int) {
	record.Status = status
	record.Version = version
	record.Message = message
	record.Code = code
	record.Time = time.Now().UTC().Format(time.RFC3339)
	data, _ := json.Marshal(record)
	_ = os.MkdirAll(filepath.Dir(healthPath), 0o755)
	path := filepath.Join(filepath.Dir(healthPath), "last-update.json")
	if os.WriteFile(path+".tmp", data, 0600) == nil {
		_ = atomicReplaceFile(path+".tmp", path)
	}
}

// Windows locks the helper's executable while it runs. Retry owned ready-file
// cleanup after healthy confirmation, letting that helper finish first.
func (a *application) cleanupAfterHealthyUpdate() {
	for i := 0; i < 90; i++ {
		if validateDownloadedExecutable(a.update.readyPath, appVersion) != nil {
			return
		}
		if os.Remove(a.update.readyPath) == nil {
			a.logUpdate("Cleaned the completed update helper executable")
			return
		}
		select {
		case <-a.shutdown:
			return
		case <-time.After(time.Second):
		}
	}
}

// setUpdatePrefs changes Automatic update checks and Remind me tomorrow
// (rule 332). Turning automatic checks back on lets the next tick check.
func (a *application) setUpdatePrefs(autoCheck *bool, remind *string) error {
	a.update.mu.Lock()
	prefs := a.update.prefs
	a.update.mu.Unlock()
	if autoCheck != nil {
		prefs.AutoCheck = *autoCheck
	}
	if remind != nil {
		next, err := prefs.remindLater(*remind, time.Now())
		if err != nil {
			return err
		}
		prefs = next
	}
	if err := saveUpdatePrefs(a.update.settingsDir, prefs); err != nil {
		return fmt.Errorf("The update settings could not be saved: %w", err)
	}
	a.update.mu.Lock()
	a.update.prefs = prefs
	a.update.mu.Unlock()
	if autoCheck != nil {
		a.logUpdate("Automatic update checks turned %s", map[bool]string{true: "on", false: "off"}[prefs.AutoCheck])
	}
	return nil
}
