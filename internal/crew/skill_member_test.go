package crew

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A skill call in a crew member's chat (docs/plans/chat-or-terminal.md,
// design 7): in a turn the run's own line started, the line carrying the
// run's mark (session.Submission.RunDelivered), the call is put to the
// operator by the skill's name; a Brakeman turn's lines carry no mark, and
// a skill call in a turn of them is refused without a question.

// skillCall has the agent call its skill tool in the turn under way, the
// request in its own stream, and says whether the session put it to the
// operator (asked) or refused it with no question. The bound only bounds a
// hang.
func skillCall(t *testing.T, fp *sessiontest.FakeProtocol, local *session.Local, tag string) (asked bool) {
	t.Helper()
	input := []byte(`{"skill":"hello"}`)
	ref, call := "req-"+tag, "c-"+tag
	if !fp.ToolStarted(session.ToolStep{Ref: call, Name: "Skill", Input: input}) ||
		!fp.Permission(session.PermissionRequest{Ref: ref, Call: call, Tool: "Skill", Input: input}) {
		t.Fatal("the chat's output ended")
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		for _, r := range fp.Replies() {
			if r.Ref == ref {
				if r.Verdict.Allow || r.Verdict.Message != session.SkillOwnLineWords {
					t.Fatalf("the skill call was answered %+v", r.Verdict)
				}
				return false
			}
		}
		if att := local.Info().Attention; att.Kind == session.KindPermission {
			if att.Message != "Run a skill?" {
				t.Fatalf("the question %+v", att)
			}
			return true
		}
		if time.Now().After(deadline) {
			t.Fatalf("the skill call was neither asked nor refused: %+v", fp.Replies())
		}
		time.Sleep(time.Millisecond)
	}
}

// sentWith waits for the message to the agent whose text holds words,
// taking each turn before it as the agent would (its acknowledgement, its
// start, its end), and returns it. The bound only bounds a hang.
func sentWith(t *testing.T, fp *sessiontest.FakeProtocol, from int, words string) session.Message {
	t.Helper()
	for n := from; n < from+5; n++ {
		got := sent(t, fp, n)
		if m := got[n-1]; strings.Contains(m.Text, words) {
			return m
		}
		turn(t, fp, got[n-1])
		turnEnds(t, fp, "done")
	}
	t.Fatalf("no message with %q: %+v", words, fp.Sent())
	return session.Message{}
}

