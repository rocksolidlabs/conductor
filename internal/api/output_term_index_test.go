package api

import (
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"
)

// liveOf is the live source's allowance and the length of its folded text
// the index holds; -1 when it holds none.
func liveOf(x *outputIndex, name string) (capacity, held int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	s := x.live[name]
	if s == nil {
		return -1, -1
	}
	return s.cap, len(s.text)
}

// The allowance of the latest feed governs a source's cut: a terminal's
// history fed with a large allowance and then a small one is cut to the
// small one at once, and a feed queued while the index was held carries the
// allowance of the last feed joined to it.
func TestKeepGovernsTheCut(t *testing.T) {
	r := rand.New(rand.NewPCG(1401, 1402))
	x := testIndex(t, "", 0)
	first := words(r, 300<<10)
	x.feed("term:a", []byte(first), 1<<20)
	indexDrained(x)
	if c, n := liveOf(x, "term:a"); c != 1<<20 || n < 290<<10 {
		t.Fatalf("fed 300 KiB at 1 MiB: allowance %d, %d bytes held", c, n)
	}
	last := words(r, 2000)
	x.feed("term:a", []byte(last), 64<<10)
	indexDrained(x)
	if c, n := liveOf(x, "term:a"); c != 64<<10 || n > c+c/4 {
		t.Fatalf("then a feed at 64 KiB: allowance %d, %d bytes held", c, n)
	}
	if quotesOf(t, x, "it said "+first[1000:1100]) {
		t.Fatal("a quote of what the smaller allowance let go still caught")
	}
	if !quotesOf(t, x, "it said "+last[500:600]) {
		t.Fatal("a quote of the newest bytes not caught")
	}

	release := holdIndex(t, x)
	x.feed("term:b", []byte(words(r, 100<<10)), 1<<20)
	x.feed("term:b", []byte(words(r, 100)), 32<<10)
	release()
	indexDrained(x)
	if c, n := liveOf(x, "term:b"); c != 32<<10 || n > c+c/4 {
		t.Fatalf("a queued feed joined by one at 32 KiB: allowance %d, %d bytes held", c, n)
	}
}

// room says what a feed could take, and feedWhole takes all of its bytes or
// none: nothing while a feed of the source is queued, nothing past the
// allowance it is handed or the queue's free space across sources, and on
// a refusal nothing of the bytes is counted anywhere.
func TestRoomAndFeedWholeTakeAllOrNothing(t *testing.T) {
	r := rand.New(rand.NewPCG(1403, 1404))
	x := testIndex(t, "", 0)
	x.mu.Lock()
	x.maxQueued = 1 << 20
	x.mu.Unlock()
	if n := x.room("term:a"); n != 1<<20 {
		t.Fatalf("the room of an empty queue: %d", n)
	}
	release := holdIndex(t, x)
	x.feed("ring:z", []byte(words(r, 600<<10)), 1<<20)
	if n := x.room("term:a"); n != 1<<20-600<<10 {
		t.Fatalf("the room beside another source's feed: %d", n)
	}
	state := func() (int, int64, bool) {
		x.mu.Lock()
		defer x.mu.Unlock()
		return x.queued, x.fed["term:a"], x.rings["term:a"] != nil
	}
	refused := func(what string, p []byte, keep int) {
		t.Helper()
		q0, f0, r0 := state()
		if x.feedWhole("term:a", p, keep) {
			t.Fatalf("%s: taken", what)
		}
		if q, f, rr := state(); q != q0 || f != f0 || rr != r0 {
			t.Fatalf("%s: refused, and counted: queued %d->%d, fed %d->%d, queued feed %v->%v", what, q0, q, f0, f, r0, rr)
		}
	}
	refused("past the queue's free space", []byte(words(r, 500<<10)), 1<<20)
	refused("past its allowance", []byte(words(r, 300<<10)), 100<<10)
	copyText := words(r, 300<<10)
	if !x.feedWhole("term:a", []byte(copyText), 1<<20) {
		t.Fatal("a copy within its allowance and the free space refused")
	}
	if n := x.room("term:a"); n != 0 {
		t.Fatalf("the room of a source whose feed is queued: %d", n)
	}
	refused("while a feed of it is queued", []byte("one more"), 1<<20)
	after := words(r, 200)
	x.feed("term:a", []byte(after), 1<<20)
	release()
	indexDrained(x)
	if !quotesOf(t, x, "from the copy "+copyText[1000:1100]) || !quotesOf(t, x, "and after "+after[50:150]) {
		t.Fatal("the copy taken whole, and the feed joined to it, not indexed")
	}
	if !x.feedWhole("term:c", nil, 1<<20) {
		t.Fatal("an empty copy with nothing queued refused")
	}
	x.mu.Lock()
	_, queued := x.rings["term:c"]
	x.mu.Unlock()
	if queued {
		t.Fatal("an empty copy queued a feed")
	}
}

