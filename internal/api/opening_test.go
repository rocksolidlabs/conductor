package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A person's launch as Chat that carries no first message, of an agent the
// listing says opens a chat, opens in Chat (launch_way.go, openInChat): its
// session is made with Options.Opens before it is listed, and its opening's
// operation moves it to a fresh chat once its terminal shows the agent's
// prompt. A launch as Chat with a first message, or of an agent that opens
// none, is the older shape, unchanged.

// openingTerminals makes c's Runtime keep each terminal it starts.
func openingTerminals(c *chatEnvT) func() []*sessiontest.FakeProc {
	var mu sync.Mutex
	var procs []*sessiontest.FakeProc
	c.rt.Terminal = func(ext.TerminalSpec) (*sessiontest.FakeProc, error) {
		p := sessiontest.NewFakeProc()
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return p, nil
	}
	return func() []*sessiontest.FakeProc {
		mu.Lock()
		defer mu.Unlock()
		return append([]*sessiontest.FakeProc(nil), procs...)
	}
}

// claudePromptScreen is Claude Code's prompt at rest on a cleared screen.
func claudePromptScreen() string {
	rule := strings.Repeat("─", 80)
	return "\x1b[2J\x1b[H ▐▛███▜▌   Claude Code\r\n\r\n" + rule + "\r\n❯ \r\n" + rule + "\r\n  ? for shortcuts"
}

// openedAsChat launches c's agent as a chat with no first message and draws the
// agent's prompt in its terminal.
func openedAsChat(t *testing.T, c *chatEnvT, terms func() []*sessiontest.FakeProc) *session.Local {
	t.Helper()
	code, out := c.launchAs(t, map[string]any{"way": session.WayProtocol})
	if code != http.StatusCreated {
		t.Fatalf("the launch: %d %v", code, out)
	}
	l := c.local(out["id"].(string))
	if opens, _ := l.Opening(); !opens {
		t.Fatal("a launch as Chat with no first message does not open in Chat")
	}
	if to, _ := l.Noted(); to != "" {
		t.Fatalf("the opening noted a move: %q", to)
	}
	_ = terms()[0].Print(claudePromptScreen())
	return l
}

// An opening with no first message ends in a ready, empty chat: no line
// sent, no notice of a move, the opening over.
func TestTasklessOpeningReachesEmptyChat(t *testing.T) {
	c := newMoveEnv(t, nil, nil)
	terms := openingTerminals(c)
	l := openedAsChat(t, c, terms)
	until(t, "the chat", func() bool { return l.Way() == session.WayProtocol && !l.Moving() })
	select {
	case <-l.Ready():
	case <-time.After(30 * time.Second):
		t.Fatal("the chat was never ready")
	}
	es, err := l.Transcript(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if e.Kind == session.EntryPrompt || e.Kind == session.EntryNotice {
			t.Fatalf("an entry in the opened chat: %+v", e)
		}
	}
	if opens, _ := l.Opening(); opens {
		t.Fatal("the opening lives in its chat")
	}
}

