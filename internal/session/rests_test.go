package session

import (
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

// Its program's status says that it works, read while a dialog was on the
// screen and shown once the dialog has gone.
func TestWorkReadBehindADialogEndsTheRest(t *testing.T) {
	s, p := newLocalWith(t, titled(200*time.Millisecond, Options{}))
	out(p, codexTurnBegins, codexStatus(StatusWorking, ""))
	reportState(t, s, AttentionDone, "built")
	p.outW.Write([]byte(approvalDialog("ls -la")))
	waitAttention(t, s, screenAsks)
	out(p, codexStatus(StatusBlocked, "permission"), codexStatus(StatusWorking, ""))
	if !s.Rests() {
		t.Fatal("at work before the screen says so")
	}
	p.outW.Write([]byte(approvalGone("✔ You approved codex to run ls -la\r\n› ")))
	waitAttention(t, s, statusWorks)
	if s.Rests() {
		t.Fatal("an agent at work rests")
	}
}
