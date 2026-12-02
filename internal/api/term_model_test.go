package api

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// Every session the server makes in this package is in the table: those it
// registers take their options through registeredOptions, and so keep a
// model of their terminal and feed the copied-output check its history;
// the side shell, which the registry never lists, does neither. A session made anywhere else in the package fails here until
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
				if sel, ok := c.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "registeredOptions" {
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

// helloAsking is a hello that asks for the terminal's state with lines of
// history.
func helloAsking(lines int) []byte {
	return proto.MustControl(proto.Hello{T: proto.CtlHello, Proto: 1, Cols: 80, Rows: 24, Client: "test", State: &proto.StateAsk{Format: proto.StateFormat, Lines: &lines}})
}

// replayAfterHello reads w's welcome and what follows it up to its ready:
// the welcome's replay ("" when it says none) and the SCROLLBACK's bytes.
func replayAfterHello(t *testing.T, w *wsClient) (string, []byte, bool) {
	t.Helper()
	var welcome map[string]any
	var scroll []byte
	for {
		f, err := w.read()
		if err != nil {
			t.Fatalf("reading the replay: %v", err)
		}
		if f.Type == proto.TypeScrollback {
			scroll = append(scroll, f.Payload...)
			continue
		}
		if f.Type != proto.TypeControl {
			continue
		}
		var m map[string]any
		_ = json.Unmarshal(f.Payload, &m)
		switch m["t"] {
		case proto.CtlWelcome:
			welcome = m
		case proto.CtlReady:
			r, said := welcome["replay"].(string)
			return r, scroll, said
		}
	}
}

// A window's hello that asks for the state reaches the session from the
// server's viewer socket: it is written the state; a window that does not
// ask is told nothing of a replay and sent the raw one.
func TestAHelloThatAsksIsAnsweredWithTheReplayState(t *testing.T) {
	e := newTestEnv(t, nil)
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
	typist := dialViewer(t, e, id, adminToken)
	typist.hello(80, 24)
	typist.expectControl(proto.CtlReady)
	typist.send(proto.Encode(proto.TypeInput, []byte("zebra words\r")))
	typist.expectOutput("zebra words")

	asker := dialViewer(t, e, id, adminToken)
	asker.send(helloAsking(5000))
	replay, state, said := replayAfterHello(t, asker)
	if !said || replay != proto.ReplayState || !bytes.Contains(state, []byte("zebra words")) {
		t.Fatalf("the asking window: replay %q (said %v), state %q", replay, said, state)
	}
	plain := dialViewer(t, e, id, adminToken)
	plain.hello(80, 24)
	replay, raw, said := replayAfterHello(t, plain)
	if said || !bytes.Contains(raw, []byte("zebra words")) {
		t.Fatalf("the window that did not ask: replay %q (said %v), raw %q", replay, said, raw)
	}
}

// A side shell keeps no model of its terminal: a window that asks for its
// state is told the raw replay follows.
func TestASideShellAskedAnswersTheReplayRaw(t *testing.T) {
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
	e.startShell(t, id)
	w := dialShell(t, e, id, adminToken)
	w.send(helloAsking(5000))
	if replay, _, said := replayAfterHello(t, w); !said || replay != proto.ReplayRaw {
		t.Fatalf("the side shell's window: replay %q (said %v)", replay, said)
	}
}
