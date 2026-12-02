package xterm

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// The corpora of leg 0's three tests (the report's spike). A case is steps,
// each a chunk the program wrote (as one read of the terminal hands it on:
// some end inside a sequence or a character, as reads do) or a resize, and
// the cuts: the steps after which a window opens.

type step struct {
	W      []byte `json:"-"`
	B64    string `json:"w,omitempty"`
	Resize []int  `json:"r,omitempty"`
}

type corpusCase struct {
	Name       string   `json:"name"`
	Cols       int      `json:"cols"`
	Rows       int      `json:"rows"`
	Scrollback int      `json:"scrollback"`
	Steps      []step   `json:"steps"`
	Cuts       []cut    `json:"cuts"`
	Final      dump     `json:"final"`
	FinalOver  []string `json:"finalOver,omitempty"`
	// Unopened: the browser's terminals are not opened (no colours).
	Unopened bool `json:"unopened,omitempty"`
}

type cut struct {
	At      int      `json:"at"`
	Why     string   `json:"why"`
	State   []string `json:"state"` // base64, in the frames the session sends (frames)
	Bytes   int      `json:"bytes"`
	Nanos   int64    `json:"nanos"`
	Inexact []string `json:"inexact"`
	Model   dump     `json:"model"`
	// Over is what bounds of its own the model met by the cut: past them
	// it is not xterm.js, by design, and the port is not judged there.
	Over []string `json:"over,omitempty"`
	// JudgeCut: the writer says its state is exact at the cut (its notes,
	// if any, only later bytes can show); JudgeEnd: and after the rest.
	JudgeCut bool `json:"judgeCut"`
	JudgeEnd bool `json:"judgeEnd"`
	// JudgeShown: the writer says what shows is exact at the cut, the lists
	// keeping rows out of view (judged on what shows where JudgeCut is not);
	// JudgeShownEnd: and after the rest, which resizes nothing.
	JudgeShown    bool `json:"judgeShown"`
	JudgeShownEnd bool `json:"judgeShownEnd"`
	// Redraw is the steps after the cut up to and through the program's next
	// full redraw (0: none follows): what shows is judged there too.
	Redraw int `json:"redraw,omitempty"`
	// Selection is what xterm.js's selection of every line of the active
	// screen gives, made from HistoryRows (history_test.go).
	Selection string `json:"selection"`
	// StringCut: the cut is inside a string the model keeps none or only part
	// of (an OSC past its bound, a DCS, SOS, PM or APC). A late window says
	// nothing back after it, and ends as the watching one but for EndBut:
	// what the string does in a watching window and not in a late one.
	StringCut bool     `json:"stringCut,omitempty"`
	EndBut    []string `json:"endBut,omitempty"`
	// Fewer is the state written for a window that asked for fewer lines
	// than the history holds (the server's cut), where it holds two rows
	// or more.
	Fewer *fewerCut `json:"fewer,omitempty"`
}

// fewerCut is a state written with fewer lines than the history holds:
// the lines asked, the rows written (a line's first row the first, at most
// one wrapped line's rows less one fewer), whether no row kept begins a
// line (the cut then stays inside the line), the state's frames, and
// whether the writer says it is exact at the cut.
type fewerCut struct {
	Lines    int      `json:"lines"`
	Held     int      `json:"held"`
	Inside   bool     `json:"inside"`
	State    []string `json:"state"`
	JudgeCut bool     `json:"judgeCut"`
}

// fewerLines is the lines a window asks for at a cut of m's history: where
// a row of the history continues the one before, the cut there nearest the
// middle (so the writer's cut meets a wrapped line), else the newest half;
// 0 for a history under two rows.
func fewerLines(m *Terminal) int {
	b := m.normal
	if b.ybase < 2 {
		return 0
	}
	mid := b.ybase / 2
	for d := 0; d < b.ybase; d++ {
		for _, r := range []int{mid - d, mid + d} {
			if r >= 1 && r < b.ybase {
				if l := b.lines.get(r); l != nil && l.wrapped {
					return b.ybase - r
				}
			}
		}
	}
	return b.ybase - mid
}

