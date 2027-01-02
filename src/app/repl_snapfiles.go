package main

// Files in use on the old server's data drives (rule 208): robocopy cannot
// open a file a program holds (SQL Server databases, error 32 or 33), so
// the console asks the old server's agent for those files. The agent takes
// one Volume Shadow Copy of that drive (non-persistent, auto-release, copy
// type, never deleted by hand: rule 35) and streams each file from it. Only
// the 4 MB chunks whose hash differs from the copy already here travel.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	replSnapChunk       = 4 << 20
	replSnapIdle        = 10 * time.Minute
	replSnapMaxSessions = 4
	replSnapBodyLimit   = 48 << 20
	replSnapEnd         = ^uint64(0)
	// replSnapSkip frames carry no data: their length is how many bytes the
	// agent read and found already the same here, so the console's progress
	// moves while a large file that barely changed is compared (64 KB/s
	// shown on P_ROD_log.ldf, 2026-12-09, counted only what was sent).
	replSnapSkip      = ^uint64(0) - 1
	replSnapSkipEvery = 64 << 20
)

var (
	replSnapDrive          = regexp.MustCompile(`^[A-Za-z]$`)
	replSnapStreamIdle     = 5 * time.Minute
	errReplSnapCut         = errors.New("the copy from the shadow copy was cut off")
	errReplSnapGone        = errors.New("the file is no longer on the old server")
	errReplSnapIdleTimeout = errors.New("the copy from the shadow copy timed out after receiving no data")
	errReplSnapNoOffset    = errors.New("the old server's agent did not confirm the resume offset")
)

// replSnapKeepAlive is how often Windows asks whether the old server still
// has this connection while nothing arrives on it. After ten questions without
// an answer (40 seconds) the connection ends. A network that went away and came
// back left one that only the five minutes of replSnapStreamIdle ended, with
// the services of a cutover down (rule 713). A busy agent still answers them.
const replSnapKeepAlive = 4 * time.Second

