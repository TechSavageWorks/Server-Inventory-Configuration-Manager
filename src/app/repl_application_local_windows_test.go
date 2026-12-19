//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestApplicationLocalDSN(t *testing.T) {
	const modern = "ODBC Driver 18 for SQL Server"
	const previous = "ODBC Driver 17 for SQL Server"
	for _, tc := range []struct {
		available []string
		want      string
	}{
		{nil, ""},
		{[]string{"SQL Server"}, ""},
		{[]string{previous}, previous},
		{[]string{modern}, modern},
		{[]string{previous, modern}, modern},
	} {
		got, err := appLocalDSN(func(name string) bool {
			for _, available := range tc.available {
				if name == available {
					return true
				}
			}
			return false
		})
		if tc.want == "" {
			if err == nil || got != "" {
				t.Fatal("accepted an unavailable or legacy provider")
			}
			continue
		}
		if err != nil || got != "Driver={"+tc.want+"};Server=lpc:localhost;Database=SIMMRecovery;Trusted_Connection=Yes;" {
			t.Fatalf("unexpected local connection for %v", tc.available)
		}
	}
}

type localSQLFixture struct {
	t          *testing.T
	transport  []string
	probeError error
	cancel     func()
	calls      []string
	row        string
	uncertain  bool
}

func (s *localSQLFixture) values(sql string, args ...string) ([]string, error) {
	if sql == appLocalTransport && len(args) == 0 {
		s.calls = append(s.calls, "transport")
		if s.cancel != nil {
			s.cancel()
		}
		return s.transport, s.probeError
	}
	if sql != "SELECT ProbeValue FROM dbo.Probes WHERE ProbeID=?" || len(args) != 1 {
		s.t.Fatal("unexpected statement")
	}
	s.calls = append(s.calls, "read")
	if args[0] == "known" {
		return []string{appLocalKnownRow}, nil
	}
	return []string{s.row}, nil
}

func (s *localSQLFixture) exec(sql string, args ...string) (int64, error) {
	if sql != "INSERT INTO dbo.Probes (ProbeID, ProbeValue) VALUES (?, ?)" || len(args) != 2 || args[1] != "database-"+args[0] {
		s.t.Fatal("unexpected insert")
	}
	s.calls = append(s.calls, "write")
	s.row = args[1]
	if s.uncertain {
		return 0, errors.New("reply lost")
	}
	return 1, nil
}

func TestApplicationLocalRefusesUnconfirmedTransport(t *testing.T) {
	for _, step := range []string{appReadDatabase, appWriteDatabase} {
		for _, tc := range []struct {
			name string
			rows []string
		}{
			{"TCP", []string{"TCP"}},
			{"pipe", []string{"Named pipe"}},
			{"missing", nil},
			{"blank", []string{""}},
			{"ambiguous", []string{"Shared memory", "Shared memory"}},
			{"error", []string{"Shared memory"}},
			{"cancel", []string{"Shared memory"}},
		} {
			t.Run(step+"/"+tc.name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				db := &localSQLFixture{t: t, transport: tc.rows}
				switch tc.name {
				case "error":
					db.probeError = errors.New("transport unavailable")
				case "cancel":
					db.cancel = cancel
				}
				q := applicationLocalQuery{ID: nativeHash("startup"), Step: step}
				if err := appLocalSQLStep(ctx, db, q); err == nil || strings.Join(db.calls, ",") != "transport" {
					t.Fatalf("fixture accessed without confirmation %v", db.calls)
				}
			})
		}
	}
}

func TestApplicationLocalSharedMemoryOncePerConnection(t *testing.T) {
	ctx := context.Background()
	q := applicationLocalQuery{ID: nativeHash("startup"), Previous: nativeHash("move"), Step: appReadDatabase}
	read := &localSQLFixture{t: t, transport: []string{"Shared memory"}, row: "database-" + q.Previous}
	if err := appLocalSQLStep(ctx, read, q); err != nil || strings.Join(read.calls, ",") != "transport,read,read" {
		t.Fatalf("forward acknowledgement %v %v", read.calls, err)
	}
	q.Step = appWriteDatabase
	for _, lost := range []bool{false, true} {
		db := &localSQLFixture{t: t, transport: []string{"Shared memory"}, uncertain: lost}
		err := appLocalSQLStep(ctx, db, q)
		want := "transport,write,read"
		if lost {
			want = "transport,write"
		}
		if (err != nil) != lost || strings.Join(db.calls, ",") != want || db.row != "database-"+q.ID {
			t.Fatalf("unexpected write or replay %v %v", db.calls, err)
		}
	}
}
