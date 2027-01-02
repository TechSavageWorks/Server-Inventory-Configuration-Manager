package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// nwSlowReadAPI answers a SQL and a DC read that run for a few asks.
type nwSlowReadAPI struct {
	nwAPI
	mu   sync.Mutex
	left int
	fail bool
	on   bool
}

func (a *nwSlowReadAPI) Get(ctx context.Context, path string, out any) error {
	if path != "/api/sql/state" && path != "/api/dc/state" {
		return a.nwAPI.Get(ctx, path, out)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	key, got := "sql", `"read":{"source":{"server":"OLDSQL","databases":[{"name":"Sales"}]},"target":{"server":"NEWSQL"}}`
	if path == "/api/dc/state" {
		key, got = "dc", `"readOld":{"name":"DC01"},"readNew":{"name":"DC02"},"readKind":"replace"`
	}
	in := `"plans":[]`
	switch {
	case !a.on:
	case a.left > 0:
		a.left--
		in += `,"reading":true,"message":"Reading both servers."`
	case a.fail:
		in += `,"failed":true,"message":"NEWSQL could not be reached on port 1433."`
	default:
		in += `,"message":"Read.",` + got
	}
	return json.Unmarshal([]byte(`{"`+key+`":{`+in+`}}`), out)
}

func (a *nwSlowReadAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/sql/read" || path == "/api/dc/read" {
		a.mu.Lock()
		a.on, a.left = true, 3
		a.mu.Unlock()
	}
	return a.nwAPI.Post(ctx, path, body, out)
}

// A read of two servers ends in the step by itself, with its result or with
// the reason it failed, also after leaving the page while it ran.
func TestNewMigrationReadsEndByThemselves(t *testing.T) {
	was, every := ui.Motion, nwReadEvery
	ui.Motion, nwReadEvery = &ui.MotionPolicy{Setting: "off"}, 5*time.Millisecond
	defer func() { ui.Motion, nwReadEvery = was, every }()
	for _, c := range []struct {
		key, source string
		fail, leave bool
		want        string
	}{
		{"sql", "sqldbs", false, false, "Read OLDSQL and NEWSQL (1 database)."},
		{"sql", "sqldbs", true, false, "NEWSQL could not be reached on port 1433."},
		{"sql", "sqldbs", true, true, "NEWSQL could not be reached on port 1433."},
		{"dc", "dcs", false, true, "Read DC01 and DC02."},
		{"dc", "dcs", true, false, "NEWSQL could not be reached on port 1433."},
	} {
		api := &nwSlowReadAPI{nwAPI: nwAPI{pfAPI{fakeAPI{}}}, fail: c.fail}
		m := NewNewMigration(api)
		q := make(uiThread, 64)
		m.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
		u.Resize(ui.Size{W: 1366, H: 768})
		m.Start()
		q.drain(func() bool { return m.stRead && m.plans != nil })
		m.source = c.source
		m.render()
		o := m.o()
		o.SQLOld, o.SQLNew, o.DCOld, o.DCNew = "OLDSQL", "NEWSQL", "DC01", "DC02"
		if c.key == "sql" {
			m.readSQL()
		} else {
			m.readDC()
		}
		q.drain(func() bool { return strings.HasPrefix(o.msg[c.key], "Reading") && !o.busy[c.key] })
		if c.leave {
			m.Stop()
			m.Start()
			m.render()
		}
		q.drain(func() bool { return o.msg[c.key] == c.want })
		if o.msg[c.key] != c.want || o.bad[c.key] != c.fail {
			t.Errorf("%+v: the step says %q (error %v)", c, o.msg[c.key], o.bad[c.key])
		}
		m.Stop()
	}
}

// Why Start was refused is red in the footer, like the live app.
func TestNewMigrationShowsARefusalInRed(t *testing.T) {
	m := NewNewMigration(&nwAPI{pfAPI{fakeAPI{}}})
	m.renderNav()
	if m.foot.Why.Weight != ui.WeightNormal {
		t.Error("a plain hint is heavy")
	}
	m.errText = "Turn AUTO_CLOSE off first."
	m.renderNav()
	if m.foot.Why.Text != m.errText || m.foot.Why.Weight != ui.WeightSemibold {
		t.Errorf("the refusal shows as %q, weight %v", m.foot.Why.Text, m.foot.Why.Weight)
	}
}
