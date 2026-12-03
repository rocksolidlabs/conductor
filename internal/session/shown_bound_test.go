package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
)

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

// What an entry keeps as drawn is built through a writer that stops at
// MaxShownText: the review's input passes it, and the writer holds nothing
// past the bound nor room for more, its walk refused (fits false).
func TestTheKeptTextIsBuiltUnderItsBound(t *testing.T) {
	input := deepAtBound(t)
	var v any
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	var w shownWriter
	w.keptValue(v, 0, true)
	if !w.over || len(w.b) > MaxShownText || cap(w.b) > MaxShownText {
		t.Fatalf("over %v, %d bytes written, room for %d", w.over, len(w.b), cap(w.b))
	}
	if parts, fits := shownOf(TranscriptEntry{Tool: "Bash"}, input); fits || parts != nil {
		t.Fatalf("the review's input kept %d parts", len(parts))
	}
}

// The worst ordinary inputs at the bound a card reads are shown: a file's
// text of code (tabs, lines ending in spaces, line feeds), a command of
// words and a file change's diff, each kept within MaxShownText, its parts
// counted.
func TestTheWorstOrdinaryInputIsShown(t *testing.T) {
	var code strings.Builder
	for i := 0; code.Len() < MaxTranscriptPart; i++ {
		code.WriteString("\tif crate.Shelf(")
		code.WriteString(strings.Repeat("amber", i%4))
		code.WriteString(") {  \n\t\treturn nil\n\t}\n")
	}
	fill := func(wrap func(string) any, s string) []byte {
		empty, _ := json.Marshal(wrap(""))
		for len(s) > 0 {
			b, _ := json.Marshal(wrap(s))
			if len(b) <= MaxTranscriptPart {
				if len(b) < MaxTranscriptPart-64 {
					t.Fatalf("an input of %d bytes", len(b))
				}
				return b
			}
			s = s[:len(s)-max(1, (len(b)-MaxTranscriptPart)/2)]
		}
		t.Fatalf("nothing fits beside %d bytes", len(empty))
		return nil
	}
	words := strings.Repeat("git log --oneline shop-api ", MaxTranscriptPart/20)
	diff := strings.ReplaceAll(code.String(), "\n", "\n+")
	most := 0
	for name, c := range map[string]struct {
		e     TranscriptEntry
		input []byte
	}{
		"a file's code": {TranscriptEntry{Tool: "Write", Cwd: "/home/ada/code/shop-api"}, fill(func(s string) any {
			return map[string]any{"file_path": "/home/ada/code/shop-api/shelf.go", "content": s}
		}, code.String())},
		"a command": {TranscriptEntry{Tool: "Bash"}, fill(func(s string) any { return map[string]any{"command": s} }, words)},
		"a diff": {TranscriptEntry{Tool: "fileChange"}, fill(func(s string) any {
			return map[string]any{"changes": []any{map[string]any{"path": "/home/ada/code/shop-api/shelf.go", "kind": map[string]any{"type": "update"}, "diff": s}}}
		}, diff)},
	} {
		parts, fits := shownOf(c.e, c.input)
		if !fits {
			t.Fatalf("%s (%d bytes): not shown", name, len(c.input))
		}
		n := shownSize(parts)
		most = max(most, n)
		t.Logf("%s: an input of %d bytes keeps %d bytes in %d parts", name, len(c.input), n, len(parts))
	}
	if most > MaxShownText {
		t.Fatalf("kept %d bytes", most)
	}
}

// A request whose text as drawn would pass MaxShownText is not shown: the
// review's input, as a call's request and as a tool server's, is refused
// before its entry is published, in the words a request whose input passes
// the bound a card reads is refused with, the agent told so; and nothing of
// its input is handed on as drawn.
func TestARequestPastTheKeptBoundIsRefused(t *testing.T) {
	var mu sync.Mutex
	pieces := map[string][]byte{}
	s, _, f := protocolSession(t, Options{OnTranscriptPiece: func(_, key string, b []byte) {
		mu.Lock()
		pieces[key] = append(pieces[key], b...)
		mu.Unlock()
	}})
	input := deepAtBound(t)
	f.TurnStarted("")
	f.ToolStarted(ToolStep{Ref: "call-deep", Name: "Bash", Input: input})
	f.Permission(PermissionRequest{Ref: "req-deep", Call: "call-deep", Tool: "Bash", Input: input})
	server, err := json.Marshal(map[string]any{"server": "notes", "message": "Add these?", "tool": "add", "arguments": map[string]any{"a": map[string]any{"b": map[string]any{"c": map[string]any{"d": strings.Repeat("\x7f", MaxTranscriptPart-128) + "\n "}}}}})
	if err != nil {
		t.Fatal(err)
	}
	canon, ok := StrictCanonical(server)
	if !ok || len(canon) > MaxTranscriptPart {
		t.Fatalf("a server's input of %d bytes", len(canon))
	}
	f.Permission(PermissionRequest{Ref: "srv-deep", Kind: PermissionServer, Tool: "add", Input: canon, Server: "notes", Message: "Add these?"})
	// And put to the prompt tool, for a call the stream showed.
	f.ToolStarted(ToolStep{Ref: "call-asked", Name: "Bash", Input: input})
	if v := ask(s, "call-asked", "Bash", string(input)).returned(t); v.Allow || v.Message != TooLargeWords {
		t.Fatalf("the prompt tool's request was answered %+v", v)
	}
	words := map[string]string{"req-deep": TooLargeWords, "srv-deep": ServerNotShownWords, "call-asked": TooLargeWords}
	for _, e := range allEntries(t, s) {
		if e.Kind != EntryPermission {
			continue
		}
		ref := e.Ref
		if ref == "" {
			ref = e.Call
		}
		want, ok := words[ref]
		if !ok || e.State != PermissionDenied || e.Why != want {
			t.Fatalf("the entry of %s: %s, %q", e.Ref, e.State, e.Why)
		}
		delete(words, ref)
		mu.Lock()
		for key, b := range pieces {
			if strings.HasPrefix(key, pieceKey(e.Seq, PartShown)) && (len(b) > 1<<10 || bytes.Contains(b, []byte(`\u007F`)) || bytes.Contains(b, []byte("\x7f"))) {
				t.Errorf("%s keeps %d bytes under %s, its input among them", e.Ref, len(b), key)
			}
		}
		mu.Unlock()
	}
	if len(words) != 0 {
		t.Fatalf("no entry for %v", words)
	}
	told := map[string]string{}
	for _, r := range f.Replies() {
		told[r.Ref] = r.Verdict.Message
	}
	if told["req-deep"] != TooLargeWords || told["srv-deep"] != ServerNotShownWords {
		t.Fatalf("the agent was told %v", told)
	}
}

