package crew

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// While a member's prompt waits on its prompt box (#1142), the member's
// session asks for a person (#1205): needs_input, source box, in the box's
// words, so that the member and its run read as needing input. It asks at
// the first try at which its terminal has had no key from a person for the
// quiet period (boxQuiet): a person still typing is not paged for their own
// keys. The ask holds nothing: the engine's own readiness wait takes it for
// no question, the prompt is tried again each poll and typed alone once the
// box is empty, and the ask goes then, with an agent that reports nothing.

// askRig is an engine whose member lead runs Claude Code's prompt shape,
// with the product's readiness rule (a short poll and quiet, readyWait) run
// after lead's process has done what before does: a wait that took the
// box's ask for a question would hold the prompt for good. Its tries are
// stepped: the first runs at once, each next one when try lets it, so that
// a test says what each try met. The quiet spell is read on the rig's
// clock, which a test sets (at).
type askRig struct {
	e      *Engine
	fl     *fakeLauncher
	sub    *session.Subscription
	next   chan struct{}
	parked atomic.Int64
	clock  atomic.Int64
}

func newAskRig(t *testing.T, before func(r *askRig, p *sessiontest.FakeProc, l *session.Local, sub *session.Subscription)) *askRig {
	t.Helper()
	r := &askRig{next: make(chan struct{})}
	r.e, r.fl = newEngine(t)
	r.fl.shape = claudeShape(t)
	r.e.boxNow = func() time.Time { return time.Unix(0, r.clock.Load()) }
	gate := make(chan struct{})
	ready := readyWait{poll: 5 * time.Millisecond, quiet: 20 * time.Millisecond}
	r.e.await = func(ctx context.Context, l *session.Local, held func(string)) error {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
		if r.parked.Add(1) > 1 {
			select {
			case <-r.next:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return ready.await(ctx, l, held)
	}
	subs := make(chan *session.Subscription, 1)
	r.fl.onLaunch = func(_ string, p *sessiontest.FakeProc, l *session.Local) {
		sub, err := l.Attach("", session.RoleControl, "", 80, 24, nopSink{})
		if err != nil {
			t.Error(err)
			return
		}
		before(r, p, l, sub)
		subs <- sub
		close(gate)
	}
	if _, err := r.e.Launch(t.Context(), testCrew(immediate("lead", "Plan it."))); err != nil {
		t.Fatal(err)
	}
	r.sub = <-subs
	return r
}

// runID is the rig's run.
func (r *askRig) runID(t *testing.T) string {
	t.Helper()
	runs := r.e.List()
	if len(runs) != 1 {
		t.Fatalf("%d runs", len(runs))
	}
	return runs[0].ID
}

// tried waits until try n has ended at the box: the next one waits for its
// step.
func (r *askRig) tried(t *testing.T, n int64) {
	t.Helper()
	if !boxUntil(10*time.Second, func() bool { return r.parked.Load() >= n+1 }) {
		t.Fatalf("try %d never ended at the box: %d began", n, r.parked.Load())
	}
}

// step lets the next try go.
func (r *askRig) step(t *testing.T) {
	t.Helper()
	select {
	case r.next <- struct{}{}:
	case <-time.After(10 * time.Second):
		t.Fatal("no try waited for its step")
	}
}

// try lets the next try go and waits until it has ended at the box.
func (r *askRig) try(t *testing.T) {
	t.Helper()
	n := r.parked.Load()
	r.step(t)
	r.tried(t, n)
}

// maxTypingTries bounds the tries typedOnce lets go.
const maxTypingTries = 20

// typedOnce lets tries go, one at a time, until the member's line is typed
// into p, and returns what p was written up to and including its Enter
// (writes already there first: a person's keys). A try that meets the box
// as it was before the test's last frame (the session reads what the
// program prints on a goroutine of its own, and a wait for a word the
// frame before showed too does not wait for it: redrawn) is refused there
// and waits for its next step: so each try is stepped and seen to end,
// refused (the next one waits for its step) or typed, each within the
// code's own caps (the readiness wait's readyCap, a try's poll), never one
// step and a wait on the clock.
func (r *askRig) typedOnce(t *testing.T, p *sessiontest.FakeProc) string {
	t.Helper()
	var got string
	typed := func() bool {
		for {
			select {
			case b := <-p.Input:
				got += string(b)
				continue
			default:
			}
			return strings.Contains(got, "\r")
		}
	}
	for i := 0; i < maxTypingTries; i++ {
		n := r.parked.Load()
		r.step(t)
		if !boxUntil(readyCap+10*time.Second, func() bool { return typed() || r.parked.Load() >= n+1 }) {
			t.Fatalf("try %d neither typed nor ended at the box (written %q)", n, got)
		}
		if typed() {
			return got[:strings.Index(got, "\r")+1]
		}
	}
	t.Fatalf("not typed in %d tries (written %q)", maxTypingTries, got)
	return ""
}

// at sets the rig's clock to d after the last key a person typed into l.
func (r *askRig) at(l *session.Local, d time.Duration) {
	r.clock.Store(l.PersonKeyAt().Add(d).UnixNano())
}

// inQuiet and pastQuiet are a moment in the quiet period after a key, and
// one after it.
const (
	inQuiet   = 5 * time.Second
	pastQuiet = boxQuietPeriod + time.Second
)

// boxAsks reports whether l asks for its box in words.
func boxAsks(l *session.Local, words string) bool {
	att := l.Info().Attention
	return att.State == session.AttentionNeedsInput && att.Source == session.SourceBox && att.Message == words && att.ID != ""
}

// boxAsking reports whether l asks for its box, in either of its words.
func boxAsking(l *session.Local) bool {
	att := l.Info().Attention
	return att.State == session.AttentionNeedsInput && att.Source == session.SourceBox
}

// askedBox reports whether l ever asked for its box: an attention entry in
// its activity log in either of the box's words.
func askedBox(l *session.Local) bool {
	return slices.ContainsFunc(l.Activity(), func(a session.ActivityEntry) bool {
		return a.Type == session.ActivityAttention && (a.Message == session.BoxHoldsWords || a.Message == session.BoxMayHoldWords)
	})
}

// noAsk fails if l asks for its box now or ever did (an attention entry).
func noAsk(t *testing.T, l *session.Local, when string) {
	t.Helper()
	if boxAsking(l) || askedBox(l) {
		t.Fatalf("%s: the session asked for its box: %+v", when, l.Info().Attention)
	}
}

// leadNeedsInput reports whether the run reads its member lead as needing
// input, and counts it.
func leadNeedsInput(e *Engine, runID string) bool {
	r, ok := e.Get(runID)
	if !ok || len(r.Members) == 0 {
		return false
	}
	return r.Members[0].NeedsInput && r.State == RunNeedsInput && r.NeedsInput == 1
}

// TestAMemberWhoseBoxHoldsAWordAsksOnceItsTerminalIsQuiet: a word a person
// left in the member's box holds its prompt; within the quiet period after
// the person's key, try after try, the session asks nothing and records no
// attention entry, as on main: the log's line once, the member starting
// and marked held by its box. The clock past the period, the next try asks,
// in the box's words, and the run reads lead as needing input and counts
// it; keys typed then, and the tries after, keep the one ask. The person
// clears the box: the prompt is typed and entered alone, and the ask is
// gone, though the agent reports nothing.
func TestAMemberWhoseBoxHoldsAWordAsksOnceItsTerminalIsQuiet(t *testing.T) {
	r := newAskRig(t, func(r *askRig, p *sessiontest.FakeProc, l *session.Local, sub *session.Subscription) {
		keys(t, l, sub, "pear")
		drawn(t, p, l, claudeBox("pear", 7, true), "pear")
		r.at(l, inQuiet)
	})
	run := r.runID(t)
	l, p := r.fl.member("lead")
	r.tried(t, 1)
	waitLogged(t, r.e, run, boxLine, 1, 10*time.Second)
	for range 3 {
		r.try(t)
	}
	noAsk(t, l, "within the quiet period")
	if got, _ := r.e.Get(run); !got.Members[0].BoxHeld || got.Members[0].Status != MemberStarting || got.Members[0].NeedsInput {
		t.Fatalf("lead within the quiet period: %+v", got.Members[0])
	}

	r.at(l, pastQuiet)
	r.try(t)
	if !boxAsks(l, session.BoxHoldsWords) {
		t.Fatalf("the try past the quiet period: %+v", l.Info().Attention)
	}
	waitTrue(t, "the run reading lead as needing input", func() bool { return leadNeedsInput(r.e, run) })
	id := l.Info().Attention.ID
	keys(t, l, r.sub, "s")
	drawn(t, p, l, claudeBox("pears", 8, true), "pears")
	r.at(l, inQuiet)
	r.try(t)
	if att := l.Info().Attention; att.ID != id || !boxAsks(l, session.BoxHoldsWords) {
		t.Fatalf("the ask after more keys: %+v", att)
	}
	if got := strings.Join(typed(p), ""); got != "pears" {
		t.Fatalf("typed into the box: %q", got)
	}

	keys(t, l, r.sub, "\x15")
	drawn(t, p, l, claudeBox(placeholder, 3, true), "Try")
	if got := r.typedOnce(t, p); !strings.HasPrefix(got, "\x15") || strings.Contains(got, "pear") || !strings.Contains(got, "Plan it.") {
		t.Fatalf("typed %q", got)
	}
	waitLogged(t, r.e, run, "typed lead's prompt", 1, 10*time.Second)
	if att := l.Info().Attention; att.State == session.AttentionNeedsInput {
		t.Fatalf("still asks once its prompt is typed: %+v", att)
	}
	if got, _ := r.e.Get(run); got.Members[0].NeedsInput || got.NeedsInput != 0 || got.Members[0].Status != MemberRunning {
		t.Fatalf("the run once the prompt is typed: %+v", got)
	}
}

// TestAWordTypedWhileTheAgentLoadedAndLeftAsksAtTheFirstTry: the person's
// key long before the first try: the session asks at that try.
func TestAWordTypedWhileTheAgentLoadedAndLeftAsksAtTheFirstTry(t *testing.T) {
	r := newAskRig(t, func(r *askRig, p *sessiontest.FakeProc, l *session.Local, sub *session.Subscription) {
		keys(t, l, sub, "pear")
		drawn(t, p, l, claudeBox("pear", 7, true), "pear")
		r.at(l, pastQuiet)
	})
	l, _ := r.fl.member("lead")
	r.tried(t, 1)
	if !boxAsks(l, session.BoxHoldsWords) {
		t.Fatalf("the first try: %+v", l.Info().Attention)
	}
	waitTrue(t, "the run reading lead as needing input", func() bool { return leadNeedsInput(r.e, r.runID(t)) })
}

// TestAWordSentWithinTheQuietPeriodIsNeverAsked: the person sends the word
// with an Enter within the period: the prompt is typed after it, alone, and
// the session never asked (no attention entry at all).
func TestAWordSentWithinTheQuietPeriodIsNeverAsked(t *testing.T) {
	r := newAskRig(t, func(r *askRig, p *sessiontest.FakeProc, l *session.Local, sub *session.Subscription) {
		keys(t, l, sub, "pear")
		drawn(t, p, l, claudeBox("pear", 7, true), "pear")
		r.at(l, inQuiet)
	})
	run := r.runID(t)
	l, p := r.fl.member("lead")
	r.tried(t, 1)
	waitLogged(t, r.e, run, boxLine, 1, 10*time.Second)
	r.try(t)
	keys(t, l, r.sub, "\r")
	redrawn(t, p, l, claudeBox("", 3, false), "shortcuts", "pear")
	r.at(l, inQuiet)
	if got := waitTyped(t, p, 10*time.Second); got != "pear\r" {
		t.Fatalf("the person's keys: %q", got)
	}
	if got := r.typedOnce(t, p); !strings.Contains(got, "Plan it.") || strings.Contains(got, "pear") {
		t.Fatalf("typed %q", got)
	}
	waitLogged(t, r.e, run, "typed lead's prompt", 1, 10*time.Second)
	noAsk(t, l, "a word sent within the period")
}

// TestTheBoxAsksSentenceChangesOnlyInAQuietSpell: the session asks in the
// typed text's words; the person then edits it with a key the session does
// not follow: within the quiet period after that key the words stay, try
// after try; past it, the next try asks in the edited text's words.
func TestTheBoxAsksSentenceChangesOnlyInAQuietSpell(t *testing.T) {
	r := newAskRig(t, func(r *askRig, p *sessiontest.FakeProc, l *session.Local, sub *session.Subscription) {
		keys(t, l, sub, "pear")
		drawn(t, p, l, claudeBox("pear", 7, true), "pear")
		r.at(l, pastQuiet)
	})
	l, p := r.fl.member("lead")
	r.tried(t, 1)
	if !boxAsks(l, session.BoxHoldsWords) {
		t.Fatalf("the first try: %+v", l.Info().Attention)
	}
	// The clock set within the period of the key about to go in, before it
	// does: no try meets the key on a clock past it.
	r.clock.Store(time.Now().Add(inQuiet).UnixNano())
	keys(t, l, r.sub, "\x1b[D")
	drawn(t, p, l, claudeBox("pear", 6, true), "pear")
	r.at(l, inQuiet)
	for range 2 {
		r.try(t)
	}
	waitLogged(t, r.e, r.runID(t), boxEditedLine, 1, 10*time.Second)
	if !boxAsks(l, session.BoxHoldsWords) {
		t.Fatalf("the words changed within the quiet period: %+v", l.Info().Attention)
	}
	r.at(l, pastQuiet)
	r.try(t)
	if !boxAsks(l, session.BoxMayHoldWords) {
		t.Fatalf("the try past the quiet period: %+v", l.Info().Attention)
	}
}

// TestABoxAskGoesWithTheRunsStop: the run stopped while the member's session
// asks for its box: the ask is gone, and nothing was typed.
func TestABoxAskGoesWithTheRunsStop(t *testing.T) {
	r := newAskRig(t, func(r *askRig, p *sessiontest.FakeProc, l *session.Local, sub *session.Subscription) {
		keys(t, l, sub, "pear")
		drawn(t, p, l, claudeBox("pear", 7, true), "pear")
		r.at(l, pastQuiet)
	})
	l, p := r.fl.member("lead")
	r.tried(t, 1)
	if !boxAsks(l, session.BoxHoldsWords) {
		t.Fatalf("the first try: %+v", l.Info().Attention)
	}
	stopRun(t, r.e, r.runID(t))
	waitTrue(t, "the ask gone with the stop", func() bool { return !boxAsking(l) })
	if got := typed(p); len(got) != 1 || got[0] != "pear" {
		t.Fatalf("typed: %q", got)
	}
}

// TestAMemberNobodyTypedInNeverAsksForItsBox: a box showing its placeholder,
// no one having typed, the clock past any quiet period: the prompt is typed
// at the first try and the session never asked (no attention entry in the
// box's words).
func TestAMemberNobodyTypedInNeverAsksForItsBox(t *testing.T) {
	r := newAskRig(t, func(r *askRig, p *sessiontest.FakeProc, l *session.Local, _ *session.Subscription) {
		drawn(t, p, l, claudeBox(placeholder, 3, true), "Try")
		r.clock.Store(time.Now().Add(time.Hour).UnixNano())
	})
	waitLogged(t, r.e, r.runID(t), "typed lead's prompt", 1, 10*time.Second)
	l, _ := r.fl.member("lead")
	noAsk(t, l, "an untouched member")
}

// TestAMemberAtAScreenNotItsPromptDoesNotAsk: the member's agent still
// loading (a screen not its prompt's shape), the clock past any quiet
// period: its prompt waits, its session asks nothing, try after try;
// drawn, its prompt is typed.
func TestAMemberAtAScreenNotItsPromptDoesNotAsk(t *testing.T) {
	r := newAskRig(t, func(r *askRig, p *sessiontest.FakeProc, l *session.Local, _ *session.Subscription) {
		drawn(t, p, l, loadingScreen, "Loading")
		r.clock.Store(time.Now().Add(time.Hour).UnixNano())
	})
	l, p := r.fl.member("lead")
	r.tried(t, 1)
	r.try(t)
	if att := l.Info().Attention; att.State == session.AttentionNeedsInput {
		t.Fatalf("a member at a screen not its prompt asks: %+v", att)
	}
	noAsk(t, l, "a screen not its prompt")
	drawn(t, p, l, claudeBox(placeholder, 3, true), "Try")
	if got := r.typedOnce(t, p); !strings.Contains(got, "Plan it.") {
		t.Fatalf("typed %q", got)
	}
}

// TestAChatMemberKeptInItsTerminalAsksForItsBox: a Chat run's member a
// person typed in stays in its terminal (the witness), and its task line
// waits on its box: with the quiet period past, its session asks in the
// box's words; the box cleared, the line is typed alone and the ask is gone.
func TestAChatMemberKeptInItsTerminalAsksForItsBox(t *testing.T) {
	dir := newRepo(t)
	sc := newScreens()
	name := attemptName("lead", "build", 1)
	sc.first[name] = loadingScreen
	e, fl, _ := chatEngine(t, sc)
	e.boxNow = func() time.Time { return time.Now().Add(time.Hour) }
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
	waitTrue(t, "the member's session asking for its box", func() bool { return boxAsks(local, session.BoxHoldsWords) })
	keys(t, local, sub, "\x15")
	if got := readWrite(t, p); got != "\x15" {
		t.Fatalf("the person's Ctrl-U: %q", got)
	}
	drawClaudePrompt(name, p, local)
	if got := waitTyped(t, p, 10*time.Second); got != taskLine(c.Tasks[0], 1)+"\r" {
		t.Fatalf("typed %q", got)
	}
	waitTrue(t, "the ask gone once the line is typed", func() bool { return !boxAsking(local) })
	stopRun(t, e, run.ID)
}

// The session's ask says what the run's log says of the box, for the
// member's own page: the log's line without "<member>'s", beginning "The",
// ending " in the terminal", for typed text and for edited text alike.
func TestTheBoxAskSaysTheRunLogsLine(t *testing.T) {
	for edited, words := range map[bool]string{false: session.BoxHoldsWords, true: session.BoxMayHoldWords} {
		if got := "The" + strings.TrimPrefix(BoxHoldsText("lead", edited), "lead's") + " in the terminal"; got != words {
			t.Errorf("edited %v: the log's line makes %q, the ask says %q", edited, got, words)
		}
	}
}

// The box's ask says nothing of whether the member's terminal is ready
// (#1205, C3-2): with it up and the box cleared, the line waits for the
// readiness rule exactly as with no ask, on the wait's own clock and its
// ticks: output just drawn is not quiet; bracketed paste turned on and
// then off is between two screens. Nothing is typed until the rule holds;
// then the line is typed once, inside the paste the agent has on. Each
// frame is waited for as the session holds it (readFrame), and the last
// step hands the wait look after look until the line is typed
// (typedAtLooks); in the third case the frame that turns paste on again is
// read only once the wait has looked at the screen without it, the order a
// loaded machine gives.
func TestABoxAskLeavesTheMembersReadinessAsItWas(t *testing.T) {
	for _, c := range []struct {
		name           string
		pasteOff, late bool
	}{
		{"fresh output", false, false},
		{"paste seen then off", true, false},
		{"paste seen then off, on again read after a look", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, fl := newEngine(t)
			fl.shape = claudeShape(t)
			e.boxNow = func() time.Time { return time.Now().Add(time.Hour) }
			var clock atomic.Int64
			ticks := make(chan time.Time)
			ready := readyWait{poll: time.Hour, quiet: time.Second, ticks: ticks, clock: func() time.Time { return time.Unix(0, clock.Load()) }}
			gate := make(chan struct{})
			e.await = func(ctx context.Context, l *session.Local, held func(string)) error {
				select {
				case <-gate:
				case <-ctx.Done():
					return ctx.Err()
				}
				return ready.await(ctx, l, held)
			}
			subs := make(chan *session.Subscription, 1)
			fl.onLaunch = func(_ string, p *sessiontest.FakeProc, l *session.Local) {
				sub, err := l.Attach("", session.RoleControl, "", 80, 24, nopSink{})
				if err != nil {
					t.Error(err)
					return
				}
				readFrame(t, p, l, "\x1b[?2004h", "", true)
				keys(t, l, sub, "pear")
				readFrame(t, p, l, claudeBox("pear", 7, true), "pear", true)
				// Quiet long since: the first try is ready, and refused at the box.
				clock.Store(l.LastOutputAt().Add(2 * time.Second).UnixNano())
				subs <- sub
				close(gate)
			}
			if _, err := e.Launch(t.Context(), testCrew(immediate("lead", "Plan it."))); err != nil {
				t.Fatal(err)
			}
			sub := <-subs
			l, p := fl.member("lead")
			waitTrue(t, "lead's session asking for its box", func() bool { return boxAsks(l, session.BoxHoldsWords) })
			if got := strings.Join(typed(p), ""); got != "pear" {
				t.Fatalf("typed: %q", got)
			}
			// From now the output is fresh on the wait's clock: the next try
			// waits for a tick, and takes one only from its wait.
			tick := func() {
				t.Helper()
				select {
				case ticks <- time.Now():
				case <-time.After(10 * time.Second):
					t.Fatal("the readiness wait took no tick: it did not wait")
				}
			}
			clock.Store(l.LastOutputAt().UnixNano())
			tick()
			keys(t, l, sub, "\x15")
			if got := readWrite(t, p); got != "\x15" {
				t.Fatalf("the person's Ctrl-U: %q", got)
			}
			frame := claudeBox(placeholder, 3, true)
			if c.pasteOff {
				frame += "\x1b[?2004l"
			}
			readFrame(t, p, l, frame, "Try", !c.pasteOff)
			clock.Store(l.LastOutputAt().UnixNano())
			tick()
			tick()
			if c.pasteOff {
				// Quiet now, but between two screens: still not ready.
				clock.Store(l.LastOutputAt().Add(2 * time.Second).UnixNano())
				tick()
				tick()
			}
			if got := typed(p); len(got) != 0 {
				t.Fatalf("typed before the terminal was ready: %q", got)
			}
			var looked func(n int)
			if c.pasteOff {
				on := "\x1b[?2004h" + claudeBox(placeholder, 3, true)
				if c.late {
					// Printed once the wait has taken two ticks: the look
					// between them met the screen without it. Read whole
					// before the next look.
					looked = func(n int) {
						if n == 2 {
							readFrame(t, p, l, on, "Try", true)
						}
					}
				} else {
					readFrame(t, p, l, on, "Try", true)
				}
			}
			if got := typedAtLooks(t, ticks, p, l, &clock, looked); got != "\x1b[200~Plan it.\x1b[201~\r" {
				t.Fatalf("typed %q", got)
			}
			waitTrue(t, "the ask gone", func() bool { return !boxAsking(l) })
		})
	}
}

// readFrame is drawn for a frame the session must have read whole before
// the test goes on: it prints frame and waits for the screen to show want
// and for what the readiness wait decides by to be the frame's, which the
// session takes after the screen: its output's time moved past the one
// before it, and bracketed paste on as pasteOn says.
func readFrame(t *testing.T, p *sessiontest.FakeProc, l *session.Local, frame, want string, pasteOn bool) {
	t.Helper()
	before := l.LastOutputAt()
	drawn(t, p, l, frame, want)
	read := func() bool {
		seen, on := l.BracketedPaste()
		return l.LastOutputAt().After(before) && seen && on == pasteOn
	}
	if !boxUntil(10*time.Second, read) {
		seen, on := l.BracketedPaste()
		t.Errorf("the frame was not read: output at %v (before %v), paste seen %v on %v", l.LastOutputAt(), before, seen, on)
	}
}

// typedAtLooks hands the readiness wait look after look until the member's
// line is typed into p, and returns what p was written up to and including
// its Enter. Before each look the wait's clock is set quiet, 2 s past the
// output the session last read, and each tick is taken only once the look
// before it has ended unready (the wait takes its ticks between looks), so
// that a look which met the screen before the test's last frame is followed
// by another, never by a wait on the clock. looked, when set, is called with
// the number of ticks taken so far, before the clock of the next look is
// set. A tick's wait is bounded by the readiness wait's own cap, the looks
// by maxTypingTries.
func typedAtLooks(t *testing.T, ticks chan<- time.Time, p *sessiontest.FakeProc, l *session.Local, clock *atomic.Int64, looked func(n int)) string {
	t.Helper()
	var got string
	for n := 1; n <= maxTypingTries; n++ {
		clock.Store(l.LastOutputAt().Add(2 * time.Second).UnixNano())
		deadline := time.After(readyCap + 10*time.Second)
		for taken := false; !taken; {
			select {
			case ticks <- time.Now():
				taken = true
			case b := <-p.Input:
				got += string(b)
				if i := strings.Index(got, "\r"); i >= 0 {
					return got[:i+1]
				}
			case <-deadline:
				t.Fatalf("look %d: the wait took no tick and nothing was typed (written %q)", n, got)
			}
		}
		if looked != nil {
			looked(n)
		}
	}
	t.Fatalf("not typed in %d looks (written %q)", maxTypingTries, got)
	return ""
}
