package session

import (
	"context"
	"errors"
	"testing"
	"time"
)

// untilTurnWaiters waits until n submissions wait for the session's turn.
func untilTurnWaiters(t *testing.T, s *Local, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for s.TurnWaiters() != n {
		if time.Now().After(deadline) {
			t.Fatalf("%d submissions wait for the turn, want %d", s.TurnWaiters(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

// A line that does not wait on a person's hold (UnlessHeld, the run's
// message bar) waiting for the turn while another line holds it gives up
// the moment that line's end holds the turn for a person: a zero result, no
// error, nothing written. A handoff's line (UnlessWaiting alone), waiting
// beside it, goes on waiting for the hold to end. While the hold stands,
// such a line is refused at once and never waits; the person's keys end
// the hold, and the handoff's line is typed after them.
func TestALineThatDoesNotWaitOnAHoldGivesUpAsTheHoldBegins(t *testing.T) {
	s, p := newLocalWith(t, Options{ScrollbackBytes: 4096, InputWait: 5 * time.Second, SubmitPause: time.Hour})
	owner := ownerOf(t, s)
	gone := make(chan struct{})
	first := submitAsync(s, Submission{Text: "first", ByName: "sched", Withdrawn: gone})
	if got := written(t, p); got != "first" {
		t.Fatalf("written %q", got)
	}
	// In its pause, the turn its own: the bar's line and a handoff's wait.
	bar := submitAsync(s, Submission{Text: "from the bar", ByName: "jd", UnlessWaiting: true, UnlessHeld: true, ByPerson: true})
	untilTurnWaiters(t, s, 1)
	handoff := submitAsync(s, Submission{Text: "handoff", ByName: "crew", UnlessWaiting: true})
	untilTurnWaiters(t, s, 2)
	select {
	case got := <-bar:
		t.Fatalf("the bar's line returned while the first line held the turn: %+v, %v", got.res, got.err)
	default:
	}

	close(gone)
	got := returnsWithin(t, 5*time.Second, "the withdrawn line", func() submitted { return <-first })
	if !errors.Is(got.err, ErrRevoked) || !got.res.Typed || got.res.Entered {
		t.Fatalf("the first line: %+v, %v; want typed, not entered, withdrawn", got.res, got.err)
	}
	heldShows(t, s)
	got = returnsWithin(t, 5*time.Second, "the bar's line", func() submitted { return <-bar })
	if got.err != nil || got.res != (SubmitResult{}) {
		t.Fatalf("the bar's line: %+v, %v; want a zero result, nothing written", got.res, got.err)
	}
	untilTurnWaiters(t, s, 1)
	select {
	case got := <-handoff:
		t.Fatalf("the handoff's line gave up on the hold: %+v, %v", got.res, got.err)
	default:
	}

	// The hold standing: refused at once, never among the waiters.
	again := returnsWithin(t, 5*time.Second, "a bar's line at the hold", func() submitted {
		res, err := s.Submit(context.Background(), Submission{Text: "again", ByName: "jd", UnlessWaiting: true, UnlessHeld: true})
		return submitted{res, err}
	})
	if again.err != nil || again.res != (SubmitResult{}) || s.TurnWaiters() != 1 {
		t.Fatalf("a bar's line at the hold: %+v, %v, %d waiting", again.res, again.err, s.TurnWaiters())
	}
	select {
	case b := <-p.input:
		t.Fatalf("written %q while the hold stands", b)
	default:
	}

	// A person's keys end the hold: the handoff's line is typed after them.
	if err := s.Input(owner, []byte{0x15}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\x15", "handoff"} {
		if got := written(t, p); got != want {
			t.Fatalf("written %q, want %q", got, want)
		}
	}
}

// A line that does not wait on a person's hold still waits for a turn
// another line holds, as any line does, until its context ends: its error
// then is the context's, nothing written (the broadcast's busy).
func TestALineThatDoesNotWaitOnAHoldWaitsForAnotherLinesTurn(t *testing.T) {
	s, p := newLocalWith(t, Options{ScrollbackBytes: 4096, InputWait: 5 * time.Second, SubmitPause: time.Hour})
	first := submitAsync(s, Submission{Text: "first", ByName: "sched"})
	if got := written(t, p); got != "first" {
		t.Fatalf("written %q", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	bar := make(chan submitted, 1)
	go func() {
		res, err := s.Submit(ctx, Submission{Text: "from the bar", ByName: "jd", UnlessWaiting: true, UnlessHeld: true})
		bar <- submitted{res, err}
	}()
	untilTurnWaiters(t, s, 1)
	select {
	case got := <-bar:
		t.Fatalf("the bar's line returned while another line held the turn: %+v, %v", got.res, got.err)
	default:
	}
	cancel()
	got := returnsWithin(t, 5*time.Second, "the bar's line", func() submitted { return <-bar })
	if !errors.Is(got.err, context.Canceled) || got.res.Typed {
		t.Fatalf("the bar's line: %+v, %v; want the context's end, nothing typed", got.res, got.err)
	}
	select {
	case got := <-first:
		t.Fatalf("the first line returned in its pause: %+v, %v", got.res, got.err)
	default:
	}
}