// replSnapRelPath accepts only a path inside the drive: relative, no "..",
// no colon (alternate streams, drives), no device or UNC prefix.
func replSnapRelPath(p string) (string, error) {
	p = strings.ReplaceAll(strings.TrimSpace(p), "/", `\`)
	if strings.HasPrefix(p, `\\`) {
		return "", fmt.Errorf("%q is not a file path on the drive", p)
	}
	p = strings.TrimLeft(p, `\`)
	if p == "" || strings.Contains(p, ":") || strings.ContainsAny(p, "*?\"<>|\x00") {
		return "", fmt.Errorf("%q is not a file path on the drive", p)
	}
	for _, part := range strings.Split(p, `\`) {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("%q is not a file path on the drive", p)
		}
	}
	return p, nil
}

func replSnapJoin(root, rel string) string {
	sep := string(os.PathSeparator)
	return strings.TrimRight(root, `\/`) + sep + strings.ReplaceAll(rel, `\`, sep)
}

// replSnapOpener takes a shadow copy of one drive of this computer and
// returns the folder its files are read from. Set on Windows.
var replSnapOpener func(drive string) (root string, release func(), err error)

type replSnapSession struct {
	drive, root string
	release     func()
	used        time.Time
	busy        int
}

type replSnapTable struct {
	mu       sync.Mutex
	sessions map[string]*replSnapSession
	ticker   sync.Once
}

var replSnaps = &replSnapTable{}

func (t *replSnapTable) detachExpiredLocked(now time.Time, evictIdleDrive string) []*replSnapSession {
	var expired []*replSnapSession
	for id, s := range t.sessions {
		if s.busy != 0 {
			continue
		}
		if now.Sub(s.used) > replSnapIdle || (evictIdleDrive != "" && strings.EqualFold(s.drive, evictIdleDrive)) {
			expired = append(expired, s)
			delete(t.sessions, id)
		}
	}
	return expired
}

func releaseSnapSessions(sessions []*replSnapSession) {
	for _, s := range sessions {
		if s != nil && s.release != nil {
			s.release()
		}
	}
}

func (t *replSnapTable) reap(now time.Time) {
	t.mu.Lock()
	expired := t.detachExpiredLocked(now, "")
	t.mu.Unlock()
	releaseSnapSessions(expired)
}

func (t *replSnapTable) activeCount() int {
	t.mu.Lock()
	expired := t.detachExpiredLocked(time.Now(), "")
	n := len(t.sessions)
	t.mu.Unlock()
	releaseSnapSessions(expired)
	return n
}

func (t *replSnapTable) open(drive string) (string, error) {
	if !replSnapDrive.MatchString(drive) {
		return "", fmt.Errorf("%q is not a drive letter", drive)
	}
	drive = strings.ToUpper(drive)
	if replSnapOpener == nil {
		return "", errors.New("this server cannot take a shadow copy of its drives")
	}
	t.ticker.Do(func() {
		go func() {
			for range time.Tick(time.Minute) {
				t.reap(time.Now())
			}
		}()
	})
	// Evict expired sessions and any idle orphan session for this same drive
	// (e.g. left behind when a console restarted mid-pass) outside t.mu before
	// opening a fresh shadow copy.
	t.mu.Lock()
	expired := t.detachExpiredLocked(time.Now(), drive)
	tooMany := len(t.sessions) >= replSnapMaxSessions
	t.mu.Unlock()
	releaseSnapSessions(expired)
	if tooMany {
		return "", errors.New("too many shadow copies are open on this server; try again in a few minutes")
	}
	root, release, err := replSnapOpener(drive)
	if err != nil {
		return "", err
	}
	raw := make([]byte, 16)
	rand.Read(raw)
	id := hex.EncodeToString(raw)
	t.mu.Lock()
	moreExpired := t.detachExpiredLocked(time.Now(), drive)
	if len(t.sessions) >= replSnapMaxSessions {
		t.mu.Unlock()
		releaseSnapSessions(moreExpired)
		if release != nil {
			release()
		}
		return "", errors.New("too many shadow copies are open on this server; try again in a few minutes")
	}
	if t.sessions == nil {
		t.sessions = map[string]*replSnapSession{}
	}
	t.sessions[id] = &replSnapSession{drive: drive, root: root, release: release, used: time.Now()}
	t.mu.Unlock()
	releaseSnapSessions(moreExpired)
	return id, nil
}

func (t *replSnapTable) take(id string) (*replSnapSession, func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.sessions[id]
	if s == nil {
		return nil, nil
	}
	s.busy++
	s.used = time.Now()
	return s, func() {
		t.mu.Lock()
		s.busy--
		s.used = time.Now()
		t.mu.Unlock()
	}
}

func (t *replSnapTable) close(id string) {
	t.mu.Lock()
	s := t.sessions[id]
	delete(t.sessions, id)
	t.mu.Unlock()
	if s != nil && s.release != nil {
		s.release()
	}
}

func (t *replSnapTable) closeAll() {
	t.mu.Lock()
	var all []*replSnapSession
	for id, s := range t.sessions {
		all = append(all, s)
		delete(t.sessions, id)
	}
	t.mu.Unlock()
	releaseSnapSessions(all)
}

// replSnapRequest asks for one file; Hashes are the SHA-256 of each chunk
// of the copy already here starting at Offset, joined and base64 encoded.
type replSnapRequest struct {
	ID     string `json:"id"`
	Drive  string `json:"drive,omitempty"`
	Path   string `json:"path,omitempty"`
	Hashes string `json:"hashes,omitempty"`
	// Skips says the console reads replSnapSkip frames (3.5.44 and later).
	// Consoles before it refuse them as a bad chunk, so an agent sends them
	// only when asked.
	Skips          bool   `json:"skips,omitempty"`
	Offset         int64  `json:"offset,omitempty"`
	SourceSize     int64  `json:"sourceSize,omitempty"`
	SourceModified string `json:"sourceModified,omitempty"`
}

type replSnapSourceFile interface {
	io.ReadCloser
	io.Seeker
}

var replSnapOpenFile = func(path string) (replSnapSourceFile, os.FileInfo, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		file.Close()
		if err == nil {
			err = errors.New("not a file")
		}
		return nil, nil, err
	}
	return file, info, nil
}

var vsJournalHandler http.HandlerFunc

// vsSecHashHandler answers "sechashes", every item's security hash of a
// drive in bulk (rule 301). Nil on computers that cannot read them.
var vsSecHashHandler http.HandlerFunc
var liveNICHandler http.HandlerFunc

// rtFactsHandler answers "rtfacts", the agent's read-only real-time
// readiness facts (rule 271). Nil on computers that cannot read them.
var rtFactsHandler http.HandlerFunc

// replServeSnap answers snapopen, snapfile, snaplinks and snapclose. It
// returns false for any other action.
func replServeSnap(w http.ResponseWriter, request *http.Request, action string) bool {
	if action == "liveadapters" && liveNICHandler != nil {
		liveNICHandler(w, request)
		return true
	}
	if action == "rtfacts" && rtFactsHandler != nil {
		rtFactsHandler(w, request)
		return true
	}
	if action == "readsweep" && vsSweepHandler != nil {
		vsSweepHandler(w, request)
		return true
	}
	if action == "sechashes" && vsSecHashHandler != nil {
		vsSecHashHandler(w, request)
		return true
	}
	if action == "filejournal" && vsJournalHandler != nil {
		vsJournalHandler(w, request)
		return true
	}
	if action == "snaplinks" {
		return replServeSnapLinks(w, request)
	}
	if action != "snapopen" && action != "snapfile" && action != "snapclose" {
		return false
	}
	var body replSnapRequest
	if request.Method != http.MethodPost || json.NewDecoder(io.LimitReader(request.Body, replSnapBodyLimit)).Decode(&body) != nil {
		vmReceiverError(w, http.StatusBadRequest, "bad request")
		return true
	}
	switch action {
	case "snapopen":
		if !replSnapDrive.MatchString(body.Drive) {
			vmReceiverError(w, http.StatusConflict, fmt.Sprintf("%q is not a drive letter", body.Drive))
			return true
		}
		if replSnapOpener == nil {
			vmReceiverError(w, http.StatusConflict, "this server cannot take a shadow copy of its drives")
			return true
		}
		replSnaps.mu.Lock()
		expired := replSnaps.detachExpiredLocked(time.Now(), strings.ToUpper(body.Drive))
		tooMany := len(replSnaps.sessions) >= replSnapMaxSessions
		replSnaps.mu.Unlock()
		releaseSnapSessions(expired)
		if tooMany {
			vmReceiverError(w, http.StatusConflict, "too many shadow copies are open on this server; try again in a few minutes")
			return true
		}
		// Stream leading whitespace keepalives (valid RFC 8259 JSON) while VSS
		// creates the snapshot set so busy DCs/SQL servers whose writers take
		// minutes never trip the console's idle timer or firewall timeouts.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte(" "))
		if flusher != nil {
			flusher.Flush()
		}
		type openResult struct {
			id  string
			err error
		}
		ch := make(chan openResult, 1)
		go func() {
			id, err := replSnaps.open(body.Drive)
			ch <- openResult{id: id, err: err}
		}()
		interval := replSnapLinksKeepalive
		if interval <= 0 {
			interval = 10 * time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case res := <-ch:
				if res.err != nil {
					_ = json.NewEncoder(w).Encode(map[string]string{"error": res.err.Error()})
				} else if encErr := json.NewEncoder(w).Encode(map[string]string{"id": res.id}); encErr != nil || request.Context().Err() != nil {
					replSnaps.close(res.id)
					return true
				}
				if flusher != nil {
					flusher.Flush()
				}
				return true
			case <-ticker.C:
				if _, err := w.Write([]byte("\n")); err != nil {
					go func() {
						if res := <-ch; res.err == nil && res.id != "" {
							replSnaps.close(res.id)
						}
					}()
					return true
				}
				if flusher != nil {
					flusher.Flush()
				}
			case <-request.Context().Done():
				go func() {
					if res := <-ch; res.err == nil && res.id != "" {
						replSnaps.close(res.id)
					}
				}()
				return true
			}
		}
	case "snapclose":
		replSnaps.close(body.ID)
		vmReceiverJSON(w, map[string]bool{"ok": true})
	case "snapfile":
		session, done := replSnaps.take(body.ID)
		if session == nil {
			vmReceiverError(w, http.StatusGone, "the shadow copy was closed; open it again")
			return true
		}
		defer done()
		rel, err := replSnapRelPath(body.Path)
		if err != nil {
			vmReceiverError(w, http.StatusBadRequest, err.Error())
			return true
		}
		if body.Offset < 0 || body.Offset%replSnapChunk != 0 {
			vmReceiverError(w, http.StatusBadRequest, "bad offset")
			return true
		}
		have, err := base64.StdEncoding.DecodeString(body.Hashes)
		if err != nil || len(have)%sha256.Size != 0 {
			vmReceiverError(w, http.StatusBadRequest, "bad chunk hashes")
			return true
		}
		file, info, err := replSnapOpenFile(replSnapJoin(session.root, rel))
		if err != nil {
			if os.IsNotExist(err) {
				vmReceiverError(w, http.StatusNotFound, errReplSnapGone.Error())
			} else if err.Error() == "not a file" {
				vmReceiverError(w, http.StatusBadRequest, "not a file")
			} else {
				vmReceiverError(w, http.StatusConflict, err.Error())
			}
			return true
		}
		defer file.Close()
		startOffset := int64(0)
		hashBaseIndex := int(body.Offset / replSnapChunk)
		if body.Offset > 0 && body.Offset <= info.Size() {
			sizeMatches := body.SourceSize <= 0 || info.Size() == body.SourceSize
			modMatches := body.SourceModified == "" || info.ModTime().UTC().Format(time.RFC3339Nano) == body.SourceModified
			if sizeMatches && modMatches {
				if _, err := file.Seek(body.Offset, io.SeekStart); err != nil {
					vmReceiverError(w, http.StatusConflict, err.Error())
					return true
				}
				startOffset = body.Offset
			}
		}
		replSnapStreamCtx(request.Context(), w, file, info, startOffset, hashBaseIndex, have, body.Skips)
	}
	return true
}

func replSnapStream(w http.ResponseWriter, file io.Reader, info os.FileInfo, have []byte, skips bool) {
	replSnapStreamCtx(context.Background(), w, file, info, 0, 0, have, skips)
}

func replSnapStreamAt(w http.ResponseWriter, file io.Reader, info os.FileInfo, startOffset int64, hashBaseIndex int, have []byte, skips bool) {
	replSnapStreamCtx(context.Background(), w, file, info, startOffset, hashBaseIndex, have, skips)
}

func replSnapStreamCtx(ctx context.Context, w http.ResponseWriter, file io.Reader, info os.FileInfo, startOffset int64, hashBaseIndex int, have []byte, skips bool) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Snap-Size", strconv.FormatInt(info.Size(), 10))
	w.Header().Set("X-Snap-Modified", info.ModTime().UTC().Format(time.RFC3339Nano))
	w.Header().Set("X-Snap-Chunk", strconv.Itoa(replSnapChunk))
	w.Header().Set("X-Snap-Offset", strconv.FormatInt(startOffset, 10))
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	// Send the headers now: a file whose chunks all match is read to the
	// end before anything else is written, and the console waited for the
	// headers that long (MSSQL\LOG\P_ROD_log.ldf, 2026-12-09).
	if flusher != nil {
		flusher.Flush()
	}
	buffer := make([]byte, replSnapChunk)
	var sparse *replSparseMap
	if f, ok := file.(*os.File); ok && replSnapAllocation != nil {
		sparse = replSnapAllocation(f, info)
	}
	var emptyHash [sha256.Size]byte
	if sparse != nil {
		emptyHash = sha256.Sum256(buffer)
	}
	var frame [12]byte
	var skipped int64
	lastSend := time.Now()
	sendSkipped := func() bool {
		if skipped == 0 || !skips {
			skipped = 0
			return true
		}
		binary.BigEndian.PutUint64(frame[:8], replSnapSkip)
		binary.BigEndian.PutUint32(frame[8:], uint32(skipped))
		skipped = 0
		if _, werr := w.Write(frame[:]); werr != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		lastSend = time.Now()
		return true
	}
	startIndex := int(startOffset / replSnapChunk)
	for index := startIndex; ; index++ {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		hole, err := sparse.skip(int64(index) * replSnapChunk)
		if err != nil {
			return // no end frame, as for a failed read
		}
		n := replSnapChunk
		if !hole {
			n, err = io.ReadFull(file, buffer)
		}
		if n > 0 {
			matched := false
			if index >= hashBaseIndex {
				at := (index - hashBaseIndex) * sha256.Size
				if at+sha256.Size <= len(have) {
					sum := emptyHash
					if !hole {
						sum = sha256.Sum256(buffer[:n])
					}
					matched = bytes.Equal(have[at:at+sha256.Size], sum[:])
				}
			}
			if matched {
				skipped += int64(n)
				if (skipped >= replSnapSkipEvery || time.Since(lastSend) >= 30*time.Second) && !sendSkipped() {
					return
				}
			} else {
				if !sendSkipped() {
					return
				}
				binary.BigEndian.PutUint64(frame[:8], uint64(index)*replSnapChunk)
				binary.BigEndian.PutUint32(frame[8:], uint32(n))
				if _, werr := w.Write(frame[:]); werr != nil {
					return
				}
				if hole {
					// A stale nonzero destination chunk still needs replacing.
					for i := range buffer {
						buffer[i] = 0
					}
				}
				if _, werr := w.Write(buffer[:n]); werr != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
				lastSend = time.Now()
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return // no end frame: the console sees the stream was cut
		}
	}
	if !sendSkipped() {
		return
	}
	binary.BigEndian.PutUint64(frame[:8], replSnapEnd)
	binary.BigEndian.PutUint32(frame[8:], 0)
	w.Write(frame[:])
}

// replSnapReader is what the console needs from an agent that can read its
// files from a shadow copy. Older agents answer "not found" to these calls.
type replSnapReader interface {
	SnapOpen(ctx context.Context, drive string) (string, error)
	SnapFile(ctx context.Context, id, rel string, hashes []byte, apply func(offset int64, data []byte) error) (int64, time.Time, error)
	SnapClose(ctx context.Context, id string) error
}

type replSnapStreamMeta struct {
	StartOffset int64
	Size        int64
	Modified    time.Time
}

type replSnapOffsetReader interface {
	SnapFileAt(ctx context.Context, id, rel string, offset, sourceSize int64, sourceModified time.Time, hashes []byte, onHeader func(replSnapStreamMeta), apply func(offset int64, data []byte) error) (replSnapStreamMeta, error)
}

type replSnapIdleBody struct {
	rc        io.ReadCloser
	timer     *time.Timer
	idle      time.Duration
	cancel    context.CancelFunc
	idleFired *atomic.Bool
}

func (b *replSnapIdleBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if n > 0 && b.timer != nil && b.idle > 0 {
		b.timer.Reset(b.idle)
	}
	if err != nil && b.idleFired != nil && b.idleFired.Load() {
		return n, errReplSnapIdleTimeout
	}
	return n, err
}

func (b *replSnapIdleBody) Close() error {
	if b.timer != nil {
		b.timer.Stop()
	}
	err := b.rc.Close()
	if b.cancel != nil {
		b.cancel()
	}
	return err
}

// snapClient is the agent client without an overall time limit: instead of a
// fixed total timeout, snapPost enforces an idle timeout that resets whenever
// headers or stream bytes arrive.
func (c *replAgentClient) snapClient() *http.Client {
	c.snapOnce.Do(func() {
		transport, ok := c.client.Transport.(*http.Transport)
		if !ok {
			c.snapHTTP = &http.Client{Transport: c.client.Transport}
			return
		}
		clone := transport.Clone()
		clone.ResponseHeaderTimeout = 0
		clone.DialContext = replDialAny((&net.Dialer{Timeout: 30 * time.Second, KeepAlive: replSnapKeepAlive}).DialContext, net.DefaultResolver.LookupIPAddr, time.Second)
		c.snapHTTP = &http.Client{Transport: clone}
	})
	return c.snapHTTP
}

// replSnapShouldRetryReset reports a transport error caused by a stale pooled
// keep-alive socket or peer reset before any HTTP response headers arrived.
func replSnapShouldRetryReset(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	low := strings.ToLower(err.Error())
	for _, token := range []string{"forcibly closed", "connection reset", "broken pipe", "use of closed network connection", "eof"} {
		if strings.Contains(low, token) {
			return true
		}
	}
	return false
}

func (c *replAgentClient) snapPost(ctx context.Context, action string, body interface{}) (*http.Response, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "https", Host: c.address, Path: replAgentPath + action}
	idle := replSnapStreamIdle
	var response *http.Response
	var reqCtx context.Context
	var cancel context.CancelFunc
	var idleFired atomic.Bool
	var timer *time.Timer
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			c.snapClient().CloseIdleConnections()
		}
		idleFired.Store(false)
		reqCtx, cancel = context.WithCancel(ctx)
		timer = nil
		if idle > 0 {
			timer = time.AfterFunc(idle, func() {
				idleFired.Store(true)
				cancel()
			})
		}
		request, reqErr := http.NewRequestWithContext(reqCtx, http.MethodPost, u.String(), bytes.NewReader(raw))
		if reqErr != nil {
			if timer != nil {
				timer.Stop()
			}
			cancel()
			return nil, reqErr
		}
		request.Header.Set("Authorization", "Bearer "+c.key)
		response, err = c.snapClient().Do(request)
		if err == nil {
			break
		}
		if timer != nil {
			timer.Stop()
		}
		cancel()
		if idleFired.Load() {
			return nil, errReplSnapIdleTimeout
		}
		if attempt == 0 && ctx.Err() == nil && replSnapShouldRetryReset(err) {
			continue
		}
		return nil, err
	}
	if timer != nil {
		timer.Reset(idle)
	}
	if response.StatusCode != http.StatusOK {
		if timer != nil {
			timer.Stop()
		}
		defer func() {
			response.Body.Close()
			cancel()
		}()
		var problem struct {
			Error string `json:"error"`
		}
		json.NewDecoder(io.LimitReader(response.Body, 1<<16)).Decode(&problem)
		if response.StatusCode == http.StatusNotFound && problem.Error == errReplSnapGone.Error() {
			return nil, errReplSnapGone
		}
		if problem.Error == "" || problem.Error == "not found" {
			if response.StatusCode == http.StatusNotFound {
				return nil, errors.New("the old server's agent is older and cannot read files from a shadow copy; install this version's agent there")
			}
			problem.Error = response.Status
		}
		return nil, errors.New(problem.Error)
	}
	response.Body = &replSnapIdleBody{rc: response.Body, timer: timer, idle: idle, cancel: cancel, idleFired: &idleFired}
	return response, nil
}

func (c *replAgentClient) SnapOpen(ctx context.Context, drive string) (string, error) {
	response, err := c.snapPost(ctx, "snapopen", replSnapRequest{Drive: drive})
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	var answer struct {
		ID    string `json:"id"`
		Error string `json:"error,omitempty"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<16)).Decode(&answer); err != nil {
		if errors.Is(err, errReplSnapIdleTimeout) {
			return "", err
		}
		return "", errors.New("the agent did not open a shadow copy")
	}
	if answer.Error != "" {
		return "", errors.New(answer.Error)
	}
	if answer.ID == "" {
		return "", errors.New("the agent did not open a shadow copy")
	}
	return answer.ID, nil
}

