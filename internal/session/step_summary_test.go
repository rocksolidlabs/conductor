package session

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestAStepsSummaryIsWhatTheWireSends: a tool step's summary is cleaned
// once (stepSummary), cut on a character's boundary at its bound: a
// two-byte letter across the bound is left out whole, and what the entry
// keeps is valid UTF-8 the wire's cleaning leaves as it is (wireText), so
// that its row draws what stepShown keeps. A byte that is not UTF-8 within
// the bound is read as U+FFFD, as before; control characters go.
func TestAStepsSummaryIsWhatTheWireSends(t *testing.T) {
	row := "Shelf\u200blabel amber 4417"
	for _, c := range []struct{ in, want string }{
		{strings.Repeat(" ", 475) + row + "é and the rest", row},
		{strings.Repeat("a", 498) + "é", strings.Repeat("a", 498) + "é"},
		{strings.Repeat("a", 499) + "é", strings.Repeat("a", 499)},
		{strings.Repeat("a", 498) + "€", strings.Repeat("a", 498)},
		{"ls\x00 -la\x1b[31m \xff end\n\tnext", "ls -la[31m � end next"},
	} {
		got := stepSummary(c.in)
		if got != c.want || !utf8.ValidString(got) || wireText(got) != got {
			t.Errorf("stepSummary(%q) = %q, want %q (wire %q)", c.in, got, c.want, wireText(got))
		}
		if shown := stepShown(got); shown != nil && bytes.Contains(bytes.Join(shown, nil), []byte("�")) != strings.Contains(c.want, "�") {
			t.Errorf("%q kept as drawn %q", got, shown)
		}
	}
}
