package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// boxPromptScript is Claude Code at its prompt (bkPromptScript's screen),
// its terminal raw with no echo, every byte that reaches it kept in
// typed.txt.
const boxPromptScript = `stty raw -echo; : > typed.txt; r=$(printf '─%.0s' $(seq 60)); printf " ▐▛███▛█   Claude Code v2.1.319\r\n\r\n%s\r\n❯\302\240Try \"create a util logging.py that...\"\r\n%s\r\n  ? for shortcuts\r\n" "$r" "$r"; exec cat > typed.txt`

// sessionAttention is the attention GET /api/sessions/{id} answers.
func sessionAttention(t *testing.T, e *testEnv, id string) map[string]any {
	t.Helper()
	_, out := e.do("GET", "/api/sessions/"+id, adminToken, nil)
	sess, _ := out["session"].(map[string]any)
	att, _ := sess["attention"].(map[string]any)
	return att
}

// A word a person typed into a crew member's terminal before its prompt
// went in holds the prompt (#1142), and the member's session asks for a
// person while it does (#1205): GET /api/sessions/{id} answers its
// attention needs_input, source box, in the box's words; GET
// /api/runs/{run} reads the member as needing input and counts it; the
// run's message bar is answered needs_input for it at once (it is
// starting, not "not running"). The person's Ctrl-U clears the box: the
// prompt is typed, and the routes say nobody is asked any more.
func TestABoxHeldMembersSessionAsksThroughTheRoutes(t *testing.T) {
	e := newTestEnvAgents(t, nil, slog.New(slog.DiscardHandler), []catalog.Agent{
		{ID: "boxed", Name: "boxed", Command: []string{"/bin/sh", "-c", boxPromptScript}, Questions: builtInQuestions("claude"), PromptShape: builtInShape("claude")},
	})
	e.stopEverything(t)
	gate := make(chan struct{})
	e.srv.runs.SetReadyAfterForTest(gate)
	// The person's key is past the quiet period at every try: the box asks
	// at once.
	e.srv.runs.SetBoxClockForTest(func() time.Time { return time.Now().Add(time.Hour) })
	runID := e.launchCrew(t, "Boxed", map[string]any{"name": "lead", "agentId": "boxed", "prompt": "do the work", "start": map[string]any{"when": "immediately"}})
	var sid string
	if !waitFor(30*time.Second, func() bool {
		_, out := e.do("GET", "/api/runs/"+runID, adminToken, nil)
		id, _ := runMember(t, out["run"].(map[string]any), "lead")["sessionId"].(string)
		sid = id
		return sid != ""
	}) {
		t.Fatal("lead never had a session")
	}
	l := e.local(sid)
	if !waitFor(30*time.Second, func() bool { return strings.Contains(strings.Join(l.ScreenLines(12), "\n"), "? for shortcuts") }) {
		t.Fatalf("the agent never drew its prompt: %q", l.ScreenLines(12))
	}
	sub, err := l.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "ann", Cols: 80, Rows: 24}, &gapSink{})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Input(sub, []byte("x")); err != nil {
		t.Fatal(err)
	}
	close(gate)

	var att map[string]any
	if !waitFor(30*time.Second, func() bool {
		att = sessionAttention(t, e, sid)
		return att["state"] == "needs_input" && att["source"] == session.SourceBox
	}) {
		t.Fatalf("the session never asked: %v", att)
	}
	if att["message"] != session.BoxHoldsWords || att["id"] == "" || att["options"] != nil || att["kind"] != nil {
		t.Fatalf("the session asks %v", att)
	}
	_, out := e.do("GET", "/api/runs/"+runID, adminToken, nil)
	run := out["run"].(map[string]any)
	if m := runMember(t, run, "lead"); m["needsInput"] != true || m["status"] != "starting" || run["state"] != "needs_input" || run["needsInput"] != 1.0 {
		t.Fatalf("the run: %v", run)
	}
	resp, out := e.do("POST", "/api/runs/"+runID+"/broadcast", adminToken, map[string]any{"text": "stand by", "byName": "jd"})
	want := map[string]any{"sent": []any{}, "skipped": []any{map[string]any{"member": "lead", "reason": "needs_input"}}}
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(out, want) {
		t.Fatalf("broadcast: %d %v", resp.StatusCode, out)
	}

	if err := l.Input(sub, []byte("\x15")); err != nil {
		t.Fatal(err)
	}
	if !waitFor(30*time.Second, func() bool {
		b, _ := os.ReadFile(filepath.Join(e.root, "typed.txt"))
		return strings.Contains(string(b), "do the work")
	}) {
		b, _ := os.ReadFile(filepath.Join(e.root, "typed.txt"))
		t.Fatalf("the prompt was never typed: %q", b)
	}
	if !waitFor(30*time.Second, func() bool {
		_, out := e.do("GET", "/api/runs/"+runID, adminToken, nil)
		run := out["run"].(map[string]any)
		return runMember(t, run, "lead")["status"] == "running"
	}) {
		t.Fatal("lead never ran")
	}
	if att := sessionAttention(t, e, sid); att["state"] == "needs_input" {
		t.Fatalf("still asks once its prompt is typed: %v", att)
	}
	_, out = e.do("GET", "/api/runs/"+runID, adminToken, nil)
	if run := out["run"].(map[string]any); runMember(t, run, "lead")["needsInput"] == true || run["needsInput"] != 0.0 {
		t.Fatalf("the run once the prompt is typed: %v", run)
	}
}

