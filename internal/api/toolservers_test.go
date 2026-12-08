package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/brakeman"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// Claude Code's question about a folder's tool servers, met by a scripted
// agent that draws it and records every byte its terminal reads: the
// session asks it, and nothing of Conductor's types into it.

// toolServersDraw is the question as the scripted agents draw it.
const toolServersDraw = `printf "\033[2J\033[H────────────────────────────────────────────────────────────────────────────────\r\n  New MCP server found in this project: tools\r\n\r\n  MCP servers may execute code or access system resources.\r\n\r\n    Use this MCP server\r\n    Use this and all future MCP servers in this project\r\n  ❯ Continue without using this MCP server\r\n\r\n  Enter to confirm · Esc to reject"
`

// bkToolsScript is a Brakeman agent at the question, its terminal kept as
// bkSignInScript's is.
const bkToolsScript = bkRecord + toolServersDraw + bkKeep

// toolServersAgent is an agent with Claude Code's startup questions and
// prompt shape that draws the question and records what its terminal
// reads into record, made before it draws.
func toolServersAgent(id, record string) catalog.Agent {
	script := `stty raw -echo; : > "$1"; ` + toolServersDraw + `exec cat > "$1"`
	return catalog.Agent{ID: id, Name: id, Command: []string{"/bin/sh", "-c", script, "sh", record}, Questions: builtInQuestions("claude"), PromptShape: builtInShape("claude")}
}

// toolServersAsked waits until l asks the question: a startup question
// with no choices, the one answered in its terminal.
func toolServersAsked(t *testing.T, l *session.Local) session.Attention {
	t.Helper()
	var att session.Attention
	if !waitFor(30*time.Second, func() bool {
		att = l.Info().Attention
		return att.State == session.AttentionNeedsInput && att.Source == session.SourceTrust && att.ID != "" && l.StartupInTerminal()
	}) {
		t.Fatalf("the question was never asked: %+v, the screen %q", att, l.ScreenLines(12))
	}
	return att
}

// No path that answers the catalog's startup questions types into Claude
// Code's question about a folder's tool servers on a server session: the
// session offers no choice; the page's reply over the viewer's socket (a
// typed reply naming the question) and a viewer's line are refused; an
// extension's submit is refused, as a choice's keys (Enter, a digit, an
// arrow and Enter) and as a line, naming the question or not; and keys
// given to the session as a choice's (AnswerAs) are refused. The agent's
// terminal reads nothing, and the session notes no write.
func TestNoAnsweringPathTypesIntoTheToolServersQuestion(t *testing.T) {
	record := filepath.Join(t.TempDir(), "typed")
	e := newTestEnvAgents(t, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), []catalog.Agent{toolServersAgent("tools", record)})
	id := e.createSession("tools")
	l := e.local(id)
	att := toolServersAsked(t, l)
	if len(att.Options) != 0 || att.Message != "New MCP server found in this project" {
		t.Fatalf("the question %+v", att)
	}

	v := dialViewer(t, e, id, adminToken)
	v.hello(80, 24)
	v.expectControl(proto.CtlWelcome)
	v.send(proto.MustControl(proto.Answer{T: proto.CtlAnswer, ReqID: "r1", Question: att.ID, Text: "use it"}))
	if m := v.expectControl(proto.CtlError); m["requestId"] != "r1" {
		t.Fatalf("the page's reply: %v", m)
	}
	v.send(proto.MustControl(proto.Submit{T: proto.CtlSubmit, Text: "fix the bug", ReqID: "r2"}))
	if m := v.expectControl(proto.CtlError); m["requestId"] != "r2" || m["code"] != proto.ErrCodeNotSent {
		t.Fatalf("a viewer's line: %v", m)
	}

	h := testHost(e.srv, t.Context(), "sched")
	for _, r := range []ext.SubmitRequest{
		{Session: id, Question: att.ID, Input: "\r", By: ada},
		{Session: id, Question: att.ID, Input: "1", By: ada},
		{Session: id, Question: att.ID, Input: "\x1b[B\r", By: ada},
		{Session: id, Question: att.ID, Text: "use it", By: ada},
		{Session: id, Text: "fix the bug", By: ada},
	} {
		if res, err := h.Submit(t.Context(), r); err == nil {
			t.Fatalf("an extension's submit %+v: %+v", r, res)
		}
	}
	for _, keys := range []string{"\r", "1", "\x1b[B\r"} {
		if err := l.AnswerAs(context.Background(), att.ID, keys, session.Actor{Name: "ext"}); err == nil {
			t.Fatalf("AnswerAs(%q) was taken", keys)
		}
	}

	if got := inputs(l); len(got) != 0 {
		t.Fatalf("typed %q", got)
	}
	if l.Written() {
		t.Fatal("the session notes a write")
	}
	b, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("the agent kept no record of its terminal: %v", err)
	}
	if len(b) != 0 {
		t.Fatalf("the agent's terminal read %q", b)
	}
}