// writeFewer is m's state for a window that asks for lines of history.
func writeFewer(m *Terminal, lines int) *fewerCut {
	res := serializeSafeLines(m, lines)
	held := lines - res.Omitted
	// Inside: every row from the cut on continues the one before, the
	// screen's first row too.
	b := m.normal
	inside := true
	for r := b.ybase - lines; r <= b.ybase && inside; r++ {
		l := b.lines.get(r)
		inside = l != nil && l.wrapped
	}
	return &fewerCut{Lines: lines, Held: held, Inside: inside, State: frames(res.Bytes), JudgeCut: res.Outcome != None && exactNow(res.Inexact) && len(m.over) == 0}
}

func w(s string) step { return step{W: []byte(s)} }

func resize(c, r int) step { return step{Resize: []int{c, r}} }

// promptBox is the redraw program's frames (web/e2e/fixtures/redraw): what it
// printed, then a coloured box drawn again in place 400 times, each inside a
// synchronized update; one frame is cut by reads inside a sequence and inside
// a character.
func promptBox() corpusCase {
	const cols, rows = 100, 30
	c := corpusCase{Name: "prompt box in synchronized updates", Cols: cols, Rows: rows, Scrollback: 5000}
	var hist strings.Builder
	for i := 1; i <= 200; i++ {
		fmt.Fprintf(&hist, "\x1b[38;5;%dmline %d\x1b[0m done \x1b[1;32m✓\x1b[0m café\r\n", 16+i%200, i)
	}
	c.Steps = append(c.Steps, w(hist.String()))
	rule := strings.Repeat("─", cols)
	box := func(n int) string {
		return "\x1b[38;2;200;120;50m" + rule + "\x1b[0m\r\n\x1b[1;34m> alpha box #" + fmt.Sprint(n) + "\x1b[0m \x1b[48;5;236m \x1b[0m\r\n\x1b[38;2;200;120;50m" + rule + "\x1b[0m"
	}
	c.Steps = append(c.Steps, w(box(1)))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "after the first box"})
	for n := 2; n <= 400; n++ {
		frame := "\x1b[?2026h\r\x1b[2A\x1b[J" + box(n) + "\x1b[?2026l"
		switch n {
		case 200:
			// Three reads: inside a colour's sequence, inside a "─".
			i := strings.Index(frame, "200;1")
			j := strings.Index(frame, "─") + 1
			c.Steps = append(c.Steps, w(frame[:i+4]))
			c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "frame 200 cut inside an SGR's parameters, inside a synchronized update"})
			c.Steps = append(c.Steps, w(frame[i+4:j]))
			c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "frame 200 cut inside a UTF-8 character"})
			c.Steps = append(c.Steps, w(frame[j:]))
		default:
			c.Steps = append(c.Steps, w(frame))
		}
		if n == 199 {
			c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "after frame 199"})
		}
	}
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "after frame 400"})
	c.Steps = append(c.Steps, w("\r\n\x1b[33mdone\x1b[0m $ "))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "after a prompt the program printed last"})
	c.Steps = append(c.Steps, w("ls\r\n"))
	return c
}