// Each line the run delivers to a member running as a chat starts a turn in
// which a skill call is asked of the operator: the member's prompt (sent
// after its move to its chat), a managed run's task line, a handoff from
// another member, a managed run's message, a decision's answer, the
// operator's request for more information on a decision, and the reminder
// that a done is no result.
func TestAChatMembersSkillIsAskedInATurnTheRunsLineStarted(t *testing.T) {
	t.Run("the prompt, sent after its move to its chat", func(t *testing.T) {
		e, fl := readyEngine(t)
		c := testCrew(immediate("lead", "Plan it."))
		c.Way = WayChat
		run, err := e.Launch(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		fp, local := chatOf(t, fl, "lead")
		turn(t, fp, sent(t, fp, 1)[0])
		if !skillCall(t, fp, local, "1") {
			t.Fatal("refused in the prompt's turn")
		}
		stopRun(t, e, run.ID)
	})
	t.Run("a task's line", func(t *testing.T) {
		dir := newRepo(t)
		e, fl, _ := managedEngine(t)
		run := launchManaged(t, e, chatCrew(dir, work("build", "lead")))
		fp, local := chatOf(t, fl, attemptName("lead", "build", 1))
		msg := sent(t, fp, 1)[0]
		if !strings.Contains(msg.Text, `"build"`) {
			t.Fatalf("the task's line %q", msg.Text)
		}
		turn(t, fp, msg)
		if !skillCall(t, fp, local, "1") {
			t.Fatal("refused in the task line's turn")
		}
		stopRun(t, e, run.ID)
	})
	t.Run("a handoff", func(t *testing.T) {
		e, fl := readyEngine(t)
		c := testCrew(immediate("lead", "Plan it."), immediate("writer", "Write it."))
		c.Way = WayChat
		run, err := e.Launch(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		lead, leadLocal := chatOf(t, fl, "lead")
		writer, writerLocal := chatOf(t, fl, "writer")
		turn(t, lead, sent(t, lead, 1)[0])
		turn(t, writer, sent(t, writer, 1)[0])
		turnEnds(t, writer, "done")
		e.OnActivity(leadLocal.Info().ID, handoffEntry("writer", "use the hello skill on the notes"), session.AttentionDone, "")
		turn(t, writer, sentWith(t, writer, 2, "use the hello skill on the notes"))
		if !skillCall(t, writer, writerLocal, "1") {
			t.Fatal("refused in the handoff's turn")
		}
		stopRun(t, e, run.ID)
	})
	t.Run("a managed run's message", func(t *testing.T) {
		dir := newRepo(t)
		e, fl, _ := managedEngine(t)
		run := launchManaged(t, e, chatCrew(dir, work("build", "lead"), work("docs", "writer")))
		lead, leadLocal := chatOf(t, fl, attemptName("lead", "build", 1))
		writer, _ := chatOf(t, fl, attemptName("writer", "docs", 1))
		turn(t, lead, sent(t, lead, 1)[0])
		turn(t, writer, sent(t, writer, 1)[0])
		w := waitAttempt(t, e, run.ID, "docs", ledger.AttemptRunning)
		if _, err := e.SendMessage(t.Context(), w.Attempt.SessionID, "lead", "use the hello skill on the docs"); err != nil {
			t.Fatal(err)
		}
		turnEnds(t, lead, "done")
		turn(t, lead, sentWith(t, lead, 2, "use the hello skill on the docs"))
		if !skillCall(t, lead, leadLocal, "1") {
			t.Fatal("refused in the message's turn")
		}
		stopRun(t, e, run.ID)
	})
	t.Run("a decision's answer", func(t *testing.T) {
		dir := newRepo(t)
		e, fl, ld := decisionEngine(t)
		run := launchManaged(t, e, chatCrew(dir, work("build", "lead")))
		lead, leadLocal := chatOf(t, fl, attemptName("lead", "build", 1))
		turn(t, lead, sent(t, lead, 1)[0])
		b := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
		d := ask(t, e, b.Attempt.SessionID, approval("q1", "Merge it?"))
		mirrorOf(t, leadLocal, d.ID)
		answer(t, e, d.ID, Response{ResponseID: "r1", Choice: choice(0), ExpectedRev: 1})
		decisionWhen(t, ld, d.ID, "applied", inState(ledger.DecisionApplied))
		turnEnds(t, lead, "done")
		turn(t, lead, sentWith(t, lead, 2, d.ID))
		if !skillCall(t, lead, leadLocal, "1") {
			t.Fatal("refused in the answer's turn")
		}
		stopRun(t, e, run.ID)
	})
	t.Run("a request for more information", func(t *testing.T) {
		dir := newRepo(t)
		e, fl, _ := decisionEngine(t)
		run := launchManaged(t, e, chatCrew(dir, work("build", "lead")))
		lead, leadLocal := chatOf(t, fl, attemptName("lead", "build", 1))
		turn(t, lead, sent(t, lead, 1)[0])
		b := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
		d := ask(t, e, b.Attempt.SessionID, clarification("q1", "Which index?"))
		mirrorOf(t, leadLocal, d.ID)
		if _, err := e.CommentDecision(t.Context(), d.ID, "o1", 0, MoreInfoKind, "Which table is it for?", "admin"); err != nil {
			t.Fatal(err)
		}
		turnEnds(t, lead, "done")
		turn(t, lead, sentWith(t, lead, 2, "The operator asks about "+d.ID))
		if !skillCall(t, lead, leadLocal, "1") {
			t.Fatal("refused in the request's turn")
		}
		stopRun(t, e, run.ID)
	})
	t.Run("the reminder", func(t *testing.T) {
		dir := newRepo(t)
		e, fl, _ := managedEngine(t)
		run := launchManaged(t, e, chatCrew(dir, work("build", "lead")))
		fp, local := chatOf(t, fl, attemptName("lead", "build", 1))
		turn(t, fp, sent(t, fp, 1)[0])
		turnEnds(t, fp, "done")
		msg := sent(t, fp, 2)[1]
		if !strings.Contains(msg.Text, "a done does not finish task") {
			t.Fatalf("the reminder %q", msg.Text)
		}
		turn(t, fp, msg)
		if !skillCall(t, fp, local, "1") {
			t.Fatal("refused in the reminder's turn")
		}
		stopRun(t, e, run.ID)
	})
}

// A Brakeman turn's line carries no run's mark: its member's session held
// at its launch and put in a chat before its prompt (a Brakeman turn never
// runs as one; its session here has no Brakeman mark of its own, so the
// engine's mark alone decides), its prompt's turn refuses a skill call
// without a question.
func TestABrakemanTurnsLineCarriesNoRunsMark(t *testing.T) {
	e, fl := readyEngine(t)
	hold, held := make(chan struct{}), make(chan *session.Local, 1)
	fl.launchHold, fl.launchHeld = hold, held
	released := false
	t.Cleanup(func() {
		if !released {
			close(hold)
		}
	})
	type launched struct {
		run *Run
		err error
	}
	got := make(chan launched, 1)
	go func() {
		run, release, err := e.LaunchNamedWith(context.Background(), brakemanCrew(), "Brakeman · briefing br-1", LaunchOpts{Class: ClassBrakeman, Request: "br-1"})
		release()
		got <- launched{run, err}
	}()
	var local *session.Local
	select {
	case local = <-held:
	case <-time.After(30 * time.Second):
		t.Fatal("the turn's member was never launched")
	}
	fp := sessiontest.NewFakeProtocol()
	if err := sessiontest.EnterProtocol(local, fp.Start()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fp.Child().End(0) })
	released = true
	close(hold)
	var l launched
	select {
	case l = <-got:
	case <-time.After(30 * time.Second):
		t.Fatal("the launch never returned")
	}
	if l.err != nil {
		t.Fatal(l.err)
	}
	if local.Info().Crew == nil || local.Info().Crew.Brakeman != nil {
		t.Fatalf("the member's crew reference %+v", local.Info().Crew)
	}
	turn(t, fp, sent(t, fp, 1)[0])
	if skillCall(t, fp, local, "1") {
		t.Fatal("asked in a Brakeman turn's line's turn")
	}
	stopRun(t, e, l.run.ID)
}
