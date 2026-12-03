package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// cardEntry is the entry a call's request of tool with input is published
// with, as its path makes it.
func cardEntry(tool string, input []byte, cwd string) TranscriptEntry {
	canon, _ := strictCanonical(input)
	return requestEntry("call-1", tool, input, digestOf(tool, canon), cwd)
}

// madeCard is the card of a call's request of tool with input, whole.
func madeCard(t *testing.T, tool, input, cwd string) (*CardHead, cardMade) {
	t.Helper()
	r := cardRequest{tool: tool, cwd: cwd, input: []byte(input)}
	e := cardEntry(tool, r.input, cwd)
	h, in, err := makeHead(r, e)
	if err != nil {
		t.Fatalf("the head: %v", err)
	}
	c, err := makeCard(r, e, h, in)
	if err != nil {
		t.Fatalf("the card: %v", err)
	}
	return h, c
}

// cardHeader is a card part's header line.
type cardHeader struct {
	V           int             `json:"v"`
	InputSha256 string          `json:"inputSha256"`
	Short       bool            `json:"short"`
	Hidden      bool            `json:"hidden"`
	Head        CardHead        `json:"head"`
	Tree        json.RawMessage `json:"tree"`
}

// readCard reads a card part as a page must: its header line (every key
// known), its text, and the tree drawn in the notation of drawnTree, its
// pieces' lengths partitioning the text exactly (one line feed between two
// leaves).
func readCard(t *testing.T, part []byte) (cardHeader, string) {
	t.Helper()
	line, text, ok := bytes.Cut(part, []byte("\n"))
	if !ok {
		t.Fatal("no header line")
	}
	var h cardHeader
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&h); err != nil {
		t.Fatalf("the header: %v", err)
	}
	return h, drawnTree(t, h.Tree, text)
}

// drawnTree is tree over text in a notation of its own: a container
// type(child child), a leaf kind{"plain bytes" style"bytes"}; it fails the
// test where the pieces do not partition the text.
func drawnTree(t *testing.T, tree json.RawMessage, text []byte) string {
	t.Helper()
	var nodes []json.RawMessage
	if err := json.Unmarshal(tree, &nodes); err != nil {
		t.Fatalf("the tree: %v", err)
	}
	at, leaves := 0, 0
	var draw func(n json.RawMessage) string
	draw = func(n json.RawMessage) string {
		var parts []json.RawMessage
		if err := json.Unmarshal(n, &parts); err != nil || len(parts) == 0 {
			t.Fatalf("a node: %s", n)
		}
		var typ string
		if err := json.Unmarshal(parts[0], &typ); err != nil {
			t.Fatalf("a node's type: %s", n)
		}
		switch typ {
		case "whole", "member", "object", "array", "item", "inset":
			kids := make([]string, 0, len(parts)-1)
			for _, k := range parts[1:] {
				kids = append(kids, draw(k))
			}
			return typ + "(" + strings.Join(kids, " ") + ")"
		case "ask", "tool", "server", "line", "label", "name", "place", "text", "json", "canon":
		default:
			t.Fatalf("a node of type %q", typ)
		}
		if leaves > 0 {
			if at >= len(text) || text[at] != '\n' {
				t.Fatalf("no line feed before leaf %d at %d", leaves, at)
			}
			at++
		}
		leaves++
		pieces := make([]string, 0, len(parts)-1)
		for _, p := range parts[1:] {
			var piece []json.RawMessage
			var style string
			var n int
			if json.Unmarshal(p, &piece) != nil || len(piece) != 2 || json.Unmarshal(piece[0], &style) != nil || json.Unmarshal(piece[1], &n) != nil {
				t.Fatalf("a piece: %s", p)
			}
			switch style {
			case "plain", "mark", "spaces", "break", "code":
			default:
				t.Fatalf("a piece of style %q", style)
			}
			if n <= 0 || at+n > len(text) {
				t.Fatalf("a piece of %d bytes at %d of %d", n, at, len(text))
			}
			b := string(text[at : at+n])
			at += n
			if style == "plain" {
				style = ""
			}
			pieces = append(pieces, fmt.Sprintf("%s%q", style, b))
		}
		return typ + "{" + strings.Join(pieces, " ") + "}"
	}
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, draw(n))
	}
	if at != len(text) {
		t.Fatalf("the pieces take %d bytes of a text of %d", at, len(text))
	}
	return strings.Join(out, " ")
}

