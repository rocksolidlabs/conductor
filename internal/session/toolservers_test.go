package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// Claude Code's question about a folder's tool servers, as the session
// sees it with Claude Code's recipe: the server's own session's options and
// a hosted one's alike.

// The question as the session's tests draw it: one server, and several.
const (
	toolServersOne     = " New MCP server found in .mcp.json: tools\r\n\r\n ❯ Use this and all future MCP servers in this project\r\n   Use this MCP server\r\n   Continue without using this MCP server\r\n\r\n Enter to confirm · Esc to reject"
	toolServersSeveral = " New MCP servers found in .mcp.json\r\n\r\n Select any you wish to enable.\r\n\r\n ❯ [ ] tools\r\n   [ ] search\r\n   [ ] files\r\n\r\n Space to select · Enter to confirm · Esc to reject"
)

// toolServersAsked draws screen on ts and waits for the question it asks:
// a startup question (source trust) shown with its id.
func toolServersAsked(t *testing.T, ts *session.TestSession, screen string) session.Attention {
	t.Helper()
	ts.Write("\x1b[2J\x1b[H" + screen)
	deadline := time.Now().Add(15 * time.Second)
	for {
		att := ts.Info().Attention
		if att.State == session.AttentionNeedsInput && att.Source == session.SourceTrust && att.ID != "" {
			return att
		}
		if time.Now().After(deadline) {
			t.Fatalf("the question was never asked: %+v", att)
		}
		time.Sleep(time.Millisecond)
	}
}

// A plain terminal session of Claude Code at its question about a folder's
// tool servers reads it as that question, never as the prompt, and reports
// that it asks: a startup question with no choices, the one answered in
// its terminal (StartupInTerminal), with what the pattern matched as its
// words. So does a hosted session started with the recipe a host is sent.
// It is known as that question from the change that shows it: told of
// that change (Options.OnChange, called once the change's lock is let
// go), a reader already finds it the one answered in its terminal.
func TestTheToolServersQuestionIsAskedAndIsNoPrompt(t *testing.T) {
	claude, _ := catalog.Default().Get("claude")
	for name, opts := range map[string]session.Options{"server": serverOptions(t, claude), "hosted": hostedOptions(t, claude)} {
		for form, screen := range map[string]string{"one server": toolServersOne, "several servers": toolServersSeveral} {
			t.Run(name+", "+form, func(t *testing.T) {
				var ts *session.TestSession
				var mu sync.Mutex
				told, unmarked := 0, 0
				opts.OnChange = func(info session.Info) {
					att := info.Attention
					if att.State != session.AttentionNeedsInput || att.Source != session.SourceTrust || !strings.HasPrefix(att.Message, "New MCP server") {
						return
					}
					mu.Lock()
					defer mu.Unlock()
					told++
					if !ts.StartupInTerminal() {
						unmarked++
					}
				}
				ts = session.NewTestSession(t, opts, 80, 24)
				att := toolServersAsked(t, ts, screen)
				want := "New MCP server found in"
				if form == "several servers" {
					want = "New MCP servers found in"
				}
				if att.Message != want || len(att.Options) != 0 || att.Kind != session.KindPrompt {
					t.Fatalf("the attention %+v", att)
				}
				if !ts.StartupInTerminal() {
					t.Fatal("the question shown is not the one answered in its terminal")
				}
				r := ts.ReadPrompt()
				if r.Prompt() || !r.Question() {
					t.Fatalf("read: prompt %v question %v", r.Prompt(), r.Question())
				}
				mu.Lock()
				defer mu.Unlock()
				if told == 0 || unmarked != 0 {
					t.Fatalf("told of the question %d times, %d of them not yet known as the one answered in its terminal", told, unmarked)
				}
			})
		}
	}
}

