package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// What a session keeps as drawn is held to its budget through the hooks
// and the index: a session whose budget holds about four cards keeps an
// open request's card and its newest closed ones; the oldest closed cards
// go whole, and their lines, copied off them, are no longer output, while
// the open card's and the newest card's still are.
func TestTheOldestShownCardsLeaveTheIndexPastTheBudget(t *testing.T) {
	e := syncEnv(t, syncDataDir(t), newFakeSync())
	ctx := context.Background()
	const card = 20 << 10
	proc := sessiontest.NewFakeProc()
	l := session.NewLocal(session.Info{ID: session.NewID(), Name: "cards", Kind: session.KindServer, Cwd: t.TempDir(), Cols: 80, Rows: 24}, proc, session.Options{
		ScrollbackBytes: 4096, OnTranscriptPiece: e.srv.transcriptPiece, OnTranscriptDropped: e.srv.transcriptDropped, MaxShownKept: 3 * card,
	})
	t.Cleanup(func() {
		_ = l.Stop(ctx)
		proc.End(0)
	})
	f := sessiontest.NewFakeProtocol()
	if err := sessiontest.EnterProtocol(l, f.Start()); err != nil {
		t.Fatal(err)
	}
	lines := func(i int) string {
		return fmt.Sprintf("Shelf label amber %04d\nShelf label birch %04d", 4400+i, 9900+i)
	}
	input := func(i int) []byte {
		b, err := json.Marshal(map[string]any{"note": lines(i), "pad": strings.Repeat("crate ", card/24)})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for i := range 8 {
		shortLines(t, lines(i))
	}
	f.TurnStarted("")
	// The oldest card is an open request's: held.
	f.ToolStarted(session.ToolStep{Ref: "call-open", Name: "mcp__notes__add", Input: input(0)})
	f.Permission(session.PermissionRequest{Ref: "req-open", Call: "call-open", Tool: "mcp__notes__add", Input: input(0)})
	// Then closed ones: refused (no call the stream showed), each card
	// drawing its input.
	for i := 1; i < 8; i++ {
		f.Permission(session.PermissionRequest{Ref: fmt.Sprintf("req-%d", i), Call: fmt.Sprintf("call-%d", i), Tool: "mcp__notes__add", Input: input(i)})
	}
	es, err := l.Transcript(0, session.MaxTranscriptPage)
	if err != nil {
		t.Fatal(err)
	}
	kept := map[string]session.TranscriptEntry{}
	for _, en := range es {
		if en.Kind == session.EntryPermission {
			kept[en.Ref] = en
		}
	}
	if en, ok := kept["req-open"]; !ok || en.State != session.PermissionOpen {
		t.Fatalf("the open request: %+v", en)
	}
	if _, ok := kept["req-1"]; ok {
		t.Fatal("the oldest closed card is still in the transcript")
	}
	if _, ok := kept["req-7"]; !ok {
		t.Fatal("the newest closed card left the transcript")
	}
	waitUntil(t, "the index whole", func() bool { return e.srv.outputs.whole(ctx) })
	quoted := func(text string) bool {
		t.Helper()
		q, err := e.srv.outputs.quotes(text)
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	if quoted(lines(1)) {
		t.Fatal("the dropped card's lines are still output")
	}
	if !quoted(lines(0)) || !quoted(lines(7)) {
		t.Fatalf("the open card's lines output %v, the newest card's %v", quoted(lines(0)), quoted(lines(7)))
	}
}
