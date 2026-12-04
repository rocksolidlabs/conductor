package session

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// ordinary is an ordinary input at the bound a card reads
// (MaxTranscriptPart), with its tool and its folder, and how many requests
// of it the door let in before the session made the card (least).
type ordinary struct {
	name, tool, cwd string
	input           []byte
	least           int
}

// ordinaryShapes are the three ordinary inputs at the bound a card reads: a
// file's text of code (tabs, lines ending in spaces, line feeds), a command
// of words and a file change's diff.
func ordinaryShapes(t *testing.T) []ordinary {
	t.Helper()
	var code strings.Builder
	for i := 0; code.Len() < MaxTranscriptPart; i++ {
		code.WriteString("\tif crate.Shelf(")
		code.WriteString(strings.Repeat("amber", i%4))
		code.WriteString(") {  \n\t\treturn nil\n\t}\n")
	}
	fill := func(wrap func(string) any, s string) []byte {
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
		t.Fatal("nothing fits")
		return nil
	}
	words := strings.Repeat("git log --oneline shop-api ", MaxTranscriptPart/20)
	diff := strings.ReplaceAll(code.String(), "\n", "\n+")
	return []ordinary{
		{"a file's code", "Write", "/home/ada/code/shop-api", fill(func(s string) any {
			return map[string]any{"file_path": "/home/ada/code/shop-api/shelf.go", "content": s}
		}, code.String()), 26},
		{"a long command", "Bash", "", fill(func(s string) any { return map[string]any{"command": s} }, words), 63},
		{"a diff", "fileChange", "", fill(func(s string) any {
			return map[string]any{"changes": []any{map[string]any{"path": "/home/ada/code/shop-api/shelf.go", "kind": map[string]any{"type": "update"}, "diff": s}}}
		}, diff), 25},
	}
}

// The door holds an ordinary long session: for each ordinary input at the
// bound a card reads, as many requests as MaxShownKept holds of what one
// costs at the door (its card part, its head's text, its strings) are at
// least as many as before the session made the card (26, 63 and 25), and a
// session asked that many in a row, each answered before the next, takes
// every one of them with no refusal, each counted as it costs.
func TestTheDoorHoldsAnOrdinaryLongSession(t *testing.T) {
	for _, c := range ordinaryShapes(t) {
		t.Run(c.name, func(t *testing.T) {
			cost := doorCost(PermissionRequest{Ref: "req", Call: "call", Tool: c.tool, Input: c.input, Cwd: c.cwd}, true)
			fit := MaxShownKept / cost
			t.Logf("%s: an input of %d bytes costs %d bytes at the door: %d fit", c.name, len(c.input), cost, fit)
			if fit < c.least {
				t.Fatalf("%d fit, fewer than %d", fit, c.least)
			}
			s, _, f := protocolSession(t, Options{})
			f.TurnStarted("")
			for i := range fit {
				call, ref := fmt.Sprintf("call-%d", i), fmt.Sprintf("req-%d", i)
				f.ToolStarted(ToolStep{Ref: call, Name: c.tool, Input: c.input})
				f.Permission(PermissionRequest{Ref: ref, Call: call, Tool: c.tool, Input: c.input, Cwd: c.cwd})
				e, ok := refOf(t, s, ref)
				if !ok || e.State != PermissionOpen || doorOf(s, e.Seq) != cost {
					t.Fatalf("request %d: %v %s %q, counted %d", i, ok, e.State, e.Why, doorOf(s, e.Seq))
				}
				f.PermissionWithdrawn(ref)
			}
			if n := notShown(t, s); n != 0 {
				t.Fatalf("%d refused at the door", n)
			}
			if n := shownCount(s); n < fit*cost || n > MaxShownKept {
				t.Fatalf("counted %d bytes for %d requests of %d", n, fit, cost)
			}
		})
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
// requests open (each would keep its head).
// With a budget the eight fill, none of the forty keeps anything: each
// leaves the notice in its place and the agent is told its words. With the
// session's own budget, those that fit are kept whole and any past them
// leave the notice.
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
		{"the session's own", MaxShownKept, min(refused, (MaxShownKept-MaxPendingPermissions*kept)/closed)},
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
				t.Fatalf("counted %d bytes, the budget %d", n, c.budget)
			}
			for i := range MaxPendingPermissions {
				e, ok := refOf(t, s, fmt.Sprintf("req-open-%d", i))
				if !ok || e.State != PermissionOpen || doorOf(s, e.Seq) != kept {
					t.Fatalf("the open request %d: %v %+v, %d bytes as drawn", i, ok, e, doorOf(s, e.Seq))
				}
			}
			for i := range refused {
				ref := fmt.Sprintf("req-closed-%d", i)
				e, ok := refOf(t, s, ref)
				v := replyTo(t, f, ref)
				if i < c.fit {
					if !ok || e.Why != TooManyRequestsWords || doorOf(s, e.Seq) != closed || v.Message != TooManyRequestsWords {
						t.Fatalf("%s: %v %+v, %d bytes as drawn, told %q", ref, ok, e, doorOf(s, e.Seq), v.Message)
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