// toolServersHeldLine is the run's log line of a Brakeman turn's member
// held at the question: it asks the question, answered in its terminal.
const toolServersHeldLine = `brakeman asks "New MCP server found in this project": answer it in brakeman's terminal; its prompt waits`

// A Brakeman turn whose agent opens on Claude Code's question about a
// folder's tool servers is not ended as at a screen no answer passes (no
// "its login refused"): the session asks the question, the engine holds
// the turn's line at it and the run's log says the member asks it and to
// answer it in its terminal. At the turn's start bound, on the desk's
// clock, the turn fails in the words of an agent that did not start, the
// screen's words in them. Nothing reaches the agent's terminal. A wake
// turn and a person's own turn alike.
func TestABrakemanTurnAtTheToolServersQuestion(t *testing.T) {
	for _, kind := range []string{"a wake turn", "a person's turn"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			agents := append(bkAgents(), catalog.Agent{ID: "bktools", Name: "bktools", Command: []string{"/bin/sh", "-c", bkToolsScript}, Adapter: "claude", AllowArgs: true,
				Questions: builtInQuestions("claude"), PromptShape: builtInShape("claude")})
			b := bkEnvOf(t, newTestEnvAgents(t, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), agents))
			var c *clock
			var id string
			if kind == "a wake turn" {
				c = b.background(t, "bktools", nil)
				id = b.failTask(t, c, "build")
			} else {
				c = b.fakeClock()
				b.enable(t, "bktools", nil)
				id = b.briefing(t)
			}
			b.launched(t, id)
			sid, _, l := b.turnSession(t, id)
			toolServersAsked(t, l)
			run := b.runOf(t, sid)
			if !waitFor(30*time.Second, func() bool {
				r, _ := b.srv.runs.Get(run)
				return slices.ContainsFunc(r.Log, func(e session.ActivityEntry) bool { return strings.Contains(e.Message, "brakeman asks") })
			}) {
				t.Fatalf("the engine never held the line: %q", l.ScreenLines(12))
			}
			r, _ := b.srv.runs.Get(run)
			var held []string
			for _, e := range r.Log {
				if strings.Contains(e.Message, "brakeman asks") || strings.Contains(e.Message, "not recognised") {
					held = append(held, e.Message)
				}
			}
			if len(held) != 1 || held[0] != toolServersHeldLine {
				t.Fatalf("the run's log says %q, want %q", held, toolServersHeldLine)
			}
			b.settle(t)
			if q, _ := b.desk.st.Get(id); !q.Open() {
				t.Fatalf("the turn was ended at the question: %+v", q)
			}
			words := screenWords(l)
			by, wait := b.startBy(t, id)
			c.add(by.Sub(c.now()))
			b.settle(t)
			q := b.waitState(t, id, brakeman.StateFailed)
			head := fmt.Sprintf("the agent did not start in %d minutes, no call to Conductor (signed out, or held at a screen Conductor does not know?); its screen shows %q", max(1, int(wait.Round(time.Minute)/time.Minute)), words)
			if want := head + ": sign it in or answer it in a session of that agent; Brakeman tries again by itself, or ask it now"; q.Why != want {
				t.Fatalf("the turn's words:\n%q\nwant\n%q", q.Why, want)
			}
			if !strings.Contains(q.Why, "Continue without using this MCP server") || strings.Contains(q.Why, "its login refused") {
				t.Fatalf("the turn's words: %q", q.Why)
			}
			b.slotFree(t)
			if got := b.typedInto(t, id); got != "" {
				t.Fatalf("keys reached the question: %q", got)
			}
		})
	}
}