func (c *replAgentClient) SnapClose(ctx context.Context, id string) error {
	response, err := c.snapPost(ctx, "snapclose", replSnapRequest{ID: id})
	if err != nil {
		return err
	}
	response.Body.Close()
	if c.snapHTTP != nil {
		c.snapHTTP.CloseIdleConnections()
	}
	return nil
}

func (c *replAgentClient) SnapFile(ctx context.Context, id, rel string, hashes []byte, apply func(int64, []byte) error) (int64, time.Time, error) {
	meta, err := c.SnapFileAt(ctx, id, rel, 0, 0, time.Time{}, hashes, nil, apply)
	return meta.Size, meta.Modified, err
}

func (c *replAgentClient) SnapFileAt(ctx context.Context, id, rel string, offset, sourceSize int64, sourceModified time.Time, hashes []byte, onHeader func(replSnapStreamMeta), apply func(int64, []byte) error) (replSnapStreamMeta, error) {
	req := replSnapRequest{
		ID:     id,
		Path:   rel,
		Hashes: base64.StdEncoding.EncodeToString(hashes),
		Skips:  true,
		Offset: offset,
	}
	if offset > 0 {
		if sourceSize > 0 {
			req.SourceSize = sourceSize
		}
		if !sourceModified.IsZero() {
			req.SourceModified = sourceModified.UTC().Format(time.RFC3339Nano)
		}
	}
	response, err := c.snapPost(ctx, "snapfile", req)
	if err != nil {
		return replSnapStreamMeta{}, err
	}
	defer response.Body.Close()
	if offset > 0 && response.Header.Get("X-Snap-Offset") == "" {
		return replSnapStreamMeta{}, errReplSnapNoOffset
	}
	if raw := response.Header.Get("X-Snap-Offset"); raw != "" && raw != "0" {
		// A changed source may fall back to zero. Every positive offset
		// must be the one this reader confirmed for that file version.
		if offset <= 0 || raw != strconv.FormatInt(offset, 10) || sourceSize < offset || sourceModified.IsZero() ||
			response.Header.Get("X-Snap-Size") != strconv.FormatInt(sourceSize, 10) || response.Header.Get("X-Snap-Modified") != req.SourceModified {
			return replSnapStreamMeta{}, errReplSnapNoOffset
		}
	}
	return replSnapReadStreamAt(response, onHeader, apply)
}

