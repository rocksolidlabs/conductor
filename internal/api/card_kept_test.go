package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// chatWith is a chat on the test server, in the protocol way, in a turn.
func chatWith(t *testing.T) (*testEnv, *session.Local, *sessiontest.FakeProtocol) {
	t.Helper()
	e := syncEnv(t, syncDataDir(t), newFakeSync())
	id := e.createSession("cat")
	l, _ := e.srv.lookupLocal(id)
	p := sessiontest.NewFakeProtocol()
	if err := sessiontest.EnterProtocol(l, p.Start()); err != nil {
		t.Fatal(err)
	}
	p.TurnStarted("")
	return e, l, p
}

// indexedAll waits for the index to hold all that was fed it: folding the
// megabyte a card past a part keeps takes tens of seconds under the race
// detector on a loaded machine, past the shared wait's bound, so this wait
// has a bound of its own, which only bounds a hang. Each check waits on the
// feeds itself (whole, up to its catch-up bound).
func indexedAll(t *testing.T, e *testEnv) {
	t.Helper()
	end := time.Now().Add(3 * time.Minute)
	for !e.srv.outputs.whole(context.Background()) {
		if time.Now().After(end) {
			t.Fatal("the index never held all that was fed it")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A cut between two parts of what a card keeps falls where it falls, and
// the next part begins far enough back that the run a copy matches is
// whole in it however much whitespace it spans: two strings of 32 bytes as
// drawn, each with a mark (a zero-width space, drawn "\u200B", so that
// the input's own bytes hold no such run) and a quotation mark (so that the
// input's canonical line drawn holds none either), around 3,000 spaces, the
// cut 1,500 spaces in, copied off the card (65 bytes as the index folds
// them, one line), are judged output.
func TestARunAcrossACutBetweenPartsIsKeptWhole(t *testing.T) {
	const s1 = "Shelf\u200blabel amber 4417 \"ok\""
	const s2 = "\"ok\" Shelf\u200blabel birch 9921"
	drawn := func(s string) string { return strings.ReplaceAll(s, "\u200b", `\u200B`) }
	if len(drawn(s1)) != 32 || len(drawn(s2)) != 32 {
		t.Fatalf("strings of %d and %d bytes as drawn", len(drawn(s1)), len(drawn(s2)))
	}
	spaces := strings.Repeat(" ", 3000)
	copied := drawn(s1) + spaces + drawn(s2)
	if n := len(foldText([]byte(copied))); n != 65 {
		t.Fatalf("the copy folds to %d bytes", n)
	}
	// The cut, at the first part's end, falls 1,500 spaces into the drawn
	// value: the pad before it is set so.
	at := func(pad int) (session.PermissionRequest, int) {
		r := serverAsk(t, "srv-cut", "Add these?", map[string]any{"a": strings.Repeat("crate ", pad/6) + strings.Repeat("x", pad%6) + "end", "b": s1 + spaces + s2})
		k := sessiontest.RequestKept(r, true)
		for i, key := range k.Keys {
			if strings.HasSuffix(key, "/"+session.PartShown+"/1") {
				return r, bytes.Index(k.Pieces[i], []byte(drawn(s1)))
			}
		}
		t.Fatal("no first part")
		return r, 0
	}
	want := session.MaxTranscriptPart - 1500 - len(drawn(s1))
	_, p := at(240000)
	if p < 0 {
		t.Fatal("the drawn value is not in the first part")
	}
	req, p := at(240000 + want - p)
	if p != want || len(req.Input) > session.MaxTranscriptPart {
		t.Fatalf("the drawn value at %d, not %d; an input of %d bytes", p, want, len(req.Input))
	}
	e, l, f := chatWith(t)
	f.Permission(req)
	entriesWhen(t, l, "the request open", func(es []session.TranscriptEntry) bool {
		return hasEntry(es, func(e session.TranscriptEntry) bool {
			return e.Kind == session.EntryPermission && e.State == session.PermissionOpen && e.Ref == "srv-cut"
		})
	})
	indexedAll(t, e)
	const run = "team-00000001"
	newLedgerRun(t, e.srv.ledger, run, ledger.RunRunning)
	quotedOutput(t, e, run, "g1", copied)
}

// A no-break space is drawn as a mark, on the page and by the session (the
// one table): an engine's copy would turn it into an ordinary space. The
// read's two lines, each with one between "Shelf" and "label", copied off
// the card as drawn (55 bytes, each line matched whole), are judged output.
func TestANoBreakSpaceIsDrawnAsAMark(t *testing.T) {
	const message = "Shelf\u00a0label amber 4417\nShelf\u00a0label birch 9921"
	const copied = `Shelf\u00A0label amber 4417` + "\n" + `Shelf\u00A0label birch 9921`
	shortLines(t, copied)
	e, l, f := chatWith(t)
	f.Permission(serverAsk(t, "srv-nbsp", message, nil))
	entriesWhen(t, l, "the request open", func(es []session.TranscriptEntry) bool {
		return hasEntry(es, func(e session.TranscriptEntry) bool {
			return e.Kind == session.EntryPermission && e.State == session.PermissionOpen && e.Ref == "srv-nbsp"
		})
	})
	indexedAll(t, e)
	const run = "team-00000001"
	newLedgerRun(t, e.srv.ledger, run, ledger.RunRunning)
	quotedOutput(t, e, run, "g1", copied)
}

// A tool step keeps its summary as its row draws it (ToolStepRow.vue,
// markHidden), under its own entry: the read's example, an object of eight
// short strings each with a zero-width space, its summary copied off the
// row as drawn (178 bytes, one line), is judged output. No permission is
// asked for the call: nothing of a request's card keeps it.
func TestAToolStepsSummaryIsKeptAsItsRowDrawsIt(t *testing.T) {
	tags := make([]any, 8)
	for i := range tags {
		tags[i] = fmt.Sprintf("item%02dabcdef\u200b", i)
	}
	input, err := json.Marshal(map[string]any{"tags": tags})
	if err != nil {
		t.Fatal(err)
	}
	copied := strings.ReplaceAll(string(input), "\u200b", `\u200B`)
	if len(copied) != 178 {
		t.Fatalf("the summary is %d bytes as drawn", len(copied))
	}
	e, l, f := chatWith(t)
	f.ToolStarted(session.ToolStep{Ref: "call-tags", Name: "mcp__notes__tag", Input: input})
	entriesWhen(t, l, "the step running", func(es []session.TranscriptEntry) bool {
		return hasEntry(es, func(e session.TranscriptEntry) bool { return e.Kind == session.EntryTool && e.Ref == "call-tags" })
	})
	indexedAll(t, e)
	const run = "team-00000001"
	newLedgerRun(t, e.srv.ledger, run, ledger.RunRunning)
	quotedOutput(t, e, run, "g1", copied)
}

// A tool step's summary is cleaned once, cut on a character's boundary,
// before it is kept and before it is sent: the review's example, two
// steps whose summaries put a two-byte letter across the summary's bound
// (475 spaces, then "Shelf", a zero-width space and "label amber 4417",
// the letter at byte 499). Each entry holds the summary its row draws,
// (TestAStepsSummaryIsWhatTheWireSends: the wire leaves it as it is), and
// the two lines copied off the rows as
// drawn (55 bytes, each line matched whole) are judged output.
func TestAStepsSummaryIsCleanedOnceBeforeItIsKeptAndSent(t *testing.T) {
	rows := []string{"Shelf\u200blabel amber 4417", "Shelf\u200blabel birch 9921"}
	const copied = `Shelf\u200Blabel amber 4417` + "\n" + `Shelf\u200Blabel birch 9921`
	shortLines(t, copied)
	e, l, f := chatWith(t)
	for i, row := range rows {
		summary := strings.Repeat(" ", 475) + row + "\u00e9 and the rest of the line"
		if strings.Index(summary, "\u00e9") != 499 {
			t.Fatalf("the letter begins at byte %d", strings.Index(summary, "\u00e9"))
		}
		f.ToolStarted(session.ToolStep{Ref: fmt.Sprintf("call-shelf-%d", i), Name: "commandExecution", Summary: summary, Input: []byte(`{"command":"ls"}`)})
	}
	es := entriesWhen(t, l, "both steps running", func(es []session.TranscriptEntry) bool {
		n := 0
		for _, en := range es {
			if en.Kind == session.EntryTool && strings.HasPrefix(en.Ref, "call-shelf-") {
				n++
			}
		}
		return n == 2
	})
	for _, en := range es {
		if en.Kind != session.EntryTool || !strings.HasPrefix(en.Ref, "call-shelf-") {
			continue
		}
		if want := rows[en.Ref[len(en.Ref)-1]-'0']; en.Summary != want {
			t.Fatalf("%s keeps %q, want %q", en.Ref, en.Summary, want)
		}
	}
	indexedAll(t, e)
	const run = "team-00000001"
	newLedgerRun(t, e.srv.ledger, run, ledger.RunRunning)
	quotedOutput(t, e, run, "g1", copied)
}

// A command's reason is a row of its card, kept as drawn for the copied-output
// check as the command's is: Codex's request, its input the command, the
// folder and the reason (two lines, a zero-width space in each), bound to
// its step by the command and the folder; the reason copied off the card as
// drawn (55 bytes, each line matched whole) is judged output.
func TestACommandsReasonIsKeptAsItsRowDrawsIt(t *testing.T) {
	const reason = "Shelf\u200blabel amber 4417\nShelf\u200blabel birch 9921"
	const copied = `Shelf\u200Blabel amber 4417` + "\n" + `Shelf\u200Blabel birch 9921`
	shortLines(t, copied)
	step, err := json.Marshal(map[string]string{"command": "ls", "cwd": "/home/ada/code/shop-api"})
	if err != nil {
		t.Fatal(err)
	}
	shown, err := json.Marshal(map[string]string{"command": "ls", "cwd": "/home/ada/code/shop-api", "reason": reason})
	if err != nil {
		t.Fatal(err)
	}
	e, l, f := chatWith(t)
	f.ToolStarted(session.ToolStep{Ref: "call-reason", Name: "commandExecution", Input: step})
	f.Permission(session.PermissionRequest{Ref: "req-reason", Call: "call-reason", Tool: "commandExecution", Input: shown, StepInput: step, Cwd: "/home/ada/code/shop-api"})
	entriesWhen(t, l, "the request open", func(es []session.TranscriptEntry) bool {
		return hasEntry(es, func(e session.TranscriptEntry) bool {
			return e.Kind == session.EntryPermission && e.State == session.PermissionOpen && e.Ref == "req-reason"
		})
	})
	indexedAll(t, e)
	const run = "team-00000001"
	newLedgerRun(t, e.srv.ledger, run, ledger.RunRunning)
	quotedOutput(t, e, run, "g1", copied)
}
