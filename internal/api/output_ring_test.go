package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// What the copied-output check does with a session's ring (ring:<id>),
// pinned as it was before the terminal's history became a source of its
// own: these tests are written on that tree and stay as they are.

// ringStream is a fixed stream of a session's output: lines of words with
// colours, a title, erases and carriage returns, in chunks of fixed sizes.
func ringStream() [][]byte {
	r := rand.New(rand.NewPCG(1301, 1302))
	var all strings.Builder
	for i := 0; all.Len() < 600<<10; i++ {
		switch i % 7 {
		case 0:
			fmt.Fprintf(&all, "\x1b[3%dm%s\x1b[0m\r\n", i%8, words(r, 20+r.IntN(120)))
		case 3:
			fmt.Fprintf(&all, "\x1b]0;%s\x07%s\r\n", words(r, 12), words(r, 40+r.IntN(80)))
		case 5:
			fmt.Fprintf(&all, "%s\r\x1b[2K%s\r\n", words(r, 30), words(r, 60))
		default:
			fmt.Fprintf(&all, "%s\r\n", words(r, 10+r.IntN(150)))
		}
	}
	b := []byte(all.String())
	var chunks [][]byte
	sizes := []int{1, 17, 4096, 333, 16 << 10, 900, 64}
	for i := 0; len(b) > 0; i++ {
		n := min(len(b), sizes[i%len(sizes)])
		chunks = append(chunks, b[:n])
		b = b[n:]
	}
	return chunks
}

// ringDigest is what the index holds of a live source: its folded text and
// where it begins, every fingerprint it keeps in memory and in its file, and
// how many prunes of it are recorded, as one digest.
func ringDigest(t *testing.T, x *outputIndex, name string) string {
	t.Helper()
	h := sha256.New()
	x.mu.Lock()
	s := x.live[name]
	if s == nil {
		x.mu.Unlock()
		t.Fatalf("no live source %s", name)
	}
	fmt.Fprintf(h, "base %d cap %d\n", s.base, s.cap)
	h.Write(s.text)
	refs := slices.Clone(s.refs)
	x.mu.Unlock()
	slices.SortFunc(refs, func(a, b fpHash) int {
		if c := a.ref.off - b.ref.off; c != 0 {
			return int(c)
		}
		if c := a.ref.kind - b.ref.kind; c != 0 {
			return c
		}
		switch {
		case a.h < b.h:
			return -1
		case a.h > b.h:
			return 1
		}
		return 0
	})
	for _, f := range refs {
		fmt.Fprintf(h, "m %x %d %d %d\n", f.h, f.ref.off, f.ref.kind, f.ref.n)
	}
	rows, err := x.db.Query("SELECT h, off, kind, n FROM fp WHERE source = ? ORDER BY off, kind, h", name)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var hh, off int64
		var kind, n int
		if err := rows.Scan(&hh, &off, &kind, &n); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(h, "f %x %d %d %d\n", uint64(hh), off, kind, n)
	}
	rows.Close()
	var prunes int
	if err := x.db.QueryRow("SELECT COUNT(*) FROM prunes WHERE source = ?", name).Scan(&prunes); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(h, "prunes %d\n", prunes)
	return hex.EncodeToString(h.Sum(nil))
}

// A session's ring is fed with the server's scrollback setting at every
// chunk, and the index keeps that allowance for the source's life: fed
// one chunk at a time, and with chunks joined while the index was held.
func TestTheRingKeepsOneAllowanceForItsLife(t *testing.T) {
	e := syncEnv(t, syncDataDir(t), newFakeSync())
	x := e.srv.outputs
	keep := e.srv.cfg.ScrollbackBytes
	chunks := ringStream()
	for _, c := range chunks[:40] {
		e.srv.outputArrived("s-one", c)
	}
	indexDrained(x)
	release := holdIndex(t, x)
	for _, c := range chunks[40:200] {
		e.srv.outputArrived("s-one", c)
	}
	x.mu.Lock()
	q := x.rings["ring:s-one"]
	queued := 0
	if q != nil {
		queued = len(q.buf)
	}
	x.mu.Unlock()
	if q == nil || queued > keep+keep/4 {
		t.Fatalf("the ring's feed queued while held: %v, %d bytes", q != nil, queued)
	}
	release()
	indexDrained(x)
	x.mu.Lock()
	s := x.live["ring:s-one"]
	got := -1
	if s != nil {
		got = s.cap
	}
	x.mu.Unlock()
	if got != keep {
		t.Fatalf("the ring's allowance in the index: %d, want the scrollback setting %d", got, keep)
	}
}