func replSnapReadStream(response *http.Response, apply func(int64, []byte) error) (int64, time.Time, error) {
	meta, err := replSnapReadStreamAt(response, nil, apply)
	return meta.Size, meta.Modified, err
}

func replSnapReadStreamAt(response *http.Response, onHeader func(replSnapStreamMeta), apply func(int64, []byte) error) (replSnapStreamMeta, error) {
	size, err := strconv.ParseInt(response.Header.Get("X-Snap-Size"), 10, 64)
	if err != nil || size < 0 {
		return replSnapStreamMeta{}, errors.New("the agent did not say how large the file is")
	}
	modified, _ := time.Parse(time.RFC3339Nano, response.Header.Get("X-Snap-Modified"))
	startOffset := int64(0)
	if rawOff := response.Header.Get("X-Snap-Offset"); rawOff != "" {
		parsedOff, oerr := strconv.ParseInt(rawOff, 10, 64)
		if oerr != nil || parsedOff < 0 || parsedOff%replSnapChunk != 0 || parsedOff > size {
			return replSnapStreamMeta{}, errors.New("the agent sent a bad offset")
		}
		startOffset = parsedOff
	}
	meta := replSnapStreamMeta{StartOffset: startOffset, Size: size, Modified: modified}
	if onHeader != nil {
		onHeader(meta)
	}
	var frame [12]byte
	buffer := make([]byte, replSnapChunk)
	for {
		if _, err := io.ReadFull(response.Body, frame[:]); err != nil {
			if errors.Is(err, errReplSnapIdleTimeout) {
				return meta, errReplSnapIdleTimeout
			}
			return meta, errReplSnapCut
		}
		offset, length := binary.BigEndian.Uint64(frame[:8]), binary.BigEndian.Uint32(frame[8:])
		if offset == replSnapEnd {
			return meta, nil
		}
		if offset == replSnapSkip {
			// Read and the same here: only progress, never data.
			if err := apply(-int64(length), nil); err != nil {
				return meta, err
			}
			continue
		}
		if length > replSnapChunk || int64(offset)+int64(length) > size || offset%replSnapChunk != 0 {
			return meta, errors.New("the agent sent a bad chunk")
		}
		if _, err := io.ReadFull(response.Body, buffer[:length]); err != nil {
			if errors.Is(err, errReplSnapIdleTimeout) {
				return meta, errReplSnapIdleTimeout
			}
			return meta, errReplSnapCut
		}
		if err := apply(int64(offset), buffer[:length]); err != nil {
			return meta, err
		}
	}
}

