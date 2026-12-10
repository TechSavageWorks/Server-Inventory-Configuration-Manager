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
	"path/filepath"
	"time"
)

// virtioWinKeepFor is how long a downloaded ISO is used again before a new
// stable release is fetched.
const virtioWinKeepFor = 30 * 24 * time.Hour

// virtioWinISO returns the virtio-win ISO in LocalAppData Drivers\virtio-win,
// downloading it from the Fedora project when there is none or it is old.
// Nothing is installed: Switch-ToCopy.ps1 opens it read only and takes only
// packages whose catalog Windows verifies.
func (a *application) virtioWinISO(ctx context.Context, log func(string)) (string, error) {
	folder := filepath.Join(a.update.appDataRoot, "Drivers", "virtio-win")
	path := filepath.Join(folder, virtioWinFile)
	if info, err := os.Stat(path); err == nil && info.Size() > 100<<20 && time.Since(info.ModTime()) < virtioWinKeepFor {
		log("Using the virtio-win drivers downloaded " + uiWhen(info.ModTime()) + ".")
		return path, nil
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	log("Downloading the virtio-win drivers (about 700 MB) from fedorapeople.org.")
	client := &http.Client{
		Timeout: 2 * time.Hour,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 8 {
				return errors.New("too many redirects")
			}
			if !virtioWinHostAllowed(req.URL) {
				return fmt.Errorf("the download link led to %s, which is not the Fedora project's download address", req.URL.Host)
			}
			return nil
		},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, virtioWinURL, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fedorapeople.org answered %s", response.Status)
	}
	if !virtioWinHostAllowed(response.Request.URL) {
		return "", fmt.Errorf("the download came from %s, which is not the Fedora project's download address", response.Request.URL.Host)
	}
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	partial := filepath.Join(folder, "virtio-win-"+hex.EncodeToString(suffix)+".part")
	file, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	total := response.ContentLength
	counter := &virtioProgress{total: total, log: log, next: time.Now().Add(10 * time.Second)}
	written, copyErr := io.Copy(io.MultiWriter(file, counter), io.LimitReader(response.Body, virtioWinLimit+1))
	closeErr := file.Close()
	if copyErr == nil && written > virtioWinLimit {
		copyErr = errors.New("the file is far larger than the virtio-win ISO")
	}
	if copyErr == nil && total > 0 && written != total {
		copyErr = fmt.Errorf("the download stopped after %d of %d bytes", written, total)
	}
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		_ = os.Remove(partial)
		return "", copyErr
	}
	_ = os.Remove(path)
	if err := os.Rename(partial, path); err != nil {
		_ = os.Remove(partial)
		return "", err
	}
	log(fmt.Sprintf("Downloaded the virtio-win drivers (%.0f MB).", float64(written)/(1<<20)))
	return path, nil
}

type virtioProgress struct {
	total, done int64
	log         func(string)
	next        time.Time
}

func (p *virtioProgress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	if time.Now().After(p.next) {
		p.next = time.Now().Add(10 * time.Second)
		if p.total > 0 {
			p.log(fmt.Sprintf("Downloading the virtio-win drivers: %d%%.", p.done*100/p.total))
		} else {
			p.log(fmt.Sprintf("Downloading the virtio-win drivers: %.0f MB.", float64(p.done)/(1<<20)))
		}
	}
	return len(b), nil
}
