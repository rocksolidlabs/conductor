package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// The budget of what a session's cards keep as drawn is held at the door
// (shownFitsLocked): a request whose text has no room keeps nothing, a
// notice of fixed words in its place, and nothing is dropped for the
// budget; what an entry keeps leaves with it and at no other moment.

// handedLog records what a session hands the copied-output check: the
// pieces by key, what it captured whole, and the keys it let go.
type handedLog struct {
	mu       sync.Mutex
	pieces   map[string]int
	captured [][]byte
	dropped  []string
}

func (k *handedLog) options(o Options) Options {
	k.pieces = map[string]int{}
	o.OnTranscriptPiece = func(_, key string, b []byte) { k.mu.Lock(); k.pieces[key] += len(b); k.mu.Unlock() }
	o.OnCaptured = func(_ string, b []byte) { k.mu.Lock(); k.captured = append(k.captured, bytes.Clone(b)); k.mu.Unlock() }
	o.OnTranscriptDropped = func(_ string, keys []string) { k.mu.Lock(); k.dropped = append(k.dropped, keys...); k.mu.Unlock() }
	return o
}

// deepAtBound is the review's input: a string at depth five of characters
// each drawn as six (a DEL, one byte as JSON), ending in a line break and a
// space, the input exactly at the bound a card reads (MaxTranscriptPart).
func deepAtBound(t *testing.T) []byte {
	t.Helper()
	wrap := func(s string) any {
		return map[string]any{"a": map[string]any{"b": map[string]any{"c": map[string]any{"d": map[string]any{"e": s}}}}}
	}
	empty, _ := json.Marshal(wrap("\n "))
	b, err := json.Marshal(wrap(strings.Repeat("\x7f", MaxTranscriptPart-len(empty)) + "\n "))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != MaxTranscriptPart {
		t.Fatalf("an input of %d bytes", len(b))
	}
	return b
}

// doorOf is what the session counts of the entry seq at its door.
func doorOf(s *Local, seq uint64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if re := s.transcript.find(seq); re != nil {
		return re.shown
	}
	return 0
}

// capturedHolding is how many captures hold b.
func (k *handedLog) capturedHolding(b []byte) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	n := 0
	for _, c := range k.captured {
		if bytes.Contains(c, b) {
			n++
		}
	}
	return n
}

func (k *handedLog) droppedKeys() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.dropped...)
}

// doorCost is what the door counts of the request r, taken or refused, as
// its path keeps it (keptOf): its card part, its head's text, its strings.
func doorCost(r PermissionRequest, taken bool) int { return keptOf(r, taken).Door }

// shownCount is what the session counts kept as drawn.
func shownCount(s *Local) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transcript.shownBytes
}

// notShown is how many notices stand in the place of a request the budget
// had no room for, each in its fixed words.
func notShown(t *testing.T, s *Local) int {
	t.Helper()
	n := 0
	for _, e := range allEntries(t, s) {
		if e.Kind == EntryNotice && e.Code == noticeNotShown {
			if e.Words != ShownFullWords {
				t.Fatalf("the notice says %q", e.Words)
			}
			n++
		}
	}
	return n
}

// refOf is the entry of a request by its ref, or its call for a request to
// the prompt tool.
func refOf(t *testing.T, s *Local, ref string) (TranscriptEntry, bool) {
	t.Helper()
	for _, e := range allEntries(t, s) {
		if e.Kind == EntryPermission && (e.Ref == ref || e.Ref == "" && e.Call == ref) {
			return e, true
		}
	}
	return TranscriptEntry{}, false
}