// largestKept is an input of a call of tool whose texts are the largest a
// request taken keeps (its card as near MaxCardBytes as one more of its
// characters comes), what a request of it taken counts at the door, and
// what one refused for the requests open counts: a string of characters
// each drawn as six, its lines ending in a space.
func largestKept(t *testing.T, tool string) ([]byte, int, int) {
	t.Helper()
	in := func(n int) PermissionRequest {
		b, err := json.Marshal(map[string]any{"a": strings.Repeat("\x7f", n) + "\n "})
		if err != nil {
			t.Fatal(err)
		}
		return PermissionRequest{Ref: "req", Call: "call", Tool: tool, Input: b}
	}
	taken := func(n int) bool { return containsKey(keptOf(in(n), true).Keys, pieceKey(1, PartCard)) }
	// Each character counts some twenty bytes of a card.
	lo, hi := 1, MaxCardBytes/16
	if !taken(lo) || taken(hi) {
		t.Fatal("no bound between the two")
	}
	for hi-lo > 1 {
		if mid := (lo + hi) / 2; taken(mid) {
			lo = mid
		} else {
			hi = mid
		}
	}
	r := in(lo)
	return r.Input, doorCost(r, true), doorCost(r, false)
}

// The budget is held at the door: eight requests open, each keeping the
// largest texts a request taken keeps, then forty more refused past the
// requests open (each would keep its head and its card's text as drawn).
// With a budget the eight fill, none of the forty keeps anything: each
// leaves the notice in its place and the agent is told its words. With the
// session's own budget, those that fit are kept whole and the rest leave
// the notice.
// Either way the count stays within the budget, every open request is
// whole, and no entry leaves the transcript: nothing is dropped for the
// budget.
func TestTheBudgetIsHeldAtTheDoor(t *testing.T) {
	input, kept, closed := largestKept(t, "Bash")
	if kept < MaxCardBytes {
		t.Fatalf("the largest texts kept are %d bytes", kept)
	}
	const refused = 40
	for _, c := range []struct {
		name   string
		budget int
		fit    int
	}{
		{"the open requests fill it", MaxPendingPermissions * kept, 0},
		{"the session's own", MaxShownKept, (MaxShownKept - MaxPendingPermissions*kept) / closed},
	} {
		t.Run(c.name, func(t *testing.T) {
			var k handedLog
			s, _, f := protocolSession(t, k.options(Options{MaxShownKept: c.budget}))
			f.TurnStarted("")
			for i := range MaxPendingPermissions {
				call := fmt.Sprintf("call-open-%d", i)
				f.ToolStarted(ToolStep{Ref: call, Name: "Bash", Input: input})
				f.Permission(PermissionRequest{Ref: fmt.Sprintf("req-open-%d", i), Call: call, Tool: "Bash", Input: input})
			}
			for i := range refused {
				f.Permission(PermissionRequest{Ref: fmt.Sprintf("req-closed-%d", i), Call: fmt.Sprintf("call-closed-%d", i), Tool: "Bash", Input: input})
			}
			if n := shownCount(s); n > c.budget || n != MaxPendingPermissions*kept+c.fit*closed {
				t.Fatalf("counted %d bytes as drawn, the budget %d", n, c.budget)
			}
			for i := range MaxPendingPermissions {
				e, ok := refOf(t, s, fmt.Sprintf("req-open-%d", i))
				if !ok || e.State != PermissionOpen || k.shownOfSeq(e.Seq) != kept {
					t.Fatalf("the open request %d: %v %+v, %d bytes as drawn", i, ok, e, k.shownOfSeq(e.Seq))
				}
			}
			for i := range refused {
				ref := fmt.Sprintf("req-closed-%d", i)
				e, ok := refOf(t, s, ref)
				v := replyTo(t, f, ref)
				if i < c.fit {
					if !ok || e.Why != TooManyRequestsWords || k.shownOfSeq(e.Seq) != closed || v.Message != TooManyRequestsWords {
						t.Fatalf("%s: %v %+v, %d bytes as drawn, told %q", ref, ok, e, k.shownOfSeq(e.Seq), v.Message)
					}
				} else if ok || v.Message != ShownFullWords {
					t.Fatalf("%s: an entry %v, told %q", ref, ok, v.Message)
				}
			}
			if n := notShown(t, s); n != refused-c.fit {
				t.Fatalf("%d notices, want %d", n, refused-c.fit)
			}
			// The input reached the check as the eight steps', the eight
			// open requests' and the kept refusals' alone.
			if n := k.capturedHolding(input); n != 2*MaxPendingPermissions+c.fit {
				t.Fatalf("the input was captured %d times", n)
			}
			if d := k.droppedKeys(); len(d) != 0 {
				t.Fatalf("let go %v", d)
			}
		})
	}
}