// What the index holds of a ring fed a fixed stream: the same text, the
// same fingerprints and the same prunes, fed a chunk at a time (each taken
// before the next) and fed with every chunk joined while the index was
// held.
func TestARingIndexesAFixedStreamAsItDid(t *testing.T) {
	const keep = 64 << 10
	chunks := ringStream()
	t.Run("a chunk at a time", func(t *testing.T) {
		x := testIndex(t, "", 0)
		for _, c := range chunks {
			x.feed("ring:fixed", c, keep)
			indexDrained(x)
		}
		if got, want := ringDigest(t, x, "ring:fixed"), "ae317a23068f0f9d2fe068d15ba76a8fe25adf7acea77b5d585a87487c35afd1"; got != want {
			t.Fatalf("the index of the stream fed a chunk at a time: %s, want %s", got, want)
		}
	})
	t.Run("joined while held", func(t *testing.T) {
		x := testIndex(t, "", 0)
		release := holdIndex(t, x)
		for _, c := range chunks {
			x.feed("ring:fixed", c, keep)
		}
		release()
		indexDrained(x)
		if got, want := ringDigest(t, x, "ring:fixed"), "2a841c7f69f113ca239a7d547843993dd79f0d04f09ca7df317b134eaa5198d0"; got != want {
			t.Fatalf("the index of the stream joined while held: %s, want %s", got, want)
		}
	})
}

// What the check answers for a ring fed a fixed stream, with nothing else
// captured: a quote of what the ring holds is output, the waiting check and
// the one that never waits alike; one of what it let go, a person's own
// words, a run one byte short and a single whole line are clean; two whole
// lines of it are output; and with the index behind its feeds every text
// the rule could catch is pending.
func TestTheCheckAnswersForARingAsItDid(t *testing.T) {
	ctx := context.Background()
	const keep = 64 << 10
	x := testIndex(t, "", 0)
	var plain strings.Builder
	for _, c := range ringStream() {
		x.feed("ring:fixed", c, keep)
		plain.Write(c)
	}
	indexDrained(x)
	text := plainLines(plain.String())
	g := &outputGuard{index: x}
	last := text[len(text)-1000:]
	// Whole lines of the tail, long enough to count as lines and too short
	// to hold a run of their own (the first is cut by where the tail begins).
	var tail []string
	for _, l := range strings.Split(last, "\n")[1:] {
		if l = strings.TrimSpace(l); len(l) >= 20 && len(l) < 60 {
			tail = append(tail, l)
		}
	}
	if len(tail) < 2 {
		t.Fatalf("the stream's tail has %d short whole lines", len(tail))
	}
	head := text[2000:2100]
	cases := []struct {
		what, text, want string
	}{
		{"a quote of the ring's tail", "it printed " + last[200:300] + " and stopped", verdictOutput},
		{"a quote of what the ring let go", "it printed " + head + " long ago", verdictClean},
		{"a person's own words", "a person's own sentence, long enough to be judged here", verdictClean},
		{"a run one byte short", "QQ" + foldString(last[300:363]) + "QQ", verdictClean},
		{"one whole line", "my note\n" + tail[0] + "\nthat is all", verdictClean},
		{"two whole lines", "my note\n" + tail[0] + "\n" + tail[1] + "\nthat is all", verdictOutput},
	}
	for _, c := range cases {
		if v := g.Check(ctx, c.text); v != c.want {
			t.Errorf("%s, the waiting check: %s, want %s", c.what, v, c.want)
		}
		if v := g.JudgeNow(ctx, c.text, false); v != c.want {
			t.Errorf("%s, the check that never waits: %s, want %s", c.what, v, c.want)
		}
	}
	release := holdIndex(t, x)
	x.feed("ring:fixed", []byte("one more line of output\r\n"), keep)
	for _, c := range cases[:3] {
		if v := g.JudgeNow(ctx, c.text, false); v != verdictPending {
			t.Errorf("%s with the index behind, the check that never waits: %s", c.what, v)
		}
	}
	release()
}

// plainLines is captured output made plain as the index reads it: escape
// sequences out, a carriage return a line's end.
func plainLines(raw string) string {
	var p plainState
	return string(p.next([]byte(raw)))
}

// foldString is text folded as the index folds it.
func foldString(s string) string { return string(foldText([]byte(s))) }