// The card's structural fixtures (web/e2e/stub-protocol.mjs
// STRUCTURE_INPUTS, drawn today as web/e2e/card-structure.json holds):
// the maker emits the page's containment and order: the root's members as
// received; in a nested object the one-line values, then the boxes, then
// the text of several lines; an array's items each under its place; a
// nested string in an inset, a nested JSON value not; a box past depth
// three or a hundred members its canonical line; an empty name drawn as
// none at the top and as an empty name nested; a root that is no object one
// row with no name, its canonical line; the line of a long input only.
func TestTheCardDrawsTheStructuralFixturesAsThePageDoes(t *testing.T) {
	wide := map[string]int{}
	for i := range 101 {
		wide[fmt.Sprintf("k%03d", i)] = i
	}
	wideJSON, err := json.Marshal(map[string]any{"m": wide})
	if err != nil {
		t.Fatal(err)
	}
	wideCanon, _ := strictCanonical(wideJSON)
	mCanon, _ := strictCanonical(mustJSON(t, wide))
	const head = `ask{"Run a command?"} tool{"Bash"}`
	for _, c := range []struct{ name, input, want string }{
		{"nest", `{"a":[{"b":"x"},["y"],"z",{},[]]}`, head + ` whole(member(name{"a"} array(` +
			`item(place{"1 of 5"} object(member(name{"b"} inset(text{"x"})))) ` +
			`item(place{"2 of 5"} array(item(place{"1 of 1"} inset(text{"y"})))) ` +
			`item(place{"3 of 5"} inset(text{"z"})) ` +
			`item(place{"4 of 5"} json{"{}"}) ` +
			`item(place{"5 of 5"} json{"[]"}))))`},
		{"beside", `{"command":"echo hi","options":{"retries":3,"note":"two\nlines","list":["p","q"],"when":null}}`, head +
			` whole(member(name{"command"} text{"echo hi"}) member(name{"options"} object(` +
			`member(name{"retries"} json{"3"}) member(name{"when"} json{"null"}) ` +
			`member(name{"list"} array(item(place{"1 of 2"} inset(text{"p"})) item(place{"2 of 2"} inset(text{"q"})))) ` +
			`member(name{"note"} inset(text{"two\nlines"})))))`},
		{"deep", `{"a":{"b":{"c":{"d":{"e":"f"}}}}}`, head +
			` whole(member(name{"a"} object(member(name{"b"} object(member(name{"c"} object(member(name{"d"} inset(canon{"{\"e\":\"f\"}"})))))))))`},
		{"wide", string(wideJSON), head + fmt.Sprintf(` line{%q} whole(member(name{"m"} canon{%q}))`, wideCanon, mCanon)},
		{"names", `{"":"top","n":{"":"nested"}}`, head + ` whole(member(text{"top"}) member(name{"n"} object(member(name{} inset(text{"nested"})))))`},
		{"list", `["a",{"b":1}]`, head + ` whole(member(canon{"[\"a\",{\"b\":1}]"}))`},
		{"word", `"just a string"`, head + ` whole(member(canon{"\"just a string\""}))`},
		{"mixed", `{"z":{"k":1,"t":"one\ntwo","l":[1],"s":"short"},"a":"one\ntwo","m":5,"b":["x"]}`, head +
			` line{"{\"a\":\"one\\ntwo\",\"b\":[\"x\"],\"m\":5,\"z\":{\"k\":1,\"l\":[1],\"s\":\"short\",\"t\":\"one\\ntwo\"}}"}` +
			` whole(member(name{"z"} object(member(name{"k"} json{"1"}) member(name{"s"} inset(text{"short"})) ` +
			`member(name{"l"} array(item(place{"1 of 1"} json{"1"}))) member(name{"t"} inset(text{"one\ntwo"})))) ` +
			`member(name{"a"} text{"one\ntwo"}) member(name{"m"} json{"5"}) member(name{"b"} array(item(place{"1 of 1"} inset(text{"x"})))))`},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, made := madeCard(t, "Bash", c.input, "")
			hdr, got := readCard(t, made.part)
			if got != c.want {
				t.Fatalf("drawn\n%s\nwant\n%s", got, c.want)
			}
			e := cardEntry("Bash", []byte(c.input), "")
			if hdr.V != cardVersion || hdr.InputSha256 != e.InputSha256 || hdr.Short != !strings.Contains(c.want, " line{") || hdr.Hidden {
				t.Fatalf("the header %+v", hdr)
			}
			// The header carries the entry's head, as the entry encodes it.
			a, _ := proto.MarshalRaw(h)
			b, _ := proto.MarshalRaw(hdr.Head)
			if !bytes.Equal(a, b) {
				t.Fatalf("the header's head %s, the entry's %s", b, a)
			}
			if !bytes.HasSuffix(made.part, made.text) || len(made.part) != bytes.IndexByte(made.part, '\n')+1+len(made.text) {
				t.Fatal("the part's text is not the card's text")
			}
		})
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Every character a person cannot see is a mark of its own, made by the
// session: a tab, a carriage return, a zero-width space, a no-break space
// and an astral format character each its escape; a run of spaces at a
// value's line end its "·" each; in the one line, a line feed its "⏎ " and
// spaces at a line's end as they are. The head and the card say a mark is
// there.
func TestTheCardMarksEveryCharacterNotShownAsTyped(t *testing.T) {
	cmd := "a\tb\rc\u200bd\u00a0e\U000E0020f  \ng   "
	input := string(mustJSON(t, map[string]string{"command": cmd, "description": strings.Repeat("line\n", 9)}))
	h, made := madeCard(t, "Bash", input, "")
	pieces := `"a" mark"\\t" "b" mark"\\r" "c" mark"\\u200B" "d" mark"\\u00A0" "e" mark"\\u{E0020}" "f`
	wantLine := `line{` + pieces + `  " break"⏎ " "g   "}`
	_, got := readCard(t, made.part)
	if !strings.Contains(got, wantLine) {
		t.Fatalf("the card's line: %s", got)
	}
	if want := `member(name{"command"} text{` + pieces + `" spaces"··" "\ng" spaces"···"})`; !strings.Contains(got, want) {
		t.Fatalf("the command's value:\n%s\nwant\n%s", got, want)
	}
	if !h.Hidden {
		t.Fatal("the head does not say a mark is there")
	}
	if hdr, _ := readCard(t, made.part); !hdr.Hidden {
		t.Fatal("the card does not say a mark is there")
	}
	if !strings.Contains(drawnTree(t, h.Tree, []byte(h.Text)), wantLine) {
		t.Fatalf("the head's line: %s", drawnTree(t, h.Tree, []byte(h.Text)))
	}
}

