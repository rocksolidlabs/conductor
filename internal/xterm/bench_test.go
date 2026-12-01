package xterm

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// fullHistory is a terminal 200 columns wide holding the full view's 5,000
// lines above its screen, every line coloured and styled in runs: the
// largest state the session writes for a window.
func fullHistory() (*Terminal, []byte) {
	t := New(Options{Cols: 200, Rows: 50, Scrollback: 5000})
	var b strings.Builder
	for i := 0; i < 5100; i++ {
		for k := 0; k < 10; k++ {
			fmt.Fprintf(&b, "\x1b[38;5;%d;48;2;%d;%d;%dm%s", (i+k)%256, k*20, i%256, 40, strings.Repeat(string(rune('a'+k)), 19))
			if k%3 == 0 {
				b.WriteString("\x1b[1;4m日\x1b[22;24m")
			} else {
				b.WriteString("  ")
			}
		}
		b.WriteString("\x1b[0m\r\n")
	}
	raw := []byte(b.String())
	t.Write(raw)
	return t, raw
}

func BenchmarkSerializeFullHistory(b *testing.B) {
	t, _ := fullHistory()
	var n int
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n = len(t.Snapshot().Serialize(MaxStateBytes, 5000).Bytes)
	}
	b.ReportMetric(float64(n), "state-bytes")
}

func BenchmarkWrite(b *testing.B) {
	_, raw := fullHistory()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t := New(Options{Cols: 200, Rows: 50, Scrollback: 5000})
		t.Write(raw)
	}
}

// typicalOutput is a CLI's styled output: lines of words with a coloured
// stamp, a bold word and a dim tail, about 130 bytes a line.
func typicalOutput(lines int) []byte {
	var b strings.Builder
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&b, "\x1b[32m12:%02d:%02d\x1b[0m \x1b[1;34mINFO\x1b[0m request %d served from cache in %d ms \x1b[2m(worker %d, shard %d)\x1b[0m\r\n", i%60, i%60, i, i%97, i%8, i%13)
	}
	return []byte(b.String())
}

func BenchmarkWriteTypical(b *testing.B) {
	raw := typicalOutput(20000)
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t := New(Options{Cols: 200, Rows: 50, Scrollback: 5000})
		for p := raw; len(p) > 0; {
			n := min(len(p), 16<<10)
			t.Write(p[:n])
			p = p[n:]
		}
	}
}

// BenchmarkWriteTypicalFull is the same output into a terminal whose history
// is already full: a session's steady state.
func BenchmarkWriteTypicalFull(b *testing.B) {
	raw := typicalOutput(20000)
	t := New(Options{Cols: 200, Rows: 50, Scrollback: 5000})
	t.Write(raw)
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for p := raw; len(p) > 0; {
			n := min(len(p), 16<<10)
			t.Write(p[:n])
			p = p[n:]
		}
	}
}

// BenchmarkSnapshotFullHistory is what taking a snapshot costs at full
// history (the bytes it allocates and its time): the lines' headers, not
// their cells.
func BenchmarkSnapshotFullHistory(b *testing.B) {
	t, _ := fullHistory()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = t.Snapshot()
	}
}

// TestTheFeedIsFastEnough gates the feed's speed: a session's steady state
// (typical styled output into a full history) at 100 MB/s or more. A timing
// gate, so it runs with XTERM_PERF_GATE=1 on a quiet machine; elsewhere it
// reports the number.
func TestTheFeedIsFastEnough(t *testing.T) {
	if testing.Short() || raceOn {
		t.Skip("a benchmark")
	}
	r := testing.Benchmark(BenchmarkWriteTypicalFull)
	mbs := float64(r.Bytes) * float64(r.N) / r.T.Seconds() / 1e6
	t.Logf("the feed: %.1f MB/s (%v)", mbs, r)
	if os.Getenv("XTERM_PERF_GATE") == "1" && mbs < 100 {
		t.Errorf("the feed reads %.1f MB/s, under 100", mbs)
	}
}