// A person's fresh chat's argv, as the API itself produces it: its first
// start a new conversation by the recipe's start with the person's chat's
// permission mode; its restart past the input bound resumes it; a chat that
// does not start falls back to a terminal started afresh by the recipe's
// start on another new conversation.
func TestPersonFreshArgvFromAPI(t *testing.T) {
	t.Run("the first start and the restart", func(t *testing.T) {
		c := newMoveEnv(t, nil, nil)
		c.srv.chatMaxInput = 1
		terms := openingTerminals(c)
		l := openedAsChat(t, c, terms)
		until(t, "the chat", func() bool { return l.Way() == session.WayProtocol && !l.Moving() })
		conv := l.Info().AgentSession.ID
		specs := c.pipeSpecs()
		if len(specs) != 1 {
			t.Fatalf("%d children", len(specs))
		}
		first := specs[0].Argv
		if i := indexOf(first, "--session-id"); i < 0 || first[i+1] != conv || indexOf(first, "--resume") >= 0 {
			t.Fatalf("the first start: %q, want --session-id %s", first, conv)
		}
		if i := indexOf(first, "--permission-mode"); i < 0 || first[i+1] != "default" {
			t.Fatalf("the first start's mode: %q", first)
		}
		for _, text := range []string{"first", "second"} {
			if _, err := l.Submit(context.Background(), session.Submission{Text: text}); err != nil && !errors.Is(err, session.ErrSubmitPending) {
				t.Fatal(err)
			}
		}
		entriesWhen(t, l, "the second answered by the new child", func(es []session.TranscriptEntry) bool {
			return hasEntry(es, func(e session.TranscriptEntry) bool {
				return e.Kind == session.EntryText && e.Text == "stub chat: second" && e.Final
			})
		})
		restarted := c.pipeSpecs()[1].Argv
		if i := indexOf(restarted, "--resume"); i < 0 || restarted[i+1] != conv || indexOf(restarted, "--session-id") >= 0 {
			t.Fatalf("the restart: %q, want --resume %s", restarted, conv)
		}
	})
	t.Run("the fallback", func(t *testing.T) {
		c := newMoveEnv(t, map[string]string{"STUB_PROTOCOL_INIT": "none"}, nil)
		c.srv.chatInitWait = 300 * time.Millisecond
		terms := openingTerminals(c)
		l := openedAsChat(t, c, terms)
		was := l.Info().AgentSession.ID
		until(t, "the terminal afresh", func() bool { return len(terms()) == 2 && !l.Moving() && l.Way() == session.WayTerminal })
		chat := c.pipeSpecs()[0].Argv
		chatOn := chat[indexOf(chat, "--session-id")+1]
		argv := c.rt.Asked("StartTerminal")[1].Spec.(ext.TerminalSpec).Argv
		i := indexOf(argv, "--session-id")
		if i < 0 || indexOf(argv, "--resume") >= 0 || argv[i+1] == chatOn || argv[i+1] == was || argv[i+1] != l.Info().AgentSession.ID {
			t.Fatalf("the terminal afresh: %q (the chat's %s, the launch's %s)", argv, chatOn, was)
		}
		// Ended without its chat: a launch as Chat of the older shape, its
		// move noted.
		until(t, "the move noted", func() bool { to, _ := l.Noted(); return to == session.WayProtocol })
		if opens, _ := l.Opening(); opens {
			t.Fatal("the opening lives after the fallback")
		}
	})
}

// The older shape is untouched: a launch as Chat that carries a first
// message notes its move at the launch in today's words, opens nothing,
// and its first message waits to be typed by today's path; an agent the
// listing does not say opens a chat (Codex) is never opened.
func TestOldShapeUnchanged(t *testing.T) {
	c := newMoveEnv(t, nil, nil)
	code, out := c.launchAs(t, map[string]any{"way": session.WayProtocol, "message": "fix the parser"})
	if code != http.StatusCreated {
		t.Fatalf("the launch: %d %v", code, out)
	}
	l := c.local(out["id"].(string))
	if opens, _ := l.Opening(); opens {
		t.Fatal("a launch with a first message opens in Chat")
	}
	if to, why := l.Noted(); to != session.WayProtocol || why != session.AfterFirstReplyWords {
		t.Fatalf("the noted move: %q %q", to, why)
	}
	if fm := l.Info().FirstMessage; fm != "waiting" {
		t.Fatalf("the first message: %q", fm)
	}
	codex, ok := catalog.Default().Get("codex")
	if !ok {
		t.Fatal("no built-in Codex")
	}
	if opensChat(codex) {
		t.Fatal("Codex opens a chat")
	}
}