// The line, of the head and of the card alike, is read from a member of the
// input itself: a command nested in another member is not the line.
func TestTheLineIsTheInputsOwnTopLevelMember(t *testing.T) {
	input := `{"nested":{"command":"echo safe"},"command":"rm important-file","description":"` + strings.Repeat(`line\n`, 9) + `"}`
	h, made := madeCard(t, "Bash", input, "")
	if want := `line{"rm important-file"}`; !strings.Contains(drawnTree(t, h.Tree, []byte(h.Text)), want) {
		t.Fatalf("the head: %s", drawnTree(t, h.Tree, []byte(h.Text)))
	}
	if _, got := readCard(t, made.part); !strings.Contains(got, ` line{"rm important-file"} whole(`) {
		t.Fatalf("the card: %s", got)
	}
}

// A call's tool as announced is, byte for byte, the tool its entry shows,
// or no head is made: a tool the entry's cleaning changes (a control
// character, spaces at its edges, more than the entry keeps) is refused.
// A tool server's tool is drawn from its input, whole: one of 101 printable
// bytes is drawn.
func TestAToolTheEntryShowsOtherwiseMakesNoHead(t *testing.T) {
	for _, tool := range []string{"Bash\x01", " Bash", strings.Repeat("t", MaxEventTool+1)} {
		r := cardRequest{tool: tool, input: []byte(`{"command":"ls"}`)}
		if _, _, err := makeHead(r, cardEntry(tool, r.input, "")); !errors.Is(err, errToolShown) {
			t.Fatalf("%q: %v", tool, err)
		}
	}
	tool := strings.Repeat("t", 101)
	req := PermissionRequest{Kind: PermissionServer, Ref: "srv-1", Tool: tool, Server: "notes", Message: "May I?",
		Input: mustJSON(t, map[string]any{"server": "notes", "message": "May I?", "tool": tool, "arguments": map[string]any{"q": 1}})}
	canon, _ := strictCanonical(req.Input)
	e := serverTaken(serverEntry(req, digestOf(req.Tool, canon)), req)
	r := cardRequest{tool: req.Tool, input: canon}
	h, in, err := makeHead(r, e)
	if err != nil {
		t.Fatal(err)
	}
	made, err := makeCard(r, e, h, in)
	if err != nil {
		t.Fatal(err)
	}
	_, got := readCard(t, made.part)
	want := `server{"Tool server " code"notes" " asks"} label{"It says:"} whole(member(name{"tool"} text{"` + tool + `"}) ` +
		`member(name{"message"} text{"May I?"}) member(name{"arguments"} object(member(name{"q"} json{"1"}))))`
	if got != want {
		t.Fatalf("drawn\n%s\nwant\n%s", got, want)
	}
}

