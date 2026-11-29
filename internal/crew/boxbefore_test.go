package crew

import (
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// TestAMembersPromptAfterTextInItsBoxIsTypedAndNotEntered: the member's box
// holds text the session never saw typed (a "/" its agent drew there), so
// its prompt is typed, and the box shows the prompt after that text: its
// Enter is left out (session.SubmitResult.TextBefore). The run's log says
// so once, as an error, the member is prompted and running, nothing is
// typed again, and a person's Enter in its terminal later reaches its
// agent, the turn the session held for a person given back and the
// member's reason for the Brakeman desk retired.
func TestAMembersPromptAfterTextInItsBoxIsTypedAndNotEntered(t *testing.T) {
	e, fl, _, subs := boxEngine(t, func(p *sessiontest.FakeProc, l *session.Local, sub *session.Subscription) {
		drawn(t, p, l, claudeBox("/", 4, false), "\u00a0/")
	})
	fl.echoWait = 30 * time.Second
	run, err := e.Launch(t.Context(), testCrew(immediate("lead", "Plan it.")))
	if err != nil {
		t.Fatal(err)
	}
	sub := <-subs
	l, p := fl.member("lead")
	text := readWrite(t, p)
	if !strings.Contains(text, "Plan it.") {
		t.Fatalf("the prompt's text: %q", text)
	}
	drawn(t, p, l, claudeBox("/"+text, 4+len([]rune(text)), false), "Plan it.")
	waitLogged(t, e, run.ID, TextBeforeWords("lead"), 1, 10*time.Second)
	if st := memberState(t, e, run.ID, "lead"); st.Status != MemberRunning || !st.TextBefore {
		t.Fatalf("the member: %+v", st)
	}
	if !l.TurnHeld() {
		t.Fatal("the session's turn is not held for a person")
	}
	select {
	case b := <-p.Input:
		t.Fatalf("written after the prompt's text: %q", b)
	default:
	}
	keys(t, l, sub, "\r")
	if got := readWrite(t, p); got != "\r" {
		t.Fatalf("the person's Enter: %q", got)
	}
	waitTrue(t, "the turn given back", func() bool { return !l.TurnHeld() })
	waitTrue(t, "the member's reason retired", func() bool { return !memberState(t, e, run.ID, "lead").TextBefore })
	if n := logCount(t, e, run.ID, TextBeforeWords("lead")); n != 1 {
		t.Fatalf("the run's log says it %d times", n)
	}
	if got := typed(p); len(got) != 0 {
		t.Fatalf("typed again: %q", got)
	}
}

// TestAMembersRefusedConfirmingEnterSaysSoAndHolds: the member's prompt
// typed at its box's start and entered; its agent, one that reports taking
// a prompt, does not, and by the time the Enter is to be pressed again the
// box shows the prompt after a "/": the confirming Enter is left out, the
// run's log says the text stood before it, once, the member keeps that
// reason, and its session holds its turn for a person.
func TestAMembersRefusedConfirmingEnterSaysSoAndHolds(t *testing.T) {
	e, fl, _, _ := boxEngine(t, func(p *sessiontest.FakeProc, l *session.Local, sub *session.Subscription) {
		drawn(t, p, l, claudeBox(placeholder, 3, false), "Try")
	})
	fl.echoWait, fl.confirm, fl.confirmWait = 30*time.Second, true, 5*time.Second
	run, err := e.Launch(t.Context(), testCrew(immediate("lead", "Plan it.")))
	if err != nil {
		t.Fatal(err)
	}
	l, p := fl.member("lead")
	text := readWrite(t, p)
	drawn(t, p, l, claudeBox(text, 3+len([]rune(text)), false), "Plan it.")
	if got := readWrite(t, p); got != "\r" {
		t.Fatalf("the Enter: %q", got)
	}
	drawn(t, p, l, claudeBox("/"+text, 4+len([]rune(text)), false), " /")
	waitLogged(t, e, run.ID, TextBeforeWords("lead"), 1, 30*time.Second)
	if st := memberState(t, e, run.ID, "lead"); !st.TextBefore {
		t.Fatalf("the member: %+v", st)
	}
	if !l.EditHeld() {
		t.Fatal("the session's turn is not held for the person's edit")
	}
	if got := typed(p); len(got) != 0 {
		t.Fatalf("written after the refusal: %q", got)
	}
}

// exactLog counts the entries of a run's log whose message is msg.
func exactLog(t *testing.T, e *Engine, runID, msg string) int {
	t.Helper()
	r, ok := e.Get(runID)
	if !ok {
		t.Fatalf("run %s not found", runID)
	}
	n := 0
	for _, en := range r.Log {
		if en.Message == msg {
			n++
		}
	}
	return n
}

// TestAPromptTypedWithoutItsEnterIsSaidByItsErrorAlone: where a member's
// prompt is typed and its Enter left out (the screen not its prompt when
// the Enter was due; a question come in the pause; text that stood before
// it in its box), the run's log holds the error that says so, once, and no
// plain "typed lead's prompt" after it. A prompt entered keeps that line.
func TestAPromptTypedWithoutItsEnterIsSaidByItsErrorAlone(t *testing.T) {
	plain := "typed lead's prompt"
	for _, tc := range []struct {
		name, words string
		after       func(p *sessiontest.FakeProc, l *session.Local, text string)
	}{
		{"the screen not its prompt", "typed lead's prompt without its Enter: lead's screen was not its prompt when the Enter was due; press Enter in its terminal",
			func(p *sessiontest.FakeProc, l *session.Local, _ string) {
				_ = p.Print("\x1b[2J\x1b[H  Acme Agent 9.0\r\n\r\n  You are not signed in.\r\n")
			}},
		{"a question in the pause", "typed lead's prompt without its Enter: lead waits on a question; answer it, then press Enter in its terminal",
			func(_ *sessiontest.FakeProc, l *session.Local, _ string) {
				l.SetAttention(session.AttentionNeedsInput, "Allow?", session.SourceAPI)
			}},
		{"text before it in its box", TextBeforeWords("lead"),
			func(p *sessiontest.FakeProc, l *session.Local, text string) {
				_ = p.Print(claudeBox("/"+text, 4+len([]rune(text)), false))
			}},
		{"entered", "",
			func(p *sessiontest.FakeProc, l *session.Local, text string) {
				_ = p.Print(claudeBox(text, 3+len([]rune(text)), false))
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, fl, _, _ := boxEngine(t, func(p *sessiontest.FakeProc, l *session.Local, sub *session.Subscription) {
				drawn(t, p, l, claudeBox(placeholder, 3, false), "Try")
			})
			fl.echoWait = 30 * time.Second
			run, err := e.Launch(t.Context(), testCrew(immediate("lead", "Plan it.")))
			if err != nil {
				t.Fatal(err)
			}
			l, p := fl.member("lead")
			tc.after(p, l, readWrite(t, p))
			if tc.words == "" {
				if got := readWrite(t, p); got != "\r" {
					t.Fatalf("the Enter: %q", got)
				}
				waitLogged(t, e, run.ID, plain, 1, 10*time.Second)
				if n := exactLog(t, e, run.ID, plain); n != 1 {
					t.Fatalf("the plain line %d times:\n%s", n, logLines(e, run.ID))
				}
				return
			}
			waitLogged(t, e, run.ID, tc.words, 1, 10*time.Second)
			waitStatus(t, e, run.ID, "lead", MemberRunning, 10*time.Second)
			if n := exactLog(t, e, run.ID, plain); n != 0 {
				t.Fatalf("the plain line after the error %d times:\n%s", n, logLines(e, run.ID))
			}
			if n := exactLog(t, e, run.ID, tc.words); n != 1 {
				t.Fatalf("the error %d times:\n%s", n, logLines(e, run.ID))
			}
		})
	}
}

// TestNoReportOfTheAgentsEndsTheEditHold: the member's prompt typed after a
// "/" in its box and its Enter left out, the box still showing the "/" and
// the prompt, a line queued for the session's turn. Then, each in turn, the
// agent's reports: a hook's working for a turn already under way, a title's
// and a status's working, a hook's done delivered late. After each the hold
// stands, the member keeps its reason, nothing is written and the queued
// line still waits. A person's plain Enter at the prompt ends the hold: the
// reason is retired and the queued line goes.
func TestNoReportOfTheAgentsEndsTheEditHold(t *testing.T) {
	var sub *session.Subscription
	e, fl, _, subs := boxEngine(t, func(p *sessiontest.FakeProc, l *session.Local, s *session.Subscription) {
		drawn(t, p, l, claudeBox("/", 4, false), "\u00a0/")
	})
	fl.echoWait = 30 * time.Second
	run, err := e.Launch(t.Context(), testCrew(immediate("lead", "Plan it.")))
	if err != nil {
		t.Fatal(err)
	}
	sub = <-subs
	l, p := fl.member("lead")
	text := readWrite(t, p)
	drawn(t, p, l, claudeBox("/"+text, 4+len([]rune(text)), false), "Plan it.")
	waitLogged(t, e, run.ID, TextBeforeWords("lead"), 1, 10*time.Second)
	waitTrue(t, "the member's reason", func() bool { return memberState(t, e, run.ID, "lead").TextBefore })
	queued := make(chan error, 1)
	go func() {
		_, err := l.Submit(t.Context(), session.Submission{Text: "a handoff from the reviewer", ByName: "crew"})
		queued <- err
	}()
	stands := func(what string) {
		t.Helper()
		if !l.EditHeld() || !memberState(t, e, run.ID, "lead").TextBefore {
			t.Fatalf("after %s: held %v, reason %v", what, l.EditHeld(), memberState(t, e, run.ID, "lead").TextBefore)
		}
		select {
		case b := <-p.Input:
			t.Fatalf("after %s: written %q", what, b)
		case err := <-queued:
			t.Fatalf("after %s: the queued line went: %v", what, err)
		default:
		}
	}
	stands("the prompt left out")
	for _, r := range []struct {
		what   string
		state  session.AttentionState
		source string
	}{
		{"a hook's working for a turn under way", session.AttentionWorking, session.SourceAPI},
		{"a title's working", session.AttentionWorking, session.SourceTitle},
		{"a status's working", session.AttentionWorking, session.SourceStatus},
		{"a hook's done delivered late", session.AttentionDone, session.SourceAPI},
	} {
		l.SetAttention(r.state, "", r.source)
		stands(r.what)
	}
	keys(t, l, sub, "\r")
	if got := readWrite(t, p); got != "\r" {
		t.Fatalf("the person's Enter: %q", got)
	}
	waitTrue(t, "the hold ended", func() bool { return !l.EditHeld() })
	drawn(t, p, l, claudeBox("", 3, false), "? for shortcuts")
	if got := waitTyped(t, p, 10*time.Second); got != "a handoff from the reviewer\r" {
		t.Fatalf("the queued line: %q", got)
	}
	if err := <-queued; err != nil {
		t.Fatalf("the queued line: %v", err)
	}
	waitTrue(t, "the member's reason retired", func() bool { return !memberState(t, e, run.ID, "lead").TextBefore })
}
