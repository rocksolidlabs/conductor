package crew

import (
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// promptEntries are the prompt entries of a chat's transcript, oldest first.
func promptEntries(t *testing.T, l *session.Local) []session.TranscriptEntry {
	t.Helper()
	es, _ := l.Transcript(0, session.MaxTranscriptPage)
	var out []session.TranscriptEntry
	for _, e := range es {
		if e.Kind == session.EntryPrompt {
			out = append(out, e)
		}
	}
	return out
}

// Who a chat's line is signed by is the server's word, never the name: a
// decision's answer by a person whose name is "crew" says its name is a
// person's (TranscriptEntry.ByPerson); the run's own lines, which go by
// "crew" too (a task's line, a managed run's message from another member)
// and the operator's request for more information, do not.
func TestADecisionsAnswerSaysItsNameIsAPersons(t *testing.T) {
	decisionAnswerSigned(t, "crew", "crew")
}

// A decision's answer by a person whose name is only format characters is
// a guest's, with byPerson, never byPerson with no name (#1171).
func TestADecisionsAnswerWithAFormatOnlyNameIsAGuests(t *testing.T) {
	decisionAnswerSigned(t, "\u00ad\u202e\u2066", session.GuestName)
}

// decisionAnswerSigned answers a decision of a Chat run's member by byName
// and checks the answer's entry says a person's words, signed want, and the
// run's own lines no person.
func decisionAnswerSigned(t *testing.T, byName, want string) {
	t.Helper()
	dir := newRepo(t)
	e, fl, ld := decisionEngine(t)
	run := launchManaged(t, e, chatCrew(dir, work("build", "lead"), work("docs", "writer")))
	lead, leadLocal := chatOf(t, fl, attemptName("lead", "build", 1))
	writer, _ := chatOf(t, fl, attemptName("writer", "docs", 1))
	turn(t, lead, sent(t, lead, 1)[0])
	turn(t, writer, sent(t, writer, 1)[0])
	b := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	w := waitAttempt(t, e, run.ID, "docs", ledger.AttemptRunning)
	if _, err := e.SendMessage(t.Context(), w.Attempt.SessionID, "lead", "the docs are in"); err != nil {
		t.Fatal(err)
	}
	turnEnds(t, lead, "done")
	turn(t, lead, sentWith(t, lead, 2, "the docs are in"))
	d := ask(t, e, b.Attempt.SessionID, approval("q1", "Merge it?"))
	mirrorOf(t, leadLocal, d.ID)
	answer(t, e, d.ID, Response{ResponseID: "r1", Choice: choice(0), ExpectedRev: 1, ByName: byName})
	decisionWhen(t, ld, d.ID, "applied", inState(ledger.DecisionApplied))
	turnEnds(t, lead, "done")
	// The answer's entry: the one prompt that is neither the task's line,
	// the message nor the reminder (it answers the decision's question, or
	// names the decision).
	var answered session.TranscriptEntry
	found := func() bool {
		for _, p := range promptEntries(t, leadLocal) {
			if p.Answers != "" || strings.Contains(p.Text, d.ID) {
				answered = p
				return true
			}
		}
		return false
	}
	deadline := time.Now().Add(30 * time.Second)
	for !found() {
		if time.Now().After(deadline) {
			t.Fatalf("no answer's entry: %+v", promptEntries(t, leadLocal))
		}
		time.Sleep(time.Millisecond)
	}
	if answered.By != "conductor" || answered.ByName != want || !answered.ByPerson {
		t.Fatalf("the answer's entry %+v", answered)
	}
	for _, p := range promptEntries(t, leadLocal) {
		if p.Seq == answered.Seq {
			continue
		}
		if p.By != "conductor" || p.ByName != "crew" || p.ByPerson {
			t.Fatalf("the run's own line %+v", p)
		}
	}
	stopRun(t, e, run.ID)
}
