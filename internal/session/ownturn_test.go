package session

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
)

// turnWords records what a line's Turn is told, in order.
type turnWords struct {
	mu    sync.Mutex
	words []string
}

func (w *turnWords) told(ended bool, kind string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if ended {
		w.words = append(w.words, "end "+kind)
		return
	}
	w.words = append(w.words, "start")
}

func (w *turnWords) seen() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.words)
}

// A line's Turn is told its own turn alone: not the turn of a line written
// before it, which it waits behind, nor one under way as it was queued;
// once it is written, the turn after is its, told started and ended once.
// An agent that names the line it took in the turn under way makes that
// turn its own; a line never written is told nothing.
func TestALinesTurnIsItsOwn(t *testing.T) {
	t.Run("behind another line", func(t *testing.T) {
		s, f := skillChat(t)
		var w turnWords
		a := lineWritten(t, s, f, Submission{Text: "a person's line", ByName: "Grace"})
		f.Accepted(a)
		f.TurnStarted("")
		if _, err := s.Submit(context.Background(), Submission{Text: "the crew's prompt", ByName: "crew", Turn: w.told}); !errors.Is(err, ErrSubmitPending) {
			t.Fatal(err)
		}
		f.TurnEnded("done", Usage{})
		// Written once the other's turn ended: its turn is the next.
		waitCalls(t, f, "the crew's prompt written", sends(2))
		if got := w.seen(); len(got) != 0 {
			t.Fatalf("told of another line's turn: %q", got)
		}
		f.Accepted(f.Sent()[1].Ref)
		f.TurnStarted("")
		f.TurnEnded("done", Usage{})
		untilIdle(t, s)
		if got := w.seen(); !slices.Equal(got, []string{"start", "end " + KindDone}) {
			t.Fatalf("told %q", got)
		}
		// Later turns are not its.
		f.TurnStarted("")
		f.TurnEnded("interrupted", Usage{})
		untilIdle(t, s)
		if got := w.seen(); len(got) != 2 {
			t.Fatalf("told of a later turn: %q", got)
		}
	})
	t.Run("unconfirmed, its turn's start untold", func(t *testing.T) {
		s, f := skillChat(t)
		var w turnWords
		lineWritten(t, s, f, Submission{Text: "the crew's prompt", ByName: "crew", Turn: w.told})
		f.TurnEnded("interrupted", Usage{})
		untilIdle(t, s)
		if got := w.seen(); !slices.Equal(got, []string{"start", "end " + KindInterrupted}) {
			t.Fatalf("told %q", got)
		}
	})
	t.Run("named in the turn under way", func(t *testing.T) {
		// The agent names the line it took in the turn under way (one it
		// began on its own): that turn is the line's.
		s, f := skillChat(t)
		var w turnWords
		ref := lineWritten(t, s, f, Submission{Text: "the crew's prompt", ByName: "crew", Turn: w.told})
		f.TurnStarted("")
		untilIdle(t, s)
		if got := w.seen(); !slices.Equal(got, []string{"start"}) {
			t.Fatalf("told %q at the turn's start", got)
		}
		f.Accepted(ref)
		f.TurnEnded("done", Usage{})
		untilIdle(t, s)
		if got := w.seen(); !slices.Equal(got, []string{"start", "end " + KindDone}) {
			t.Fatalf("told %q", got)
		}
	})
	t.Run("never written", func(t *testing.T) {
		s, f := skillChat(t)
		var w turnWords
		lineWritten(t, s, f, Submission{Text: "a person's line", ByName: "Grace"})
		f.TurnStarted("")
		if _, err := s.Submit(context.Background(), Submission{Text: "the crew's prompt", ByName: "crew", Turn: w.told}); !errors.Is(err, ErrSubmitPending) {
			t.Fatal(err)
		}
		_ = s.Stop(context.Background())
		if got := w.seen(); len(got) != 0 {
			t.Fatalf("a line never written was told %q", got)
		}
	})
}
