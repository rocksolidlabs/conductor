package crew

import (
	"sync"
	"testing"
	"time"
)

// A Chat run's member whose prompt box holds tracked input (#1191) stays in
// its terminal at once: the engine asks whether it keeps its terminal
// before it waits for the member's prompt (session.Local.KeepsTerminal), so
// a box no prompt shape takes (a digit in it, a choice's form) never makes
// it wait on what its box reads as.

// heldFirstLook holds the engine's first look at a screen other than the
// member's prompt (lookedOther) until the returned func is called: at is
// closed once the look is held.
func heldFirstLook(t *testing.T, e *Engine) (at <-chan struct{}, release func()) {
	t.Helper()
	held, gate := make(chan struct{}), make(chan struct{})
	var first sync.Once
	e.lookedOther = func(int) {
		first.Do(func() {
			close(held)
			<-gate
		})
	}
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	return held, release
}

// boxRow is Claude Code's prompt as the stub draws it, its box holding text.
func boxRow(text string) string {
	return claudePromptFrame + claudeRule + "\r\n❯ " + text + "\r\n" + claudeRule + "\r\n  ? for shortcuts"
}

// keptAtOnce waits for the run's log to say lead stays in its terminal as
// a person typed in it first, and fails if it ever said its terminal shows
// another screen, or a move was asked, a chat started or its terminal
// stopped.
func keptAtOnce(t *testing.T, e *Engine, fl *fakeLauncher, runID, name string) {
	t.Helper()
	waitLogged(t, e, runID, "lead (task build, attempt 1): in its terminal: "+typedFirstWords, 1, 10*time.Second)
	if n := logCount(t, e, runID, notPromptWords); n != 0 {
		t.Fatalf("the run's log said %d times its terminal shows another screen", n)
	}
	if moves := fl.movesAsked(); len(moves) != 0 || fl.chatsStarted() != 0 || fl.procOf(name).Stopped() {
		t.Fatalf("moves %+v, chats %d, stopped %v", moves, fl.chatsStarted(), fl.procOf(name).Stopped())
	}
}

// TestAMemberTypedAChoicesFormIntoStaysInItsTerminalAtOnce: a person types
// "1. fix the bug" at the member's prompt (a box no prompt shape takes):
// the member stays in its terminal at once, the run's log saying a person
// typed in it first and never that its terminal shows another screen, no
// move asked; its prompt waits as its box holds text, nothing typed after
// the person's text; the box cleared, its prompt is typed and entered
// alone, once.
func TestAMemberTypedAChoicesFormIntoStaysInItsTerminalAtOnce(t *testing.T) {
	dir := newRepo(t)
	sc := newScreens()
	name := attemptName("lead", "build", 1)
	sc.first[name] = loadingScreen
	e, fl, _ := chatEngine(t, sc)
	at, release := heldFirstLook(t, e)
	c := chatCrew(dir, work("build", "lead"))
	run := launchManaged(t, e, c)
	within(t, "the engine's look at the loading screen", at)
	local := sessionOf(t, fl, name)
	p := fl.procOf(name)
	sub := control(t, local)
	drawn(t, p, local, boxRow(""), "? for shortcuts")
	keys(t, local, sub, "1. fix the bug")
	if got := readWrite(t, p); got != "1. fix the bug" {
		t.Fatalf("the person's keys: %q", got)
	}
	drawn(t, p, local, boxRow("1. fix the bug"), "❯ 1. fix the bug")
	release()
	keptAtOnce(t, e, fl, run.ID, name)
	waitLogged(t, e, run.ID, boxLine, 1, 10*time.Second)
	select {
	case b := <-p.Input:
		t.Fatalf("written while the box holds the person's text: %q", b)
	default:
	}
	keys(t, local, sub, "\x15")
	if got := readWrite(t, p); got != "\x15" {
		t.Fatalf("the person's Ctrl-U: %q", got)
	}
	drawClaudePrompt(name, p, local)
	if got := waitTyped(t, p, 10*time.Second); got != taskLine(c.Tasks[0], 1)+"\r" {
		t.Fatalf("typed %q", got)
	}
	stopRun(t, e, run.ID)
}

// TestAMemberWhoseBoxShowsADigitTypedWhileItLoadedStaysInItsTerminal: a
// digit and a space typed while the member's agent loads (a dialog's keys,
// which mark no person's text), then its box drawn with the digit: the box
// shows tracked input, so the member stays in its terminal at once, no
// move asked; the question about a folder's tool servers drawn after it
// starts no move either: its terminal is not stopped and nothing is sent
// to a chat.
func TestAMemberWhoseBoxShowsADigitTypedWhileItLoadedStaysInItsTerminal(t *testing.T) {
	dir := newRepo(t)
	sc := newScreens()
	name := attemptName("lead", "build", 1)
	sc.first[name] = loadingScreen
	e, fl, _ := chatEngine(t, sc)
	at, release := heldFirstLook(t, e)
	run := launchManaged(t, e, chatCrew(dir, work("build", "lead")))
	within(t, "the engine's look at the loading screen", at)
	local := sessionOf(t, fl, name)
	p := fl.procOf(name)
	sub := control(t, local)
	keys(t, local, sub, "1 ")
	if got := readWrite(t, p); got != "1 " {
		t.Fatalf("the person's keys: %q", got)
	}
	drawn(t, p, local, boxRow("1"), "❯ 1")
	release()
	keptAtOnce(t, e, fl, run.ID, name)
	waitLogged(t, e, run.ID, boxLine, 1, 10*time.Second)
	drawn(t, p, local, toolsScreen, "New MCP server found")
	// The prompt tried again at the question: refused there, in the
	// startup rule's words.
	waitTrue(t, "the member's prompt waiting at the question", func() bool {
		r, _ := e.Get(run.ID)
		return logged(r, "lead's prompt waits: ")
	})
	if moves := fl.movesAsked(); len(moves) != 0 || fl.chatsStarted() != 0 || p.Stopped() {
		t.Fatalf("after the tool servers' question: moves %+v, chats %d, stopped %v", moves, fl.chatsStarted(), p.Stopped())
	}
	stopRun(t, e, run.ID)
}
