package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A broadcast's line to a member that runs as a chat (#1171): the chat
// queues it at once, so the broadcast judges it by how it ended, within its
// bound. Taken by the agent, it was sent; a write that failed after the
// queue is the member skipped as not running; a line still on its way at the
// bound is unconfirmed, neither sent nor skipped; a member whose turn is
// under way is skipped for its turn, and one that asks, for its question.

// chatMember is a run of one member, `lead`, whose session is a chat with a
// fake driver.
func chatMember(t *testing.T, e *testEnv) (crew.Run, *session.Local, *sessiontest.FakeProtocol) {
	t.Helper()
	id, l, f := chatSession(t, e)
	return crew.Run{ID: "run-chat", Members: []crew.MemberState{{Name: "lead", Status: crew.MemberRunning, SessionID: id}}}, l, f
}

// bounded is the broadcast's bound in a test: it only bounds a hang.
func bounded(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestBroadcastToAChatIsSentOnlyOnceItsAgentTookTheLine(t *testing.T) {
	e := newTestEnv(t, nil)
	run, _, f := chatMember(t, e)
	got := make(chan string, 1)
	go func() { got <- e.srv.broadcastTo(bounded(t), run, "lead", "run the suite", "jd") }()
	until(t, "the line written to the agent", func() bool { return len(f.Sent()) == 1 })
	f.Accepted(f.Sent()[0].Ref)
	if r := <-got; r != "" {
		t.Fatalf("a line the agent took: %q", r)
	}
}

func TestBroadcastToAChatWhoseWriteFailsAfterTheQueueSkipsItAsNotRunning(t *testing.T) {
	e := newTestEnv(t, nil)
	run, _, f := chatMember(t, e)
	f.SendErr = errors.New("write |1: broken pipe")
	if r := e.srv.broadcastTo(bounded(t), run, "lead", "run the suite", "jd"); r != skipNotRunning {
		t.Fatalf("a write that failed: %q", r)
	}
	if n := len(f.Sent()); n != 1 {
		t.Fatalf("written %d times", n)
	}
}

func TestBroadcastToAChatStillOnItsWayAtTheBoundIsUnconfirmed(t *testing.T) {
	e := newTestEnv(t, nil)
	run, _, f := chatMember(t, e)
	gate, at := make(chan struct{}), make(chan struct{})
	f.BeforeSend = func(session.Message) {
		close(at)
		<-gate
	}
	t.Cleanup(func() { close(gate) })
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan string, 1)
	go func() { got <- e.srv.broadcastTo(ctx, run, "lead", "run the suite", "jd") }()
	// The bound passes while the write is held: the line is on its way.
	<-at
	cancel()
	if r := <-got; r != unconfirmed {
		t.Fatalf("a line on its way at the bound: %q", r)
	}
}

func TestBroadcastToAChatInATurnSkipsItForItsTurnAndAskingForItsQuestion(t *testing.T) {
	e := newTestEnv(t, nil)
	run, _, f := chatMember(t, e)
	f.TurnStarted("")
	if r := e.srv.broadcastTo(bounded(t), run, "lead", "run the suite", "jd"); r != skipInTurn {
		t.Fatalf("a chat in a turn: %q", r)
	}
	if n := len(f.Sent()); n != 0 {
		t.Fatalf("written %d times into a turn", n)
	}

	run2, l2, f2 := chatMember(t, e)
	if _, err := l2.TryAskID("Ship it?", session.SourceAPI, session.KindPrompt, nil); err != nil {
		t.Fatal(err)
	}
	if r := e.srv.broadcastTo(bounded(t), run2, "lead", "run the suite", "jd"); r != skipNeedsInput {
		t.Fatalf("a chat that asks: %q", r)
	}
	if n := len(f2.Sent()); n != 0 {
		t.Fatalf("written %d times into a question", n)
	}
}

// A person's words through a provider's submission and through the message
// bar, whose name is only format characters, are signed by a guest's name
// with byPerson, never with no name (#1171).
func TestAPersonsLineWithAFormatOnlyNameIsAGuestsThroughAProviderAndTheBar(t *testing.T) {
	e := newTestEnv(t, nil)
	id, l, f := chatSession(t, e)
	if _, err, _ := e.srv.submitTo(context.Background(), l, ext.SubmitRequest{Session: id, Text: "go on", By: ext.Principal{Subject: "u-1", Name: "\u00ad\u202e\u2066"}}, nil); err != nil {
		t.Fatal(err)
	}
	until(t, "the provider's line written", func() bool { return len(f.Sent()) == 1 })
	f.Accepted(f.Sent()[0].Ref)
	// Its turn ends: the chat takes the next line.
	f.TurnStarted("")
	f.TurnEnded("done", session.Usage{})
	run := crew.Run{ID: "run-chat", Members: []crew.MemberState{{Name: "lead", Status: crew.MemberRunning, SessionID: id}}}
	got := make(chan string, 1)
	go func() { got <- e.srv.broadcastTo(bounded(t), run, "lead", "and the notes", "\u00ad\u202e\u2066") }()
	until(t, "the bar's line written", func() bool { return len(f.Sent()) == 2 })
	f.Accepted(f.Sent()[1].Ref)
	if r := <-got; r != "" {
		t.Fatalf("the bar's line: %q", r)
	}
	es, _ := l.Transcript(0, session.MaxTranscriptPage)
	var n int
	for _, en := range es {
		if en.Kind != session.EntryPrompt {
			continue
		}
		n++
		if en.By != "conductor" || en.ByName != session.GuestName || !en.ByPerson {
			t.Fatalf("a person's line with a format-only name: %+v", en)
		}
	}
	if n != 2 {
		t.Fatalf("%d prompts", n)
	}
}
