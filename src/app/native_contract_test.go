package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// TestNativeWindowReadsWhatTheEngineSends compares, for every /api/ route
// the native window reads, the Go types it decodes into with the types the
// route's handler writes. A bool read where the engine sends a text costs a
// screen its data (the first real move, 3.6.63: readiness' ahead.running),
// and tests with example data can't notice. Values the engine passes on as
// raw JSON are not covered.
func TestNativeWindowReadsWhatTheEngineSends(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks the whole application")
	}
	c := newContract(t)
	found := c.compare()
	if c.compared < 100 {
		t.Fatalf("only %d reads were compared; the test no longer finds the routes", c.compared)
	}
	for _, f := range found {
		t.Error(f)
	}
}

// contract holds both sides, type-checked for Windows.
type contract struct {
	fset     *token.FileSet
	info     *types.Info // the engine's
	files    []*ast.File
	screens  []*ast.File
	scrInfo  *types.Info
	funcs    map[types.Object]*ast.FuncDecl
	assigned map[types.Object][]ast.Expr
	keys     map[types.Object]map[string][]sent // m["k"] = v
	routes   map[string][]sent
	compared int
}

// sent is a value the engine writes: its type, and the expression it comes
// from so that a map[string]any can be followed key by key.
type sent struct {
	t types.Type
	x ast.Expr
}

func newContract(t *testing.T) *contract {
	t.Helper()
	type listed struct {
		ImportPath, Dir, Export string
		GoFiles                 []string
	}
	// The check reads source only, the same on every system. A test program
	// that was built elsewhere (the Windows shards) can meet another Go, whose
	// compiled packages this one cannot read; go test ./... on Linux runs it.
	if v, err := exec.Command("go", "env", "GOVERSION").Output(); err != nil || strings.TrimSpace(string(v)) != runtime.Version() {
		t.Skipf("built with %s, but go here is %q (%v)", runtime.Version(), strings.TrimSpace(string(v)), err)
	}
	cmd := exec.Command("go", "list", "-export", "-deps", "-json=ImportPath,Dir,Export,GoFiles", ".")
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	pkgs := map[string]listed{}
	for d := json.NewDecoder(strings.NewReader(string(out))); ; {
		var p listed
		if err := d.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		pkgs[p.ImportPath] = p
	}
	c := &contract{fset: token.NewFileSet(), funcs: map[types.Object]*ast.FuncDecl{}, assigned: map[types.Object][]ast.Expr{},
		keys: map[types.Object]map[string][]sent{}, routes: map[string][]sent{}}
	imp := importer.ForCompiler(c.fset, "gc", func(p string) (io.ReadCloser, error) { return os.Open(pkgs[p].Export) })
	load := func(path string) ([]*ast.File, *types.Info) {
		p, ok := pkgs[path]
		if !ok {
			t.Fatalf("package %s was not listed", path)
		}
		var files []*ast.File
		for _, g := range p.GoFiles {
			f, err := parser.ParseFile(c.fset, filepath.Join(p.Dir, g), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
		conf := types.Config{Importer: imp, Sizes: types.SizesFor("gc", "amd64")}
		if _, err := conf.Check(path, c.fset, files, info); err != nil {
			t.Fatal(err)
		}
		return files, info
	}
	c.files, c.info = load("serverinventory/src/app")
	c.screens, c.scrInfo = load("serverinventory/src/app/nativeui/screens")
	for _, f := range c.files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				c.funcs[c.info.Defs[fd.Name]] = fd
			}
		}
		ast.Inspect(f, c.noteAssignments)
	}
	for _, f := range c.files {
		ast.Inspect(f, c.noteRoute)
	}
	return c
}

func (c *contract) object(id *ast.Ident) types.Object {
	if o := c.info.Defs[id]; o != nil {
		return o
	}
	return c.info.Uses[id]
}