// Nothing of Conductor's answers Claude Code's question about a folder's
// tool servers, on a server session and a hosted one: no choice is offered
// for it; keys given as a choice's (an extension's answer, a decision
// link's, a host's: AnswerAs) are refused, Enter, a digit, an arrow, the
// trust question's answer and Escape alike; and every line is refused, a
// viewer's (a reply bar's, a crew's handoff, a broadcast), one naming the
// question (the page's reply, an extension's submit), a person's line
// passed on by an extension, and a Brakeman turn's (typed only at the
// prompt). The program reads nothing.
func TestNothingOfConductorsAnswersTheToolServersQuestion(t *testing.T) {
	claude, _ := catalog.Default().Get("claude")
	for name, opts := range map[string]session.Options{"server": serverOptions(t, claude), "hosted": hostedOptions(t, claude)} {
		t.Run(name, func(t *testing.T) {
			ts := session.NewTestSession(t, opts, 80, 24)
			att := toolServersAsked(t, ts, toolServersOne)
			if len(att.Options) != 0 {
				t.Fatalf("choices offered: %+v", att.Options)
			}
			for _, keys := range []string{"\r", "1", "3", "\x1b[B", "\x1b[B\r", "\x1b", "y"} {
				if err := ts.AnswerAs(context.Background(), att.ID, keys, session.Actor{Name: "ext"}); !errors.Is(err, session.ErrNotAChoice) {
					t.Fatalf("AnswerAs(%q) = %v, want ErrNotAChoice", keys, err)
				}
			}
			for what, sub := range map[string]session.Submission{
				"a viewer's line":            {Text: "fix the bug", By: ts.Sub},
				"a viewer's Enter alone":     {Text: "", By: ts.Sub},
				"a reply naming it":          {Text: "use it", By: ts.Sub, Question: att.ID},
				"an extension's reply":       {Text: "use it", ByName: "ada", ByPerson: true, Question: att.ID},
				"an extension's line":        {Text: "fix the bug", ByName: "ada", ByPerson: true, UnlessWaiting: true},
				"a Brakeman turn's line":     {Text: "Brakeman request bk-1 (briefing): read it", OnlyAtPrompt: true, EmptyBox: true},
				"a crew member's role line":  {Text: "Plan it.", EmptyBox: true, Confirm: true},
				"a line answering a mention": {Text: "1", ByName: "ada", Question: att.ID},
			} {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				res, err := ts.Submit(ctx, sub)
				cancel()
				// A line that must never answer a prompt (UnlessWaiting) is
				// given up with nothing typed and no error; any other is
				// refused.
				if (err == nil && !sub.UnlessWaiting) || res.Typed || res.Entered {
					t.Fatalf("%s: %+v %v", what, res, err)
				}
			}
			if w := ts.Written(t); len(w) != 0 {
				t.Fatalf("the program read %q", w)
			}
			if ts.Local.Written() {
				t.Fatal("the session notes a write")
			}
		})
	}
}

// A host that does not know the mark (an older host) reads the recipe the
// server sends it as it reads registered, ignoring a field it does not
// know: the question stays in its recipe, its watch compiled from what it
// knows has the question with no mark and no choices, and its session
// asks it with no choices, refusing a choice's keys and a line, as it asks
// any startup question with no answers.
func TestAHostThatDoesNotKnowTheMarkIgnoresIt(t *testing.T) {
	claude, _ := catalog.Default().Get("claude")
	b, err := json.Marshal(proto.Registered{T: proto.HostRegistered, SessionID: "h", Links: []string{}, Recipe: agents.HostRecipe(claude)})
	if err != nil || !strings.Contains(string(b), `"inTerminal":true`) {
		t.Fatalf("registered %s: %v", b, err)
	}
	// The key renamed to one the reader does not know is what an older
	// host meets: its RecipeQuestion has no such field.
	older := strings.Replace(string(b), `"inTerminal":true`, `"aFieldThisHostDoesNotKnow":true`, 1)
	var reg proto.Registered
	if err := json.Unmarshal([]byte(older), &reg); err != nil || reg.Recipe == nil {
		t.Fatalf("an older host read %s: %v", older, err)
	}
	if err := reg.Recipe.Check(); err != nil {
		t.Fatal(err)
	}
	w, err := agents.CompileRecipe(reg.Recipe)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, q := range w.Questions {
		if q.Pattern.MatchString("New MCP server found in .mcp.json") {
			found = true
			if q.InTerminal || len(q.Answers) != 0 || q.Anytime {
				t.Fatalf("the older host's question %+v", q)
			}
		}
	}
	if !found {
		t.Fatal("the older host's recipe lost the question")
	}
	var o session.Options
	w.Apply(&o)
	ts := session.NewTestSession(t, o, 80, 24)
	att := toolServersAsked(t, ts, toolServersOne)
	if len(att.Options) != 0 || ts.StartupInTerminal() {
		t.Fatalf("the older host's session: %+v, in its terminal %v", att, ts.StartupInTerminal())
	}
	if err := ts.AnswerAs(context.Background(), att.ID, "\r", session.Actor{Name: "ext"}); !errors.Is(err, session.ErrNotAChoice) {
		t.Fatalf("AnswerAs = %v", err)
	}
	if _, err := ts.Submit(t.Context(), session.Submission{Text: "fix the bug", By: ts.Sub}); err == nil {
		t.Fatal("a line was taken")
	}
	if w := ts.Written(t); len(w) != 0 {
		t.Fatalf("the program read %q", w)
	}
}
