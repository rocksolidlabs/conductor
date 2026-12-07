package crew

import (
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
)

// typedWait writes keys as a person's and waits until the session has
// accounted them: until ok says so of it.
func typedWait(t *testing.T, l *session.Local, sub *session.Subscription, keys string, ok func() bool) {
	t.Helper()
	if err := l.Input(sub, []byte(keys)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%q never accounted", keys)
		}
		time.Sleep(time.Millisecond)
	}
}

// unresolvedNow says a report's prefix waits unresolved.
func unresolvedNow(l *session.Local) bool {
	_, u := l.UnresolvedGen()
	return u
}

// lookNTimes hands the opening n looks, each seen to end, the opening alive
// after each.
func lookNTimes(t *testing.T, o *opening, l *session.Local, n int) {
	t.Helper()
	for i := range n {
		if !o.look(t) {
			t.Fatalf("the opening returned at look %d", i+1)
		}
		if opens, _ := l.Opening(); !opens {
			t.Fatalf("the opening ended at look %d", i+1)
		}
	}
}

// Nothing waits for good while a session opens: a report's prefix nobody
// completes (a lone Escape) at eight looks in a row ends the opening, noted
// as a launch as Chat of the older shape; the written fact stays unset and
// the prefix stays, for a rest that comes late. Seven looks are not enough.
func TestAnOpeningEndsOnAPrefixLeftUnresolved(t *testing.T) {
	l, p, sub := openSession(t)
	o := openIn(t, l, nil, nil)
	drawnAs(t, l, p, claudePrompt, isPrompt)
	typedWait(t, l, sub, "\x1b", func() bool { return unresolvedNow(l) })
	lookNTimes(t, o, l, unresolvedLooks-1)
	if o.notes.Load() != 0 {
		t.Fatal("noted before its eighth look")
	}
	o.look(t)
	o.over(t)
	if opens, _ := l.Opening(); opens || o.notes.Load() != 1 || l.Way() != session.WayTerminal {
		t.Fatalf("opens %v, notes %d, way %s", opens, o.notes.Load(), l.Way())
	}
	if l.Written() || !unresolvedNow(l) {
		t.Fatalf("written %v, unresolved %v: the end changed the account", l.Written(), unresolvedNow(l))
	}
}

// The same prefix is the same by identity, not by its bytes: a write that
// completes the report and begins another with the same bytes restarts the
// count, eight more looks.
func TestAnotherPrefixOfTheSameBytesCountsAfresh(t *testing.T) {
	l, p, sub := openSession(t)
	o := openIn(t, l, nil, nil)
	drawnAs(t, l, p, claudePrompt, isPrompt)
	typedWait(t, l, sub, "\x1b[12;4", func() bool { return unresolvedNow(l) })
	lookNTimes(t, o, l, unresolvedLooks-1)
	gen, _ := l.UnresolvedGen()
	typedWait(t, l, sub, "0R\x1b[12;4", func() bool { g, u := l.UnresolvedGen(); return u && g != gen })
	lookNTimes(t, o, l, unresolvedLooks-1)
	o.look(t)
	o.over(t)
	if opens, _ := l.Opening(); opens || o.notes.Load() != 1 || l.Written() {
		t.Fatalf("opens %v, notes %d, written %v", opens, o.notes.Load(), l.Written())
	}
}

// The end is made only on what it judged: a rest that completes the report
// as the eighth look is about to end the opening (held at the seam) leaves
// the opening alive, and the same look, at the prompt, moves it to a fresh
// chat.
func TestAPrefixCompletedAsTheEndComesIsNoEnd(t *testing.T) {
	l, p, sub := openSession(t)
	var seamed bool
	o := openInWith(t, l, nil, nil, func() {
		seamed = true
		typedWait(t, l, sub, "0R", func() bool { return !unresolvedNow(l) })
	})
	drawnAs(t, l, p, claudePrompt, isPrompt)
	typedWait(t, l, sub, "\x1b[12;4", func() bool { return unresolvedNow(l) })
	lookNTimes(t, o, l, unresolvedLooks-1)
	o.look(t)
	o.over(t)
	if !seamed {
		t.Fatal("the end was never tried")
	}
	if l.Way() != session.WayProtocol || o.notes.Load() != 0 || l.Written() {
		t.Fatalf("way %s, notes %d, written %v", l.Way(), o.notes.Load(), l.Written())
	}
}

// A prefix while a startup question is drawn counts too: the question's
// early return comes after the count.
func TestAPrefixAtAQuestionCounts(t *testing.T) {
	l, p, sub := openSessionWith(t, claudeWatch(t))
	o := openIn(t, l, nil, nil)
	drawnAs(t, l, p, toolsScreen[len("\x1b[2J\x1b[H"):], isQuestion)
	o.look(t)
	typedWait(t, l, sub, "\x1b", func() bool { return unresolvedNow(l) })
	lookNTimes(t, o, l, unresolvedLooks-1)
	o.look(t)
	o.over(t)
	if opens, _ := l.Opening(); opens || o.notes.Load() != 1 || l.Written() {
		t.Fatalf("opens %v, notes %d, written %v", opens, o.notes.Load(), l.Written())
	}
}