// A launch that carried a first message, its session listed and the
// launch held before it goes on: Chat pressed then is never a fresh move,
// and the first message is typed once, by today's path.
func TestAPressBeforeTheLaunchGoesOnIsNoFreshMove(t *testing.T) {
	c := newMoveEnv(t, nil, nil)
	terms := openingTerminals(c)
	pressed := make(chan map[string]any, 1)
	c.srv.createdSeam = func(local *session.Local) {
		_ = terms()[0].Print(claudePromptScreen())
		until(t, "the prompt", local.AtPrompt)
		_, out := c.move(t, local.Info().ID, session.WayProtocol)
		pressed <- out
	}
	code, out := c.launchAs(t, map[string]any{"way": session.WayProtocol, "message": "fix the parser"})
	if code != http.StatusCreated {
		t.Fatalf("the launch: %d %v", code, out)
	}
	l := c.local(out["id"].(string))
	if got := <-pressed; got["moving"] == true {
		t.Fatalf("the press made a move: %v", got)
	}
	var typed []string
	until(t, "the first message typed", func() bool {
		for {
			select {
			case b := <-terms()[0].Input:
				typed = append(typed, string(b))
				continue
			default:
			}
			break
		}
		return strings.Contains(strings.Join(typed, ""), "fix the parser")
	})
	if n := strings.Count(strings.Join(typed, ""), "fix the parser"); n != 1 || l.Way() != session.WayTerminal || len(c.pipeSpecs()) != 0 {
		t.Fatalf("typed %d times, way %s, %d chats", n, l.Way(), len(c.pipeSpecs()))
	}
}

// The listing's opensChat: true for an agent that opens a chat, absent
// (never false) for one that does not; a body carrying it back is taken
// and the word ignored.
func TestListingSaysOpensChat(t *testing.T) {
	c := newMoveEnv(t, nil, nil)
	resp, out := c.do("GET", "/api/catalog", adminToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the listing: %d %v", resp.StatusCode, out)
	}
	agents, _ := out["agents"].([]any)
	for _, a := range agents {
		m := a.(map[string]any)
		v, present := m["opensChat"]
		switch {
		case m["id"] == "claude" && v != true:
			t.Fatalf("claude: opensChat %v", v)
		case m["id"] != "claude" && present:
			t.Fatalf("%v: opensChat %v", m["id"], v)
		}
	}
	claude, _ := catalog.Default().Get("claude")
	for name, change := range map[string]func(*catalog.Agent){
		"no prompt shape":  func(a *catalog.Agent) { a.PromptShape = "" },
		"no fresh start":   func(a *catalog.Agent) { a.Session.StartArgs = nil },
		"another protocol": func(a *catalog.Agent) { a.Protocol.Name = "codex-app-server" },
		"no protocol":      func(a *catalog.Agent) { a.Protocol = nil },
		"no recipe":        func(a *catalog.Agent) { a.Session = nil },
	} {
		a := claude.Copy()
		change(&a)
		if opensChat(a) {
			t.Errorf("%s: opensChat", name)
		}
	}
	if !slices.Contains([]bool{opensChat(claude)}, true) {
		t.Fatal("the built-in Claude Code does not open a chat")
	}
}

// The note of an opening that ended without its chat is the server's
// noteOpeningEnd: held until a press of Terminal has been made through the
// route, it notes nothing and says nothing; with no press it notes the
// move once.
func TestAPressOfTerminalWithdrawsTheOpeningsNote(t *testing.T) {
	for _, pressed := range []bool{true, false} {
		t.Run(map[bool]string{true: "pressed", false: "not pressed"}[pressed], func(t *testing.T) {
			c := newMoveEnv(t, nil, nil)
			openingTerminals(c)
			code, out := c.launchAs(t, map[string]any{"way": session.WayProtocol})
			if code != http.StatusCreated {
				t.Fatalf("the launch: %d %v", code, out)
			}
			l := c.local(out["id"].(string))
			// The opening's look ends it (something written), its note's
			// callback not yet run.
			if !l.EndOpening() {
				t.Fatal("the opening did not end")
			}
			if pressed {
				if code, out := c.move(t, l.Info().ID, session.WayTerminal); code != http.StatusOK || out["noted"] != nil {
					t.Fatalf("Terminal: %d %v", code, out)
				}
			}
			c.srv.noteOpeningEnd(t.Context(), l)
			to, why := l.Noted()
			switch {
			case pressed && to != "":
				t.Fatalf("noted %q after a press of Terminal", to)
			case !pressed && (to != session.WayProtocol || why != session.AfterFirstReplyWords):
				t.Fatalf("not noted: %q %q", to, why)
			}
		})
	}
}

