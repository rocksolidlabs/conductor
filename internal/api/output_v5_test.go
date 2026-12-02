package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
)

// How often the check that never waits answers pending on the named
// workload: six sessions printing steadily while decisions are written,
// each decision's parts judged inside the ledger's transaction as the
// server judges them. A measurement, run only when CONDUCTOR_V5 is set
// (its numbers are a gate read by a person, not a test's verdict).
func TestPendingWhileSixSessionsPrint(t *testing.T) {
	if os.Getenv("CONDUCTOR_V5") == "" {
		t.Skip("a measurement: set CONDUCTOR_V5=1")
	}
	off := false
	// A line every 10 ms by default; CONDUCTOR_V5_EVERY sets the pause (in
	// seconds, as sleep takes it).
	every := "0.01"
	if s := os.Getenv("CONDUCTOR_V5_EVERY"); s != "" {
		every = s
	}
	printer := catalog.Agent{ID: "printer", Name: "printer", Probe: &off, Command: []string{"/bin/sh", "-c",
		`i=0; while :; do i=$((i+1)); echo "line $i of the printer's steady output, some words of a build log after it"; sleep "$1"; done`, "printer", every}}
	e := syncEnv(t, syncDataDir(t), newFakeSync(), printer)
	var ids []string
	for range 6 {
		ids = append(ids, e.createSession("printer"))
	}
	for _, id := range ids {
		waitUntil(t, "the printer printing", func() bool { return strings.Contains(strings.Join(e.srv.screenOf(id), "\n"), "line 3 ") })
	}
	var judged, pending atomic.Int64
	e.srv.ledger.SetOutputCheck(func(ctx context.Context, text string, agent bool) string {
		v := e.srv.copyCheck.JudgeNow(ctx, text, agent)
		if len(text) >= indexLine {
			judged.Add(1)
			if v == verdictPending {
				pending.Add(1)
			}
		}
		return v
	})
	r := rand.New(rand.NewPCG(5, 5))
	n := 1500
	if s := os.Getenv("CONDUCTOR_V5_DECISIONS"); s != "" {
		fmt.Sscan(s, &n)
	}
	for i := range n {
		// A run keeps at most 64 decisions open: a run of its own for each 50.
		run := fmt.Sprintf("team-%08x", 0xa5a50000+i/50)
		if i%50 == 0 {
			newLedgerRun(t, e.srv.ledger, run, ledger.RunRunning)
		}
		q, _ := json.Marshal(map[string]any{"question": "Should the team " + words(r, 60) + "?", "options": []map[string]any{{"label": "Approve it now"}, {"label": "Reject it for now"}},
			"subject": map[string]any{"kind": "plan", "plan": "pl-1", "digest": "d1"}})
		openPlanDecision(t, e.srv.ledger, run, fmt.Sprintf("g%d", i), string(q))
	}
	if os.Getenv("CONDUCTOR_V5_WHY") != "" {
		x := e.srv.outputs
		behind := 0
		for range 200 {
			x.mu.Lock()
			if x.done < x.taken {
				behind++
			}
			x.mu.Unlock()
			time.Sleep(time.Millisecond)
		}
		t.Logf("V5 why: the index behind at %d of 200 looks; its state %q", behind, x.state())
	}
	j, p := judged.Load(), pending.Load()
	t.Logf("V5 (a line every %ss): %d of %d texts judged pending by the check that never waits (%.2f%%)", every, p, j, 100*float64(p)/float64(max(j, 1)))
}