// A session that asks for its box (session.Local.AskBox) is one item of
// the inbox as a held turn is: no answer, the held turn's words (the ask's
// own are its question's), the terminal first in its evidence; the decision router routes it as no question; an answer naming
// its id is refused by the session, nothing typed.
func TestInboxBoxAskOffersNoAnswer(t *testing.T) {
	e := newTestEnv(t, nil)
	id := sessionHex("boxed")
	fs := newFakeSession(t, e, id, session.Options{})
	fs.l.AskBox(false)
	ask := fs.l.Info().Attention
	if ask.State != session.AttentionNeedsInput || ask.Source != session.SourceBox || ask.Message != session.BoxHoldsWords {
		t.Fatalf("the ask: %+v", ask)
	}
	if q := question(fs.l.Info()); q != "" {
		t.Fatalf("routed as the question %q", q)
	}
	page, _ := e.inboxList(t, "")
	if page.Total != 1 || !listed(page, questionRef(id, ask.ID)) || len(page.Items[0].Actions) != 0 {
		t.Fatalf("the list: %+v", page)
	}
	it := e.itemOf(t, questionRef(id, ask.ID))
	if len(it.Actions) != 0 || it.Question != session.BoxHoldsWords || !strings.HasSuffix(it.Brief, "'s turn is held for keys typed in its terminal: open the terminal to go on") ||
		it.Blocking.Words != it.Brief || strings.Contains(it.Brief, session.BoxHoldsWords) || it.Evidence[0].Ref != "session:"+id {
		t.Fatalf("the box's item: %+v", it)
	}
	before := len(fs.written())
	sub := fs.owner(t, "Nate")
	if err := fs.l.AnswerInput(context.Background(), sub, ask.ID, []byte("x\r")); !errors.Is(err, session.ErrQuestionAnswered) {
		t.Fatalf("an answer naming the box's ask: %v", err)
	}
	if got := fs.written(); len(got) != before {
		t.Fatalf("typed at the box's ask: %q", got[before:])
	}
	fs.l.EndBoxAsk()
	if att := fs.l.Info().Attention; att.State != session.AttentionNone {
		t.Fatalf("after its end: %+v", att)
	}
}

// A running member whose task line waits on its prompt box, its session
// asking for the box: the bar's line goes to it not at all (needs_input),
// as to one waiting on a prompt, though the ask is no attention of the
// session's own that Submit would refuse at. Its ask ended, the line is
// typed.
func TestBroadcastToARunningMemberThatAsksForItsBoxIsNeedsInput(t *testing.T) {
	e := newTestEnv(t, nil)
	id := sessionHex("box-running")
	fs := newFakeSession(t, e, id, session.Options{SubmitPause: time.Millisecond})
	fs.l.AskBox(false)
	if got := e.srv.broadcastTo(t.Context(), broadcastRun(id), "lead", "stand by", "jd"); got != skipNeedsInput {
		t.Fatalf("asking for its box: %q, want %q", got, skipNeedsInput)
	}
	if got := fs.written(); len(got) != 0 {
		t.Fatalf("written %q", got)
	}
	fs.l.EndBoxAsk()
	if got := e.srv.broadcastTo(t.Context(), broadcastRun(id), "lead", "stand by", "jd"); got != "" {
		t.Fatalf("its ask ended: %q", got)
	}
}
