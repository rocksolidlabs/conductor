package session

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// TestWhatAnEntryKeepsLeavesWithItAlone: a request taken, its count and
// its pieces, through every change but its entry's going: answered,
// withdrawn by the program, the chat's child started again, the session
// stopped, and its input part let go alone by the parts' bound. Each
// leaves the count as it was and lets go of nothing of the entry's text
// as drawn.
func TestWhatAnEntryKeepsLeavesWithItAlone(t *testing.T) {
	text := `{"text":"Shelf label amber 4417"}`
	taken := func(t *testing.T, s *Local, f *sessiontest.FakeProtocol, k *handedLog) (TranscriptEntry, int) {
		t.Helper()
		f.Permission(serverAsk("srv-kept", "notes", "Add this?", "add", text))
		e := lastEntry(t, s)
		if e.State != PermissionOpen {
			t.Fatalf("the request: %+v", e)
		}
		n := shownCount(s)
		if n == 0 || k.shownOfSeq(e.Seq) != n {
			t.Fatalf("counted %d, handed on %d", n, k.shownOfSeq(e.Seq))
		}
		return e, n
	}
	unchanged := func(t *testing.T, s *Local, k *handedLog, e TranscriptEntry, n int) {
		t.Helper()
		if c := shownCount(s); c != n {
			t.Fatalf("counted %d, was %d", c, n)
		}
		for _, d := range k.droppedKeys() {
			if d == fmt.Sprint(e.Seq) || strings.HasPrefix(d, pieceKey(e.Seq, PartShown)) {
				t.Fatalf("let go %s", d)
			}
		}
		s.mu.Lock()
		kept := s.transcript.find(e.Seq) != nil
		s.mu.Unlock()
		if !kept {
			t.Fatal("the entry left the transcript")
		}
	}
	t.Run("answered", func(t *testing.T) {
		var k handedLog
		s, _, f := protocolSession(t, k.options(Options{}))
		e, n := taken(t, s, f, &k)
		if err := s.AnswerPermission(context.Background(), operator(t, s), answerOf(e, proto.PermissionDeny)); err != nil {
			t.Fatal(err)
		}
		replyTo(t, f, "srv-kept")
		unchanged(t, s, &k, e, n)
	})
	t.Run("withdrawn", func(t *testing.T) {
		var k handedLog
		s, _, f := protocolSession(t, k.options(Options{}))
		e, n := taken(t, s, f, &k)
		f.PermissionWithdrawn("srv-kept")
		if got := entryOf(t, s, e.Seq); got.State == PermissionOpen {
			t.Fatalf("still open: %+v", got)
		}
		unchanged(t, s, &k, e, n)
	})
	t.Run("the child started again", func(t *testing.T) {
		var k handedLog
		s, _ := newLocalWith(t, k.options(Options{ScrollbackBytes: 4096}))
		s.SetAgentSession(AgentSession{ID: "conv-1", Source: AgentSessionSet})
		f, again := sessiontest.NewFakeProtocol(), sessiontest.NewFakeProtocol()
		f.InterruptErr = ErrNoInterrupt
		if err := s.enterProtocol(context.Background(), f.Start(again)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Stop(context.Background()) })
		f.TurnStarted("")
		e, n := taken(t, s, f, &k)
		if err := s.Interrupt(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
		waitCalls(t, again, "the child started again", func(c []string) bool { return sessiontest.Count(c, "begin") == 1 })
		restarted := false
		for _, en := range allEntries(t, s) {
			restarted = restarted || en.Kind == EntryNotice && en.Code == noticeRestarted
		}
		if !restarted {
			t.Fatal("no notice of the restart")
		}
		unchanged(t, s, &k, e, n)
	})
	t.Run("stopped", func(t *testing.T) {
		var k handedLog
		s, _, f := protocolSession(t, k.options(Options{}))
		e, n := taken(t, s, f, &k)
		if err := s.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
		if !s.Info().Status.Ended() {
			t.Fatalf("the session is %s", s.Info().Status)
		}
		unchanged(t, s, &k, e, n)
	})
	t.Run("its input part let go alone", func(t *testing.T) {
		var k handedLog
		s, _, f := protocolSession(t, k.options(Options{}))
		e, n := taken(t, s, f, &k)
		f.PermissionWithdrawn("srv-kept")
		// Steps' inputs past the parts' bound let the oldest part go, the
		// request's input (no longer held) first.
		big, err := json.Marshal(map[string]string{"command": strings.Repeat("crate ", MaxTranscriptPart/7)})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i*len(big) <= MaxTranscriptParts; i++ {
			f.ToolStarted(ToolStep{Ref: fmt.Sprintf("call-%d", i), Name: "Bash", Input: big})
		}
		if !containsKey(k.droppedKeys(), pieceKey(e.Seq, PartInput)) {
			t.Fatalf("its input part was not let go: %v", k.droppedKeys())
		}
		unchanged(t, s, &k, e, n)
	})
}