// vsSnapHashes is the chunk hash list of a copy here, saved beside the
// copy's size and time so the next pass need not read the copy again.
type vsSnapHashes struct {
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Hashes   string    `json:"hashes"`
}

// vsSnapPartial keeps the last confirmed offset synced to disk on an in-flight
// shadow-copy file transfer so a resumed pass skips already confirmed chunks
// on both source and destination without re-reading them (rule 237).
type vsSnapPartial struct {
	Offset         int64     `json:"offset"`
	SourceSize     int64     `json:"sourceSize"`
	SourceModified time.Time `json:"sourceModified"`
	DestSize       int64     `json:"destSize"`
	DestModified   time.Time `json:"destModified"`
	Hashes         string    `json:"hashes"`
	PrefixDigest   string    `json:"prefixDigest,omitempty"`
}

func vsSnapHashFile(cacheDir, dest string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(dest)))
	return filepath.Join(cacheDir, hex.EncodeToString(sum[:12])+".json")
}

func vsSnapPartFile(cacheDir, dest string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(dest)))
	return filepath.Join(cacheDir, hex.EncodeToString(sum[:12])+".part.json")
}

func vsHashFile(file *os.File) ([]byte, error) {
	return vsHashFileFromFn(file, 0)
}

var vsHashFileFromFn = vsHashFileFrom