func (c *contract) noteAssignments(n ast.Node) bool {
	switch a := n.(type) {
	case *ast.ValueSpec:
		for i, id := range a.Names {
			if i < len(a.Values) {
				o := c.object(id)
				c.assigned[o] = append(c.assigned[o], a.Values[i])
			}
		}
	case *ast.AssignStmt:
		for i, l := range a.Lhs {
			if len(a.Lhs) != len(a.Rhs) && i > 0 {
				break
			}
			switch x := l.(type) {
			case *ast.Ident:
				if o := c.object(x); o != nil {
					c.assigned[o] = append(c.assigned[o], a.Rhs[i])
				}
			case *ast.IndexExpr:
				id, ok := x.X.(*ast.Ident)
				v := c.info.Types[x.Index].Value
				if !ok || v == nil || v.Kind() != constant.String {
					continue
				}
				o, k := c.object(id), constant.StringVal(v)
				if c.keys[o] == nil {
					c.keys[o] = map[string][]sent{}
				}
				c.keys[o][k] = append(c.keys[o][k], sent{c.info.Types[a.Rhs[i]].Type, a.Rhs[i]})
			}
		}
	}
	return true
}

// noteRoute collects what a route's handler, and the handlers it hands the
// answer to, write as JSON.
func (c *contract) noteRoute(n ast.Node) bool {
	call, ok := n.(*ast.CallExpr)
	if !ok || len(call.Args) < 2 {
		return true
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	v := c.info.Types[call.Args[0]].Value
	if !ok || sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle" || v == nil || v.Kind() != constant.String {
		return true
	}
	route, done := constant.StringVal(v), map[*ast.FuncDecl]bool{}
	var visit func(body ast.Node, depth int)
	visit = func(body ast.Node, depth int) {
		ast.Inspect(body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				fd := c.funcs[c.object(x)]
				if fd == nil || depth == 0 || done[fd] {
					return true
				}
				if depth >= 4 || strings.Contains(c.info.Defs[fd.Name].Type().String(), "ResponseWriter") {
					done[fd] = true
					visit(fd.Body, depth-1)
				}
			case *ast.CallExpr:
				var a ast.Expr
				switch f := x.Fun.(type) {
				case *ast.Ident:
					if strings.Contains(strings.ToLower(f.Name), "json") && len(x.Args) >= 2 {
						a = x.Args[len(x.Args)-1]
					}
				case *ast.SelectorExpr:
					if f.Sel.Name == "Encode" && len(x.Args) == 1 {
						a = x.Args[0]
					}
				}
				if a != nil {
					c.routes[route] = append(c.routes[route], sent{c.info.Types[a].Type, a})
				}
			}
			return true
		})
	}
	visit(call.Args[1], 5)
	return true
}

// mapKeys follows a map expression to the values under each key.
func (c *contract) mapKeys(x ast.Expr, depth int, out map[string][]sent) {
	if depth > 6 {
		return
	}
	switch e := x.(type) {
	case *ast.ParenExpr:
		c.mapKeys(e.X, depth+1, out)
	case *ast.CompositeLit:
		for _, el := range e.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if v := c.info.Types[kv.Key].Value; v != nil && v.Kind() == constant.String {
					k := constant.StringVal(v)
					out[k] = append(out[k], sent{c.info.Types[kv.Value].Type, kv.Value})
				}
			}
		}
	case *ast.Ident:
		o := c.object(e)
		for k, v := range c.keys[o] {
			out[k] = append(out[k], v...)
		}
		for _, v := range c.assigned[o] {
			c.mapKeys(v, depth+1, out)
		}
	case *ast.CallExpr:
		var fd *ast.FuncDecl
		switch f := e.Fun.(type) {
		case *ast.Ident:
			fd = c.funcs[c.object(f)]
		case *ast.SelectorExpr:
			fd = c.funcs[c.object(f.Sel)]
		}
		if fd == nil {
			return
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if _, ok := n.(*ast.FuncLit); ok {
				return false
			}
			if r, ok := n.(*ast.ReturnStmt); ok && len(r.Results) > 0 {
				c.mapKeys(r.Results[0], depth+1, out)
			}
			return true
		})
	}
}

func deref(t types.Type) types.Type {
	for {
		p, ok := t.(*types.Pointer)
		if !ok {
			return t
		}
		t = p.Elem()
	}
}

