package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A permission request's head, card and strings as the copied-output check
// keeps them, through the session's real admission and the server's feed:
// each test names the source that confirmed the copy, read off the index's
// seam (confirmed), so that no other source can make it pass.

// cardChat is a chat on the test server in a turn, with its session's id.
func cardChat(t *testing.T) (*testEnv, string, *session.Local, *sessiontest.FakeProtocol) {
	t.Helper()
	e := syncEnv(t, syncDataDir(t), newFakeSync())
	id := e.createSession("cat")
	l, _ := e.srv.lookupLocal(id)
	p := sessiontest.NewFakeProtocol()
	if err := sessiontest.EnterProtocol(l, p.Start()); err != nil {
		t.Fatal(err)
	}
	p.TurnStarted("")
	return e, id, l, p
}

// confirming is whether copied is judged output, and every source the
// index confirmed a hit of it in.
func confirming(t *testing.T, e *testEnv, copied string) (bool, map[string]bool) {
	t.Helper()
	indexedAll(t, e)
	var mu sync.Mutex
	got := map[string]bool{}
	x := e.srv.outputs
	x.mu.Lock()
	x.confirmed = func(src string) { mu.Lock(); got[src] = true; mu.Unlock() }
	x.mu.Unlock()
	defer func() {
		x.mu.Lock()
		x.confirmed = nil
		x.mu.Unlock()
	}()
	q, err := x.quotes(copied)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	return q, got
}

// judgedFrom fails the test unless copied is judged output with the
// source of the entry seq of the session id under part among the sources
// that confirmed it.
func judgedFrom(t *testing.T, e *testEnv, id string, seq uint64, part, copied string) map[string]bool {
	t.Helper()
	q, got := confirming(t, e, copied)
	if src := transcriptSource(id, fmt.Sprintf("%d/%s", seq, part)); !q || !got[src] {
		t.Fatalf("%q: output %v, confirmed in %v, not in %s", copied, q, got, src)
	}
	return got
}

// cardRequestOf is the permission entry whose ref is ref, once it is in state.
func cardRequestOf(t *testing.T, l *session.Local, ref, state string) session.TranscriptEntry {
	t.Helper()
	var found session.TranscriptEntry
	entriesWhen(t, l, "the request "+ref+" "+state, func(es []session.TranscriptEntry) bool {
		for _, en := range es {
			if en.Kind == session.EntryPermission && en.Ref == ref && en.State == state {
				found = en
				return true
			}
		}
		return false
	})
	return found
}

// callAsk is a Bash call's request in the stream, announced first unless
// unannounced (then refused: a call this session is not making).
func callAsk(t *testing.T, f *sessiontest.FakeProtocol, ref, tool string, input map[string]string, cwd string, announced bool) {
	t.Helper()
	b, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if announced {
		f.ToolStarted(session.ToolStep{Ref: "call-" + ref, Name: tool, Input: b})
	}
	f.Permission(session.PermissionRequest{Ref: ref, Call: "call-" + ref, Tool: tool, Input: b, Cwd: cwd})
}

// A head's last line and a card's last line are each a whole line of their
// sources: the command line of a refused request's head (it has no card)
// and the last value of a taken request's card, two lines of 27 bytes with
// a zero-width space each, copied as drawn, are judged output, the head's
// in its head and the card's in its card.
func TestAHeadsAndACardsLastLinesAreWholeLines(t *testing.T) {
	const copied = `Shelf\u200Blabel amber 4417` + "\n" + `Shelf\u200Blabel birch 9921`
	shortLines(t, copied)
	e, id, l, f := cardChat(t)
	callAsk(t, f, "req-refused", "Bash", map[string]string{"command": "Shelf\u200blabel amber 4417"}, "", false)
	refused := cardRequestOf(t, l, "req-refused", session.PermissionDenied)
	callAsk(t, f, "req-taken", "Bash", map[string]string{"command": "ls", "description": "Shelf\u200blabel birch 9921"}, "", true)
	taken := cardRequestOf(t, l, "req-taken", session.PermissionOpen)
	got := judgedFrom(t, e, id, refused.Seq, session.PartHead, copied)
	if src := transcriptSource(id, fmt.Sprintf("%d/%s", taken.Seq, session.PartCard)); !got[src] {
		t.Fatalf("confirmed in %v, not in %s", got, src)
	}
}

// A card's text is kept whole to its own bound: a run of 64 bytes that
// begins past 256 KiB of a card's text (a description after a command of
// 240,000 bytes, drawn twice: its line and its row) is judged output from
// the card.
func TestARunPast256KiBOfACardIsFoundInIt(t *testing.T) {
	const tail = "the shelf label amber 4417 ends this description, and so does birch"
	e, id, l, f := cardChat(t)
	callAsk(t, f, "req-long", "Bash", map[string]string{"command": strings.Repeat("echo step ", 24000), "description": tail}, "", true)
	taken := cardRequestOf(t, l, "req-long", session.PermissionOpen)
	judgedFrom(t, e, id, taken.Seq, session.PartCard, tail)
}

