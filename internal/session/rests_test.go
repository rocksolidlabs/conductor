package session

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// An agent rests from its done until it goes on: it says that it works, or,
// of one that never says so, an Enter reaches it. Keys that enter nothing, a
// question and its withdrawal say nothing of that. Whoever asks at each change
// told (OnChange, OnActivity) knows it.
func TestAnAgentRestsUntilItGoesOn(t *testing.T) {
	var s *Local
	var told atomic.Bool
	s, p := newLocalWith(t, titled(time.Hour, Options{
		InputWait:  5 * time.Second,
		OnChange:   func(Info) { told.Store(s.Rests()) },
		OnActivity: func(string, ActivityEntry, AttentionState, string) { told.Store(s.Rests()) },
	}))
	owner := ownerOf(t, s)
	rests := func(want bool, after string) {
		t.Helper()
		if got := s.Rests(); got != want {
			t.Fatalf("after %s: rests %v, want %v", after, got, want)
		}
		for end := time.Now().Add(5 * time.Second); told.Load() != want; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("after %s: told that it rests %v, want %v", after, !want, want)
			}
		}
	}
	press := func(keys string) {
		t.Helper()
		if err := s.Input(owner, []byte(keys)); err != nil {
			t.Fatal(err)
		}
		if got := written(t, p); got != keys {
			t.Fatalf("written %q, want %q", got, keys)
		}
		untilIdle(t, s)
	}
	hold := func() {
		t.Helper()
		go holdNow(s)
		heldShows(t, s)
	}

	// One that never says that it works.
	rests(false, "its start")
	reportState(t, s, AttentionDone, "built")
	rests(true, "its done")
	press("go")
	rests(true, "keys that enter nothing")
	press("\r")
	rests(false, "an Enter")
	reportState(t, s, AttentionDone, "built, as I said")
	hold()
	rests(true, "a line left in its box")
	press("\x15")
	heldCleared(t, s)
	rests(true, "that line cleared")
	press("\r")
	rests(false, "an Enter with no done in sight")
	reportState(t, s, AttentionDone, "built, once more")
	hold()
	press("\r")
	heldCleared(t, s)
	rests(false, "the line in its box entered")

	// One that has said so.
	reportState(t, s, AttentionWorking, "")
	rests(false, "its word that it works")
	askOwn(t, s, "Which database?")
	reportState(t, s, AttentionDone, "asked")
	rests(true, "its done, its question showing")
	s.SetAttention(AttentionNone, "", SourceAdmin)
	rests(true, "its question withdrawn")
	press("\r")
	rests(true, "an Enter it says nothing of")
	hold()
	reportState(t, s, AttentionWorking, "")
	rests(false, "its work told under a line left in its box")
}

// Its program's status says that it works, for the first time or as before,
// read while a dialog was on the screen: at work once the dialog has gone,
// answered here or in the terminal, and on when somebody clears what the
// session shows. It says when it works, so an Enter after its next done ends
// no rest.
func TestWorkReadBehindADialogEndsTheRest(t *testing.T) {
	for i := range 4 {
		here, before := i&1 == 1, i&2 == 2
		s, p := newLocalWith(t, titled(200*time.Millisecond, Options{InputWait: 5 * time.Second}))
		owner := ownerOf(t, s)
		if before {
			out(p, codexTurnBegins, codexStatus(StatusWorking, ""))
		}
		reportState(t, s, AttentionDone, "built")
		p.outW.Write([]byte(approvalDialog("ls -la")))
		asked := waitAttention(t, s, screenAsks)
		out(p, codexStatus(StatusBlocked, "permission"), codexStatus(StatusWorking, ""))
		if !s.Rests() {
			t.Fatal("at work before the screen says so")
		}
		if here {
			if err := s.AnswerInput(t.Context(), owner, asked.ID, []byte("y")); err != nil {
				t.Fatal(err)
			}
		} else {
			p.outW.Write([]byte(approvalGone("✔ You approved codex to run ls -la\r\n› ")))
		}
		waitAttention(t, s, statusWorks)
		s.SetAttention(AttentionNone, "", SourceAdmin)
		if s.Rests() {
			t.Fatalf("an agent at work rests (answered here: %v, it worked before: %v)", here, before)
		}
		reportState(t, s, AttentionDone, "built, and tested")
		if err := s.Input(owner, []byte("\r")); err != nil {
			t.Fatal(err)
		}
		untilIdle(t, s)
		if !s.Rests() {
			t.Fatalf("an Enter it says nothing of ended its rest (answered here: %v, it worked before: %v)", here, before)
		}
	}
}

// An Enter that is left out at the last check before its write reaches nobody:
// the agent rests on, and its done still shows.
func TestAnEnterLeftOutEndsNoRest(t *testing.T) {
	s, p := newLocalWith(t, titled(time.Hour, Options{InputWait: 5 * time.Second}))
	reportState(t, s, AttentionDone, "built")
	shut := func() { s.writeGate.close() }
	s.beforeEnter.Store(&shut)
	if _, err := s.Submit(t.Context(), Submission{Text: "go on"}); !errors.Is(err, ErrMoving) {
		t.Fatalf("the line: %v, want its Enter refused", err)
	}
	if got, shown := written(t, p), s.Info().Attention.State; got != "go on" || !s.Rests() || shown != AttentionDone {
		t.Fatalf("written %q, rests %v, shows %q", got, s.Rests(), shown)
	}
}
