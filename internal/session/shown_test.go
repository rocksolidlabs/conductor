package session

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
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
// own; and its tool and folder. Past maxShownKept the text is cut at the
// end of the last whole line within it.
func TestAnEntryKeepsEveryStringItsCardDraws(t *testing.T) {
	input := []byte(`{"changes":[{"diff":"+Crate\tamber 4417 \n","kind":{"type":"update"},"path":"/home/ada/code/shop-api/a.md"}],"cmd":["git","log"],"deep":{"a":{"b":{"c":{"note":"Crate birch 9921"}}}},"pa` + "\u200b" + `th":1}`)
	p := shownKept(7, "fileChange", "/home/ada/code/shop-api", input)
	if len(p) != 1 || p[0].key != "7/shown" || !p[0].again {
		t.Fatalf("kept %+v", p)
	}
	lines := strings.Split(string(p[0].b), "\n")
	has := func(l string) bool {
		for _, x := range lines {
			if x == l {
				return true
			}
		}
		return false
	}
	for _, want := range []string{
		"fileChange", "/home/ada/code/shop-api",
		"+Crate\tamber 4417 ", `+Crate\tamber 4417·`, `+Crate\tamber 4417 ⏎ `,
		"update", "/home/ada/code/shop-api/a.md", "changes", "kind", "type",
		"git log", "Crate birch 9921",
		`{"note":"Crate birch 9921"}`, `{"c":{"note":"Crate birch 9921"}}`,
		"pa\u200bth", `pa\u200Bth`,
	} {
		if !has(want) {
			t.Errorf("no line %q in %q", want, p[0].b)
		}
	}
	// Past the bound: cut at a line's end, within it.
	big := make([]string, 0, 3000)
	for i := range 3000 {
		big = append(big, strings.Repeat("x", 100)+string(rune('a'+i%26)))
	}
	b, _ := json.Marshal(map[string]any{"rows": big})
	kept := shownKept(8, "", "", b)
	if n := len(kept[0].b); n > maxShownKept || n < maxShownKept-200 || kept[0].b[n-1] != '\n' {
		t.Fatalf("kept %d bytes, ending %q", n, kept[0].b[n-1:])
	}
	if shownKept(9, "", "", []byte("not json")) != nil {
		t.Fatal("an input that is not JSON, no tool or folder, kept something")
	}
}
