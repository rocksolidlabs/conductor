package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/ext/local"
	"github.com/rocksolidlabs/conductor/internal/config"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// termEnv is a server with a sync store, so with the copied-output check,
// whose sessions' rings hold scrollback bytes.
func termEnv(t *testing.T, scrollback int, opts ...Option) *testEnv {
	t.Helper()
	f := newFakeSync()
	providers := local.Fill(ext.Providers{Continuity: f, All: []ext.Entry{{Kind: ext.KindSync, Name: f.Name(), Value: f}}})
	return newTestEnvAgents(t, func(c *config.Config) {
		c.DataDir = syncDataDir(t)
		c.ScrollbackBytes = scrollback
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, append([]Option{WithExtensions(providers)}, opts...)...)
}

// fedSession is a session on a fake process of cols x rows, made with the
// options the server registers a session with, its output arriving as a
// registered session's does, and registered.
type fedSession struct {
	t    *testing.T
	l    *session.Local
	proc *sessiontest.FakeProc
}

func newFedTermSession(t *testing.T, e *testEnv, name string, cols, rows uint16) *fedSession {
	t.Helper()
	id := sessionHex(name)
	proc := sessiontest.NewFakeProc()
	opts := e.srv.registeredOptions(session.Options{ScrollbackBytes: e.srv.cfg.ScrollbackBytes, OnOutput: e.srv.outputArrived,
		Log: slog.New(slog.DiscardHandler)})
	l := session.NewLocal(session.Info{ID: id, Name: name, Cwd: e.root, Cols: cols, Rows: rows, Status: session.StatusRunning}, proc, opts)
	if err := e.srv.registry.Add(l); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { proc.End(0) })
	return &fedSession{t: t, l: l, proc: proc}
}

// print writes s as the program's output and returns once the session has
// taken it whole (the model, its feeder, the ring and the viewers): the
// pump reads again only then.
func (f *fedSession) print(s string) {
	f.t.Helper()
	for len(s) > 0 {
		n := min(len(s), 8<<10)
		if err := f.proc.Print(s[:n]); err != nil {
			f.t.Fatal(err)
		}
		s = s[n:]
	}
	if err := f.proc.Print(""); err != nil {
		f.t.Fatal(err)
	}
}

// lines prints the lines, each ended, then n line feeds more: the lines
// scroll into the history.
func (f *fedSession) lines(lines []string, n int) {
	f.t.Helper()
	f.print(strings.Join(lines, "\r\n") + "\r\n" + strings.Repeat("\r\n", n))
}

// redraws draws a box in place n times, a counter in it, the way an
// agent's interface redraws while it works: the ring fills with redraws
// alone and the history does not move.
func (f *fedSession) redraws(n int) {
	f.t.Helper()
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "\x1b[20;1H\x1b[J\x1b[36m+-- working %d --+\x1b[0m\r\n| a status line of the agent's own, drawn again %d |\r\n+----------------+", i, i)
		if b.Len() > 6<<10 {
			f.print(b.String())
			b.Reset()
		}
	}
	f.print(b.String())
}

// passageLines is a passage of words as lines of at most width bytes.
func passageLines(r *rand.Rand, n, width int) ([]string, string) {
	text := words(r, n)
	var lines []string
	for len(text) > 0 {
		k := min(len(text), width)
		lines = append(lines, strings.TrimSpace(text[:k]))
		text = text[k:]
	}
	return lines, strings.Join(lines, "\n")
}

// sourceHolds says the index's live source name holds text (folded).
func sourceHolds(x *outputIndex, name, text string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	s := x.live[name]
	return s != nil && strings.Contains(string(s.text), foldString(text))
}

// A passage that scrolled into a session's history and then out of its
// ring (an agent's interface redrawing in place while it works, the ring
// filled with redraws alone), no longer on its screen, is still output: a
// window that opens late is written that history, and the check keeps it.
func TestTermKeepsAPassagePastTheRing(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "printer", 80, 24)
	r := rand.New(rand.NewPCG(1501, 1502))
	lines, passage := passageLines(r, 600, 70)
	s.lines(lines, 30)
	s.redraws(200)
	x := e.srv.outputs
	indexDrained(x)
	quote := "it printed this: " + passage[200:320] + " and stopped"
	id := s.l.Info().ID
	if sourceHolds(x, "ring:"+id, passage[200:320]) || sourceHolds(x, "screen:"+id, passage[200:320]) {
		t.Fatal("the ring or the screen's snapshots still hold the passage: the test proves nothing")
	}
	if strings.Contains(strings.Join(e.srv.screenOf(id), "\n"), passage[200:240]) {
		t.Fatal("the passage is still on the screen")
	}
	g := e.srv.copyCheck
	if v := g.Check(context.Background(), quote); v != verdictOutput {
		t.Fatalf("a quote of the history past the ring, the waiting check: %s", v)
	}
	if v := g.JudgeNow(context.Background(), quote, false); v != verdictOutput {
		t.Fatalf("a quote of the history past the ring, the check that never waits: %s", v)
	}
}

// A session the server registers with a check feeds it its terminal's
// history; its side shell does not.
func TestARegisteredSessionFeedsTheCheckItsSideShellDoesNot(t *testing.T) {
	e := syncEnv(t, syncDataDir(t), newFakeSync())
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
	d, _ := e.srv.registry.Get(id)
	if l, ok := d.(*session.Local); !ok || !l.FeedsTerm() {
		t.Fatalf("the registered session does not feed the check its history (%T)", d)
	}
	e.startShell(t, id)
	e.srv.shells.mu.Lock()
	sh := e.srv.shells.by[id]
	e.srv.shells.mu.Unlock()
	if sh == nil || sh.local.FeedsTerm() {
		t.Fatal("the side shell feeds the check")
	}
	plain := newTestEnv(t, nil)
	resp, out = plain.do("POST", "/api/sessions", adminToken, map[string]any{"agentId": "cat"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch: %d %v", resp.StatusCode, out)
	}
	pid := out["id"].(string)
	t.Cleanup(func() {
		if d, ok := plain.srv.registry.Get(pid); ok {
			_ = d.Stop(context.Background())
		}
	})
	if d, _ := plain.srv.registry.Get(pid); d.(*session.Local).FeedsTerm() {
		t.Fatal("a session of a server with no check feeds one")
	}
}