func vsHashFileFrom(file *os.File, offset int64) ([]byte, error) {
	var out []byte
	buffer := make([]byte, replSnapChunk)
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	for {
		n, err := io.ReadFull(file, buffer)
		if n > 0 {
			sum := sha256.Sum256(buffer[:n])
			out = append(out, sum[:]...)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// vsSnapCopyFile brings one file here from the agent's shadow copy,
// writing only the chunks that differ. It returns the bytes sent.
func vsSnapCopyFile(ctx context.Context, reader replSnapReader, id, rel, dest, cacheDir string) (int64, error) {
	return vsSnapCopyFileProgress(ctx, reader, id, rel, dest, cacheDir, nil)
}

// vsSnapCopyFileProgress is vsSnapCopyFile that reports each chunk it
// writes (its length) to progress, so the drive's row can show it moving.
func vsSnapCopyFileProgress(ctx context.Context, reader replSnapReader, id, rel, dest, cacheDir string, progress func(int64)) (int64, error) {
	var detailed func(vsSnapFileProgress)
	if progress != nil {
		detailed = func(fp vsSnapFileProgress) {
			if fp.Delta > 0 {
				progress(fp.Delta)
			}
		}
	}
	sent, _, err := vsSnapCopyFileDetailed(ctx, reader, id, rel, dest, cacheDir, detailed)
	return sent, err
}

// vsSnapFileProgress reports per-file shadow-copy advancement, including both
// the bytes advanced in this step and the file's overall position/size.
type vsSnapFileProgress struct {
	Payload  int64 // bytes received, excluding matching chunks
	Delta    int64
	FileDone int64
	FileSize int64
}

func vsSnapCopyFileDetailed(ctx context.Context, reader replSnapReader, id, rel, dest, cacheDir string, progress func(vsSnapFileProgress)) (int64, int64, error) {
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return 0, 0, err
	}
	file, err := vsOpenSnapDestFile(dest)
	if err != nil {
		return 0, 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, 0, err
	}
	var cachePath, partPath string
	if cacheDir != "" {
		cachePath = vsSnapHashFile(cacheDir, dest)
		partPath = vsSnapPartFile(cacheDir, dest)
	}
	var hashes, prefixHashes []byte
	var resumeOffset, srcSize int64
	var srcModified time.Time
	offsetReader, supportsOffset := reader.(replSnapOffsetReader)
	if partPath != "" && supportsOffset {
		var partial vsSnapPartial
		if raw, perr := os.ReadFile(partPath); perr == nil && json.Unmarshal(raw, &partial) == nil &&
			partial.Offset > 0 && partial.SourceSize >= partial.Offset && !partial.SourceModified.IsZero() && partial.Offset%replSnapChunk == 0 && info.Size() >= partial.Offset &&
			partial.DestSize == info.Size() && partial.DestModified.Equal(info.ModTime().UTC()) {
			if decoded := partial.prefix(partPath); decoded != nil {
				prefixHashes = decoded
				resumeOffset = partial.Offset
				srcSize = partial.SourceSize
				srcModified = partial.SourceModified
				if info.Size() > resumeOffset {
					hashes, err = vsHashFileFromFn(file, resumeOffset)
					if err != nil {
						return 0, 0, err
					}
				}
			}
		}
	}
	if resumeOffset == 0 {
		var cached vsSnapHashes
		if cachePath != "" {
			if raw, rerr := os.ReadFile(cachePath); rerr == nil && json.Unmarshal(raw, &cached) == nil && cached.Size == info.Size() && cached.Modified.Equal(info.ModTime().UTC()) {
				hashes, _ = base64.StdEncoding.DecodeString(cached.Hashes)
			}
		}
		if hashes == nil && info.Size() > 0 {
			if hashes, err = vsHashFile(file); err != nil {
				return 0, 0, err
			}
		}
	}
	updated := append([]byte(nil), prefixHashes...)
	updated = append(updated, hashes...)

	var sent, checkpointed, confirmed int64
	var fileDone, fileSize int64
	var streamMeta replSnapStreamMeta
	var writeFailed bool
	confirmed = resumeOffset
	checkpointed = resumeOffset
	fileDone = resumeOffset
	if srcSize > 0 {
		fileSize = srcSize
	}

	var prefixLog vsPrefixLog
	savePartial := func() {
		if partPath == "" || writeFailed || streamMeta.Modified.IsZero() || streamMeta.Size < confirmed {
			return
		}
		aligned := (confirmed / replSnapChunk) * replSnapChunk
		if aligned <= 0 || len(updated) < int(aligned/replSnapChunk)*sha256.Size {
			return
		}
		if err := file.Sync(); err != nil {
			return
		}
		st, err := file.Stat()
		if err != nil {
			return
		}
		record := vsSnapPartial{
			Offset:         aligned,
			SourceSize:     streamMeta.Size,
			SourceModified: streamMeta.Modified,
			DestSize:       st.Size(),
			DestModified:   st.ModTime().UTC(),
		}
		if os.MkdirAll(cacheDir, 0700) != nil || !prefixLog.save(partPath, &record, updated[:int(aligned/replSnapChunk)*sha256.Size]) {
			return
		}
		raw, err := json.Marshal(record)
		if err != nil {
			return
		}
		tmp := partPath + ".tmp"
		if os.WriteFile(tmp, raw, 0600) == nil && os.Rename(tmp, partPath) == nil {
			checkpointed = aligned
		}
	}

	writing, noted := vsWritingOf(ctx), false
	applyChunk := func(offset int64, data []byte) error {
		if data == nil {
			// The agent read -offset bytes that were already the same here.
			if offset < 0 {
				delta := -offset
				fileDone += delta
				if fileSize > 0 && fileDone > fileSize {
					fileDone = fileSize
				}
				if progress != nil {
					progress(vsSnapFileProgress{Delta: delta, Payload: 0, FileDone: fileDone, FileSize: fileSize})
				}
				confirmed += delta
				if confirmed-checkpointed >= replSnapSkipEvery {
					savePartial()
				}
			}
			return nil
		}
		if !noted {
			noted = true
			writing(rel, true)
		}
		if _, err := file.WriteAt(data, offset); err != nil {
			writeFailed = true
			return err
		}
		delta := int64(len(data))
		sent += delta
		fileDone += delta
		if end := offset + delta; end > fileDone {
			fileDone = end
		}
		if fileSize > 0 && fileDone > fileSize {
			fileDone = fileSize
		}
		if progress != nil {
			progress(vsSnapFileProgress{Delta: delta, Payload: delta, FileDone: fileDone, FileSize: fileSize})
		}
		at := int(offset/replSnapChunk) * sha256.Size
		for len(updated) < at+sha256.Size {
			updated = append(updated, make([]byte, sha256.Size)...)
		}
		sum := sha256.Sum256(data)
		copy(updated[at:], sum[:])
		if offset == confirmed {
			confirmed += delta
			if confirmed-checkpointed >= replSnapSkipEvery {
				savePartial()
			}
		}
		return nil
	}

	var size int64
	var modified time.Time
	if supportsOffset {
		onHeader := func(meta replSnapStreamMeta) {
			streamMeta = meta
			fileSize = meta.Size
			if meta.StartOffset == 0 && resumeOffset > 0 {
				confirmed = 0
				checkpointed = 0
				fileDone = 0
			} else {
				if meta.StartOffset > confirmed {
					confirmed = meta.StartOffset
				}
				fileDone = meta.StartOffset
			}
			if progress != nil {
				progress(vsSnapFileProgress{Delta: 0, FileDone: fileDone, FileSize: fileSize})
			}
		}
		streamMeta, err = offsetReader.SnapFileAt(ctx, id, rel, resumeOffset, srcSize, srcModified, hashes, onHeader, applyChunk)
		if errors.Is(err, errReplSnapNoOffset) && resumeOffset > 0 {
			resumeOffset = 0
			confirmed = 0
			checkpointed = 0
			fileDone = 0
			hashes, hErr := vsHashFile(file)
			if hErr != nil {
				return sent, fileSize, hErr
			}
			updated = append([]byte(nil), hashes...)
			streamMeta, err = offsetReader.SnapFileAt(ctx, id, rel, 0, 0, time.Time{}, hashes, onHeader, applyChunk)
		}
		size, modified = streamMeta.Size, streamMeta.Modified
	} else {
		size, modified, err = reader.SnapFile(ctx, id, rel, hashes, applyChunk)
	}
	if size > 0 {
		fileSize = size
	}
	if err != nil {
		if cachePath != "" {
			os.Remove(cachePath) // incomplete whole-file hash; keep confirmed partial offset
		}
		savePartial()
		return sent, fileSize, err
	}
	if err := file.Truncate(size); err != nil {
		return sent, fileSize, err
	}
	chunks := int((size + replSnapChunk - 1) / replSnapChunk)
	if len(updated) > chunks*sha256.Size {
		updated = updated[:chunks*sha256.Size]
	}
	if err := file.Close(); err != nil {
		return sent, fileSize, err
	}
	writing(rel, false)
	if !modified.IsZero() {
		os.Chtimes(dest, modified, modified)
	}
	if partPath != "" {
		_ = os.Remove(partPath)
		_ = os.Remove(partPath + ".sha256")
	}
	if cachePath != "" {
		if after, err := os.Stat(dest); err == nil {
			raw, _ := json.Marshal(vsSnapHashes{Size: after.Size(), Modified: after.ModTime().UTC(), Hashes: base64.StdEncoding.EncodeToString(updated)})
			os.MkdirAll(cacheDir, 0700)
			os.WriteFile(cachePath, raw, 0600)
		}
	}
	return sent, size, nil
}

// vsInUsePaths lists the files robocopy could not open because they were in
// use, denied access over file sharing (error 5), or hit a transient resource
// limit, as paths inside the drive. The paired agent reads them from a shadow
// copy as LocalSystem with backup privileges.
func vsInUsePaths(text, source string) []string {
	root := strings.ToLower(strings.TrimRight(source, `\`)) + `\`
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		m := vsErrorLine.FindStringSubmatch(line)
		if m == nil || (m[1] != "32" && m[1] != "33" && m[1] != "5" && !vsTransientCodes[m[1]]) {
			continue
		}
		what := strings.TrimSpace(m[2])
		if !strings.HasPrefix(what, "Copying File ") {
			continue
		}
		what = strings.TrimSpace(strings.TrimPrefix(what, "Copying File "))
		if !strings.HasPrefix(strings.ToLower(what), root) {
			continue
		}
		rel, err := replSnapRelPath(what[len(root):])
		if err != nil || seen[strings.ToLower(rel)] {
			continue
		}
		seen[strings.ToLower(rel)] = true
		out = append(out, rel)
	}
	return out
}

// vsSnapResult is what a snapshot copy of a drive's in-use files did.
type vsSnapResult struct {
	Copied     []string // copied from the shadow copy
	Gone       []string // no longer on the old server
	Failed     []string // "path: why"
	Bytes      int64    // changed bytes transferred over the wire
	TotalBytes int64    // total verified size of every file in Copied
	Err        error    // the shadow copy could not be opened
}

// vsSnapCopy copies files of one drive from a shadow copy on the old server.
func vsSnapCopy(ctx context.Context, reader replSnapReader, letter, dest, cacheDir string, files []string, log func(string)) vsSnapResult {
	return vsSnapCopyProgress(ctx, reader, letter, dest, cacheDir, files, log, nil)
}

// vsSnapProgress is how far a shadow copy of in-use files has come: the
// file being copied (1-based) of all, cumulative bytes read/sent across
// files, and current-file progress (FileDone of FileSize).
type vsSnapProgress struct {
	File, Files int
	Name        string
	Sent        int64 // bytes examined, including matching chunks (legacy field)
	Payload     int64
	ResumedAt   int64
	FileDone    int64 `json:"fileDone,omitempty"`
	FileSize    int64 `json:"fileSize,omitempty"`
	Waiting     bool  `json:"waiting,omitempty"` // the agent gives no answer
}

// vsSnapLostWait is how long a copy from a shadow copy waits for an agent that
// takes no connection, and vsSnapLostRetry how often it asks meanwhile. Then
// the pass ends: a stopped agent has lost its shadow copy anyway, and asking
// it for every file on the list took more than an hour (rule 535).
var vsSnapLostWait, vsSnapLostRetry = time.Minute, 3 * time.Second

const vsSnapLostText = "the agent on the old server stopped answering, so this file waits for the next copy"

// vsSnapNoConnection reports a request that never reached the agent.
func vsSnapNoConnection(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// vsSnapCutOff reports a connection that ended in the middle of a request.
func vsSnapCutOff(err error) bool {
	var op *net.OpError
	return errors.Is(err, errReplSnapCut) || errors.As(err, &op) && op.Op != "dial"
}

const vsSnapCutText = "the connection to the old server ended again and again, so this file waits for the next copy"

// vsSnapCuts is how often one file goes on after its connection ended.
const vsSnapCuts = 5

// vsSnapCopyProgress is vsSnapCopy that reports its progress as it goes.
func vsSnapCopyProgress(ctx context.Context, reader replSnapReader, letter, dest, cacheDir string, files []string, log func(string), progress func(vsSnapProgress)) vsSnapResult {
	var result vsSnapResult
	id, err := reader.SnapOpen(ctx, letter)
	if err != nil {
		result.Err = err
		return result
	}
	defer reader.SnapClose(context.Background(), id)
	return vsSnapCopyWithID(ctx, reader, id, dest, cacheDir, files, log, progress)
}

var (
	vsHiveLog = regexp.MustCompile(`(?i)\.LOG[12]$`)
	// vsHiveFile is a file of Windows' registry: the server's own, and each
	// person's. Drivers' and components' settings are kept the same way.
	vsHiveFile = regexp.MustCompile(`(?i)(^Windows\\System32\\config\\[^\\.]+$|(^|\\)(ntuser\.dat|usrclass\.dat|amcache\.hve)$)`)
)

// vsWithHiveLogs adds what belongs to the registry files in a list. Windows
// writes a changed setting to SYSTEM.LOG1 or SYSTEM.LOG2 first and to SYSTEM
// much later, so SYSTEM alone can be older than the last change or not open
// at all. The three belong to one moment: they come from the same shadow copy
// whenever one of them does (rule 483). own is how many were asked for.
func vsWithHiveLogs(files []string) (all []string, own int) {
	seen := map[string]bool{}
	for _, f := range files {
		seen[strings.ToLower(f)] = true
	}
	all, own = append([]string{}, files...), len(files)
	for _, f := range files {
		base := vsHiveLog.ReplaceAllString(f, "")
		if !vsHiveFile.MatchString(base) {
			continue
		}
		for _, part := range []string{base, base + ".LOG1", base + ".LOG2"} {
			if !seen[strings.ToLower(part)] {
				seen[strings.ToLower(part)] = true
				all = append(all, part)
			}
		}
	}
	return all, own
}

// vsSnapCopyWithID copies files from an already-opened shadow copy session.
func vsSnapCopyWithID(ctx context.Context, reader replSnapReader, id, dest, cacheDir string, files []string, log func(string), progress func(vsSnapProgress)) vsSnapResult {
	var result vsSnapResult
	var total, payload int64
	files, own := vsWithHiveLogs(files)
	lost := false
	for i, rel := range files {
		if lost {
			if i < own {
				result.Failed = append(result.Failed, rel+": "+vsSnapLostText)
			}
			continue
		}
		if ctx.Err() != nil {
			result.Failed = append(result.Failed, rel+": stopped")
			continue
		}
		at := vsSnapProgress{File: i + 1, Files: len(files), Name: rel, Sent: total, Payload: payload}
		if progress != nil {
			progress(at)
		}
		var report func(vsSnapFileProgress)
		if progress != nil {
			var last time.Time
			var lastSize int64
			report = func(fp vsSnapFileProgress) {
				total += fp.Delta
				payload += fp.Payload
				if fp.Delta == 0 {
					at.ResumedAt = fp.FileDone
				}
				at.Sent, at.Payload = total, payload
				at.FileDone = fp.FileDone
				at.FileSize = fp.FileSize
				now := time.Now()
				sizeChanged := fp.FileSize > 0 && fp.FileSize != lastSize
				completed := fp.FileSize > 0 && fp.FileDone >= fp.FileSize
				if sizeChanged || completed || now.Sub(last) >= time.Second {
					last = now
					lastSize = fp.FileSize
					progress(at)
				}
			}
		}
		var sent int64
		var fileSize int64
		var ferr error
		destPath := replSnapJoin(dest, rel)
		var silent time.Time
		for attempt, cuts := 0, 0; attempt < 2; attempt++ {
			asked := time.Now()
			n, sz, copyErr := vsSnapCopyFileDetailed(ctx, reader, id, rel, destPath, cacheDir, report)
			sent += n
			if sz > 0 {
				fileSize = sz
			}
			ferr = copyErr
			if vsSnapNoConnection(ferr) && ctx.Err() == nil {
				if silent.IsZero() {
					silent = asked
				}
				if time.Since(silent) >= vsSnapLostWait {
					lost, ferr = true, errors.New(vsSnapLostText)
					break
				}
				if progress != nil && !at.Waiting {
					at.Waiting = true
					progress(at)
				}
				select {
				case <-ctx.Done():
				case <-time.After(vsSnapLostRetry):
				}
				attempt--
				continue
			}
			silent, at.Waiting = time.Time{}, false
			if vsSnapCutOff(ferr) && ctx.Err() == nil && cuts < vsSnapCuts {
				// What arrived is kept; the next request goes on after it.
				cuts++
				attempt--
				continue
			}
			if ferr == nil || ctx.Err() != nil || errors.Is(ferr, errReplSnapGone) || n == 0 {
				break
			}
		}
		if report == nil {
			total += sent
		}
		result.Bytes += sent
		switch {
		case errors.Is(ferr, errReplSnapGone) && i >= own:
			// Not every registry file has both logs.
		case errors.Is(ferr, errReplSnapGone):
			result.Gone = append(result.Gone, rel)
		case ferr != nil:
			log(fmt.Sprintf("%s: %v", rel, ferr))
			why := ferr.Error()
			if vsSnapCutOff(ferr) {
				why = vsSnapCutText
			}
			result.Failed = append(result.Failed, rel+": "+why)
		default:
			if fileSize <= 0 {
				if st, serr := os.Stat(destPath); serr == nil && !st.IsDir() {
					fileSize = st.Size()
				}
			}
			result.TotalBytes += fileSize
			if progress != nil && (at.FileSize != fileSize || at.FileDone < fileSize) {
				at.Sent = total
				at.FileSize = fileSize
				at.FileDone = fileSize
				progress(at)
			}
			result.Copied = append(result.Copied, rel)
			log(fmt.Sprintf("%s: copied from the shadow copy (%s changed).", rel, vmFormatBytes(sent)))
		}
	}
	return result
}

// vsSnapCovered: every in-use file robocopy reported was copied from the
// shadow copy (or is gone from the old server).
func vsSnapCovered(inUse []string, result vsSnapResult) bool {
	if result.Err != nil || len(inUse) == 0 {
		return false
	}
	done := map[string]bool{}
	for _, f := range append(append([]string{}, result.Copied...), result.Gone...) {
		done[strings.ToLower(f)] = true
	}
	for _, f := range inUse {
		if !done[strings.ToLower(f)] {
			return false
		}
	}
	return true
}

// vsSnapList keeps the files that needed a shadow copy, so every later pass
// (the final copy above all) copies them again even when robocopy, seeing
// the same size and time, does not try them.
func vsSnapList(previous, inUse []string, result vsSnapResult) []string {
	gone := map[string]bool{}
	for _, f := range result.Gone {
		gone[strings.ToLower(f)] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range append(append([]string{}, previous...), inUse...) {
		key := strings.ToLower(f)
		if gone[key] || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}

func vsSnapNote(result vsSnapResult) string {
	if len(result.Copied) == 0 && len(result.Gone) > 0 {
		return fmt.Sprintf("Copied. %d file(s) that could not be read earlier are no longer on the old server.", len(result.Gone))
	}
	return fmt.Sprintf("Copied. %d locked or restricted file(s) on the old server were copied from a shadow copy there (%s changed).", len(result.Copied), vmFormatBytes(result.Bytes))
}