// edgeWidths puts wide, combining and emoji characters at each of the last
// three columns, REP after a wide character, and prints with insert mode on.
func edgeWidths() corpusCase {
	const cols, rows = 20, 12
	c := corpusCase{Name: "widths at the edge", Cols: cols, Rows: rows, Scrollback: 5000}
	samples := []string{"日本", "🚀", "✅", "e\u0301", "👍🏽", "👩\u200d💻", "☁\ufe0f", "\u1100\u1161", "─│┌"}
	row := 1
	for _, s := range samples {
		for col := cols - 2; col <= cols; col++ {
			c.Steps = append(c.Steps, w(fmt.Sprintf("\x1b[%d;%dH\x1b[3%dm%s\x1b[0m", row, col, row%8, s)))
			row++
			if row > rows {
				row = 1
				c.Steps = append(c.Steps, w("\x1b[H\x1b[2J"))
			}
		}
		c.Steps = append(c.Steps, w(fmt.Sprintf("\x1b[%d;1H%s|", row, strings.Repeat(s, 12))))
		c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "after " + fmt.Sprintf("%q", s) + " at the edge and wrapping"})
		row++
		if row > rows {
			row = 1
		}
	}
	// A base character and its mark in two reads; the window opens between.
	c.Steps = append(c.Steps, w("\x1b[3;5Hcafe"))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "between a character and the mark that joins it"})
	c.Steps = append(c.Steps, w("\u0301!"))
	// A wide character's bytes in two reads.
	r := []byte("🚀")
	c.Steps = append(c.Steps, w("\x1b[4;18H"+string(r[:2])))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "inside a four-byte character at the edge"})
	c.Steps = append(c.Steps, w(string(r[2:])+"x"))
	// REP after a wide character, and after a plain one at the last column.
	c.Steps = append(c.Steps, w("\x1b[6;1H日\x1b[12b"))
	c.Steps = append(c.Steps, w("\x1b[7;19Hab"))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "the cursor waiting past the last column"})
	c.Steps = append(c.Steps, w("\x1b[3bZ"))
	// Insert mode on, printing in the middle of a line with a wide character.
	c.Steps = append(c.Steps, w("\x1b[9;1H0123456789日本ABCDEF\x1b[9;4H\x1b[4h"))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "insert mode on"})
	c.Steps = append(c.Steps, w("XY漢\x1b[4l\x1b[10;1Hend"))
	return c
}

// resizeMiddle writes long coloured lines that wrap, makes the terminal
// smaller and then larger with output between, and opens a window while the
// alternate screen is up.
func resizeMiddle(scrollback int) corpusCase {
	c := corpusCase{Name: fmt.Sprintf("resize in the middle, scrollback %d", scrollback), Cols: 120, Rows: 30, Scrollback: scrollback}
	var b strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&b, "\x1b[3%dm%04d ", i%8, i)
		for k := 0; k < 25; k++ {
			fmt.Fprintf(&b, "word%02d日 ", k)
		}
		b.WriteString("\x1b[0m\r\n")
	}
	c.Steps = append(c.Steps, w(b.String()))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "300 wrapped lines at 120 columns"})
	c.Steps = append(c.Steps, resize(80, 24))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "after a resize to 80 x 24"})
	c.Steps = append(c.Steps, w("\x1b[1;35mafter the first resize, a line long enough to wrap at eighty columns and more besides it\x1b[0m\r\n$ "))
	c.Steps = append(c.Steps, resize(100, 40))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "after a resize to 100 x 40"})
	c.Steps = append(c.Steps, w("echo hi\r\nhi\r\n$ "))
	c.Steps = append(c.Steps, w("\x1b[?1049h\x1b[H\x1b[2J\x1b[44m\x1b[2;3Hfull-screen program\x1b[0m\x1b[5;1H\x1b[7mstatus\x1b[0m\x1b[3;10r\x1b[4;1H"))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "the alternate screen up, with a scroll region"})
	c.Steps = append(c.Steps, w("line in region\r\n\x1b[r"))
	c.Steps = append(c.Steps, resize(90, 30))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "the alternate screen up after a resize"})
	c.Steps = append(c.Steps, w("\x1b[?1049l"))
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "the alternate screen left"})
	c.Steps = append(c.Steps, w("back $ "))
	return c
}

func corpora() []corpusCase {
	cs := append([]corpusCase{promptBox(), edgeWidths(), resizeMiddle(5000), resizeMiddle(200)}, fullScreenCases()...)
	return append(cs, everydayCases()...)
}

