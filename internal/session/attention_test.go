package session

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

func TestScannerEvents(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
		want   []Event
	}{
		{"bare bell", []string{"hello\a world"}, []Event{{Source: SourceBell}}},
		{"two bells", []string{"\a\a"}, []Event{{Source: SourceBell}, {Source: SourceBell}}},
		{"bell inside window title is not a bell", []string{"\x1b]0;my title\a"}, []Event{{Source: SourceTitle, Message: "my title"}}},
		{"title with ST then bell", []string{"\x1b]2;title\x1b\\\a"}, []Event{{Source: SourceTitle, Message: "title"}, {Source: SourceBell}}},
		{"osc 9", []string{"\x1b]9;Claude needs your input\a"}, []Event{{Source: SourceOSC, Message: "Claude needs your input"}}},
		{"osc 9 split across chunks", []string{"\x1b]9;wait", "ing for approval\x1b\\"}, []Event{{Source: SourceOSC, Message: "waiting for approval"}}},
		{"osc 777 notify", []string{"\x1b]777;notify;Codex;turn complete\a"}, []Event{{Source: SourceOSC, Message: "Codex: turn complete"}}},
		{"osc 777 other", []string{"\x1b]777;other;x\a"}, nil},
		{"csi bell after sgr", []string{"\x1b[31m\a\x1b[0m"}, []Event{{Source: SourceBell}}},
		{"esc split from bracket", []string{"\x1b", "]9;split esc\a"}, []Event{{Source: SourceOSC, Message: "split esc"}}},
		{"hyperlink osc ignored", []string{"\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\"}, nil},
		{"truncated message", []string{"\x1b]9;" + strings.Repeat("m", 400) + "\a"}, []Event{{Source: SourceOSC, Message: strings.Repeat("m", 200)}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var s Scanner
			var got []Event
			for _, ch := range c.chunks {
				got = append(got, s.Scan([]byte(ch))...)
			}
			if len(got) != len(c.want) {
				t.Fatalf("got %+v want %+v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("event %d: got %+v want %+v", i, got[i], c.want[i])
				}
			}
		})
	}
}

// The scanner tells a notification that ends a sequence begun in an earlier
// chunk (Carried), and a chunk that ends inside one begun before it
// (Through), so that the session can give the notification the turn its
// sequence began in.
func TestScannerTellsSequencesBegunBefore(t *testing.T) {
	var s Scanner
	for i, c := range []struct {
		chunk            string
		events           int
		carried, through bool
	}{
		{"x\x1b]9;one", 0, false, false},         // begun here
		{" two", 0, false, true},                 // through
		{" three\a\a\x1b]9;new", 2, true, false}, // ends it, a bell, begins another
		{"er\a", 1, true, false},                 // ends the one begun before
		{"\x1b]9;whole\a", 1, false, false},      // begun and ended here
		{"\x1b]9;a\x1bX", 0, false, false},       // abandoned for another sequence, begun here
		{"\x1b]9;b\a", 1, false, false},          // a new one, begun here
	} {
		got := s.Scan([]byte(c.chunk))
		if len(got) != c.events || s.Carried() != c.carried || s.Through() != c.through {
			t.Fatalf("chunk %d %q: %d events, carried %v, through %v", i, c.chunk, len(got), s.Carried(), s.Through())
		}
	}
}

func TestCleanMessage(t *testing.T) {
	if got := CleanMessage("  hi\x00there\x1b[0m  "); got != "hithere[0m" {
		t.Fatalf("got %q", got)
	}
	// Words cut where white space stands are at their bound all the same,
	// cleaned once or again; words that were not cut are trimmed.
	head, gap := strings.Repeat("x", MaxAttentionMessage-10), strings.Repeat(" ", 20)
	for name, c := range map[string]struct{ in, want string }{
		"more words than fit":          {head + gap + "and many more", head + " and many"},
		"white space again":            {head + gap + "and" + gap + "many more", head + " and many"},
		"its last space at the bound":  {strings.Repeat("x", MaxAttentionMessage-1) + gap + "y", strings.Repeat("x", MaxAttentionMessage-1)},
		"white space was all too many": {head + gap + "and", head + " and"},
		"white space alone past it":    {head + gap, head},
		"a character across the bound": {strings.Repeat("x", 496) + strings.Repeat(" ", 8) + "\U0001F600", strings.Repeat("x", 496)},
		"words that fit after a gap":   {strings.Repeat("x", 480) + strings.Repeat(" ", 19) + "é and more", strings.Repeat("x", 480) + " é and more"},
		"a long word of wide letters":  {strings.Repeat("x", 497) + "\U0001F600", strings.Repeat("x", 497)},
	} {
		got := CleanMessage(c.in)
		if j, err := json.Marshal(got); err != nil || got != c.want || CleanMessage(got) != got || !utf8.ValidString(got) || len(j)-2 > MaxAttentionMessage {
			t.Errorf("%s: %d bytes ending %q, then %d", name, len(got), got[max(0, len(got)-12):], len(CleanMessage(got)))
		}
	}
	if got := CleanMessage(strings.Repeat("x", 600)); len(got) != MaxAttentionMessage {
		t.Fatalf("len %d", len(got))
	}
}

// Words the server cuts for an attention say so, wherever white space stood:
// at their bound, with "…" at their end, and the same cleaned again (#1436).
func TestCleanAttentionMarksItsCut(t *testing.T) {
	for name, in := range map[string]string{
		"white space at the start":  "    " + strings.Repeat("x", 700),
		"white space at the cut":    strings.Repeat("x", 492) + strings.Repeat(" ", 8) + "and a clause",
		"a character across it":     strings.Repeat("x", 495) + "\U0001F600 and more",
		"control characters inside": strings.Repeat("x\x00", 600),
	} {
		got := CleanAttention(in)
		if len(got) < MaxAttentionMessage-3 || len(got) > MaxAttentionMessage || !strings.HasSuffix(got, "…") || !utf8.ValidString(got) || CleanAttention(got) != got || CleanMessage(got) != got {
			t.Errorf("%s: %d bytes ending %q", name, len(got), got[max(0, len(got)-12):])
		}
	}
	whole := strings.Repeat("x", MaxAttentionMessage)
	for in, want := range map[string]string{"  hi\x00there ": "hithere", whole: whole, "  " + whole + "  ": whole} {
		if got := CleanAttention(in); got != want {
			t.Errorf("not cut: %d bytes, want %d", len(got), len(want))
		}
	}
}

func TestCleanName(t *testing.T) {
	cases := map[string]string{
		"  Priya Shah ":          "Priya Shah",
		"":                       "guest",
		"   ":                    "guest",
		"a\x00b\x1bc":            "abc",
		strings.Repeat("x", 100): strings.Repeat("x", 40),
		"é🙂":                     "é🙂",
	}
	for in, want := range cases {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

// A name drops the invisible format characters that would turn what is
// drawn after it around or hide in it: the overrides, embeddings and
// isolates of a direction, its marks, the zero-width space, the byte order
// mark, the word joiner, the soft hyphen, the tags (#1171). It keeps the
// zero-width joiner and non-joiner, which scripts and emoji need.
func TestCleanNameDropsTheFormatCharactersANameHasNoUseFor(t *testing.T) {
	for _, tc := range []struct{ what, in, want string }{
		{"a right-to-left override", "Ada\u202erotcudnoC", "AdarotcudnoC"},
		{"every override and embedding", "\u202a\u202b\u202c\u202dAda\u202e", "Ada"},
		{"the isolates", "\u2066\u2067\u2068Conductor\u2069", "Conductor"},
		{"the marks of a direction", "A\u200ed\u200fa\u061c", "Ada"},
		{"a zero-width space and a byte order mark", "\ufeffAd\u200ba", "Ada"},
		{"the word joiner and an invisible operator", "Ad\u2060a\u2062", "Ada"},
		{"a soft hyphen", "A\u00adda", "Ada"},
		{"a tag", "Ada\U000e0041", "Ada"},
		{"nothing left", "\u202e\u2066", "guest"},
		{"a non-joiner a script needs", "mi\u200ckhaham", "mi\u200ckhaham"},
		{"a joiner an emoji needs", "\U0001f469\u200d\U0001f4bb", "\U0001f469\u200d\U0001f4bb"},
	} {
		if got := CleanName(tc.in); got != tc.want {
			t.Errorf("%s: CleanName(%+q) = %+q, want %+q", tc.what, tc.in, got, tc.want)
		}
	}
}

func TestCleanNameIsOneLineWithAGuestDefault(t *testing.T) {
	if proto.MaxNameLen != 40 {
		t.Fatalf("MaxNameLen is %d; the cases below are written for 40", proto.MaxNameLen)
	}
	for _, tc := range []struct{ in, want string }{
		{"", "guest"},
		{"  ", "guest"},
		{"\x07\x1b", "guest"},
		{"Priya", "Priya"},
		{" a\tb\nc ", "abc"},
		{"x\x7fy", "xy"},
		{strings.Repeat("é", 45), strings.Repeat("é", 40)},         // 40 runes, not 40 bytes
		{" " + strings.Repeat("é", 45), strings.Repeat("é", 40)},   // trimmed before the cut
		{strings.Repeat("a", 39) + "  b", strings.Repeat("a", 39)}, // the cut ends in a space, trimmed after
	} {
		if got := CleanName(tc.in); got != tc.want {
			t.Errorf("CleanName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The scanner reports a program status, OSC 7501, ended by BEL or ST, as a
// status event with its state, kind and app: Codex 0.163's kindless shape
// and 0.164's with a kind, the fields in any order, an unknown field
// ignored, a kind kept only with blocked; one split between two reads once
// whole; and one it does not understand (a state or a kind it does not
// know, no state, one cut at the capture) as the state unknown, a state
// declared, not nothing. The BEL that ends it is no bell.
func TestTheScannerReportsProgramStatuses(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
		want   []Event
	}{
		{"0.163 blocked, no kind", []string{"\x1b]7501;state=blocked:app=codex\x1b\\"}, []Event{{Source: SourceStatus, Message: StatusBlocked, App: "codex"}}},
		{"0.164 blocked with a kind, BEL", []string{"\x1b]7501;state=blocked:app=codex:kind=question\a"}, []Event{{Source: SourceStatus, Message: StatusBlocked, Kind: "question", App: "codex"}}},
		{"working, fields in another order, one unknown", []string{"\x1b]7501;app=codex:extra=1:state=working\x1b\\"}, []Event{{Source: SourceStatus, Message: StatusWorking, App: "codex"}}},
		{"a kind with working is dropped", []string{"\x1b]7501;state=working:kind=permission\x1b\\"}, []Event{{Source: SourceStatus, Message: StatusWorking}}},
		{"done, error, idle, clear", []string{"\x1b]7501;state=done:app=codex\x1b\\\x1b]7501;state=error\x1b\\\x1b]7501;state=idle\x1b\\\x1b]7501;state=clear\x1b\\"},
			[]Event{{Source: SourceStatus, Message: StatusDone, App: "codex"}, {Source: SourceStatus, Message: StatusError}, {Source: SourceStatus, Message: StatusIdle}, {Source: SourceStatus, Message: StatusClear}}},
		{"split between reads", []string{"\x1b]7501;state=bloc", "ked:app=codex:kind=auth\x1b\\"}, []Event{{Source: SourceStatus, Message: StatusBlocked, Kind: "auth", App: "codex"}}},
		{"an unknown state", []string{"\x1b]7501;state=paused:app=codex\x1b\\"}, []Event{{Source: SourceStatus, Message: StatusUnknown, App: "codex"}}},
		{"an unknown kind", []string{"\x1b]7501;state=blocked:app=codex:kind=review\x1b\\"}, []Event{{Source: SourceStatus, Message: StatusUnknown, App: "codex"}}},
		{"no state", []string{"\x1b]7501;app=codex\x1b\\"}, []Event{{Source: SourceStatus, Message: StatusUnknown, App: "codex"}}},
		{"cut at the capture", []string{"\x1b]7501;state=working:app=" + strings.Repeat("c", 400) + "\x1b\\"}, []Event{{Source: SourceStatus, Message: StatusUnknown}}},
		{"then a bell", []string{"\x1b]7501;state=working\a\a"}, []Event{{Source: SourceStatus, Message: StatusWorking}, {Source: SourceBell}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var s Scanner
			var got []Event
			for _, ch := range c.chunks {
				got = append(got, s.Scan([]byte(ch))...)
			}
			if fmt.Sprint(got) != fmt.Sprint(c.want) {
				t.Fatalf("events %+v, want %+v", got, c.want)
			}
		})
	}
}

// A label longer than a choice's bound is cut with an ellipsis, where a
// word ends when one ends near the bound: Claude Code's choices read off
// its dialogs are often longer (#288).
func TestALongChoiceIsCutWhereAWordEnds(t *testing.T) {
	for in, want := range map[string]string{
		"Yes, and switch to BYPASS PERMISSIONS (no further prompts) for this session":                                     "Yes, and switch to BYPASS PERMISSIONS (no further prompts)…",
		"Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session (shift+tab)": "Yes, and switch to accept edits (auto-approve file edits…",
		strings.Repeat("l", 70):  strings.Repeat("l", MaxOptionLabel-1) + "…",
		"Yes, and use auto mode": "Yes, and use auto mode",
	} {
		got := CleanOptions([]Option{{Label: in, Input: "1"}})
		if len(got) != 1 || got[0].Label != want || len([]rune(got[0].Label)) > MaxOptionLabel {
			t.Errorf("%q: %+v", in, got)
		}
	}
}
