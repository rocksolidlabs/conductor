package session

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// yardStream is a fixed stream of the issue's program's kind (issue 1228,
// web/e2e/fixtures/redraw/redraw.py), in chunks the pump reads whole: lines
// an agent's CLI printed, with colours, then the box under them (a rule as
// wide as the terminal, the prompt, a rule), drawn again in place 400 times
// inside synchronized updates (the cursor up to the box's first line, the
// rows from there erased, the box), as a CLI's spinner does while its agent
// works.
func yardStream(cols int) (chunks []string, total int) {
	const lines, draws = 1500, 400
	var b strings.Builder
	for i := 1; i <= lines; i++ {
		fmt.Fprintf(&b, "\x1b[2m%4d\x1b[22m the agent read \x1b[36mweb/app/pages/yard.vue\x1b[39m and wrote line %d\r\n", i, i)
	}
	rule := strings.Repeat("=", cols)
	box := func(n int) string { return rule + "\r\n" + fmt.Sprintf("> tile box #%d", n) + "\r\n" + rule }
	b.WriteString(box(1))
	for n := 2; n <= draws+1; n++ {
		b.WriteString("\x1b[?2026h\r\x1b[2A\x1b[J" + box(n) + "\x1b[?2026l")
	}
	s := b.String()
	for len(s) > 0 {
		n := min(len(s), 8<<10)
		chunks = append(chunks, s[:n])
		s = s[n:]
	}
	return chunks, b.Len()
}

// sentBeforeLive is what a viewer was sent before its first live frame:
// every frame's bytes (its type byte too), the terminal's part of them (the
// welcome and the SCROLLBACK frames), and what its welcome said follows.
type sentBeforeLive struct {
	all, terminal int
	replay        string
}

func beforeLive(t *testing.T, sink *chanSink) (sentBeforeLive, bool) {
	t.Helper()
	var got sentBeforeLive
	for i := range sink.count() {
		raw := sink.frame(i)
		f, err := proto.Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case f.Type == proto.TypeOutput:
			return got, true
		case f.Type == proto.TypeScrollback:
			got.terminal += len(raw)
		case ctlType(f) == proto.CtlWelcome:
			got.terminal += len(raw)
			got.replay = string(stateWelcome(t, f).Replay)
			if got.replay == "" {
				got.replay = "unsaid (raw)"
			}
		}
		got.all += len(raw)
	}
	return got, false
}

// What a Yard of twelve tiles is sent (issue 1228): twelve sessions that
// printed the same stream at 200 x 50, the replay the server keeps at its
// default (256 KiB), each with one viewer that asks for a state of 1,000
// lines (a tile's retention, TILE_SCROLLBACK) and one that does not (today's
// raw replay); the bytes each is sent before its first live frame, logged.
// A measure, not a gate: it fails only where a viewer never got its live
// frame, or a viewer that asked was not given a state. The viewers follow
// the session's size; the process's budget for states being written is one
// of the test's own, shared by the twelve as the process's is.
func TestWhatAYardOfTwelveTilesIsSent(t *testing.T) {
	const tiles, cols, rows = 12, 200, 50
	chunks, total := yardStream(cols)
	process := newStateBudget(processStateBudget)
	type tile struct {
		s           *Local
		w           *pumpedWriter
		asks, plain *chanSink
		subs        [2]*Subscription
	}
	yard := make([]*tile, tiles)
	for i := range yard {
		p := newFakeProc()
		s := NewLocal(Info{ID: fmt.Sprintf("tile-%d", i), Cwd: realDir(t, t.TempDir()), Cols: cols, Rows: rows}, p, Options{Model: true})
		t.Cleanup(func() { p.exit() })
		s.budgets = [2]*stateBudget{newStateBudget(sessionStateBudget), process}
		w := newPumpedWriter(t, s, p)
		for _, c := range chunks {
			w.write(c)
		}
		yard[i] = &tile{s: s, w: w, asks: newChanSink(false), plain: newChanSink(false)}
	}
	for _, y := range yard {
		var err error
		if y.subs[0], err = y.s.AttachWith(AttachOptions{Role: RoleView, Name: "tile", State: askFor(1000)}, y.asks); err != nil {
			t.Fatal(err)
		}
		if y.subs[1], err = y.s.AttachWith(AttachOptions{Role: RoleView, Name: "tile"}, y.plain); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			y.s.Detach(y.subs[0])
			y.s.Detach(y.subs[1])
		})
	}
	// Live output only once every viewer has been handed all it was sent
	// at its attach (the replays are written on the viewers' own goroutines).
	for i, y := range yard {
		if !waitFor(30*time.Second, func() bool { return y.subs[0].drained() && y.subs[1].drained() }) {
			t.Fatalf("tile %d: a viewer was never handed its replay", i)
		}
		y.w.write("\x1b[?2026h\r\x1b[2A\x1b[J" + "live\x1b[?2026l")
	}
	var asked, plain []sentBeforeLive
	for i, y := range yard {
		for k, sink := range []*chanSink{y.asks, y.plain} {
			var got sentBeforeLive
			if !waitFor(30*time.Second, func() bool {
				var ok bool
				got, ok = beforeLive(t, sink)
				return ok
			}) {
				t.Fatalf("tile %d, viewer %d: no live frame", i, k)
			}
			if k == 0 {
				asked = append(asked, got)
			} else {
				plain = append(plain, got)
			}
		}
	}
	report := func(name string, vs []sentBeforeLive) {
		lo, hi, sum, term := vs[0].all, vs[0].all, 0, 0
		kinds := map[string]int{}
		for _, v := range vs {
			lo, hi = min(lo, v.all), max(hi, v.all)
			sum += v.all
			term += v.terminal
			kinds[v.replay]++
		}
		t.Logf("%s: each sent %d to %d bytes before its first live frame (the welcome and the terminal's frames: %d on average); the twelve %d bytes; welcomes %v",
			name, lo, hi, term/len(vs), sum, kinds)
	}
	t.Logf("the stream: %d bytes at %d x %d, the replay kept %d bytes", total, cols, rows, yard[0].s.ring.Cap())
	report("asking for 1,000 lines", asked)
	report("not asking", plain)
	for i, v := range asked {
		if v.replay != string(proto.ReplayState) {
			t.Errorf("tile %d: a viewer that asked was told %q", i, v.replay)
		}
	}
}
