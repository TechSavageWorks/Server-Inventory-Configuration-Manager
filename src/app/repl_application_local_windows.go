//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Rule 321: the server-side application check, run by the agent as
// LocalSystem. No PowerShell, WMI or command line (rule 35): the share's
// folder comes from the Server service (NetShareGetInfo). Use a local SQL
// connection and verify its transport before touching the fixture. The
// legacy SQL Server provider can silently use TCP even with an LPC hint.
// The fixture values match the network check (applicationFixtures).
const (
	appLocalShare    = "SIMMRecovery$"
	appLocalKnown    = "SIMM-share-known"
	appLocalKnownRow = "SIMM-database-known"
)

var (
	appNetShareGetInfo = windows.NewLazySystemDLL("netapi32.dll").NewProc("NetShareGetInfo")
	appNetBufferFree   = windows.NewLazySystemDLL("netapi32.dll").NewProc("NetApiBufferFree")
)

func (replWindowsPlatform) applicationLocal(ctx context.Context, q applicationLocalQuery) error {
	if !q.valid() {
		return errApplicationLocal
	}
	switch q.Step {
	case appReadShare, appWriteShare:
		root, err := appLocalShareFolder()
		if err != nil {
			return err
		}
		return appLocalFiles(root, q)
	case appReadDatabase, appWriteDatabase:
		return appLocalDatabase(ctx, q)
	}
	return errApplicationLocal
}

// SHARE_INFO_2 (lmshare.h).
type appShareInfo2 struct {
	NetName     *uint16
	Type        uint32
	Remark      *uint16
	Permissions uint32
	MaxUses     uint32
	CurrentUses uint32
	Path        *uint16
	Passwd      *uint16
}

// The share must be a plain disk share the Server service offers now, on a
// local folder that exists.
func appLocalShareFolder() (string, error) {
	name, err := windows.UTF16PtrFromString(appLocalShare)
	if err != nil {
		return "", errApplicationLocal
	}
	var info *appShareInfo2
	rc, _, _ := appNetShareGetInfo.Call(0, uintptr(unsafe.Pointer(name)), 2, uintptr(unsafe.Pointer(&info)))
	if info != nil {
		defer appNetBufferFree.Call(uintptr(unsafe.Pointer(info)))
	}
	if rc != 0 || info == nil {
		return "", errors.New("the test share is not offered by the server")
	}
	const stypeMask, stypeDisk = 0xff, 0
	path := windows.UTF16PtrToString(info.Path)
	if info.Type&stypeMask != stypeDisk || !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) {
		return "", errors.New("the test share is not a local folder")
	}
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		return "", errors.New("the test share's folder is missing")
	}
	return path, nil
}

// Read the known file (and the forward value on a return), or create one
// new file that never existed and read it back. Never replace a file.
func appLocalFiles(root string, q applicationLocalQuery) error {
	read := func(name, want string) error {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(data) != want {
			return errors.New("unconfirmed share value")
		}
		return nil
	}
	if q.Step == appReadShare {
		if err := read("known.txt", appLocalKnown); err != nil {
			return err
		}
		if q.Previous != "" {
			return read(q.Previous+".txt", "share-"+q.Previous)
		}
		return nil
	}
	path, value := filepath.Join(root, q.ID+".txt"), "share-"+q.ID
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("unconfirmed share write")
	}
	_, err = f.WriteString(value)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return errors.New("unconfirmed share write")
	}
	return read(q.ID+".txt", value)
}

// Select one installed provider before connecting. Do not try another
// endpoint, transport or provider after a connection or statement fails.
func appLocalDSN(installed func(string) bool) (string, error) {
	for _, driver := range []string{"ODBC Driver 18 for SQL Server", "ODBC Driver 17 for SQL Server"} {
		if installed(driver) {
			return "Driver={" + driver + "};Server=lpc:localhost;Database=SIMMRecovery;Trusted_Connection=Yes;", nil
		}
	}
	return "", errors.New("no supported local SQL provider is available")
}

