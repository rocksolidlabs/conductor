package session

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

var updateNotAsking = flag.Bool("update-not-asking", false, "rewrite testdata/not-asking.golden from the frames the viewers are sent")

// stampOf is a time a frame carries (a roster's since, an entry's at), and
// minted is a chat line's id: the parts of a frame that are the clock's and
// the random source's, not the session's. editorOffer is a welcome's offer
// of Neovim, made only where Neovim is installed: the machine's, not the
// session's either, so a run on a machine without it reads the same.
var (
	stampOf     = regexp.MustCompile(`"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z"`)
	minted      = regexp.MustCompile(`"id":"[0-9a-f]{16}"`)
	editorOffer = regexp.MustCompile(`"nvim":true,|"nvimSettled":true,`)
)

// goldenFrames writes each frame of sink as a line: its type, and its
// payload as Go quotes it, a time in it as the word "stamp" and a chat
// line's id as "minted", the session's folder as "the folder", and a
// welcome's offer of Neovim left out.
func goldenFrames(sink *chanSink, cwd string) string {
	var b strings.Builder
	for i := range sink.count() {
		f, err := proto.Decode(sink.frame(i))
		if err != nil {
			fmt.Fprintf(&b, "undecodable %q\n", sink.frame(i))
			continue
		}
		payload := f.Payload
		if f.Type == proto.TypeControl {
			payload = stampOf.ReplaceAll(payload, []byte(`"stamp"`))
			payload = minted.ReplaceAll(payload, []byte(`"id":"minted"`))
			payload = editorOffer.ReplaceAll(payload, nil)
			payload = bytes.ReplaceAll(payload, []byte(`"cwd":"`+cwd+`"`), []byte(`"cwd":"the folder"`))
		}
		fmt.Fprintf(&b, "%d %q\n", f.Type, payload)
	}
	return b.String()
}

// notAskingStream is the fixed stream of the golden: styled output that
// wraps the ring, two viewers that do not ask (the owner's window, which
// sizes the session, and a link's viewer), output and a resize while they
// watch, and the sizer's leave. It answers each viewer's frames.
func notAskingStream(t *testing.T, opts Options) (owner, link string) {
	t.Helper()
	opts.ScrollbackBytes = 40 << 10
	s, p := newLocalWith(t, opts)
	pumped := make(chan []byte, 16)
	hook := func(chunk []byte) { pumped <- chunk }
	s.afterBroadcast.Store(&hook)
	write := func(chunk []byte) {
		t.Helper()
		if _, err := p.outW.Write(chunk); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-pumped:
			if !bytes.Equal(got, chunk) {
				t.Fatalf("the pump read %d bytes of a write of %d", len(got), len(chunk))
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the pump never handed the chunk on")
		}
	}
	for i := range 4 {
		var c bytes.Buffer
		for c.Len() < 14<<10 {
			fmt.Fprintf(&c, "\x1b[1;3%dmline %d of part %d\x1b[0m plain words\r\n", c.Len()%8, c.Len(), i)
		}
		write(c.Bytes())
	}
	write([]byte("\x1b]0;a title\x07"))
	write([]byte("\x1b[?1049h\x1b[2J\x1b[Hon the other screen\x1b[?25l"))
	drained := func(subs ...*Subscription) {
		t.Helper()
		if !waitFor(10*time.Second, func() bool {
			for _, sub := range subs {
				if !sub.drained() {
					return false
				}
			}
			return true
		}) {
			t.Fatal("a viewer was never handed what it was sent")
		}
	}
	a := newChanSink(false)
	subA, err := s.AttachWith(AttachOptions{ID: "va", Role: RoleControl, Name: "Ada", Cols: 100, Rows: 30}, a)
	if err != nil {
		t.Fatal(err)
	}
	drained(subA)
	b := newChanSink(false)
	subB, err := s.AttachWith(AttachOptions{ID: "vb", Role: RoleView, LinkID: "L", LinkLabel: "studio", Name: "Bo", Cols: 90, Rows: 20}, b)
	if err != nil {
		t.Fatal(err)
	}
	drained(subA, subB)
	write([]byte("\x1b[?1049l\x1b[32mback\x1b[0m\r\n"))
	if err := s.ResizeWith(subA, 120, 40, false); err != nil {
		t.Fatal(err)
	}
	write([]byte("after the resize\r\n"))
	drained(subA, subB)
	s.Detach(subA)
	write([]byte("after the leave\r\n"))
	drained(subB)
	cwd := s.Info().Cwd
	return goldenFrames(a, cwd), goldenFrames(b, cwd)
}

