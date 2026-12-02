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

// What a session keeps as drawn is held to its budget at the door, through
// the hooks and the index: a session whose budget holds three cards keeps
// an open request's card and the first two closed ones whole, in the
// transcript and in the index, their lines output; the later cards are
// not shown, a notice in each one's place, and their lines are not
// output. No card leaves the transcript or the index for the budget.
func TestACardPastTheBudgetIsNotShownAndNoCardLeavesForIt(t *testing.T) {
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
	notices := 0
	for _, en := range es {
		switch {
		case en.Kind == session.EntryPermission:
			kept[en.Ref] = en
		case en.Kind == session.EntryNotice && en.Words == session.ShownFullWords:
			notices++
		}
	}
	if en, ok := kept["req-open"]; !ok || en.State != session.PermissionOpen {
		t.Fatalf("the open request: %+v", en)
	}
	for i := 1; i < 8; i++ {
		if _, ok := kept[fmt.Sprintf("req-%d", i)]; ok != (i < 3) {
			t.Fatalf("card %d in the transcript: %v", i, ok)
		}
	}
	if notices != 5 {
		t.Fatalf("%d notices", notices)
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
	for i := range 8 {
		if quoted(lines(i)) != (i < 3) {
			t.Fatalf("card %d's lines output: %v", i, quoted(lines(i)))
		}
	}
}
