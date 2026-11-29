package session

import (
	"context"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// A people's chat's message sent on to an agent is its author's, passed on
// by Conductor (#1171): its prompt entry carries the author's name, by
// Conductor and marked ByPerson, whoever sent it on; a person's own line,
// typed on their own connection, is theirs alone. In the session's own chat
// and in the run's.

// promptsOf is the chat's prompt entries, oldest first.
func promptsOf(t *testing.T, s *Local) []TranscriptEntry {
	t.Helper()
	es, _ := s.Transcript(0, MaxTranscriptPage)
	var out []TranscriptEntry
	for _, e := range es {
		if e.Kind == EntryPrompt {
			out = append(out, e)
		}
	}
	return out
}

func TestAMessageSentOnInTheSessionsChatIsItsAuthorsThroughConductor(t *testing.T) {
	s, _, f := protocolSession(t, Options{})
	alice, _ := s.AttachWith(AttachOptions{Role: RoleControl, Name: "Alice", Cols: 80, Rows: 24}, newChanSink(false))
	bob, _ := s.AttachWith(AttachOptions{Role: RoleControl, Name: "Bob", Cols: 80, Rows: 24}, newChanSink(false))
	hers, err := s.Chat(alice, proto.ChatPost{Text: "cover the 404 path"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.ChatSend(ctx, bob, proto.ChatSend{Ref: hers.ID}); err != nil {
		t.Fatal(err)
	}
	waitCalls(t, f, "Alice's message written", sends(1))
	f.Accepted(f.Sent()[0].Ref)
	// Bob's own message, sent on by Bob: his own line, on his own connection.
	his, err := s.Chat(bob, proto.ChatPost{Text: "and the 500"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ChatSend(ctx, bob, proto.ChatSend{Ref: his.ID}); err != nil {
		t.Fatal(err)
	}
	ps := promptsOf(t, s)
	if len(ps) != 2 {
		t.Fatalf("prompts %+v", ps)
	}
	if p := ps[0]; p.Text != "cover the 404 path" || p.By != "conductor" || p.ByName != "Alice" || !p.ByPerson {
		t.Fatalf("Alice's message sent on by Bob: %+v", p)
	}
	if p := ps[1]; p.Text != "and the 500" || p.By != "person" || p.ByName != "Bob" || p.ByPerson {
		t.Fatalf("Bob's own: %+v", p)
	}
}

func TestAMessageSentOnInTheRunsChatIsItsAuthorsThroughConductor(t *testing.T) {
	room := NewChatRoom(nil, func(string) bool { return true })
	a, _, _ := protocolSession(t, Options{RunChat: room})
	b, _, fb := protocolSession(t, Options{RunChat: room})
	room.Join(a, "core")
	room.Join(b, "tests")
	alice, _ := a.AttachWith(AttachOptions{Role: RoleControl, Name: "Alice", Cols: 80, Rows: 24}, newChanSink(false))
	bob, _ := a.AttachWith(AttachOptions{Role: RoleControl, Name: "Bob", Cols: 80, Rows: 24}, newChanSink(false))
	hers, err := a.Chat(alice, proto.ChatPost{Scope: proto.ChatScopeRun, Text: "cover the 404 path"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ChatSend(context.Background(), bob, proto.ChatSend{Scope: proto.ChatScopeRun, Ref: hers.ID, To: "tests"}); err != nil {
		t.Fatal(err)
	}
	waitCalls(t, fb, "Alice's message written to tests", sends(1))
	ps := promptsOf(t, b)
	if len(ps) != 1 {
		t.Fatalf("prompts %+v", ps)
	}
	if p := ps[0]; p.Text != "cover the 404 path" || p.By != "conductor" || p.ByName != "Alice" || !p.ByPerson {
		t.Fatalf("Alice's message sent on by Bob to tests: %+v", p)
	}
}