// notAskingOptions are the options of the golden's session: as a server
// registers its sessions (with the model of the terminal).
func notAskingOptions() Options { return Options{Model: true} }

// A viewer that does not ask for a state is sent what it was sent before the
// server kept a model of the terminal, byte for byte and in the same order:
// the frames of a fixed stream are those recorded on the tree before.
func TestNotAskingByteForByte(t *testing.T) {
	owner, link := notAskingStream(t, notAskingOptions())
	got := "# the owner's window\n" + owner + "# the link's viewer\n" + link
	path := filepath.Join("testdata", "not-asking.golden")
	if *updateNotAsking {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		gl, wl := strings.Split(got, "\n"), strings.Split(string(want), "\n")
		for i := range max(len(gl), len(wl)) {
			var g, w string
			if i < len(gl) {
				g = gl[i]
			}
			if i < len(wl) {
				w = wl[i]
			}
			if g != w {
				t.Fatalf("line %d differs:\n got  %.300s\n want %.300s", i+1, g, w)
			}
		}
	}
}

// discardSink takes every frame at once.
type discardSink struct{}

func (discardSink) WriteFrame([]byte) error { return nil }
func (discardSink) Close(error)             {}

// BenchmarkPumpStyledOutput is the pump's throughput for ordinary styled
// output (an agent's coloured lines, 16 KiB a read), one viewer watching:
// what a session's Terminal view waits on.
func BenchmarkPumpStyledOutput(b *testing.B) {
	opts := notAskingOptions()
	p := newFakeProc()
	s := NewLocal(Info{ID: "bench", Cwd: b.TempDir(), Cols: 120, Rows: 40}, p, opts)
	defer p.exit()
	sub, err := s.AttachWith(AttachOptions{Role: RoleControl, Name: "Ada", Cols: 120, Rows: 40}, discardSink{})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Detach(sub)
	var c bytes.Buffer
	for n := 0; c.Len() < proto.MaxOutput-200; n++ {
		fmt.Fprintf(&c, "\x1b[38;5;%dm%4d\x1b[0m \x1b[1mfile.go\x1b[22m: \x1b[32m+ added a line of words here\x1b[0m\r\n", n%256, n)
	}
	chunk := c.Bytes()
	pumped := make(chan struct{}, 1024)
	hook := func([]byte) { pumped <- struct{}{} }
	s.afterBroadcast.Store(&hook)
	b.SetBytes(int64(len(chunk)))
	b.ResetTimer()
	for range b.N {
		if _, err := p.outW.Write(chunk); err != nil {
			b.Fatal(err)
		}
		<-pumped
	}
}

// BenchmarkThePumpsHoldOfTheModel is how long the pump holds the model's
// lock for a chunk of ordinary styled output (16 KiB a read): the model's
// write, the ring's and the broadcast, measured from the lock taken to the
// chunk handed on.
func BenchmarkThePumpsHoldOfTheModel(b *testing.B) {
	p := newFakeProc()
	s := NewLocal(Info{ID: "bench", Cwd: b.TempDir(), Cols: 120, Rows: 40}, p, Options{Model: true})
	defer p.exit()
	sub, err := s.AttachWith(AttachOptions{Role: RoleControl, Name: "Ada", Cols: 120, Rows: 40}, discardSink{})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Detach(sub)
	var c bytes.Buffer
	for n := 0; c.Len() < proto.MaxOutput-200; n++ {
		fmt.Fprintf(&c, "\x1b[38;5;%dm%4d\x1b[0m \x1b[1mfile.go\x1b[22m: \x1b[32m+ added a line of words here\x1b[0m\r\n", n%256, n)
	}
	chunk := c.Bytes()
	var start time.Time
	var held time.Duration
	took := func([]byte) { start = time.Now() }
	s.pumpHoldsVT.Store(&took)
	pumped := make(chan struct{}, 1024)
	hook := func([]byte) {
		held += time.Since(start)
		pumped <- struct{}{}
	}
	s.afterBroadcast.Store(&hook)
	b.SetBytes(int64(len(chunk)))
	b.ResetTimer()
	for range b.N {
		if _, err := p.outW.Write(chunk); err != nil {
			b.Fatal(err)
		}
		<-pumped
	}
	b.ReportMetric(float64(held.Microseconds())/float64(b.N), "us/hold")
}
