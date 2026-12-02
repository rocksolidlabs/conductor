package api

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// What the copied-output check covers of a session's terminal history at
// its edges: the newest row, a feed the index let go, a model that failed,
// a line that never ends, and a copy due while its source's feed waits.

// row80 is a row of 80 bytes of words, a letter at each end.
func row80(r *rand.Rand) string {
	b := []byte(words(r, 80))
	b[0], b[79] = 'q', 'z'
	return string(b)
}

// The history's tail holds 64 bytes as folded before its newest row: a run
// of the last row fed and the newest (which is not fed), across a line's
// end or a soft wrap, is read in the model's capture once the ring and the
// screen's snapshots have let both rows go.
func TestARunAcrossTheLastRowFedAndTheNewest(t *testing.T) {
	for _, c := range []struct {
		name string
		wrap bool
	}{{"a line's end", false}, {"a soft wrap", true}} {
		t.Run(c.name, func(t *testing.T) {
			e := termEnv(t, 4096)
			s := newFedTermSession(t, e, "newest", 80, 24)
			r := rand.New(rand.NewPCG(1541, 1542))
			first, second := row80(r), row80(r)
			between, quote := "\r\n", "pasted: "+first[48:]+"\n"+second[:31]+" and more"
			if c.wrap {
				between, quote = "", "pasted: "+first[48:]+second[:32]+" and more"
			}
			// The two rows end at the screen's bottom; 23 line feeds scroll the
			// second out as the history's newest row, the first before it.
			s.print(strings.Repeat("filler line\r\n", 30) + first + between + second + "\r\n" + strings.Repeat("\r\n", 23))
			s.redraws(200)
			id := s.l.Info().ID
			x := e.srv.outputs
			indexDrained(x)
			if !sourceHolds(x, "term:"+id, first) || sourceHolds(x, "term:"+id, second[:40]) {
				t.Fatal("the first row is not the last fed, or the second was fed: the test proves nothing")
			}
			if screen := strings.Join(e.srv.screenOf(id), "\n"); strings.Contains(screen, second[:40]) || strings.Contains(screen, first[:40]) {
				t.Fatal("a row is still on the screen")
			}
			for _, src := range []string{"ring:", "screen:"} {
				if sourceHolds(x, src+id, first[48:]) || sourceHolds(x, src+id, second[:31]) {
					t.Fatalf("%s holds a row: the test proves nothing", src)
				}
			}
			if now, waiting := judgeBoth(e, quote); now != verdictOutput || waiting != verdictOutput {
				t.Fatalf("a run across the last row fed and the newest: %s and %s", now, waiting)
			}
		})
	}
}
