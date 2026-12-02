package xterm

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The two fuzz targets of R4. FuzzParser feeds any bytes, cut into reads at
// any places, to a small terminal; FuzzTerminal mixes resizes in. Both hold
// the invariants (checkInvariants) after every step, and neither may panic.
// With XTERM_FUZZ_SLOW_DIR set, an input slower than slowInput is kept there;
// testdata/slow holds those kept so far, which BenchmarkSlowInputs runs.

const slowInput = 20 * time.Millisecond

func keepIfSlow(data []byte, d time.Duration) {
	dir := os.Getenv("XTERM_FUZZ_SLOW_DIR")
	if dir == "" || d < slowInput {
		return
	}
	sum := sha256.Sum256(data)
	_ = os.WriteFile(filepath.Join(dir, hex.EncodeToString(sum[:8])), data, 0o600)
}

func seeds(f *testing.F) {
	for _, c := range append(corpora()[1:2], handlerCorpora()...) {
		var all []byte
		for _, s := range c.Steps {
			all = append(all, s.W...)
		}
		f.Add(all)
	}
	f.Add([]byte("a\x1b[" + huge + "b\x1b[4h\x1b[" + huge + "@\x1b]8;;http://x\x07\x1bc"))
}

func FuzzParser(f *testing.F) {
	seeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		start := time.Now()
		m := New(Options{Cols: 20, Rows: 5, Scrollback: 10, MaxBytes: 64 << 10})
		for i := 0; i < len(data); {
			n := 1 + int(data[i])%37
			n = min(n, len(data)-i)
			m.Write(data[i : i+n])
			i += n
		}
		checkInvariants(t, m)
		keepIfSlow(data, time.Since(start))
	})
}

// FuzzTerminal: a byte 0xFE followed by two bytes resizes (columns and rows,
// each 0 to 63); everything else is written.
func FuzzTerminal(f *testing.F) {
	seeds(f)
	f.Add([]byte("long line of words that wraps\xfe\x05\x03more\xfe\x30\x10\x1b[?1049hx\xfe\x02\x01y"))
	f.Fuzz(func(t *testing.T, input []byte) {
		start := time.Now()
		m := New(Options{Cols: 24, Rows: 6, Scrollback: 30, MaxBytes: 128 << 10})
		feedFuzz(m, input, func() { checkInvariants(t, m) })
		// A snapshot is the state as it was: writing on does not change it
		// (the writer itself is leg 3's to fuzz).
		snap := m.Snapshot()
		before := dumpTerminal(snap.t)
		m.Write([]byte("\x1b[2J\x1b[Hafter\x1b[?1049l\x1b]4;1;#fff\x07"))
		m.Resize(7, 3)
		if after := dumpTerminal(snap.t); !sameDump(before, after) {
			t.Fatalf("a snapshot changed when the terminal went on")
		}
		keepIfSlow(input, time.Since(start))
	})
}

// feedFuzz is FuzzTerminal's reading of its input: 0xFE and two bytes
// resize, runs of up to 64 other bytes are written; after reaches each step.
func feedFuzz(m *Terminal, data []byte, after func()) {
	for len(data) > 0 {
		if data[0] == 0xFE && len(data) >= 3 {
			m.Resize(int(data[1]&63), int(data[2]&63))
			data = data[3:]
		} else {
			k := 0
			for k < len(data) && k < 64 && data[k] != 0xFE {
				k++
			}
			k = max(k, 1)
			m.Write(data[:k])
			data = data[k:]
		}
		after()
	}
}

// BenchmarkSlowInputs runs the inputs FuzzTerminal found slowest (each under
// 5 ms once the fuzzer's own checks are taken away; kept so a change that
// makes them slower shows).
func BenchmarkSlowInputs(b *testing.B) {
	files, _ := filepath.Glob("testdata/slow/*")
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(filepath.Base(f), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				m := New(Options{Cols: 24, Rows: 6, Scrollback: 30, MaxBytes: 128 << 10})
				feedFuzz(m, data, func() {})
			}
		})
	}
}
