package session

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

// The session draws a tool step's line as its row does: the fixture the
// page's test reads too (PermissionQuestion.test.ts,
// drawsTheFixtureAsTheSessionKeepsIt) holds made-up inputs with every kind
// of mark the page draws and the text each is drawn as in one line. A
// character whose mark the session does not draw as the page does fails
// here.
func TestTheSessionDrawsAStepsLineAsItsRowDoes(t *testing.T) {
	raw, err := os.ReadFile("../../web/app/utils/hiddenMarks.drawn.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		In   string `json:"in"`
		Line string `json:"line"`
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
		if got := drawnText(c.In, false, false); got != c.Line {
			t.Errorf("%q in one line: %q, the page draws %q", c.In, got, c.Line)
		}
	}
}
