package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// heldSlashScript is Claude Code at its prompt with a "/" standing in its
// box (bkSlashScript's screen), echoing what it reads in raw mode and
// keeping every byte that reaches it in typed.txt: a member's prompt is
// typed after the "/", its Enter left out, and the session's turn is held
// for a person's Enter.
const heldSlashScript = `stty raw echo; : > typed.txt; r=$(printf '─%.0s' $(seq 60)); printf " ▐▛███▛█   Claude Code v2.1.319\r\n\r\n%s\r\n❯\302\240/\r\n\r\n\r\n\r\n\r\n\r\n\r\n%s\r\n  ? for shortcuts\033[4;4H" "$r" "$r"; exec cat > typed.txt`

// heldMemberEnv is a server whose catalog holds slash (heldSlashScript,
// with Claude Code's questions and prompt shape) beside cat.
func heldMemberEnv(t *testing.T) *testEnv {
	t.Helper()
	e := newTestEnvAgents(t, nil, slog.New(slog.DiscardHandler), []catalog.Agent{
		{ID: "slash", Name: "slash", Command: []string{"/bin/sh", "-c", heldSlashScript}, Questions: builtInQuestions("claude"), PromptShape: builtInShape("claude")},
	})
	e.stopEverything(t)
	return e
}

// heldMember launches a run of lead (slash, with a prompt) and core (cat)
// and returns the run and lead's session once lead's prompt was typed
// after the "/" in its box and its session holds its turn for a person.
func heldMember(t *testing.T, e *testEnv) (string, *session.Local) {
	t.Helper()
	runID := e.launchCrew(t, "Held", map[string]any{"name": "lead", "agentId": "slash", "prompt": "do the work", "start": map[string]any{"when": "immediately"}}, catMember("core", "immediately"))
	var l *session.Local
	if !waitFor(30*time.Second, func() bool {
		r, _ := e.srv.runs.Get(runID)
		i := slices.IndexFunc(r.Members, func(m crew.MemberState) bool { return m.Name == "lead" })
		if i < 0 || r.Members[i].Status != crew.MemberRunning || !r.Members[i].TextBefore {
			return false
		}
		l = e.local(r.Members[i].SessionID)
		return l.EditHeld() && l.Held()
	}) {
		r, _ := e.srv.runs.Get(runID)
		t.Fatalf("lead's turn was never held: %+v", r)
	}
	e.waitRunning(t, runID, "core")
	return runID, l
}

// typedInto is what reached lead's agent so far (typed.txt in the root).
func typedInto(t *testing.T, e *testEnv) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.root, "typed.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A line from the run's message bar to a member whose session holds its
// turn for a person (its prompt typed after text in its box, its Enter
// left out) is answered at once, needs_input, beside a member it was sent
// to: the route answered while the hold still stands, no line waiting for
// the session's turn, nothing more written into the member (the old route
// waited for the turn until its 15 s ran out and said not_running). Once
// the person's Enter ends the hold, a second line is judged by what the
// session then shows: sent, or needs_input; never not_running or busy.
func TestBroadcastAnswersAMemberWhoseTurnIsHeldAtOnce(t *testing.T) {
	e := heldMemberEnv(t)
	runID, l := heldMember(t, e)
	before := typedInto(t, e)

	resp, out := e.do("POST", "/api/runs/"+runID+"/broadcast", adminToken, map[string]any{"text": "stand by", "members": []any{"lead", "core"}, "byName": "jd"})
	want := map[string]any{"sent": []any{"core"}, "skipped": []any{map[string]any{"member": "lead", "reason": "needs_input"}}}
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(out, want) {
		t.Fatalf("broadcast: %d %v", resp.StatusCode, out)
	}
	if !l.Held() || l.TurnWaiters() != 0 {
		t.Fatalf("answered with the hold %v and %d lines waiting for the turn", l.Held(), l.TurnWaiters())
	}
	if got := inputsBy(l, "jd"); len(got) != 0 {
		t.Fatalf("lead records %q", got)
	}
	if got := typedInto(t, e); got != before {
		t.Fatalf("written into lead: %q after %q", got[len(before):], before)
	}

	// The person's Enter in lead's terminal ends the hold.
	sub, err := l.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "ann", Cols: 80, Rows: 24}, &gapSink{})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Input(sub, []byte("\r")); err != nil {
		t.Fatal(err)
	}
	if !waitFor(10*time.Second, func() bool { return !l.TurnHeld() }) {
		t.Fatal("the person's Enter did not end the hold")
	}
	resp, out = e.do("POST", "/api/runs/"+runID+"/broadcast", adminToken, map[string]any{"text": "go on", "members": []any{"lead"}, "byName": "jd"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second broadcast: %d %v", resp.StatusCode, out)
	}
	// Sent, or skipped for what the screen shows (the "/" and the prompt
	// still in the box: not the agent's prompt as the line is taken).
	sent, skipped := out["sent"].([]any), out["skipped"].([]any)
	if !(reflect.DeepEqual(sent, []any{"lead"}) && len(skipped) == 0) &&
		!(len(sent) == 0 && reflect.DeepEqual(skipped, []any{map[string]any{"member": "lead", "reason": "needs_input"}})) {
		t.Fatalf("second broadcast: %v", out)
	}
}

// broadcastRun is a run of one running member, lead, on the session id.
func broadcastRun(id string) crew.Run {
	return crew.Run{ID: "run-held", Members: []crew.MemberState{{Name: "lead", Status: crew.MemberRunning, SessionID: id}}}
}