// jsonKind is the kind of JSON value a Go type is: string, bool, int,
// float, object, "[" or "{" with its elements' kind, or "?" when it could
// be anything.
func jsonKind(t types.Type, depth int) string {
	if depth > 6 {
		return "?"
	}
	t = deref(t)
	if n, ok := t.(*types.Named); ok {
		if n.String() == "time.Time" {
			return "string"
		}
		ms := types.NewMethodSet(types.NewPointer(n))
		if ms.Lookup(nil, "MarshalJSON") != nil || ms.Lookup(nil, "UnmarshalJSON") != nil {
			return "?"
		}
		if ms.Lookup(nil, "MarshalText") != nil {
			return "string"
		}
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		switch i := u.Info(); {
		case i&types.IsString != 0:
			return "string"
		case i&types.IsBoolean != 0:
			return "bool"
		case i&types.IsInteger != 0:
			return "int"
		case i&types.IsFloat != 0:
			return "float"
		}
	case *types.Slice:
		if b, ok := u.Elem().Underlying().(*types.Basic); ok && b.Kind() == types.Byte {
			return "string"
		}
		return "[" + jsonKind(u.Elem(), depth+1)
	case *types.Array:
		return "[" + jsonKind(u.Elem(), depth+1)
	case *types.Map:
		return "{" + jsonKind(u.Elem(), depth+1)
	case *types.Struct:
		return "object"
	}
	return "?"
}

// kindsDiffer says whether decoding a value of kind from into kind to fails.
func kindsDiffer(from, to string) bool {
	switch {
	case from == to, from[0] == '?', to[0] == '?', from == "int" && to == "float",
		from == "object" && to[0] == '{', to == "object" && from[0] == '{':
		return false
	case from[0] == to[0] && (from[0] == '[' || from[0] == '{'):
		return kindsDiffer(from[1:], to[1:])
	}
	return true
}

func jsonFields(st *types.Struct, out map[string]types.Type) {
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		name := strings.Split(reflect.StructTag(st.Tag(i)).Get("json"), ",")[0]
		if name == "-" {
			continue
		}
		if s, ok := deref(f.Type()).Underlying().(*types.Struct); ok && f.Embedded() && name == "" {
			jsonFields(s, out)
			continue
		}
		if name == "" {
			if !f.Exported() {
				continue
			}
			name = f.Name()
		}
		out[name] = f.Type()
	}
}

// diff reports where value s can't be read into type to, and how many of
// to's keys the engine sends.
func (c *contract) diff(path string, to types.Type, s sent, depth int, seen map[string]bool, out *[]string) (known int) {
	if s.t == nil || depth > 9 {
		return 0
	}
	to = deref(to)
	from := deref(s.t)
	if b, ok := from.(*types.Basic); ok && b.Kind() == types.UntypedNil {
		return 0
	}
	fk, tk := jsonKind(types.Default(from), 0), jsonKind(to, 0)
	if kindsDiffer(fk, tk) {
		*out = append(*out, fmt.Sprintf("%s: the window reads %s, the engine sends %s", path, tk, fk))
		return 0
	}
	if tk == "?" {
		return 0
	}
	if fk != "{?" {
		key := path + to.String() + "|" + from.String()
		if seen[key] {
			return 0
		}
		seen[key] = true
	}
	switch n := to.Underlying().(type) {
	case *types.Slice:
		switch f := from.Underlying().(type) {
		case *types.Slice:
			if cl, ok := s.x.(*ast.CompositeLit); ok {
				for _, e := range cl.Elts {
					c.diff(path+"[]", n.Elem(), sent{c.info.Types[e].Type, e}, depth+1, seen, out)
				}
				return 0
			}
			c.diff(path+"[]", n.Elem(), sent{t: f.Elem()}, depth+1, seen, out)
		case *types.Array:
			c.diff(path+"[]", n.Elem(), sent{t: f.Elem()}, depth+1, seen, out)
		}
	case *types.Map:
		if f, ok := from.Underlying().(*types.Map); ok {
			c.diff(path+"{}", n.Elem(), sent{t: f.Elem()}, depth+1, seen, out)
		}
	case *types.Struct:
		want, has := map[string]types.Type{}, map[string][]sent{}
		jsonFields(n, want)
		switch f := from.Underlying().(type) {
		case *types.Struct:
			got := map[string]types.Type{}
			jsonFields(f, got)
			for k, t := range got {
				has[k] = []sent{{t: t}}
			}
		case *types.Map:
			if s.x != nil {
				c.mapKeys(s.x, 0, has)
			}
		}
		for k, t := range want {
			if len(has[k]) > 0 {
				known++
			}
			for _, v := range has[k] {
				c.diff(path+"."+k, t, v, depth+1, seen, out)
			}
		}
	}
	return known
}

