package main

import (
	"errors"
	"strings"
	"sync"
	"time"
)

// The drive copies' sign-in to the old server (rule 395). A person types the
// password; copies, checks and sweeps then use it by themselves, so a wrong
// or missing one would be sent again and again and could lock the account.

// errVSNoPassword: no password is held, so nothing is sent.
var errVSNoPassword = errors.New("no password is held for the drive copies")

// vsSignIns remembers the account and password an old server refused.
type vsSignIns struct {
	mu      sync.Mutex
	refused map[string]vsRefusal
}

type vsRefusal struct {
	password, text string
	at             time.Time
}

func vsSignInKey(host, user string) string {
	return strings.ToLower(strings.TrimSpace(host) + "|" + strings.TrimSpace(user))
}

// Refused is why this very password is not sent again yet, or "".
func (s *vsSignIns) Refused(host, user, password string, now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.refused[vsSignInKey(host, user)]
	if !ok || r.password != password || now.Sub(r.at) >= vsRefusedWait || now.Before(r.at) {
		return ""
	}
	return r.text
}

// Forget lets the next sign-in through: a person asked for it.
func (s *vsSignIns) Forget(host, user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.refused, vsSignInKey(host, user))
}

// Connect signs in through connect, unless there is no password or the old
// server refused this one within vsRefusedWait.
func (s *vsSignIns) Connect(host, user, password string, now time.Time, connect func(host, user, password string) (func(), error)) (func(), error) {
	if strings.TrimSpace(user) != "" && password == "" {
		return nil, errVSNoPassword
	}
	if why := s.Refused(host, user, password, now); why != "" {
		return nil, errors.New(why)
	}
	closer, err := connect(host, user, password)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch key := vsSignInKey(host, user); {
	case err == nil:
		delete(s.refused, key)
	case vsRefused(err) && strings.TrimSpace(user) != "":
		if s.refused == nil {
			s.refused = map[string]vsRefusal{}
		}
		text := err.Error()
		if !strings.Contains(text, "was refused by") {
			text = "the account or password was refused by " + host + " (" + text + ")"
		}
		s.refused[key] = vsRefusal{password: password, text: text, at: now}
	}
	return closer, err
}

// Usable says whether the held password can be used: there is one, and the
// old server did not just refuse it.
func (s *vsSignIns) Usable(plan *vsPlan, password string, now time.Time) bool {
	return password != "" && (plan == nil || s.Refused(plan.Source, plan.User, password, now) == "")
}