// A copy of a card as the page writes it, its leaves one to a line, is
// judged output from the card: the review's eight short strings with
// their places, two short lines with a zero-width space each, and a tool
// server's message of two lines with a no-break space in each.
func TestACopyOfACardAsThePageWritesItIsFoundInIt(t *testing.T) {
	e, id, l, f := cardChat(t)
	tags := make([]any, 8)
	var places []string
	for i := range tags {
		tags[i] = fmt.Sprintf("item%02dabcdef\u200b", i)
		places = append(places, fmt.Sprintf("%d of 8", i+1), fmt.Sprintf(`item%02dabcdef\u200B`, i))
	}
	b, err := json.Marshal(map[string]any{"tags": tags})
	if err != nil {
		t.Fatal(err)
	}
	f.ToolStarted(session.ToolStep{Ref: "call-tags", Name: "mcp__notes__tag", Input: b})
	f.Permission(session.PermissionRequest{Ref: "req-tags", Call: "call-tags", Tool: "mcp__notes__tag", Input: b})
	tagged := cardRequestOf(t, l, "req-tags", session.PermissionOpen)
	callAsk(t, f, "req-reason", "commandExecution", map[string]string{"command": "ls", "reason": "Shelf\u200blabel amber 4417\nShelf\u200blabel birch 9921"}, "", true)
	reason := cardRequestOf(t, l, "req-reason", session.PermissionOpen)
	f.Permission(serverAsk(t, "srv-nbsp", "Shelf\u00a0label amber 4417\nShelf\u00a0label birch 9921", nil))
	nbsp := cardRequestOf(t, l, "srv-nbsp", session.PermissionOpen)
	judgedFrom(t, e, id, tagged.Seq, session.PartCard, "tags\n"+strings.Join(places, "\n"))
	judgedFrom(t, e, id, reason.Seq, session.PartCard, `Shelf\u200Blabel amber 4417`+"\n"+`Shelf\u200Blabel birch 9921`)
	judgedFrom(t, e, id, nbsp.Seq, session.PartCard, `Shelf\u00A0label amber 4417`+"\n"+`Shelf\u00A0label birch 9921`)
}

// What <seq>/strings keeps, as received: a string a leaf draws otherwise
// (a tab in it) is found there as received; one a leaf holds whole as one
// plain piece is left out of it and found in the card; the tool as
// announced and the folder as received, each drawn otherwise, are found
// there.
func TestTheStringsAsReceivedAreFoundWhereTheCardDrawsThemOtherwise(t *testing.T) {
	const tabbed = "the shelf\tlabel amber 4417 is on the north wall, beside birch 9921 and oak"
	const plain = "a quiet shelf of maple 2210 stands by the south door, under the elm 7731"
	const tool = "mcp__shelf\u200blabel_amber_4417"
	const folder = "/srv/shelf\tlabel amber 4417"
	e, id, l, f := cardChat(t)
	callAsk(t, f, "req-strings", tool, map[string]string{"command": "ls", "note": tabbed, "other": plain}, folder, true)
	taken := cardRequestOf(t, l, "req-strings", session.PermissionOpen)
	strs := transcriptSource(id, fmt.Sprintf("%d/%s", taken.Seq, session.PartStrings))
	judgedFrom(t, e, id, taken.Seq, session.PartStrings, tabbed)
	if got := judgedFrom(t, e, id, taken.Seq, session.PartCard, plain); got[strs] {
		t.Fatalf("a string a leaf holds whole is kept in %s", strs)
	}
	judgedFrom(t, e, id, taken.Seq, session.PartStrings, tool+"\n"+folder)
}

// A request's strings are kept whole to their own bound: a quote that
// begins past byte 262,144 of them (the folder as received, then a note of
// 262,000 bytes with a tab in it) is found in them.
func TestAQuotePast256KiBOfARequestsStringsIsFoundInThem(t *testing.T) {
	const tail = "and the shelf label amber 4417 ends this note, beside birch 9921 and oak"
	folder := "/srv/" + strings.Repeat("shelf\t", 160)
	note := "a\t" + strings.Repeat("x", 262000-2-len(tail)) + tail
	e, id, l, f := cardChat(t)
	input := map[string]string{"note": note}
	b, _ := json.Marshal(input)
	// The records: the folder and its line feed, then the note (the tool
	// and the note's name each held whole by a leaf of the card).
	if at := len(folder) + 1 + len(note) - len(tail); len(b) > session.MaxTranscriptPart || at <= session.MaxTranscriptPart {
		t.Fatalf("an input of %d bytes, the quote at %d", len(b), at)
	}
	callAsk(t, f, "req-many", "Bash", input, folder, true)
	taken := cardRequestOf(t, l, "req-many", session.PermissionOpen)
	judgedFrom(t, e, id, taken.Seq, session.PartStrings, tail)
}

// The index holds a card's text whole, to the card's own bound, and a
// request's strings to theirs: a run at the start of a card's text of
// 700,000 bytes, and of strings as long, is found in each, where a piece
// of any other part keeps its last 256 KiB alone.
func TestTheIndexHoldsACardsTextAndItsStringsWhole(t *testing.T) {
	const head = "the shelf label amber 4417 begins this text, beside birch 9921 and oak"
	e, id, _, _ := cardChat(t)
	text := []byte(head + strings.Repeat(" filler", 100000))
	for _, part := range []string{session.PartCard, session.PartStrings} {
		e.srv.transcriptPiece(id, "90/"+part, text)
		judgedFrom(t, e, id, 90, part, head)
	}
	e.srv.transcriptPiece(id, "91/output", text)
	if q, got := confirming(t, e, head); got[transcriptSource(id, "91/output")] {
		t.Fatalf("output %v, the start of an output past its bound kept: %v", q, got)
	}
}