func appLocalODBC() (string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\ODBC\ODBCINST.INI\ODBC Drivers`, registry.QUERY_VALUE)
	if err != nil {
		return "", errApplicationLocal
	}
	defer key.Close()
	return appLocalDSN(func(driver string) bool {
		state, _, err := key.GetStringValue(driver)
		return err == nil && strings.EqualFold(state, "Installed")
	})
}

func appLocalDatabase(ctx context.Context, q applicationLocalQuery) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dsn, err := appLocalODBC()
	if err != nil {
		return err
	}
	db, err := appODBCConnect(dsn)
	if err != nil {
		return errors.New("could not sign in to SQL Server on the server as the local system")
	}
	defer db.close()
	return appLocalSQLStep(ctx, db, q)
}

type appLocalSession interface {
	values(string, ...string) ([]string, error)
	exec(string, ...string) (int64, error)
}

const appLocalTransport = "SELECT CONVERT(nvarchar(40), CONNECTIONPROPERTY('net_transport')) WHERE SERVERPROPERTY('InstanceName') IS NULL AND DB_NAME() = N'SIMMRecovery'"

// Check both steps on their own live connection. A successful read does
// not prove the transport of the later write.
func appLocalSQLStep(ctx context.Context, db appLocalSession, q applicationLocalQuery) error {
	if !q.valid() || (q.Step != appReadDatabase && q.Step != appWriteDatabase) {
		return errApplicationLocal
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	transport, err := db.values(appLocalTransport)
	if err != nil || len(transport) != 1 || transport[0] != "Shared memory" {
		return errors.New("could not confirm shared memory to the local default SQL Server instance")
	}
	check := func(id, want string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		got, err := db.values("SELECT ProbeValue FROM dbo.Probes WHERE ProbeID=?", id)
		if err != nil || len(got) != 1 || got[0] != want {
			return errors.New("unconfirmed database value")
		}
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if q.Step == appReadDatabase {
		if err := check("known", appLocalKnownRow); err != nil {
			return err
		}
		if q.Previous != "" {
			return check(q.Previous, "database-"+q.Previous)
		}
		return nil
	}
	value := "database-" + q.ID
	if n, err := db.exec("INSERT INTO dbo.Probes (ProbeID, ProbeValue) VALUES (?, ?)", q.ID, value); err != nil || n != 1 {
		return errors.New("unconfirmed database write")
	}
	return check(q.ID, value)
}

// A minimal ODBC client: fixed statements, string parameters only.
var (
	appODBC              = windows.NewLazySystemDLL("odbc32.dll")
	appSQLAllocHandle    = appODBC.NewProc("SQLAllocHandle")
	appSQLFreeHandle     = appODBC.NewProc("SQLFreeHandle")
	appSQLSetEnvAttr     = appODBC.NewProc("SQLSetEnvAttr")
	appSQLSetConnectAttr = appODBC.NewProc("SQLSetConnectAttrW")
	appSQLDriverConnect  = appODBC.NewProc("SQLDriverConnectW")
	appSQLDisconnect     = appODBC.NewProc("SQLDisconnect")
	appSQLSetStmtAttr    = appODBC.NewProc("SQLSetStmtAttrW")
	appSQLBindParameter  = appODBC.NewProc("SQLBindParameter")
	appSQLExecDirect     = appODBC.NewProc("SQLExecDirectW")
	appSQLRowCount       = appODBC.NewProc("SQLRowCount")
	appSQLFetch          = appODBC.NewProc("SQLFetch")
	appSQLGetData        = appODBC.NewProc("SQLGetData")
)

const (
	sqlHandleEnv, sqlHandleDbc, sqlHandleStmt = 1, 2, 3
	sqlAttrODBCVersion, sqlOVODBC3            = 200, 3
	sqlAttrLoginTimeout, sqlAttrQueryTimeout  = 103, 0
	sqlNTS                                    = ^uintptr(2) // SQL_NTS (-3)
	sqlDriverNoPrompt                         = 0
	sqlParamInput, sqlCWChar, sqlWVarChar     = 1, ^uintptr(7), ^uintptr(8) // -8, -9
	sqlNoData                                 = 100
	sqlNullData                               = -1
)

func sqlOK(rc uintptr) bool { return rc == 0 || rc == 1 }

type appODBCConn struct{ env, dbc uintptr }

func appODBCConnect(dsn string) (*appODBCConn, error) {
	if appODBC.Load() != nil {
		return nil, errApplicationLocal
	}
	c := &appODBCConn{}
	if rc, _, _ := appSQLAllocHandle.Call(sqlHandleEnv, 0, uintptr(unsafe.Pointer(&c.env))); !sqlOK(rc) {
		return nil, errApplicationLocal
	}
	if rc, _, _ := appSQLSetEnvAttr.Call(c.env, sqlAttrODBCVersion, sqlOVODBC3, 0); !sqlOK(rc) {
		c.close()
		return nil, errApplicationLocal
	}
	if rc, _, _ := appSQLAllocHandle.Call(sqlHandleDbc, c.env, uintptr(unsafe.Pointer(&c.dbc))); !sqlOK(rc) {
		c.close()
		return nil, errApplicationLocal
	}
	appSQLSetConnectAttr.Call(c.dbc, sqlAttrLoginTimeout, 8, 0)
	conn, err := windows.UTF16FromString(dsn)
	if err != nil {
		c.close()
		return nil, errApplicationLocal
	}
	if rc, _, _ := appSQLDriverConnect.Call(c.dbc, 0, uintptr(unsafe.Pointer(&conn[0])), sqlNTS, 0, 0, 0, sqlDriverNoPrompt); !sqlOK(rc) {
		appSQLFreeHandle.Call(sqlHandleDbc, c.dbc)
		c.dbc = 0
		c.close()
		return nil, errApplicationLocal
	}
	return c, nil
}

func (c *appODBCConn) close() {
	if c.dbc != 0 {
		appSQLDisconnect.Call(c.dbc)
		appSQLFreeHandle.Call(sqlHandleDbc, c.dbc)
		c.dbc = 0
	}
	if c.env != 0 {
		appSQLFreeHandle.Call(sqlHandleEnv, c.env)
		c.env = 0
	}
}

// run prepares one statement with its string parameters bound and executes
// it. The parameter buffers stay alive until the statement is freed.
func (c *appODBCConn) run(query string, args []string, use func(stmt uintptr) error) error {
	var stmt uintptr
	if rc, _, _ := appSQLAllocHandle.Call(sqlHandleStmt, c.dbc, uintptr(unsafe.Pointer(&stmt))); !sqlOK(rc) {
		return errApplicationLocal
	}
	defer appSQLFreeHandle.Call(sqlHandleStmt, stmt)
	appSQLSetStmtAttr.Call(stmt, sqlAttrQueryTimeout, 8, 0)
	bufs := make([][]uint16, len(args))
	lens := make([]int64, len(args))
	for i, a := range args {
		u, err := windows.UTF16FromString(a)
		if err != nil {
			return errApplicationLocal
		}
		bufs[i], lens[i] = u, int64(2*(len(u)-1))
		if rc, _, _ := appSQLBindParameter.Call(stmt, uintptr(i+1), sqlParamInput, sqlCWChar, sqlWVarChar, uintptr(len(u)), 0,
			uintptr(unsafe.Pointer(&bufs[i][0])), uintptr(2*len(u)), uintptr(unsafe.Pointer(&lens[i]))); !sqlOK(rc) {
			return errApplicationLocal
		}
	}
	text, err := windows.UTF16FromString(query)
	if err != nil {
		return errApplicationLocal
	}
	if rc, _, _ := appSQLExecDirect.Call(stmt, uintptr(unsafe.Pointer(&text[0])), sqlNTS); !sqlOK(rc) {
		return errApplicationLocal
	}
	err = use(stmt)
	runtime.KeepAlive(bufs) // bound buffers stay valid until the statement is done
	runtime.KeepAlive(lens)
	return err
}

func (c *appODBCConn) exec(query string, args ...string) (int64, error) {
	var n int64
	err := c.run(query, args, func(stmt uintptr) error {
		if rc, _, _ := appSQLRowCount.Call(stmt, uintptr(unsafe.Pointer(&n))); !sqlOK(rc) {
			return errApplicationLocal
		}
		return nil
	})
	return n, err
}

// values reads the first column of every row as text (at most 8 rows).
func (c *appODBCConn) values(query string, args ...string) ([]string, error) {
	var out []string
	err := c.run(query, args, func(stmt uintptr) error {
		for len(out) <= 8 {
			rc, _, _ := appSQLFetch.Call(stmt)
			if rc == sqlNoData {
				return nil
			}
			if !sqlOK(rc) {
				return errApplicationLocal
			}
			buf := make([]uint16, 512)
			var ind int64
			if rc, _, _ := appSQLGetData.Call(stmt, 1, sqlCWChar, uintptr(unsafe.Pointer(&buf[0])), uintptr(2*len(buf)), uintptr(unsafe.Pointer(&ind))); rc != 0 || ind == sqlNullData || ind < 0 || ind >= int64(2*len(buf)) {
				return errApplicationLocal
			}
			out = append(out, windows.UTF16ToString(buf[:ind/2]))
		}
		return errApplicationLocal
	})
	return out, err
}
