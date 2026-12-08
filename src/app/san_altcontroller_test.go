package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type sanAltFake struct {
	read func() (sanSnapshot, error)
}

func (f sanAltFake) Vendor() string                               { return "me" }
func (f sanAltFake) Read(context.Context) (sanSnapshot, error)    { return f.read() }
func (f sanAltFake) Run(context.Context, sanStep) (string, error) { return "", errors.New("not used") }

// When the typed controller does not answer and the other controller has a
// certificate this computer does not trust, its thumbprint is shown to trust
// for that controller only, and once trusted the read goes through it.
func TestSANOtherControllerCertificateCanBeTrustedForItself(t *testing.T) {
	const primary, alt, altThumb = "192.0.2.37", "192.0.2.36", "AA:BB:CC"
	m := newConnManager(t.TempDir()+"/connectors.json", &connMemoryStore{})
	m.settings.Arrays = []connArray{{Host: primary, Vendor: "me", User: "manage", Thumbprint: "PRIMARY", Alternates: []string{alt}}}
	if err := m.store.Save("san", primary, "manage", "secret"); err != nil {
		t.Fatal(err)
	}
	m.detect = func(ctx context.Context, host, thumbprint string, log func(string)) (sanDetected, error) {
		return sanDetected{}, &sanCallError{Call: "GET /api/show/system", Err: errors.New("could not be reached")}
	}
	var opened []connArray
	m.openArray = func(a connArray, password string) (sanArray, error) {
		opened = append(opened, a)
		return sanAltFake{read: func() (sanSnapshot, error) {
			switch {
			case a.Host == primary:
				return sanSnapshot{}, &sanCallError{Call: "GET /api/show/system", Err: errors.New("could not be reached")}
			case a.Thumbprint != altThumb:
				return sanSnapshot{}, &vmCertificateError{Thumbprint: altThumb, Reason: "unknown authority"}
			}
			return sanSnapshot{Vendor: "me", System: "ME4012"}, nil
		}}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	answer := m.serve(ctx, "/api/san/connect", connRequest{Host: primary})
	if answer.OK || answer.Trust != altThumb || answer.TrustHost != alt || !strings.Contains(answer.Error, alt) {
		t.Fatalf("the other controller's certificate must be offered to trust: %+v", answer)
	}
	if got := m.settings.Arrays[0]; got.Thumbprint != "PRIMARY" || got.Thumbprints[alt] != "" {
		t.Fatalf("nothing is trusted before the operator says so: %+v", got)
	}

	// A thumbprint for an address that is not one of the array's controllers is refused.
	if bad := m.serve(ctx, "/api/san/connect", connRequest{Host: primary, Thumbprint: altThumb, TrustHost: "198.51.100.9"}); bad.OK || !strings.Contains(bad.Error, "not one of this array's other controllers") {
		t.Fatalf("an unknown controller must be refused: %+v", bad)
	}

	answer = m.serve(ctx, "/api/san/connect", connRequest{Host: primary, Thumbprint: altThumb, TrustHost: alt})
	if !answer.OK || answer.Snapshot == nil {
		t.Fatalf("connect through the trusted other controller = %+v", answer)
	}
	got := m.settings.Arrays[0]
	if got.Thumbprint != "PRIMARY" || got.Thumbprints[alt] != altThumb {
		t.Fatalf("the pin must be kept for the other controller only: %+v", got)
	}
	for _, a := range opened {
		if a.Host == primary && a.Thumbprint == altThumb {
			t.Fatalf("the other controller's pin was used for the typed address: %+v", a)
		}
	}
}

// Prepare previews and applies through the controller that answers, with
// that controller's own trusted certificate, when the saved one does not.
func TestSANPrepareUsesTheControllerThatAnswers(t *testing.T) {
	const primary, alt, altThumb = "192.0.2.37", "192.0.2.36", "AA:BB:CC"
	m := newConnManager(t.TempDir()+"/connectors.json", &connMemoryStore{})
	m.settings.Arrays = []connArray{{Host: primary, Vendor: "me", User: "manage", Thumbprint: "PRIMARY", Alternates: []string{alt}, Thumbprints: map[string]string{alt: altThumb}}}
	if err := m.store.Save("san", primary, "manage", "secret"); err != nil {
		t.Fatal(err)
	}
	var reads []connArray
	m.openArray = func(a connArray, password string) (sanArray, error) {
		return sanAltFake{read: func() (sanSnapshot, error) {
			reads = append(reads, a)
			if a.Host == primary {
				return sanSnapshot{}, &sanCallError{Call: "GET /api/show/system", Err: errors.New("could not be reached")}
			}
			if a.Thumbprint != altThumb {
				return sanSnapshot{}, &vmCertificateError{Thumbprint: altThumb}
			}
			return sanSnapshot{Vendor: "me", System: "ME4012"}, nil
		}}, nil
	}
	ctx := context.Background()
	array, _, from, err := m.openReachable(ctx, m.settings.Arrays[0], "secret")
	if err != nil || from != alt {
		t.Fatalf("openReachable = %q, %v; want the other controller", from, err)
	}
	sanClose(array)
	m.joinFor = func(node string) (sanJoinRequest, error) { return sanJoinRequest{Node: node, Plan: "Plan"}, nil }
	answer := m.sanApply(ctx, connRequest{Target: "HV-HOST03 on " + primary})
	if strings.Contains(answer.Error, "could not be reached") {
		t.Fatalf("preview must not stop at the controller that does not answer: %+v", answer)
	}
	for _, a := range reads {
		if a.Host == primary && a.Thumbprint == altThumb {
			t.Fatalf("the other controller's pin was used for the saved address: %+v", a)
		}
	}
	// Once a read went through the other controller, it is tried first.
	m.readFrom[primary] = alt
	reads = nil
	if _, _, from, err := m.openReachable(ctx, m.settings.Arrays[0], "secret"); err != nil || from != alt || len(reads) != 1 {
		t.Fatalf("the controller that answered last must be tried first: %q %v %d", from, err, len(reads))
	}
}

// With Detect the array picked (the default), a saved array whose typed
// address does not answer still reaches its other controller: the
// certificate is offered for that controller, and the read goes through it.
// An address that answers but is not recognised still stops at detection.
func TestSANDetectFallsBackToTheOtherControllerOfASavedArray(t *testing.T) {
	const primary, alt, altThumb = "192.0.2.37", "192.0.2.36", "AA:BB:CC"
	m := newConnManager(t.TempDir()+"/connectors.json", &connMemoryStore{})
	m.settings.Arrays = []connArray{{Host: primary, Vendor: "me", User: "manage", Thumbprint: "PRIMARY", Alternates: []string{alt}}}
	if err := m.store.Save("san", primary, "manage", "secret"); err != nil {
		t.Fatal(err)
	}
	m.detect = func(ctx context.Context, host, thumbprint string, log func(string)) (sanDetected, error) {
		return sanDetected{}, sanNotReached{host}
	}
	m.openArray = func(a connArray, password string) (sanArray, error) {
		return sanAltFake{read: func() (sanSnapshot, error) {
			switch {
			case a.Host == primary:
				return sanSnapshot{}, &sanCallError{Call: "GET /api/show/system", Err: errors.New("could not be reached")}
			case a.Thumbprint != altThumb:
				return sanSnapshot{}, &vmCertificateError{Thumbprint: altThumb, Reason: "unknown authority"}
			}
			return sanSnapshot{Vendor: "me", System: "ME4012"}, nil
		}}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	answer := m.serve(ctx, "/api/san/connect", connRequest{Host: primary, Vendor: sanDetectID})
	if answer.OK || answer.Trust != altThumb || answer.TrustHost != alt {
		t.Fatalf("detection must not stop the saved array's other controller: %+v", answer)
	}
	answer = m.serve(ctx, "/api/san/connect", connRequest{Host: primary, Vendor: sanDetectID, Thumbprint: altThumb, TrustHost: alt})
	if !answer.OK || answer.Snapshot == nil {
		t.Fatalf("connect through the trusted other controller = %+v", answer)
	}
	if got := m.settings.Arrays[0]; got.Vendor != "me" || got.Thumbprint != "PRIMARY" || got.Thumbprints[alt] != altThumb {
		t.Fatalf("the saved family and pins must stay as they were: %+v", got)
	}

	// An array never saved has no other controllers to try.
	if fresh := m.serve(ctx, "/api/san/connect", connRequest{Host: "198.51.100.5", Vendor: sanDetectID, User: "manage", Password: "secret"}); fresh.OK || !strings.Contains(fresh.Error, "did not answer on HTTPS") {
		t.Fatalf("an unsaved address that does not answer must say so: %+v", fresh)
	}
	// An address that answers but is not recognised still stops at detection.
	m.detect = func(ctx context.Context, host, thumbprint string, log func(string)) (sanDetected, error) {
		return sanDetected{}, errors.New(host + " answered, but not as a storage array this app knows")
	}
	if other := m.serve(ctx, "/api/san/connect", connRequest{Host: primary, Vendor: sanDetectID}); other.OK || !strings.Contains(other.Error, "not as a storage array") {
		t.Fatalf("an unrecognised answer must not be read as the saved family: %+v", other)
	}
}