func apply(t *Terminal, s step) {
	if s.Resize != nil {
		t.Resize(s.Resize[0], s.Resize[1])
		return
	}
	t.Write(s.W)
}

// frames cuts the state into the SCROLLBACK frames the session sends it in
// (internal/session's writeReplay): FrameEnd at proto.MaxOutput.
func frames(b []byte) []string {
	var out []string
	for len(b) > 0 {
		n := FrameEnd(b, proto.MaxOutput)
		out = append(out, base64.StdEncoding.EncodeToString(b[:n]))
		b = b[n:]
	}
	return out
}

func fill(c *corpusCase, withState bool) {
	for i := range c.Steps {
		if c.Steps[i].W != nil {
			c.Steps[i].B64 = base64.StdEncoding.EncodeToString(c.Steps[i].W)
		}
	}
	for k := range c.Cuts {
		m := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
		for _, s := range c.Steps[:c.Cuts[k].At] {
			apply(m, s)
		}
		if withState {
			start := time.Now()
			res := serializeSafe(m)
			c.Cuts[k].Nanos = time.Since(start).Nanoseconds()
			c.Cuts[k].State = frames(res.Bytes)
			c.Cuts[k].Bytes = len(res.Bytes)
			c.Cuts[k].Inexact = res.Inexact
			c.Cuts[k].JudgeCut = exactNow(res.Inexact) && len(m.over) == 0
			c.Cuts[k].JudgeEnd = exactAfter(res.Inexact) && len(m.over) == 0
			c.Cuts[k].JudgeShown = exactShown(res.Inexact) && len(m.over) == 0
			c.Cuts[k].JudgeShownEnd = c.Cuts[k].JudgeShown && shownAfter(res.Inexact) && !restResizes(c.Steps[c.Cuts[k].At:])
			if lines := fewerLines(m); lines > 0 {
				c.Cuts[k].Fewer = writeFewer(m, lines)
			}
		}
		c.Cuts[k].Model = dumpTerminal(m)
		c.Cuts[k].Selection = selectionOf(m)
		c.Cuts[k].Over = slices.Clone(m.over)
	}
	m := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
	for _, s := range c.Steps {
		apply(m, s)
	}
	c.Final = dumpTerminal(m)
	c.FinalOver = slices.Clone(m.over)
}

// serializeSafe is Serialize, with a panic of the writer (leg 3's) said as
// an inexactness rather than ending the run.
func serializeSafe(m *Terminal) (res SerializeResult) {
	return serializeSafeLines(m, m.scrollback)
}

// serializeSafeLines is serializeSafe with lines of history asked.
func serializeSafeLines(m *Terminal, lines int) (res SerializeResult) {
	defer func() {
		if r := recover(); r != nil {
			res = SerializeResult{Outcome: None, Inexact: []string{fmt.Sprintf("the writer panicked: %v", r)}}
		}
	}()
	return m.Snapshot().Serialize(MaxStateBytes, lines)
}

// generatedSeed fixes the generated cases.
const generatedSeed = 1228