// TestEveryPathThatKeepsARequestMeetsTheDoor: a session whose budget has no
// room for any card's text (one byte). Every path that would keep a
// request's text, taken or refused, keeps nothing of it: a call's request
// the stream showed (taken), one for a call it did not show (refused), one
// whose input is at the bound a card reads, the same two put
// to the prompt tool, and a tool server's request taken. Each leaves the
// notice in its place, no entry of its own and nothing handed on as drawn,
// the agent told the notice's words; nothing is counted, and no entry
// leaves the transcript. (A tool server's request refused, and a call's
// refused past the requests open: TestAToolServersRefusalMeetsTheDoor,
// TestTheBudgetIsHeldAtTheDoor.)
func TestEveryPathThatKeepsARequestMeetsTheDoor(t *testing.T) {
	var k handedLog
	s, _, f := protocolSession(t, k.options(Options{MaxShownKept: 1}))
	f.TurnStarted("")
	cmd := []byte(bash("ls ~/code/shop-api"))
	deep := deepAtBound(t)
	f.ToolStarted(ToolStep{Ref: "call-shown", Name: "Bash", Input: cmd})
	f.ToolStarted(ToolStep{Ref: "call-asked", Name: "Bash", Input: cmd})
	f.ToolStarted(ToolStep{Ref: "call-deep", Name: "Bash", Input: deep})
	f.Permission(PermissionRequest{Ref: "req-taken", Call: "call-shown", Tool: "Bash", Input: cmd})
	f.Permission(PermissionRequest{Ref: "req-not-a-call", Call: "call-never", Tool: "Bash", Input: cmd})
	f.Permission(PermissionRequest{Ref: "req-too-large", Call: "call-deep", Tool: "Bash", Input: deep})
	f.Permission(serverAsk("srv-taken", "notes", "Add this?", "add", `{"text":"Shelf label amber 4417"}`))
	told := map[string]string{}
	for _, ref := range []string{"req-taken", "req-not-a-call", "req-too-large", "srv-taken"} {
		told[ref] = replyTo(t, f, ref).Message
	}
	told["asked"] = ask(s, "call-asked", "Bash", string(cmd)).returned(t).Message
	told["asked-deep"] = ask(s, "call-deep", "Bash", string(deep)).returned(t).Message
	for path, words := range told {
		if words != ShownFullWords {
			t.Errorf("%s: told %q", path, words)
		}
	}
	for _, ref := range []string{"req-taken", "req-not-a-call", "req-too-large", "srv-taken", "call-asked", "call-deep"} {
		if e, ok := refOf(t, s, ref); ok {
			t.Errorf("%s has an entry: %+v", ref, e)
		}
	}
	if n := notShown(t, s); n != len(told) {
		t.Fatalf("%d notices for %d requests", n, len(told))
	}
	k.mu.Lock()
	for key := range k.pieces {
		if strings.HasSuffix(key, "/"+PartShown) {
			t.Errorf("handed on as drawn: %s", key)
		}
	}
	k.mu.Unlock()
	// The inputs reached the check only as their steps' own.
	if n := k.capturedHolding([]byte(`ls ~/code/shop-api`)); n != 2 {
		t.Fatalf("the command was captured %d times", n)
	}
	if n := k.capturedHolding([]byte("Shelf label amber 4417")); n != 0 {
		t.Fatalf("the tool server's request was captured %d times", n)
	}
	if c := shownCount(s); c != 0 {
		t.Fatalf("counted %d bytes", c)
	}
	if d := k.droppedKeys(); len(d) != 0 {
		t.Fatalf("let go %v", d)
	}
}

// TestAToolServersRefusalMeetsTheDoor: a budget that holds the tool
// servers' requests open at their bound (MaxServerRequests) and no more.
// The next is refused for that bound: its refusal, which would keep its
// server's name and message as drawn, keeps nothing of it, the notice in
// its place, the agent told the notice's words.
func TestAToolServersRefusalMeetsTheDoor(t *testing.T) {
	card := func(i int) PermissionRequest {
		return serverAsk(fmt.Sprintf("srv-%d", i), "notes", "Add this?", "add", `{"text":"Shelf label amber 4417"}`)
	}
	one := doorCost(card(0), true)
	var k handedLog
	s, _, f := protocolSession(t, k.options(Options{MaxShownKept: MaxServerRequests * one}))
	f.TurnStarted("")
	for i := range MaxServerRequests {
		f.Permission(card(i))
		if e := lastEntry(t, s); e.State != PermissionOpen {
			t.Fatalf("request %d: %+v", i, e)
		}
	}
	next := card(MaxServerRequests)
	if doorCost(next, false) == 0 {
		t.Fatal("the refusal would keep nothing as drawn")
	}
	f.Permission(next)
	if v := replyTo(t, f, next.Ref); v.Message != ShownFullWords {
		t.Fatalf("told %q", v.Message)
	}
	if e, ok := refOf(t, s, next.Ref); ok {
		t.Fatalf("it has an entry: %+v", e)
	}
	if n := notShown(t, s); n != 1 {
		t.Fatalf("%d notices", n)
	}
	if c := shownCount(s); c != MaxServerRequests*one {
		t.Fatalf("counted %d bytes, want %d", c, MaxServerRequests*one)
	}
}

