package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/xterm"
)

// windowSink is a window's end of a session: the terminal bytes it is sent
// (the replay's SCROLLBACK, then the live OUTPUT), in order, and the
// controls.
type windowSink struct {
	mu       sync.Mutex
	bytes    [][]byte
	replay   string
	ready    bool
	received int
}

func (w *windowSink) WriteFrame(f []byte) error {
	fr, err := proto.Decode(f)
	if err != nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	switch fr.Type {
	case proto.TypeScrollback, proto.TypeOutput:
		w.bytes = append(w.bytes, append([]byte(nil), fr.Payload...))
		w.received += len(fr.Payload)
	case proto.TypeControl:
		var c struct {
			T      string `json:"t"`
			Replay string `json:"replay"`
		}
		if json.Unmarshal(fr.Payload, &c) == nil {
			switch c.T {
			case proto.CtlWelcome:
				w.replay = c.Replay
			case proto.CtlReady:
				w.ready = true
			}
		}
	}
	return nil
}

func (w *windowSink) Close(error) {}

// since is the bytes sent from the k-th part on, and the count of parts.
func (w *windowSink) since(k int) ([][]byte, int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([][]byte(nil), w.bytes[k:]...), len(w.bytes)
}

func (w *windowSink) holds(text string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	var b strings.Builder
	for _, p := range w.bytes {
		b.Write(p)
	}
	return strings.Contains(b.String(), text)
}

// lateWindow is a window that asked for the terminal's state: xterm.js in a
// browser where the differential spec runs this test (XTERM_WINDOW_DIR
// names the folder it hands the bytes over in), and the server's own port
// of it besides, both fed every byte the session sent the window. Its
// selection is xterm.js's own of its first two lines (selectLines(0, 1)).
type lateWindow struct {
	t                     *testing.T
	sink                  *windowSink
	model                 *xterm.Terminal
	cols, rows, retention int
	fed                   int
	dir                   string
	browser               bool
}

func newLateWindow(t *testing.T, sink *windowSink, cols, rows, retention int) *lateWindow {
	dir := os.Getenv("XTERM_WINDOW_DIR")
	return &lateWindow{t: t, sink: sink, model: xterm.New(xterm.Options{Cols: cols, Rows: rows, Scrollback: retention}),
		cols: cols, rows: rows, retention: retention, dir: dir, browser: dir != ""}
}

// selection feeds both windows what the session sent since the last step,
// and answers xterm.js's selection of the first two lines (the port's where
// no browser runs it: the spec holds the two to the same, and does here).
func (w *lateWindow) selection(step string) string {
	w.t.Helper()
	parts, n := w.sink.since(w.fed)
	w.fed = n
	for _, p := range parts {
		w.model.Write(p)
	}
	own := firstTwoRows(w.model)
	if !w.browser {
		return own
	}
	enc := make([]string, len(parts))
	for i, p := range parts {
		enc[i] = base64.StdEncoding.EncodeToString(p)
	}
	b, err := json.Marshal(map[string]any{"step": step, "parts": enc, "cols": w.cols, "rows": w.rows, "retention": w.retention})
	if err != nil {
		w.t.Fatal(err)
	}
	path := filepath.Join(w.dir, step+".json")
	if err := os.WriteFile(path+".new", b, 0o600); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		w.t.Fatal(err)
	}
	// The page writes its answer by renaming it into place; the wait bounds
	// a page that never answers (its own steps are each bounded).
	answer := filepath.Join(w.dir, step+".selection")
	end := time.Now().Add(5 * time.Minute)
	for {
		if raw, err := os.ReadFile(answer); err == nil {
			got := string(raw)
			if got != own {
				w.t.Errorf("%s: xterm.js selects %q, the port %q", step, got, own)
			}
			return got
		}
		if time.Now().After(end) {
			w.t.Fatalf("%s: the page did not answer", step)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// firstTwoRows is what xterm.js's selection of a terminal's first two rows
// copies, both rows of its history: each row's text, a line's end between
// them unless the second continues the first.
func firstTwoRows(m *xterm.Terminal) string {
	top, _, _ := m.HistoryState()
	var rows []string
	var joined bool
	m.HistoryRows(top, top+2, func(text string, continued bool) {
		rows = append(rows, text)
		if len(rows) == 1 {
			joined = continued
		}
	})
	if len(rows) < 2 {
		return strings.Join(rows, "\n")
	}
	if joined {
		return rows[0] + rows[1]
	}
	return rows[0] + "\n" + rows[1]
}

// A window that asked for 1,000 lines of a history of 1,001 rows whose
// first two rows are one line: its first two lines, as its own terminal
// selects them, are output by both checks once the ring and the screen hold
// neither; and again after it has watched 500 more lines, its top moved by
// its own retention into another line whose start it let go.
func TestTheFirstLinesAWindowShowsAreOutput(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "tile", 80, 24)
	head, next := "abcdefghijklmnopqrst", "uvwxyzABCDEFGHIJKLMN"
	later, after := "nopqrstuvwxyzabcdefg", "HIJKLMNOPQRSTUVWXYZa"
	filler := func(i int) string { return fmt.Sprintf("a filler line %04d", i) }
	// Rows: 0 and 1 the hundred (P's and head), 2 next, the fillers, 500 and
	// 501 another hundred (Q's and later), 502 after, the fillers to row
	// 1023: 1,001 rows of history above the screen.
	var b strings.Builder
	b.WriteString(strings.Repeat("P", 80) + head + "\r\n" + next + "\r\n")
	for i := 3; i < 500; i++ {
		b.WriteString(filler(i) + "\r\n")
	}
	b.WriteString(strings.Repeat("Q", 80) + later + "\r\n" + after + "\r\n")
	for i := 503; i < 1024; i++ {
		b.WriteString(filler(i) + "\r\n")
	}
	s.print(b.String())
	const asked = 1000
	sink := &windowSink{}
	lines := asked
	sub, err := s.l.AttachWith(session.AttachOptions{Role: session.RoleView, Name: "Bo", State: &proto.StateAsk{Format: proto.StateFormat, Lines: &lines}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.l.Detach(sub) })
	waitUntil(t, "the window's replay", func() bool {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		return sink.ready
	})
	if sink.replay != proto.ReplayState {
		t.Fatalf("the window was sent %q", sink.replay)
	}
	win := newLateWindow(t, sink, 80, 24, asked)
	id := s.l.Info().ID
	x := e.srv.outputs
	judge := func(step string, quote string, lines ...string) {
		t.Helper()
		indexDrained(x)
		for _, src := range []string{"ring:", "screen:"} {
			for _, l := range lines {
				if sourceHolds(x, src+id, l) {
					t.Fatalf("%s: %s holds %q: the test proves nothing", step, src, l)
				}
			}
		}
		if now, waiting := judgeBoth(e, quote); now != verdictOutput || waiting != verdictOutput {
			t.Errorf("%s: the window's first two lines %q: %s and %s", step, quote, now, waiting)
		}
	}
	first := win.selection("replay")
	t.Logf("the replay's first two lines: %q", first)
	judge("the replay", first, head, next)
	more := make([]string, 500)
	for i := range more {
		more[i] = fmt.Sprintf("a line watched %04d", i)
	}
	s.print(strings.Join(more, "\r\n") + "\r\n")
	waitUntil(t, "the window's 500 more lines", func() bool { return sink.holds(more[len(more)-1]) })
	second := win.selection("watched")
	if second != later+"\n"+after {
		t.Fatalf("the window's first two lines after 500 more: %q: the test proves nothing", second)
	}
	judge("after 500 more lines", second, later, after)
}
