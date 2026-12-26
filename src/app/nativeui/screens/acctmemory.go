package screens

import (
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// Account names typed into a "different account" field are remembered on
// this computer (names only, never a password) and filled in the next time,
// per kind of field and then from any field; with none yet, the current
// sign-in is the default (the page's acctLast, acctRemember and acctFill).

// acctPlaces is where the names are kept; nil keeps none.
var acctPlaces *Places

func acctPick(key string) string {
	if strings.HasPrefix(key, "hvwait-") {
		key = "hvwait"
	}
	return "account." + key
}

// acctLast is the name typed last in this kind of field, else in any.
func acctLast(key string) string {
	if acctPlaces == nil {
		return ""
	}
	if v := acctPlaces.Pick(acctPick(key)); v != "" {
		return v
	}
	return acctPlaces.Pick(acctPick("last"))
}

func acctRemember(key, name string) {
	name = strings.TrimSpace(name)
	if acctPlaces == nil || name == "" || len(name) > 256 {
		return
	}
	acctPlaces.SetPick(acctPick(key), name)
	acctPlaces.SetPick(acctPick("last"), name)
}

// acctDefault is acctLast, or the current sign-in's name.
func acctDefault(key, signedIn string) string {
	if v := acctLast(key); v != "" {
		return v
	}
	return strings.TrimSpace(signedIn)
}

// acctKeep remembers what is typed into f.
func acctKeep(f *ui.TextField, key string) {
	f.Typed = func(v string) { acctRemember(key, v) }
}
