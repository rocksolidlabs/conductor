package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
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

// largestKept is an input whose text as drawn is the largest an entry
// keeps (as near MaxShownText as a step of 64 of its characters comes),
// and that text's size: a string of characters each drawn as six, its
// lines ending in a space.
func largestKept(t *testing.T, e TranscriptEntry) ([]byte, int) {
	t.Helper()
	in := func(n int) []byte {
		b, err := json.Marshal(map[string]any{"a": strings.Repeat("\x7f", n) + "\n "})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	size := func(n int) (int, bool) {
		var w shownWriter
		var v any
		_ = json.Unmarshal(in(n), &v)
		w.keptValue(v, 0, true)
		return len(w.b), !w.over
	}
	a, _ := size(1000)
	b, _ := size(2000)
	n := 1000 + (MaxShownText-a)*1000/(b-a)
	for ; n > 0; n -= 64 {
		if parts, fits := shownOf(e, in(n)); fits {
			return in(n), shownSize(parts)
		}
	}
	t.Fatal("no input fits")
	return nil, 0
}

// What a session keeps as drawn is held to MaxShownKept: eight requests
// open and forty closed, each keeping the largest text an entry keeps.
// The session's total stays within the budget; the oldest closed entries
// go whole, named to the hooks as any entry dropped (so the index lets
// every piece of them go) and gone from the transcript; the newest closed
// entry and every open one stay, each with every piece it handed on.
func TestASessionsKeptTextIsHeldToItsBudget(t *testing.T) {
	var mu sync.Mutex
	pieces := map[string]int{}
	var dropped []string
	s, _, f := protocolSession(t, Options{
		OnTranscriptPiece: func(_, key string, b []byte) { mu.Lock(); pieces[key] += len(b); mu.Unlock() },
		OnTranscriptDropped: func(_ string, keys []string) {
			mu.Lock()
			dropped = append(dropped, keys...)
			mu.Unlock()
		},
	})
	input, kept := largestKept(t, TranscriptEntry{Tool: "Bash"})
	if kept < MaxShownText-MaxShownText/64 {
		t.Fatalf("the largest text kept is %d bytes", kept)
	}
	f.TurnStarted("")
	for i := range MaxPendingPermissions {
		call := fmt.Sprintf("call-open-%d", i)
		f.ToolStarted(ToolStep{Ref: call, Name: "Bash", Input: input})
		f.Permission(PermissionRequest{Ref: fmt.Sprintf("req-open-%d", i), Call: call, Tool: "Bash", Input: input})
	}
	const closed = 40
	for i := range closed {
		// Past the requests open: refused, its card drawing its input.
		f.Permission(PermissionRequest{Ref: fmt.Sprintf("req-closed-%d", i), Call: fmt.Sprintf("call-closed-%d", i), Tool: "Bash", Input: input})
	}
	seqOf := map[string]uint64{}
	for _, e := range allEntries(t, s) {
		if e.Kind == EntryPermission {
			seqOf[e.Ref] = e.Seq
		}
	}
	mu.Lock()
	defer mu.Unlock()
	gone := map[uint64]bool{}
	for _, d := range dropped {
		if seq, err := strconv.ParseUint(d, 10, 64); err == nil {
			gone[seq] = true
		}
	}
	shownOfSeq := func(seq uint64) int {
		n := 0
		for key, b := range pieces {
			if strings.HasPrefix(key, pieceKey(seq, PartShown)+"/") {
				n += b
			}
		}
		return n
	}
	top := uint64(0)
	for _, seq := range seqOf {
		top = max(top, seq)
	}
	total := 0
	for seq := range top + 1 {
		if !gone[seq] {
			total += shownOfSeq(seq)
		}
	}
	if total > MaxShownKept {
		t.Fatalf("the session keeps %d bytes as drawn, past %d", total, MaxShownKept)
	}
	for i := range MaxPendingPermissions {
		ref := fmt.Sprintf("req-open-%d", i)
		seq, ok := seqOf[ref]
		if !ok || gone[seq] || shownOfSeq(seq) != kept {
			t.Fatalf("the open request %s: kept %v, dropped %v, %d bytes as drawn", ref, ok, gone[seq], shownOfSeq(seq))
		}
		if e := entryOf(t, s, seq); e.State != PermissionOpen {
			t.Fatalf("the open request %s is %s", ref, e.State)
		}
	}
	first, last := "req-closed-0", fmt.Sprintf("req-closed-%d", closed-1)
	if _, ok := seqOf[first]; ok {
		t.Fatalf("the oldest closed request is still in the transcript")
	}
	if seq, ok := seqOf[last]; !ok || gone[seq] || shownOfSeq(seq) != kept {
		t.Fatalf("the newest closed request: kept %v, %d bytes as drawn", ok, shownOfSeq(seq))
	}
	// Every closed entry let go was named to the hooks.
	named := 0
	for i := range closed {
		if _, ok := seqOf[fmt.Sprintf("req-closed-%d", i)]; !ok {
			named++
		}
	}
	if len(gone) < named || named == 0 {
		t.Fatalf("%d closed entries left the transcript, %d were named to the hooks", named, len(gone))
	}
	// A page that read up to the last open request is told the entry after
	// it is gone, as for any entry dropped.
	mu.Unlock()
	_, err := s.Transcript(seqOf[fmt.Sprintf("req-open-%d", MaxPendingPermissions-1)], 1)
	mu.Lock()
	if err != ErrTranscriptGone {
		t.Fatalf("a read past the open requests: %v", err)
	}
}
