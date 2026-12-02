package session

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// The session draws a string as the permission card does: the fixture the
// page's test reads too (PermissionQuestion.test.ts,
// drawsTheFixtureAsTheSessionKeepsIt) holds made-up inputs with every kind
// of mark the page draws and the text each is drawn as, as a value, as a
// name and in one line. A character whose mark the session does not draw
// as the page does fails here.
func TestTheSessionDrawsTextAsTheCardDoes(t *testing.T) {
	raw, err := os.ReadFile("../../web/app/utils/hiddenMarks.drawn.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		In     string `json:"in"`
		Whole  string `json:"whole"`
		Hidden string `json:"hidden"`
		Line   string `json:"line"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 20 {
		t.Fatalf("the fixture holds %d cases", len(cases))
	}
	for _, c := range cases {
		if got := drawnText(c.In, true, true); got != c.Whole {
			t.Errorf("%q as a value: %q, the page draws %q", c.In, got, c.Whole)
		}
		if got := drawnText(c.In, false, true); got != c.Hidden {
			t.Errorf("%q as a name: %q, the page draws %q", c.In, got, c.Hidden)
		}
		if got := drawnText(c.In, false, false); got != c.Line {
			t.Errorf("%q in one line: %q, the page draws %q", c.In, got, c.Line)
		}
	}
}

// An entry keeps every string of its input, at any depth, its names too,
// the words of a command given as an array joined, and the canonical line
// of every object and array, each as it is and as drawn, on lines of its
// own; and its tool and folder.
func TestAnEntryKeepsEveryStringItsCardDraws(t *testing.T) {
	input := []byte(`{"changes":[{"diff":"+Crate\tamber 4417 \n","kind":{"type":"update"},"path":"/home/ada/code/shop-api/a.md"}],"cmd":["git","log"],"deep":{"a":{"b":{"c":{"note":"Crate birch 9921"}}}},"pa` + "\u200b" + `th":1}`)
	p := shownKept(7, TranscriptEntry{Tool: "fileChange", Cwd: "/home/ada/code/shop-api"}, input)
	if len(p) != 1 || p[0].key != "7/shown/1" || !p[0].again {
		t.Fatalf("kept %+v", p)
	}
	lines := strings.Split(string(p[0].b), "\n")
	for _, want := range []string{
		"fileChange", "/home/ada/code/shop-api",
		"+Crate\tamber 4417 ", `+Crate\tamber 4417·`, `+Crate\tamber 4417 ⏎ `,
		"update", "/home/ada/code/shop-api/a.md", "changes", "kind", "type",
		"git log", "Crate birch 9921",
		`{"note":"Crate birch 9921"}`,
		"pa\u200bth", `pa\u200Bth`,
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("no line %q in %q", want, p[0].b)
		}
	}
	// Every other leaf the card draws on a line of its own, by its literal.
	lit := shownKept(11, TranscriptEntry{}, []byte(`{"n":[1234567890123456,-2.50e+3,true,false,null,{},[]],"s":"x"}`))
	litLines := strings.Split(string(lit[0].b), "\n")
	for _, want := range []string{"1234567890123456", "-2.50e+3", "true", "false", "null", "{}", "[]"} {
		if !slices.Contains(litLines, want) {
			t.Errorf("no line %q in %q", want, lit[0].b)
		}
	}
	// A string or a number as the whole input is drawn as its JSON.
	if top := shownKept(12, TranscriptEntry{}, []byte(`"Crate amber 4417"`)); !slices.Contains(strings.Split(string(top[0].b), "\n"), `"Crate amber 4417"`) {
		t.Errorf("a string as the whole input: %q", top[0].b)
	}
	// A box inside one the card draws as its line is not drawn: its line is
	// not kept.
	if slices.Contains(lines, `{"c":{"note":"Crate birch 9921"}}`) {
		t.Error("kept the line of a box the card never draws")
	}
	// An input that is not strict JSON is drawn as its text: kept so; one
	// that is not UTF-8 is drawn as nothing.
	if p := shownKept(9, TranscriptEntry{}, []byte("{\"a\":1,\"a\":\"Crate\tamber 4417\"}")); len(p) != 1 || !bytes.Contains(p[0].b, []byte("\n"+`{"a":1,"a":"Crate\tamber 4417"}`+"\n")) {
		t.Fatalf("an input that is not strict JSON kept %d parts", len(p))
	}
	if shownKept(9, TranscriptEntry{}, []byte("not\xffjson")) != nil {
		t.Fatal("an input that is not UTF-8, no tool or folder, kept something")
	}
}

// What an entry keeps is cut into parts, never cut off: each part within
// MaxTranscriptPart, the next beginning shownOverlap bytes before the cut,
// so that every line shorter than that is whole in one part and every run
// of a longer line that long is too. An input past the bound a card reads
// is not walked: its card draws none of it.
func TestAnEntryKeepsItsTextInPartsWhole(t *testing.T) {
	rows := make([]string, 0, 2500)
	for i := range 2500 {
		rows = append(rows, strings.Repeat("x", 80)+"\t"+strconv.Itoa(i))
	}
	b, _ := json.Marshal(map[string]any{"rows": rows})
	parts := shownKept(8, TranscriptEntry{}, b)
	if len(parts) < 2 {
		t.Fatalf("kept in %d parts", len(parts))
	}
	for i, p := range parts {
		if p.key != "8/shown/"+strconv.Itoa(i+1) || !p.again || len(p.b) > MaxTranscriptPart || !utf8.Valid(p.b) {
			t.Fatalf("part %d: key %q, %d bytes, valid %v", i, p.key, len(p.b), utf8.Valid(p.b))
		}
	}
	inPart := func(s string) bool {
		return slices.ContainsFunc(parts, func(p capturedPiece) bool { return bytes.Contains(p.b, []byte(s)) })
	}
	for _, r := range rows {
		if !inPart("\n"+r+"\n") || !inPart("\n"+strings.ReplaceAll(r, "\t", `\t`)+"\n") {
			t.Fatalf("the row %q is not whole in a part, as it is and as drawn", r)
		}
	}
	// One line longer than a part: every run of shownOverlap bytes of it is
	// whole in one part.
	long := strings.Repeat("\x7f", MaxTranscriptPart/3)
	b, _ = json.Marshal(map[string]any{"a": long})
	parts = shownKept(9, TranscriptEntry{}, b)
	drawn := strings.Repeat(`\u007F`, MaxTranscriptPart/3)
	for i := 0; i+shownOverlap <= len(drawn); i += shownOverlap / 2 {
		if !inPart(drawn[i : i+shownOverlap]) {
			t.Fatalf("the run at %d of the long line is in no part", i)
		}
	}
	// Past the bound: the input is not walked.
	big, _ := json.Marshal(map[string]any{"a": strings.Repeat("Crate amber 4417 ", MaxTranscriptPart/16)})
	if p := shownKept(10, TranscriptEntry{Tool: "Bash"}, big); len(p) != 1 || bytes.Contains(p[0].b, []byte("Crate")) {
		t.Fatalf("an input past the bound kept %d parts", len(p))
	}
}

// maxShownParts holds for the worst inputs the bound allows: one string of
// one-byte characters each drawn as six (a DEL) at the bound, as a value,
// deep past the card's depth and as a tool server's message, and an array of
// such strings of one character each.
func TestTheMostAnEntryKeepsFitsItsParts(t *testing.T) {
	// At the bound: a DEL is one byte as JSON, so the string fills what the
	// input's other bytes leave.
	fill := func(wrap func(string) any) []byte {
		empty, _ := json.Marshal(wrap(""))
		b, _ := json.Marshal(wrap(strings.Repeat("\x7f", MaxTranscriptPart-len(empty))))
		if len(b) > MaxTranscriptPart || len(b) < MaxTranscriptPart-16 {
			t.Fatalf("an input of %d bytes", len(b))
		}
		return b
	}
	many := func(s string) any {
		items := make([]any, max(0, len(s)-12)/4)
		for i := range items {
			items[i] = "\x7f"
		}
		return map[string]any{"a": items}
	}
	for name, c := range map[string]struct {
		e     TranscriptEntry
		input []byte
	}{
		"a value": {TranscriptEntry{Tool: "Bash"}, fill(func(s string) any { return map[string]any{"a": s} })},
		"deep": {TranscriptEntry{Tool: "Bash"}, fill(func(s string) any {
			return map[string]any{"a": map[string]any{"b": map[string]any{"c": map[string]any{"d": map[string]any{"e": s}}}}}
		})},
		"a message": {TranscriptEntry{Tool: "search", Server: "notes"}, fill(func(s string) any { return map[string]any{"server": "notes", "tool": "search", "message": s} })},
		"an array":  {TranscriptEntry{Tool: "Bash"}, fill(many)},
	} {
		if c.e.Server != "" {
			var m map[string]string
			_ = json.Unmarshal(c.input, &m)
			c.e.Message = m["message"]
		}
		if n := len(shownKept(1, c.e, c.input)); n > maxShownParts {
			t.Errorf("%s: %d parts, past maxShownParts (%d)", name, n, maxShownParts)
		} else {
			t.Logf("%s: %d parts", name, n)
		}
	}
}

// The line a card reads out of a summary before its input is read is the
// page's (permissionInput.ts summaryLine): its member's string decoded as
// JSON.parse decodes it, a lone surrogate kept (drawn as its mark), the cut
// mark after a cut, tried shorter where the cut fell inside an escape.
func TestTheSummarysLineIsThePages(t *testing.T) {
	for _, c := range []struct {
		plain, summary, want string
		ok                   bool
	}{
		{"command", `{"command":"git log","description":"x"}`, "git log", true},
		// A tab escaped is drawn as its mark; one as itself is refused by
		// JSON.parse, and the line is tried shorter.
		{"command", `{"cmd":"a\tb"}`, `a\tb`, true},
		{"command", "{\"cmd\":\"a\tb\"}", "a" + SummaryCutMark, true},
		{"command", `{"cmd":"a\\tb"}`, `a\tb`, true},
		{"file", `{"a":"x","path":"/home/ada/code/shop-api/a.md"}`, "/home/ada/code/shop-api/a.md", true},
		{"command", `{"command":"Shelf label amb` + SummaryCutMark, "Shelf label amb" + SummaryCutMark, true},
		{"command", `{"command":"Shelf\u00` + SummaryCutMark, "Shelf" + SummaryCutMark, true},
		{"command", `{"command":"Shelf\` + SummaryCutMark, "Shelf" + SummaryCutMark, true},
		{"command", `{"command":"😀 \ud800"}`, "\U0001F600 \\uD800", true},
		{"tool", `{"command":"git log"}`, "", false},
		{"server", `{"message":"x"}`, "", false},
	} {
		rs, ok := summaryLine(c.plain, c.summary)
		if got := markedRunes(rs, false, false); ok != c.ok || ok && got != c.want {
			t.Errorf("%s %q: %q %v, want %q %v", c.plain, c.summary, got, ok, c.want, c.ok)
		}
	}
}