// A feed of a terminal's history is indexed in pieces of termPiece bytes,
// the index's lock let go between them, with the fingerprints one pass over
// the same bytes makes; a ring's feed is indexed in one pass, as before.
func TestFeedInPieces(t *testing.T) {
	r := rand.New(rand.NewPCG(1405, 1406))
	x := testIndex(t, "", 0)
	pieces, free := 0, 0
	x.mu.Lock()
	x.betweenPieces = func(string) {
		pieces++
		if x.mu.TryLock() {
			free++
			x.mu.Unlock()
		}
	}
	x.mu.Unlock()
	text := []byte(words(r, 4*termPiece+5))
	x.feed("term:p", text, 8<<20)
	indexDrained(x)
	if pieces != 4 || free != 4 {
		t.Fatalf("a feed of 4 pieces and 5 bytes: %d boundaries, the lock free at %d", pieces, free)
	}
	x.feed("ring:q", text, 8<<20)
	indexDrained(x)
	if pieces != 4 {
		t.Fatalf("a ring's feed handed over in pieces: %d boundaries", pieces-4)
	}
	refs := func(name string) []fpRef {
		x.mu.Lock()
		defer x.mu.Unlock()
		var out []fpRef
		for _, f := range x.live[name].refs {
			r := f.ref
			r.source = ""
			out = append(out, r)
		}
		return out
	}
	if a, b := refs("term:p"), refs("ring:q"); len(a) == 0 || !slices.Equal(a, b) {
		t.Fatalf("the pieces' fingerprints differ from one pass's: %d and %d", len(a), len(b))
	}
}

// A terminal's history is a live source as a ring is: its rows in the file
// go at the open, their prune recorded, and a lookup reads its fingerprints
// from memory alone, the file's and the cache's holding none of them.
func TestATerminalsHistoryIsReadFromMemoryAlone(t *testing.T) {
	r := rand.New(rand.NewPCG(1407, 1408))
	dir := t.TempDir()
	x, err := openOutputIndex(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	x.rebuild(nil)
	hist := words(r, 3000)
	x.feed("term:s1", []byte(hist), 1<<20)
	indexDrained(x)
	var hs []uint64
	x.mu.Lock()
	inMemory := map[uint64]int{}
	for _, f := range x.live["term:s1"].refs {
		hs = append(hs, f.h)
		inMemory[f.h] = len(x.mem[f.h])
	}
	x.mu.Unlock()
	found, err := x.lookup(hs)
	if err != nil {
		t.Fatal(err)
	}
	for h, refs := range found {
		if len(refs) != inMemory[h] {
			t.Fatalf("a fingerprint of the history found %d times, %d in memory", len(refs), inMemory[h])
		}
	}
	x.mu.Lock()
	for _, refs := range x.cache {
		for _, ref := range refs {
			if liveOnly(ref.source) {
				t.Fatalf("the cache holds a live source's row: %s", ref.source)
			}
		}
	}
	x.mu.Unlock()
	x.close()
	before := time.Now().Add(-time.Second)
	y := testIndex(t, dir, 0)
	var n int
	if err := y.db.QueryRow("SELECT COUNT(*) FROM fp WHERE source = 'term:s1'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows of the history of the process before kept at the open %v", n, err)
	}
	if pruned, err := y.prunedSince(before); err != nil || !pruned {
		t.Fatalf("the history's prune at the open: %v %v", pruned, err)
	}
	if quotesOf(t, y, "a quote: "+hist[500:600]) {
		t.Fatal("the history of the process before caught")
	}
}

// One piece of a terminal's history at the model's largest: the bytes of a
// full history of 500 columns (a quarter more for the allowance's slack)
// already held, each piece of termPiece bytes cuts and walks the kept
// fingerprints. Measured whole (the file's write with it), and the longest
// wait a taker of the index's lock meets meanwhile (what the session's
// pump can wait at its feed): that wait is a gate behind
// OUTPUT_PERF_GATE=1 (reported otherwise).
func TestATermPieceAtTheModelsLargest(t *testing.T) {
	x := testIndex(t, "", 0)
	r := rand.New(rand.NewPCG(1409, 1410))
	const span = 5000 * 500
	keep := span + span/4
	x.addLive("term:big", []byte(words(r, keep+keep/4)), keep)
	stop := make(chan struct{})
	waited := make(chan time.Duration)
	go func() {
		var longest time.Duration
		for {
			select {
			case <-stop:
				waited <- longest
				return
			default:
			}
			start := time.Now()
			x.mu.Lock()
			longest = max(longest, time.Since(start))
			x.mu.Unlock()
			time.Sleep(50 * time.Microsecond)
		}
	}()
	var worst, total time.Duration
	const n = 12
	for range n {
		p := []byte(words(r, termPiece))
		start := time.Now()
		x.addLive("term:big", p, keep)
		d := time.Since(start)
		total += d
		worst = max(worst, d)
	}
	close(stop)
	lockWait := <-waited
	t.Logf("a piece of %d bytes on a history of %d: whole, mean %v and longest %v; the longest wait for the index's lock meanwhile %v",
		termPiece, keep, total/n, worst, lockWait)
	if os.Getenv("OUTPUT_PERF_GATE") == "1" && lockWait > termPieceGate {
		t.Fatalf("a taker of the index's lock waited %v, past its gate %v", lockWait, termPieceGate)
	}
}

// termPieceGate is the longest one piece of a terminal's history may take
// at the model's largest (TestATermPieceAtTheModelsLargest).
const termPieceGate = 100 * time.Millisecond

// BenchmarkATermPiece is one piece of TestATermPieceAtTheModelsLargest.
func BenchmarkATermPiece(b *testing.B) {
	dir := b.TempDir()
	x, err := openOutputIndex(dir, 0)
	if err != nil {
		b.Fatal(err)
	}
	defer x.close()
	r := rand.New(rand.NewPCG(1411, 1412))
	const span = 5000 * 500
	keep := span + span/4
	x.addLive("term:big", []byte(words(r, keep+keep/4)), keep)
	pieces := make([][]byte, 8)
	for i := range pieces {
		pieces[i] = []byte(words(r, termPiece))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x.addLive("term:big", pieces[i%len(pieces)], keep)
	}
}
