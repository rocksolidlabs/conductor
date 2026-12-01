package xterm

import (
	"fmt"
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
		n = len(t.Serialize().Bytes)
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
