// Package engine is the native interface's link to the app's engine. It
// sends the same requests the web page sends, to the same /api/ routes with
// the same session token, so every check the engine makes (validation,
// approvals, ownership, consent) applies to the native interface unchanged.
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"serverinventory/src/app/nativeui/loose"
)

// TokenHeader carries the app token, as the page's XHR wrapper sends it
// (main.go authorize reads X-App-Token).
const TokenHeader = "X-App-Token"

// Client talks to one running engine.
type Client struct {
	base  string
	token string
	http  *http.Client
	// stream has no overall timeout, for long polls and event streams.
	stream *http.Client
	// OnMismatch hears of a value in an answer that is not of the kind the
	// window expects. The rest of the answer is used all the same, as the
	// page would.
	OnMismatch func(path string, err error)
}

// New makes a client for the engine at base (http://127.0.0.1:port) with the
// session token the engine gave its main window.
func New(base, token string) *Client {
	return &Client{
		base:   strings.TrimRight(base, "/"),
		token:  token,
		http:   &http.Client{},
		stream: &http.Client{},
	}
}

// Error is an engine refusal: its status and the plain message it returned.
type Error struct {
	Status  int
	Message string
	Code    string
	// CanElevate is set when the refusal can be retried with Windows'
	// administrator approval (a Wi-Fi key read).
	CanElevate bool
	// Body is the refusal's JSON, for routes whose refusal carries data
	// (a certificate to trust, a capacity comparison).
	Body []byte
}

// ErrBody is the refusal's JSON (screens read it without importing engine).
func (e *Error) ErrBody() []byte { return e.Body }

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("the engine answered %d", e.Status)
}

func (c *Client) request(ctx context.Context, method, path string, body any) (*http.Request, error) {
	// The loaded report is the engine's one other route a window reads.
	if route, _, _ := strings.Cut(path, "?"); !strings.HasPrefix(path, "/api/") && route != "/report/current" {
		return nil, errors.New("engine routes start with /api/")
	}
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, r)
	if err != nil {
		return nil, err
	}
	addContextHeaders(req)
	req.Header.Set(TokenHeader, c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func readError(res *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	e := &Error{Status: res.StatusCode, Body: b}
	var v struct {
		Error   string `json:"error"`
		Message string `json:"message"`
		Code    string `json:"code"`
		Elevate bool   `json:"canElevate"`
	}
	if json.Unmarshal(b, &v) == nil {
		e.Message, e.Code, e.CanElevate = v.Error, v.Code, v.Elevate
		if e.Message == "" {
			e.Message = v.Message
		}
	}
	return e
}

// readLimit is how long a read may take, whatever limit its screen gave it
// (the page's readLimitMs). Actions have no limit at all, as in the page: a
// slow server's answer is waited for, since giving up on it would show an
// action as failed that the engine still carries out.
var readLimit = 3 * time.Minute

// patient is ctx without its deadline (for a read, with a later one):
// canceling ctx still ends the request.
func patient(ctx context.Context, method string) (context.Context, context.CancelFunc) {
	out, cancel := context.WithCancel(context.Background())
	if method == http.MethodGet {
		until := time.Now().Add(readLimit)
		if d, ok := ctx.Deadline(); ok && d.After(until) {
			until = d
		}
		out, cancel = context.WithDeadline(context.Background(), until)
	}
	go func() {
		select {
		case <-ctx.Done():
			if ctx.Err() == context.Canceled {
				cancel()
			}
		case <-out.Done():
		}
	}()
	return out, cancel
}

// Do sends body as JSON (nil for none) and decodes a JSON answer into out (nil to discard).
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	req, err := c.request(ctx, method, path, body)
	if err != nil {
		return err
	}
	wait, cancel := patient(ctx, method)
	defer cancel()
	res, err := c.http.Do(req.WithContext(wait))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return readError(res)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, res.Body)
		return nil
	}
	err = decode(res.Body, out)
	var kind *json.UnmarshalTypeError
	if errors.As(err, &kind) {
		// Decode fills everything else before it reports this.
		if c.OnMismatch != nil {
			c.OnMismatch(path, err)
		}
		return nil
	}
	return err
}

// decode fills out from a JSON answer; one item stands for a list of one.
func decode(r io.Reader, out any) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return io.EOF
	}
	return loose.Unmarshal(b, out)
}

// Get and Post are Do for the two common methods.
func (c *Client) Get(ctx context.Context, path string, out any) error {
	return c.Do(ctx, http.MethodGet, path, nil, out)
}
func (c *Client) Post(ctx context.Context, path string, body, out any) error {
	return c.Do(ctx, http.MethodPost, path, body, out)
}

// Stream opens a long-lived answer (event streams, long polls, downloads).
// The caller closes the body; canceling ctx ends it.
func (c *Client) Stream(ctx context.Context, method, path string, body any) (io.ReadCloser, error) {
	req, err := c.request(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	res, err := c.stream.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		defer res.Body.Close()
		return nil, readError(res)
	}
	return res.Body, nil
}
