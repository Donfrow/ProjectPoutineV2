// API-1. Discover registrations independently of OpenAPI. A checked-in
// collection on its own cannot detect a newly introduced endpoint.
package postman

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type bindings map[string][]string

// A loop may register a family of methods and paths.
func join(parts ...[]string) []string {
	out := []string{""}
	for _, part := range parts {
		var next []string
		for _, prefix := range out {
			for _, suffix := range part {
				next = append(next, prefix+suffix)
			}
		}
		out = next
	}
	return out
}

func (env bindings) values(e ast.Expr) []string {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			s, err := strconv.Unquote(x.Value)
			if err == nil {
				return []string{s}
			}
		}
	case *ast.Ident:
		return env[x.Name]
	case *ast.ParenExpr:
		return env.values(x.X)
	case *ast.SelectorExpr:
		if pkg, ok := x.X.(*ast.Ident); ok {
			return env[pkg.Name+"."+x.Sel.Name]
		}
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			break
		}
		return join(env.values(x.X), env.values(x.Y))
	}
	return nil
}

func (env bindings) assign(lhs ast.Expr, values []string) {
	if i, ok := lhs.(*ast.Ident); ok && i.Name != "_" {
		env[i.Name] = values
	}
}

// Keep the supported registration vocabulary small. Resolve literal loops
// and concatenation. Unknown route expressions must never disappear silently.
func registrations(t *testing.T, fset *token.FileSet, file string, tree *ast.File, env bindings, routes map[string]bool) {
	t.Helper()
	add := func(pos token.Pos, patterns []string) {
		if len(patterns) == 0 {
			t.Errorf("%s: unrecognized route expression, extend API-1 discovery", fset.Position(pos))
		}
		for _, pattern := range patterns {
			method, path, ok := strings.Cut(pattern, " ")
			if !ok || method == "" || !strings.HasPrefix(path, "/") {
				t.Errorf("%s: invalid route %q", file, pattern)
				continue
			}
			if path == "/healthz" || path == "/readyz" || path == "/{$}" || path == "/chat" || strings.HasPrefix(path, "/assets/") {
				continue
			}
			routes[pattern] = true
		}
	}
	var scan func(ast.Node, bindings)
	scan = func(node ast.Node, env bindings) {
		ast.Inspect(node, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				if x.Body != nil {
					scan(x.Body, maps.Clone(env))
				}
				return false
			case *ast.ValueSpec:
				if len(x.Names) == 1 && len(x.Values) == 1 {
					env.assign(x.Names[0], env.values(x.Values[0]))
				}
			case *ast.AssignStmt:
				if len(x.Lhs) == 1 && len(x.Rhs) == 1 {
					env.assign(x.Lhs[0], env.values(x.Rhs[0]))
				}
			case *ast.RangeStmt:
				if lit, ok := x.X.(*ast.CompositeLit); ok {
					local := maps.Clone(env)
					var keys, values []string
					for _, v := range lit.Elts {
						if pair, ok := v.(*ast.KeyValueExpr); ok {
							keys = append(keys, env.values(pair.Key)...)
							v = pair.Value
						}
						values = append(values, env.values(v)...)
					}
					local.assign(x.Key, keys)
					local.assign(x.Value, values)
					scan(x.Body, local)
					return false
				}
			case *ast.CallExpr:
				switch fun := x.Fun.(type) {
				case *ast.SelectorExpr:
					if fun.Sel.Name != "HandleFunc" && fun.Sel.Name != "Handle" || len(x.Args) != 2 {
						break
					}
					// Forwarders. Their concrete call sites below supply the patterns.
					if id, ok := x.Args[0].(*ast.Ident); ok && id.Name == "pattern" && (file == "cmd/platform/core_routes.go" || file == "cmd/platform/workflowauthor.go") {
						break
					}
					if expr, ok := x.Args[0].(*ast.BinaryExpr); ok {
						if last, ok := expr.Y.(*ast.Ident); ok && (file == "cmd/platform/flow_resources.go" && last.Name == "path" || file == "cmd/platform/updates.go" && last.Name == "endpoint") {
							break
						}
					}
					add(x.Pos(), env.values(x.Args[0]))
				case *ast.Ident:
					switch fun.Name {
					case "insightRoutesFor":
						add(x.Pos(), join([]string{"GET /api/admin/"}, env.values(x.Args[0])))
					case "register":
						if file == "cmd/platform/flow_resources.go" {
							if id, ok := x.Args[0].(*ast.Ident); ok && id.Name == "method" {
								break
							}
							add(x.Pos(), join(env.values(x.Args[0]), []string{" "}, env.values(x.Args[1])))
						}
					case "bind":
						switch file {
						case "cmd/platform/updates.go":
							add(x.Pos(), join([]string{"POST "}, env["path"], []string{"/updates/"}, env.values(x.Args[0])))
						case "cmd/platform/flow_resources.go":
							add(x.Pos(), join(env.values(x.Args[0]), []string{" "}, env["base"], env.values(x.Args[1])))
						case "cmd/platform/insights.go": // checked at insightRoutesFor calls
						default:
							if len(x.Args) == 4 {
								add(x.Pos(), env.values(x.Args[1]))
							}
						}
					}
				}
			}
			return true
		})
	}
	scan(tree, env)
}