// A press of Terminal on a chat an opening began is given the fresh way
// back and the chat's fresh start for that way back's failure.
func TestAPressOfTerminalOnAnOpenedChatHasTheFreshStarts(t *testing.T) {
	c := newMoveEnv(t, nil, nil)
	terms := openingTerminals(c)
	l := openedAsChat(t, c, terms)
	until(t, "the chat", func() bool { return l.Way() == session.WayProtocol && !l.Moving() })
	m, words := c.srv.moveStarts(t.Context(), l, session.WayTerminal)
	if words != "" || m.FreshTerminal == nil || m.FreshProtocol == nil || m.Terminal == nil {
		t.Fatalf("the starts: %q, fresh terminal %v, fresh chat %v", words, m.FreshTerminal != nil, m.FreshProtocol != nil)
	}
}

// A chat made again after its fresh terminal failed is that chat from then
// on: once it takes a message, its own way back (its agent not signed in)
// and a press of Terminal resume it in the terminal, by the conversation it
// was made again on, never a fresh start on that id.
func TestAChatMadeAgainGoesBackByItsOwnStarts(t *testing.T) {
	for _, how := range []string{"its own way back", "a press of Terminal"} {
		t.Run(how, func(t *testing.T) {
			env := map[string]string{}
			if how == "its own way back" {
				env["STUB_PROTOCOL_SIGNED_OUT"] = "1"
			}
			c := newMoveEnv(t, env, nil)
			var mu sync.Mutex
			var procs []*sessiontest.FakeProc
			starts := 0
			c.rt.Terminal = func(ext.TerminalSpec) (*sessiontest.FakeProc, error) {
				mu.Lock()
				defer mu.Unlock()
				starts++
				if starts == 2 {
					// The fresh terminal of the first press of Terminal.
					return nil, errors.New("the terminal did not start")
				}
				p := sessiontest.NewFakeProc()
				procs = append(procs, p)
				return p, nil
			}
			terms := func() []*sessiontest.FakeProc {
				mu.Lock()
				defer mu.Unlock()
				return append([]*sessiontest.FakeProc(nil), procs...)
			}
			l := openedAsChat(t, c, terms)
			until(t, "the chat", func() bool { return l.Way() == session.WayProtocol && !l.Moving() })
			first := l.Info().AgentSession.ID
			if code, out := c.move(t, l.Info().ID, session.WayTerminal); code != http.StatusOK || out["moving"] != true {
				t.Fatalf("the first press: %d %v", code, out)
			}
			until(t, "the chat made again", func() bool { return len(c.pipeSpecs()) == 2 && l.Way() == session.WayProtocol && !l.Moving() })
			again := l.Info().AgentSession.ID
			if again == first || indexOf(c.pipeSpecs()[1].Argv, "--session-id") < 0 || c.pipeSpecs()[1].Argv[indexOf(c.pipeSpecs()[1].Argv, "--session-id")+1] != again {
				t.Fatalf("the chat made again: %q on %q (the first on %q)", c.pipeSpecs()[1].Argv, again, first)
			}
			if _, err := l.Submit(context.Background(), session.Submission{Text: "hello"}); err != nil && !errors.Is(err, session.ErrSubmitPending) {
				t.Fatal(err)
			}
			if how == "a press of Terminal" {
				entriesWhen(t, l, "the message answered", func(es []session.TranscriptEntry) bool {
					return hasEntry(es, func(e session.TranscriptEntry) bool { return e.Kind == session.EntryText && e.Final })
				})
				until(t, "the turn's end", func() bool {
					code, out := c.move(t, l.Info().ID, session.WayTerminal)
					return code == http.StatusOK && out["moving"] == true
				})
			}
			until(t, "the terminal", func() bool { return l.Way() == session.WayTerminal && !l.Moving() })
			asked := c.rt.Asked("StartTerminal")
			argv := asked[len(asked)-1].Spec.(ext.TerminalSpec).Argv
			if i := indexOf(argv, "--resume"); i < 0 || argv[i+1] != again || indexOf(argv, "--session-id") >= 0 {
				t.Fatalf("the terminal: %q, want --resume %s", argv, again)
			}
			if l.Info().Status.Ended() {
				t.Fatal("the session ended")
			}
		})
	}
}