// compare finds each &value the screens decode an answer into and the
// route named in the same call, or else in the same function.
func (c *contract) compare() []string {
	found := map[string]bool{}
	routesIn := func(n ast.Node) (out []string) {
		ast.Inspect(n, func(n ast.Node) bool {
			if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
				if v := c.scrInfo.Types[l].Value; v != nil && strings.HasPrefix(constant.StringVal(v), "/api/") {
					out = append(out, strings.Split(constant.StringVal(v), "?")[0])
				}
			}
			return true
		})
		return out
	}
	read := func(fd *ast.FuncDecl, stack []ast.Node, u *ast.UnaryExpr) {
		tv := c.scrInfo.Types[u.X].Type
		if tv == nil {
			return
		}
		st, ok := tv.Underlying().(*types.Struct)
		if !ok || !strings.Contains(st.String(), "json:") {
			return
		}
		var routes []string
		for i := len(stack) - 1; i >= 0 && len(routes) == 0; i-- {
			if _, ok := stack[i].(*ast.CallExpr); ok {
				routes = routesIn(stack[i])
			}
		}
		if len(routes) == 0 {
			routes = routesIn(fd.Body)
		}
		// A route answers each action in its own shape: the one that shares
		// the most keys with what is read is the one meant.
		best, lines := 0, []string(nil)
		for _, r := range routes {
			for _, s := range c.routes[r] {
				var out []string
				n := c.diff(r, tv, s, 0, map[string]bool{}, &out)
				if n > best {
					best, lines = n, nil
				}
				if n == best && n > 0 {
					lines = append(lines, out...)
				}
			}
		}
		if best > 0 {
			c.compared++
		}
		p := c.fset.Position(u.Pos())
		for _, l := range lines {
			found[fmt.Sprintf("%s (%s:%d)", l, filepath.Base(p.Filename), p.Line)] = true
		}
	}
	for _, f := range c.screens {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			var stack []ast.Node
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if n == nil {
					stack = stack[:len(stack)-1]
					return true
				}
				if u, ok := n.(*ast.UnaryExpr); ok && u.Op == token.AND && len(stack) > 0 {
					if _, ok := stack[len(stack)-1].(*ast.CallExpr); ok {
						read(fd, stack, u)
					}
				}
				stack = append(stack, n)
				return true
			})
		}
	}
	out := make([]string, 0, len(found))
	for l := range found {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// TestNativePlanFormSendsEverySetting: a save of Plan settings replaces the
// plan's settings, so one that the native form doesn't send is lost (rule 590).
func TestNativePlanFormSendsEverySetting(t *testing.T) {
	data, err := os.ReadFile("nativeui/screens/planform.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	at := strings.Index(src, "func (f *PlanForm) Settings()")
	if at < 0 {
		t.Fatal("PlanForm.Settings is gone")
	}
	form := src[at : at+strings.Index(src[at:], "\n}\n")]
	// Update keeps these itself; each has its own dialog and action.
	kept := map[string]bool{"cutoverActions": true, "bootOrder": true}
	kind := reflect.TypeOf(mbSettings{})
	for i := 0; i < kind.NumField(); i++ {
		if key := strings.Split(kind.Field(i).Tag.Get("json"), ",")[0]; !kept[key] && !strings.Contains(form, `"`+key+`"`) {
			t.Errorf("Plan settings does not send %q, so a save loses it", key)
		}
	}
}
