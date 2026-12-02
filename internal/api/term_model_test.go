package api

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session"
)

// Every session the server makes in this package is in the table: those it
// registers take their options through registeredOptions, and so keep a
// model of their terminal; the side shell, which the registry never lists,
// keeps none. A session made anywhere else in the package fails here until
// it is placed in the table.
func TestEveryRegisteredSessionPlacesItsOptions(t *testing.T) {
	want := map[string]bool{
		"sessions.go":  true,  // every launch: a session, a resume, a crew member
		"sideshell.go": false, // a side shell
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "NewLocal" {
				return true
			}
			if _, seen := got[name]; seen {
				t.Errorf("%s makes more than one session: place each in the table", name)
			}
			opts := call.Args[len(call.Args)-1]
			through := false
			if c, ok := opts.(*ast.CallExpr); ok {
				if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "registeredOptions" {
					through = true
				}
			}
			got[name] = through
			return true
		})
	}
	for name, through := range got {
		w, ok := want[name]
		switch {
		case !ok:
			t.Errorf("%s makes a session the table does not name", name)
		case w && !through:
			t.Errorf("%s registers a session whose options are not registeredOptions'", name)
		case !w && through:
			t.Errorf("%s makes a session the registry never lists with registeredOptions", name)
		}
	}
	for name := range want {
		if _, ok := got[name]; !ok {
			t.Errorf("the table names %s, which makes no session", name)
		}
	}
}

// A session the server registers keeps a model of its terminal, and its
// side shell keeps none.
func TestARegisteredSessionKeepsAModelAndItsSideShellNone(t *testing.T) {
	e := newTestEnv(t, nil)
	shellStub(t, e)
	resp, out := e.do("POST", "/api/sessions", adminToken, map[string]any{"agentId": "cat"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch: %d %v", resp.StatusCode, out)
	}
	id := out["id"].(string)
	t.Cleanup(func() {
		if d, ok := e.srv.registry.Get(id); ok {
			_ = d.Stop(context.Background())
		}
	})
	d, ok := e.srv.registry.Get(id)
	if !ok {
		t.Fatal("the session is not registered")
	}
	local, ok := d.(*session.Local)
	if !ok || !local.HasModel() {
		t.Fatalf("the registered session keeps no model (%T)", d)
	}
	e.startShell(t, id)
	e.srv.shells.mu.Lock()
	sh := e.srv.shells.by[id]
	e.srv.shells.mu.Unlock()
	if sh == nil {
		t.Fatal("no side shell")
	}
	if sh.local.HasModel() {
		t.Fatal("the side shell keeps a model")
	}
}