// TestARefusalForTheBudgetMovesTheTranscriptOn: a budget that holds three
// cards, filled by three tool servers' requests each withdrawn, none open,
// and nothing else in the transcript. Every request after them is refused
// at the door, its notice in its place, the agent told; the notices move
// the transcript's own bound on, until the first card's entry leaves by it
// (named to the hooks, its count given back), and the next request is
// taken, open, its card whole.
func TestARefusalForTheBudgetMovesTheTranscriptOn(t *testing.T) {
	card := func(i int) PermissionRequest {
		return serverAsk(fmt.Sprintf("srv-%04d", i), "notes", "Add this?", "add", fmt.Sprintf(`{"text":"Shelf label amber %04d"}`, i))
	}
	size := func(r PermissionRequest) int {
		if k := keptOf(r, true); !containsKey(k.Keys, pieceKey(1, PartCard)) {
			t.Fatal("a card does not fit its bound")
		}
		return doorCost(r, true)
	}
	one := size(card(0))
	var k handedLog
	s, _, f := protocolSession(t, k.options(Options{MaxShownKept: 3 * one}))
	seqs := map[int]uint64{}
	for i := range 3 {
		f.Permission(card(i))
		e := lastEntry(t, s)
		if e.State != PermissionOpen || size(card(i)) != one {
			t.Fatalf("card %d: %+v", i, e)
		}
		seqs[i] = e.Seq
		f.PermissionWithdrawn(card(i).Ref)
	}
	if e := entryOf(t, s, seqs[2]); e.State == PermissionOpen {
		t.Fatalf("the third card is still open: %+v", e)
	}
	if c := shownCount(s); c != 3*one {
		t.Fatalf("counted %d bytes, want %d", c, 3*one)
	}
	i := 3
	for ; ; i++ {
		if i > MaxTranscriptEntries+10 {
			t.Fatal("the first card never left the transcript")
		}
		f.Permission(card(i))
		if v := replyTo(t, f, card(i).Ref); v.Message != ShownFullWords {
			t.Fatalf("request %d: told %q", i, v.Message)
		}
		if e := lastEntry(t, s); e.Kind != EntryNotice || e.Code != noticeNotShown {
			t.Fatalf("request %d left %+v", i, e)
		}
		s.mu.Lock()
		gone := s.transcript.find(seqs[0]) == nil
		s.mu.Unlock()
		if gone {
			break
		}
	}
	if c := shownCount(s); c != 2*one {
		t.Fatalf("counted %d bytes after the first card left, want %d", c, 2*one)
	}
	if d := k.droppedKeys(); !containsKey(d, fmt.Sprint(seqs[0])) {
		t.Fatalf("the first card was not named to the hooks: %v", d)
	}
	f.Permission(card(i + 1))
	e := lastEntry(t, s)
	if e.Kind != EntryPermission || e.State != PermissionOpen || e.Ref != card(i+1).Ref {
		t.Fatalf("the request after the room came back: %+v", e)
	}
	if n := doorOf(s, e.Seq); n != one {
		t.Fatalf("its card handed on %d bytes as drawn, want %d", n, one)
	}
}

func containsKey(keys []string, k string) bool {
	for _, d := range keys {
		if d == k {
			return true
		}
	}
	return false
}