// A head fits MaxCardHead as its entry encodes it: a long line full of
// marks is shortened, with its cut mark, until it fits; a tool whose marks
// alone pass the bound makes no head.
func TestAHeadFitsItsBoundOrIsNotMade(t *testing.T) {
	input := string(mustJSON(t, map[string]string{"command": strings.Repeat("\t", 5000)}))
	h, _ := madeCard(t, "Bash", input, "")
	b, err := proto.MarshalRaw(h)
	if err != nil || len(b) > MaxCardHead || !strings.HasSuffix(h.Text, SummaryCutMark) {
		t.Fatalf("a head of %d bytes encoded: %q", len(b), h.Text)
	}
	tool := strings.Repeat("a\t", 49) + "a"
	r := cardRequest{tool: tool, input: []byte(`{"command":"ls"}`)}
	if _, _, err := makeHead(r, cardEntry(tool, r.input, "")); !errors.Is(err, errHeadBound) {
		t.Fatalf("the tool of 49 tabs: %v", err)
	}
}

// A card is written under MaxCardBytes, each piece and byte counted before
// it is appended: an input whose card would pass it (a command of 120,000
// tabs, each a mark of its own) is stopped inside its leaf and makes no
// card. Emission stops at the bound: past it, the writer is handed, for
// each node of the card's tree (ask, tool, line, whole, member, name,
// text), at most its opening, a line feed, one piece and its close, each
// refused, and never the rest of a leaf's text (the 120,000 marks again,
// over a megabyte, for a card built whole and then refused).
func TestACardPastItsBoundIsStoppedInsideItsLeaf(t *testing.T) {
	input := mustJSON(t, map[string]string{"command": strings.Repeat("\t", 120000)})
	if len(input) > MaxTranscriptPart {
		t.Fatalf("an input of %d bytes", len(input))
	}
	var room, handed, kept int
	over := false
	r := cardRequest{tool: "Bash", input: input, written: func(w *cardWriter) {
		room, handed, kept, over = w.room, w.handed, len(w.hdr)+len(w.txt), w.over
	}}
	e := cardEntry("Bash", input, "")
	h, in, err := makeHead(r, e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := makeCard(r, e, h, in); !errors.Is(err, errCardBound) {
		t.Fatalf("made: %v", err)
	}
	nodes := 7
	piece := len(`,["member"`) + len("\n") + len(`\t`) + len(`,["mark",`+strconv.Itoa(MaxCardBytes)+`]`) + len("]")
	if !over || kept > room || handed > room+nodes*piece {
		t.Fatalf("handed %d bytes, kept %d, for a room of %d", handed, kept, room)
	}
}

// The folder a request names is a row of its own, "folder" over it, unless
// the input's own cwd holds those very bytes.
func TestTheFolderIsDrawnOnce(t *testing.T) {
	_, made := madeCard(t, "Bash", `{"command":"ls"}`, "/srv/app")
	if _, got := readCard(t, made.part); !strings.Contains(got, `whole(member(label{"folder"} text{"/srv/app"}) member(name{"command"}`) {
		t.Fatalf("drawn %s", got)
	}
	_, made = madeCard(t, "Bash", `{"command":"ls","cwd":"/srv/app"}`, "/srv/app")
	if _, got := readCard(t, made.part); strings.Contains(got, `label{"folder"}`) {
		t.Fatalf("drawn %s", got)
	}
}

// What <seq>/strings keeps: the tool as announced, the folder as received
// and every name and string of the input, each a line of its own, but those
// a leaf of the card holds whole as one plain piece; a string inside a box
// drawn as its canonical line is kept, and one holding an ESC has the end
// of an escape sequence after it.
func TestTheStringsKeptAreThoseNoLeafHoldsWhole(t *testing.T) {
	_, made := madeCard(t, "Bash", `{"a":[{"b":"x"},["y"],"z",{},[]]}`, "")
	if len(made.strings) != 0 {
		t.Fatalf("kept %q", made.strings)
	}
	_, made = madeCard(t, "Bash", `{"a":{"b":{"c":{"d":{"e":"f"}}}},"t":"x\ty","esc":"\u001b[31m"}`, "/srv/app")
	// The folder, the tool and the names are held whole by leaves of their own.
	if want := "e\nf\nx\ty\n\x1b[31m" + escEnd + "\n"; string(made.strings) != want {
		t.Fatalf("kept %q, want %q", made.strings, want)
	}
}

// The canonical line the card draws of a box is the session's canonical
// form of it (strictCanonical): keys sorted by their bytes, numbers as
// written, every escape as Go's encoder writes it.
func TestTheCanonicalLineIsTheSessionsCanonicalForm(t *testing.T) {
	for _, in := range []string{
		`{"b":1,"a":[1.50,2e3,-0,true,false,null],"é":"\u0001\b\f\n\r\t\"\\/<>&\u2028\u2029\u00e9\ud83d\ude00"}`,
		`[{"z":{},"y":[]},"x"]`, `"\u007f"`, `12345678901234567890`,
	} {
		canon, ok := strictCanonical([]byte(in))
		if !ok {
			t.Fatalf("not clean: %s", in)
		}
		root, err := parseOrdered([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := canonLine(root, 1<<20); got != string(canon) {
			t.Fatalf("%s: %s, want %s", in, got, canon)
		}
	}
}

// The ordinary inputs at the bound a card reads make their cards, each
// under MaxCardBytes: a file's text of code (tabs, lines ending in spaces,
// line feeds), a command of words, a file change's diff of that code, and
// a diff with twice its tabs.
func TestTheOrdinaryInputsAtTheBoundMakeTheirCards(t *testing.T) {
	var code strings.Builder
	for i := 0; code.Len() < MaxTranscriptPart; i++ {
		code.WriteString("\tif crate.Shelf(")
		code.WriteString(strings.Repeat("amber", i%4))
		code.WriteString(") {  \n\t\treturn nil\n\t}\n")
	}
	// fill is the input wrap makes of s, s shortened until it fits the
	// bound and no more than 64 bytes short of it.
	fill := func(wrap func(string) any, s string) []byte {
		for len(s) > 0 {
			b := mustJSON(t, wrap(s))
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
	change := func(s string) any {
		return map[string]any{"changes": []any{map[string]any{"path": "/home/ada/code/shop-api/shelf.go", "kind": map[string]any{"type": "update"}, "diff": s}}}
	}
	diff := strings.ReplaceAll(code.String(), "\n", "\n+")
	for _, c := range []struct {
		name, tool, cwd string
		input           []byte
	}{
		{"a file's code", "Write", "/home/ada/code/shop-api", fill(func(s string) any {
			return map[string]any{"file_path": "/home/ada/code/shop-api/shelf.go", "content": s}
		}, code.String())},
		{"a command", "Bash", "", fill(func(s string) any { return map[string]any{"command": s} }, strings.Repeat("git log --oneline shop-api ", MaxTranscriptPart/20))},
		{"a diff", "fileChange", "", fill(change, diff)},
		{"a diff with twice its tabs", "fileChange", "", fill(change, strings.ReplaceAll(diff, "\t", "\t\t"))},
	} {
		_, made := madeCard(t, c.tool, string(c.input), c.cwd)
		if len(made.part) > MaxCardBytes {
			t.Fatalf("%s: a card of %d bytes", c.name, len(made.part))
		}
		t.Logf("%s: an input of %d bytes makes a card of %d bytes", c.name, len(c.input), len(made.part))
	}
}
