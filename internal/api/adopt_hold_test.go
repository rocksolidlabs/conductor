package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// A crew formed around a session holds it (session.ReserveAdoption): no
// move begins while the adoption runs, none had begun when it was taken,
// no second crew is formed around it meanwhile, and a body that never
// finishes holds nothing.

// crewAsked is what a crew's request was answered.
type crewAsked struct {
	code int
	out  map[string]any
	err  error
}

// askCrew asks a crew of two of agent around id with its agent token, on a
// goroutine of its own, and hands the answer to the channel.
func askCrew(c *chatEnvT, id, tok, agent string) <-chan crewAsked {
	done := make(chan crewAsked, 1)
	b, _ := json.Marshal(crewBody("me", memberDef("me", agent, "manual"), memberDef("other", agent, "manual")))
	go func() {
		req, _ := http.NewRequest("POST", c.http.URL+"/api/sessions/"+id+"/crew", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.client.Do(req)
		if err != nil {
			done <- crewAsked{err: err}
			return
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		done <- crewAsked{code: resp.StatusCode, out: out}
	}()
	return done
}

// gateAt holds the first pass through a seam until its release, which a
// failure lets go too; later passes go through.
func gateAt(t *testing.T) (seam func(string), held <-chan struct{}, release func()) {
	h, gate := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	var opened sync.Once
	release = func() { opened.Do(func() { close(gate) }) }
	t.Cleanup(release)
	return func(string) {
		if !first.CompareAndSwap(false, true) {
			return
		}
		close(h)
		<-gate
	}, h, release
}

// formed wants r a crew formed, and stops its run at the test's cleanup.
func formed(t *testing.T, c *chatEnvT, r crewAsked) {
	t.Helper()
	if r.err != nil || r.code != http.StatusCreated {
		t.Fatalf("the crew: %d %v %v", r.code, r.out, r.err)
	}
	run, _ := r.out["run"].(map[string]any)
	runID, _ := run["id"].(string)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_ = c.srv.runs.Stop(ctx, runID)
	})
}

// The adoption first: Chat pressed while the crew is formed is refused as a
// press during a move is, nothing moves; once the crew is formed the
// session is its member and a press is refused as for any member.
func TestChatPressedWhileACrewIsFormedIsRefused(t *testing.T) {
	c, _ := newCodexChatEnv(t, nil, nil)
	l := c.launchCodex(t)
	id := l.Info().ID
	c.turnEnded(t, id)
	seam, held, release := gateAt(t)
	c.srv.adoptSeam = seam
	done := askCrew(c, id, c.agentToken(id), "codex")
	<-held
	code, out := c.move(t, id, session.WayProtocol)
	if got, words := refusalOf(out); code != http.StatusConflict || got != proto.ErrCodeMoving || words != session.MovingWords {
		t.Fatalf("Chat pressed during the adoption: %d %v", code, out)
	}
	if l.Moving() || l.Way() != session.WayTerminal {
		t.Fatalf("a move began: moving %v, way %q", l.Moving(), l.Way())
	}
	release()
	formed(t, c, <-done)
	if ref := l.Info().Crew; ref == nil || ref.Member != "me" {
		t.Fatalf("the session's crew %+v", ref)
	}
	if got, words := refusalOf(func() map[string]any { _, o := c.move(t, id, session.WayProtocol); return o }()); got != proto.ErrCodeMoveRefused || words != session.CrewStaysWords {
		t.Fatalf("a member's press: %s %q", got, words)
	}
}

// The move first: a crew asked while a move to Chat is under way is
// refused as moving, nothing of the crew made; the move ends in the chat,
// the session no crew's member.
func TestACrewAskedWhileAMoveIsUnderWayIsRefused(t *testing.T) {
	c, _ := newCodexChatEnv(t, nil, nil)
	l := c.launchCodex(t)
	id := l.Info().ID
	c.turnEnded(t, id)
	seam, held, release := gateAt(t)
	c.srv.moveSeam = seam
	if code, out := c.move(t, id, session.WayProtocol); code != http.StatusOK || out["moving"] != true {
		t.Fatalf("to Chat: %d %v", code, out)
	}
	<-held
	r := <-askCrew(c, id, c.agentToken(id), "codex")
	if e, _ := r.out["error"].(map[string]any); r.code != http.StatusConflict || e["code"] != proto.ErrCodeMoving || e["message"] != session.MovingWords {
		t.Fatalf("a crew asked during the move: %d %v %v", r.code, r.out, r.err)
	}
	release()
	moved(t, l, session.WayProtocol)
	if list, total, err := c.srv.crews.List(0, 10); err != nil || total != 0 || len(list) != 0 {
		t.Fatalf("crews saved: %d %v %v", total, list, err)
	}
	if runs := c.srv.runs.List(); len(runs) != 0 || l.Info().Crew != nil {
		t.Fatalf("runs %v, crew %+v", runs, l.Info().Crew)
	}
}

// A second crew asked while one is formed around the session is refused,
// nothing of it made; the first is formed, one crew in all.
func TestASecondCrewWhileOneIsFormedIsRefused(t *testing.T) {
	c, _ := newCodexChatEnv(t, nil, nil)
	l := c.launchCodex(t)
	id := l.Info().ID
	c.turnEnded(t, id)
	seam, held, release := gateAt(t)
	c.srv.adoptSeam = seam
	tok := c.agentToken(id)
	first := askCrew(c, id, tok, "codex")
	<-held
	r := <-askCrew(c, id, tok, "codex")
	if e, _ := r.out["error"].(map[string]any); r.code != http.StatusConflict || e["code"] != "adopting" || e["message"] != session.AdoptingWords {
		t.Fatalf("a second crew: %d %v %v", r.code, r.out, r.err)
	}
	release()
	formed(t, c, <-first)
	if _, total, err := c.srv.crews.List(0, 10); err != nil || total != 1 {
		t.Fatalf("%d crews saved (%v)", total, err)
	}
	if runs := c.srv.runs.List(); len(runs) != 1 {
		t.Fatalf("%d runs", len(runs))
	}
}

// A crew's request whose body never finishes holds nothing: while its body
// is still being read, Chat pressed moves the session.
func TestACrewBodyThatNeverFinishesHoldsNothing(t *testing.T) {
	c, _ := newCodexChatEnv(t, nil, nil)
	l := c.launchCodex(t)
	id := l.Info().ID
	c.turnEnded(t, id)
	reading := make(chan struct{})
	var once sync.Once
	c.srv.selfCrewBodySeam = func(string) { once.Do(func() { close(reading) }) }
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.CloseWithError(io.ErrUnexpectedEOF) })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "POST", c.http.URL+"/api/sessions/"+id+"/crew", pr)
	req.Header.Set("Authorization", "Bearer "+c.agentToken(id))
	req.Header.Set("Content-Type", "application/json")
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		if resp, err := c.client.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	if _, err := pw.Write([]byte(`{"name":"never","goal":"`)); err != nil {
		t.Fatal(err)
	}
	<-reading
	if code, out := c.move(t, id, session.WayProtocol); code != http.StatusOK || out["moving"] != true {
		t.Fatalf("Chat pressed while a crew's body is read: %d %v", code, out)
	}
	moved(t, l, session.WayProtocol)
	cancel()
	_ = pw.CloseWithError(io.ErrUnexpectedEOF)
	<-sent
}
