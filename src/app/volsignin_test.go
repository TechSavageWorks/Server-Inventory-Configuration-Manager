package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Lab, 2026-12-22: after a restart without a remembered password, the checks
// ahead of a cutover signed in with an empty one three times in 16 minutes,
// and the refusal then blocked the cutover (rule 395).
func TestTheDriveCopiesNeverSendAMissingOrRefusedPassword(t *testing.T) {
	var s vsSignIns
	now := time.Now()
	sent, answer := 0, errors.New("the account or password was refused by OLD01")
	connect := func(_, _, _ string) (func(), error) { sent++; return func() {}, answer }
	plan := &vsPlan{Source: "OLD01", User: `EXAMPLE\\admin`}
	try := func(password string, at time.Time) error {
		_, err := s.Connect(plan.Source, plan.User, password, at, connect)
		return err
	}
	if err := try("", now); !errors.Is(err, errVSNoPassword) || sent != 0 || vsRefused(err) {
		t.Fatal("an empty password was sent", err)
	}
	for i := 0; i < 3; i++ {
		if err := try("old", now.Add(time.Duration(i)*time.Minute)); !vsRefused(err) || sent != 1 {
			t.Fatal("a refused password was sent again", sent, err)
		}
	}
	if s.Usable(plan, "old", now.Add(time.Minute)) || !s.Usable(plan, "new", now) || s.Usable(plan, "", now) {
		t.Fatal("a refused password counts as held, or a new one does not")
	}
	if !s.Usable(plan, "old", now.Add(vsRefusedWait)) || !vsRefused(try("old", now.Add(vsRefusedWait))) || sent != 2 {
		t.Fatal("it is not tried again after the wait", sent)
	}
	// A second wrong password, typed by a person, does not make the held one
	// count as good again: the row would stop saying that one is needed.
	late := now.Add(vsRefusedWait + time.Minute)
	s.ForgetOne("OLD01", plan.User, "typo")
	if err := try("typo", late); !vsRefused(err) || s.Usable(plan, "old", late) || s.Usable(plan, "typo", late) {
		t.Fatal("the held password counts again after another one was refused", err)
	}
	sent--
	s.Forget("old01", strings.ToUpper(plan.User))
	answer = nil
	if err := try("old", now.Add(vsRefusedWait+time.Minute)); err != nil || sent != 3 || !s.Usable(plan, "old", now.Add(vsRefusedWait+time.Minute)) {
		t.Fatal("a person's own try was held back", sent, err)
	}
	answer = errors.New("could not connect")
	if err := try("old", now); err == nil || !s.Usable(plan, "old", now) {
		t.Fatal("a server that is away counts as a refusal")
	}
	// The current sign-in has no password to send.
	if _, err := s.Connect("OLD01", "", "", now, func(_, _, _ string) (func(), error) { return func() {}, nil }); err != nil {
		t.Fatal(err)
	}
}

// Rule 405: forgetting a password removes it wherever the drive copies would
// find it again, and nothing else.
func TestForgettingADrivePasswordRemovesEveryCopyOfIt(t *testing.T) {
	store := newVCRemember(filepath.Join(t.TempDir(), "remember.json"), replTestSeal, replTestSeal)
	if err := store.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for server, user := range map[string]string{vsRememberKey("OLD01"): `LAB\admin`, vsRememberKey("old01.example.com"): `LAB\admin`, replPushRememberPrefix + "old01": `LAB\admin`, vsRememberKey("OTHER"): `LAB\admin`, "vc01.example.com": "administrator"} {
		if err := store.Remember(server, user, "Fict10nal!", "", now); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := vsFindRememberedPassword(store, "OLD01", `lab\Admin`); !ok {
		t.Fatal("not found before")
	}
	if err := vsForgetPassword(store, "OLD01", `lab\Admin`); err != nil {
		t.Fatal(err)
	}
	if _, ok := vsFindRememberedPassword(store, "OLD01", `LAB\admin`); ok {
		t.Fatal("still found")
	}
	if !store.Has(vsRememberKey("OTHER")) || !store.Has("vc01.example.com") {
		t.Fatal("another sign-in was forgotten too")
	}
}