// A line from the run's message bar whose wait for a member's turn,
// another line holding it (in its pause), ends with the broadcast's bound
// is busy: the member runs, nothing of the line was written. The member's
// session ended, it is not_running.
func TestBroadcastWhoseWaitForAMembersTurnRunsOutIsBusy(t *testing.T) {
	e := newTestEnv(t, nil)
	id := sessionHex("busy-member")
	fs := newFakeSession(t, e, id, session.Options{SubmitPause: time.Hour})
	first := make(chan error, 1)
	go func() {
		_, err := fs.l.Submit(context.Background(), session.Submission{Text: "first", ByName: "crew"})
		first <- err
	}()
	until(t, "the first line typed", func() bool { return slices.Contains(fs.written(), "first") })
	ctx, bound := context.WithCancel(t.Context())
	reason := make(chan string, 1)
	go func() { reason <- e.srv.broadcastTo(ctx, broadcastRun(id), "lead", "stand by", "jd") }()
	until(t, "the bar's line waits for the turn", func() bool { return fs.l.TurnWaiters() == 1 })
	select {
	case got := <-reason:
		t.Fatalf("answered %q while it waited for the turn", got)
	default:
	}
	bound() // the bound runs out
	select {
	case got := <-reason:
		if got != skipBusy {
			t.Fatalf("answered %q, want %q", got, skipBusy)
		}
	case <-time.After(testWait):
		t.Fatal("the bar's line still waits")
	}
	if got := fs.written(); !slices.Equal(got, []string{"first"}) {
		t.Fatalf("written %q", got)
	}

	fs.proc.End(0)
	<-fs.l.Ended()
	<-first
	if got := e.srv.broadcastTo(t.Context(), broadcastRun(id), "lead", "stand by", "jd"); got != skipNotRunning {
		t.Fatalf("an ended session: %q, want %q", got, skipNotRunning)
	}
}

// A member moving between its terminal and its chat (Submit's
// session.ErrMoving, nothing typed) runs, and takes the line a moment
// later: the bar's answer is busy, never not_running (#1208, C3-4). The
// other answers Submit gives at once keep their reasons.
func TestBroadcastToAMovingMemberIsBusy(t *testing.T) {
	typed := session.SubmitResult{Typed: true}
	for _, c := range []struct {
		name string
		res  session.SubmitResult
		err  error
		want string
	}{
		{"moving", session.SubmitResult{}, session.ErrMoving, skipBusy},
		{"the bound ran out", session.SubmitResult{}, context.DeadlineExceeded, skipBusy},
		{"too many waiting", session.SubmitResult{}, session.ErrTooManyRequests, skipBusy},
		{"ended", session.SubmitResult{}, session.ErrSessionEnded, skipNotRunning},
		{"typed without its Enter", typed, nil, skipNoEnter},
		{"waiting on a prompt", session.SubmitResult{}, nil, skipNeedsInput},
		{"in a turn", session.SubmitResult{InTurn: true}, nil, skipInTurn},
		{"sent", session.SubmitResult{Typed: true, Entered: true}, nil, ""},
		{"its input stalled", session.SubmitResult{}, session.ErrInputStalled, skipBusy},
		{"a chat's queue full", session.SubmitResult{}, session.ErrTooManyQueued, skipBusy},
	} {
		if got := submitSkip(c.res, c.err, func() bool { return true }); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// A write error of the process's own: not_running when the session
	// ends with it, its process gone; busy while it runs on.
	broke := errors.New("write /dev/ptmx: input/output error")
	if got := submitSkip(session.SubmitResult{}, broke, func() bool { return true }); got != skipNotRunning {
		t.Errorf("its process gone: %q", got)
	}
	if got := submitSkip(session.SubmitResult{}, broke, func() bool { return false }); got != skipBusy {
		t.Errorf("its process still there: %q", got)
	}
}

// A member whose program's input is stalled by a viewer's write (the
// program takes nothing; the write ran past the session's input wait)
// runs: the bar's line, refused before anything of it is written
// (session.ErrInputStalled), is busy, never not_running (#1208, C4-2).
func TestBroadcastToAMemberWhoseInputIsStalledIsBusy(t *testing.T) {
	e := newTestEnv(t, nil)
	id := sessionHex("stalled")
	proc := sessiontest.NewFakeProc()
	t.Cleanup(func() { proc.End(0) })
	l := session.NewLocal(session.Info{ID: id, Name: id, Cwd: e.root, Cols: 80, Rows: 24, Status: session.StatusRunning}, proc,
		session.Options{ScrollbackBytes: 4096, InputWait: 50 * time.Millisecond, Log: slog.New(slog.DiscardHandler)})
	if err := e.srv.registry.Add(l); err != nil {
		t.Fatal(err)
	}
	sub, err := l.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "ann", Cols: 80, Rows: 24}, &gapSink{})
	if err != nil {
		t.Fatal(err)
	}
	// The program takes nothing: its input fills, and the viewer's next
	// write stalls past the input wait.
	for i := 0; i < cap(proc.Input); i++ {
		if err := l.Input(sub, []byte("x")); err != nil {
			t.Fatalf("key %d: %v", i, err)
		}
	}
	if err := l.Input(sub, []byte("y")); !errors.Is(err, session.ErrInputStalled) {
		t.Fatalf("the stalled write: %v, want ErrInputStalled", err)
	}
	if got := e.srv.broadcastTo(t.Context(), broadcastRun(id), "lead", "stand by", "jd"); got != skipBusy {
		t.Fatalf("answered %q, want %q", got, skipBusy)
	}
	for range cap(proc.Input) {
		if b := <-proc.Input; string(b) != "x" {
			t.Fatalf("written %q", b)
		}
	}
	// The stalled key lands as the program reads again; nothing of the
	// bar's line is ever written.
	if b := <-proc.Input; string(b) != "y" {
		t.Fatalf("written %q", b)
	}
	select {
	case b := <-proc.Input:
		t.Fatalf("written %q", b)
	default:
	}
}
