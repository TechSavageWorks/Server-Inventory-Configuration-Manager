package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Publish the complete transition before making an external call. The
// previous record and the in-memory copy must survive a failed write.
func recoverySave(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".recovery-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Reports come from an independent observer. Do not accept a second copy
// of a field, an unknown key or a trailing document in place of a missing
// measurement. Go otherwise accepts differently cased duplicate keys.
func recoveryDecode(raw []byte, v any) error {
	invalid := errors.New("use one complete JSON report with the fields shown in the template")
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	if len(raw) == 0 || !utf8.Valid(raw) {
		return invalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	var item func(int) error
	item = func(depth int) error {
		if depth > 24 {
			return invalid
		}
		token, err := d.Token()
		if err != nil {
			return invalid
		}
		bracket, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		var keys map[string]bool
		if bracket == '{' {
			keys = map[string]bool{}
		}
		for d.More() {
			if keys != nil {
				k, err := d.Token()
				key, ok := k.(string)
				key = strings.ToLower(key)
				if err != nil || !ok || keys[key] {
					return invalid
				}
				keys[key] = true
			}
			if item(depth+1) != nil {
				return invalid
			}
		}
		_, err = d.Token()
		return err
	}
	if item(0) != nil || d.Decode(new(any)) != io.EOF {
		return invalid
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil {
		return invalid
	}
	return nil
}