// TestExportDifferentialCases writes the corpora with the model's state and
// dump at each cut for the browser's differential test, when
// XTERM_DIFF_OUT names the file.
func TestExportDifferentialCases(t *testing.T) {
	out := os.Getenv("XTERM_DIFF_OUT")
	if out == "" {
		t.Skip("XTERM_DIFF_OUT not set: the browser's differential test sets it")
	}
	cases := append(corpora(), handlerCorpora()...)
	n := 2000
	if v := os.Getenv("XTERM_GEN"); v != "" {
		fmt.Sscan(v, &n)
	}
	gen := generatedCases(generatedSeed, n)
	if only := os.Getenv("XTERM_ONLY"); only != "" {
		// One generated case, cut after every step: the first cut that
		// differs names the step that did it.
		var k int
		fmt.Sscan(only, &k)
		c := generatedCases(generatedSeed, k+1)[k]
		if os.Getenv("XTERM_SPLIT") == "1" {
			// Each write cut before every ESC, to find the sequence.
			var steps []step
			for _, st := range c.Steps {
				if st.Resize != nil {
					steps = append(steps, st)
					continue
				}
				b := st.W
				for len(b) > 0 {
					i := 1
					for i < len(b) && b[i] != 0x1b {
						i++
					}
					steps = append(steps, step{W: b[:i]})
					b = b[i:]
				}
			}
			c.Steps = steps
		}
		c.Cuts = nil
		for i := range c.Steps {
			c.Cuts = append(c.Cuts, cut{At: i + 1, Why: fmt.Sprintf("after step %d", i)})
		}
		cases, gen = nil, []corpusCase{c}
	}
	for i := range cases {
		fill(&cases[i], true)
	}
	for i := range gen {
		fill(&gen[i], true)
	}
	cases = append(cases, gen...)
	b, err := json.Marshal(map[string]any{"cases": cases})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestModelAgainstItself feeds a second model the first's written state and
// then the same bytes, and compares the two: the writer against the port,
// without a browser (the browser's test compares both against xterm.js).
func TestModelAgainstItself(t *testing.T) {
	selfTest(t, corpora(), t.Errorf)
}

// TestModelAgainstItselfHandlers runs the handler corpora the same way.
func TestModelAgainstItselfHandlers(t *testing.T) {
	selfTest(t, handlerCorpora(), t.Errorf)
}

func selfTest(t *testing.T, cases []corpusCase, report func(string, ...any)) {
	t.Helper()
	for _, c := range cases {
		for _, k := range c.Cuts {
			a := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
			for _, s := range c.Steps[:k.At] {
				apply(a, s)
			}
			res := serializeSafe(a)
			// The window that opens is at the session's size then.
			cols, rows := a.Size()
			b := New(Options{Cols: cols, Rows: rows, Scrollback: c.Scrollback})
			for _, f := range frames(res.Bytes) {
				raw, _ := base64.StdEncoding.DecodeString(f)
				b.Write(raw)
			}
			where := fmt.Sprintf("%s, %s", c.Name, k.Why)
			if !exactNow(res.Inexact) {
				t.Logf("%s: written inexactly: %v", where, res.Inexact)
				continue
			}
			compareDumps(report, where+": at the cut", dumpTerminal(a), dumpTerminal(b))
			if !exactAfter(res.Inexact) {
				continue
			}
			for _, s := range c.Steps[k.At:] {
				apply(a, s)
				apply(b, s)
			}
			compareDumps(report, where+": at the end", dumpTerminal(a), dumpTerminal(b))
		}
	}
}

func sameDump(a, b dump) bool { return reflect.DeepEqual(a, b) }

func compareDumps(report func(string, ...any), where string, a, b dump) {
	if reflect.DeepEqual(a, b) {
		return
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	report("%s: the states differ: %s", where, firstDiff(a, b, string(ja), string(jb)))
}

func firstDiff(a, b dump, ja, jb string) string {
	for _, p := range []struct {
		name string
		x, y bufDump
	}{{"normal", a.Normal, b.Normal}, {"alt", a.Alt, b.Alt}} {
		for i := 0; i < min(len(p.x.Lines), len(p.y.Lines)); i++ {
			if p.x.Lines[i] != p.y.Lines[i] {
				return fmt.Sprintf("%s line %d:\n  %s\n  %s", p.name, i, p.x.Lines[i], p.y.Lines[i])
			}
		}
		p.x.Lines, p.y.Lines = nil, nil
		if !reflect.DeepEqual(p.x, p.y) {
			return fmt.Sprintf("%s: %+v vs %+v", p.name, p.x, p.y)
		}
	}
	a.Normal, a.Alt, b.Normal, b.Alt = bufDump{}, bufDump{}, bufDump{}, bufDump{}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return fmt.Sprintf("\n  %s\n  %s", x, y)
}