func inventory(t *testing.T) map[string]bool {
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	globals := map[string]bindings{}
	for _, root := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join("..", root), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			name := strings.TrimPrefix(filepath.ToSlash(path), "../")
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			if name == "cmd/platform/bench_linux.go" {
				return nil
			} // workbench-only lab, no production route
			files[name] = file
			dir := filepath.ToSlash(filepath.Dir(name))
			if globals[dir] == nil {
				globals[dir] = bindings{}
			}
			for _, decl := range file.Decls {
				if g, ok := decl.(*ast.GenDecl); ok && g.Tok == token.CONST {
					for _, spec := range g.Specs {
						v := spec.(*ast.ValueSpec)
						if len(v.Names) == 1 && len(v.Values) == 1 {
							globals[dir].assign(v.Names[0], globals[dir].values(v.Values[0]))
						}
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	routes, portal := map[string]bool{}, map[string]bool{}
	for name, tree := range files {
		env := maps.Clone(globals[filepath.ToSlash(filepath.Dir(name))])
		for _, imp := range tree.Imports {
			path := strings.TrimPrefix(strings.Trim(imp.Path.Value, "\""), "projectpoutinev2/")
			alias := filepath.Base(path)
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			for id, value := range globals[path] {
				env[alias+"."+id] = value
			}
		}
		if name == "cmd/tenantportal/routes.go" {
			registrations(t, fset, name, tree, env, portal)
		} else {
			registrations(t, fset, name, tree, env, routes)
		}
	}
	for route := range portal {
		// Tenant Admin dispatches these three methods directly in ServeHTTP.
		switch route {
		case "GET /api/admin/setup", "POST /api/admin/setup", "POST /api/admin/setup/preview":
		case "POST /api/agent/voice":
			// The original portal allows this prefix as a standalone path,
			// but only its subpaths have handlers. Any future handler is
			// already in routes and needs its own documented operation.
			continue
		default:
			if !routes[route] {
				t.Errorf("portal path without a registered handler: %s", route)
			}
		}
		routes[route] = true
	}
	return routes
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func TestAPIContract(t *testing.T) {
	actual := inventory(t)
	var doc struct {
		Paths map[string]map[string]json.RawMessage
	}
	readJSON(t, "openapi.json", &doc)
	known := map[string]bool{}
	for path, item := range doc.Paths {
		for method := range item {
			if slices.Contains([]string{"get", "post", "put", "patch", "delete", "head", "options", "trace"}, method) {
				known[strings.ToUpper(method)+" "+path] = true
			}
		}
	}
	var prior map[string][]string
	readJSON(t, "api/remaining.json", &prior)
	var backlog []string
	for group, entries := range prior {
		if group == "" || len(entries) == 0 {
			t.Fatal("empty backlog group")
		}
		for _, key := range entries {
			backlog = append(backlog, key)
			if known[key] {
				t.Errorf("duplicate %s, remove migrated operations from remaining.json", key)
			}
			known[key] = true
		}
	}
	// Pin the initial debt independently of the generator. Update only for
	// reviewed removals. Never accept new omissions via --write.
	slices.Sort(backlog)
	const remaining = "fb02a4de7bdcd8e29e908cd71aff24cdfc46f83bdc24afe4c5e220fea1ba6b63"
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(backlog, "\n")))); got != remaining {
		t.Errorf("API-1 changed documentation backlog (%d routes, %s). Only remove migrated or retired routes", len(backlog), got)
	}
	t.Logf("%d distinct registered operations, %d documented, %d pre-existing gaps", len(actual), len(known)-len(backlog), len(backlog))
	for _, key := range slices.Sorted(maps.Keys(actual)) {
		if !known[key] {
			t.Errorf("API-1 missing OpenAPI and Postman operation: %s", key)
		}
	}
	for key := range known {
		if !actual[key] {
			t.Errorf("API-1 stale operation: %s", key)
		}
	}
}
