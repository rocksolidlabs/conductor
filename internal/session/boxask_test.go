package session

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// The box's ask (AskBox, #1205) takes no wait's place: over a question the
// agent reported it changes nothing; asked again with its words while it
// shows it changes nothing; it puts no line in the chat; a reply naming it
// is refused; it holds no turn, so the member's line goes in once the box
// is empty, the ask still up; EndBoxAsk takes it down and nothing else.
func TestTheBoxAskTakesNoWaitsPlace(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	q := reported(t, s, "Which database?")
	s.AskBox(false)
	if att := s.Info().Attention; att.ID != q.ID {
		t.Fatalf("over the agent's question: %+v", att)
	}
	s.SetAttention(AttentionNone, "", SourceAPI)

	s.AskBox(false)
	ask := s.Info().Attention
	if ask.State != AttentionNeedsInput || ask.Source != SourceBox || ask.Message != BoxHoldsWords || ask.ID == "" {
		t.Fatalf("the ask: %+v", ask)
	}
	s.AskBox(false)
	if att := s.Info().Attention; att.ID != ask.ID || att.Since != ask.Since {
		t.Fatalf("asked again: %+v, was %+v", att, ask)
	}
	if slices.ContainsFunc(s.ChatHistory(), func(m ChatMessage) bool { return m.ID == ask.ID }) {
		t.Fatal("the ask went into the chat")
	}
	sub := controller(t, s, "ann")
	if err := s.AnswerInput(t.Context(), sub, ask.ID, []byte("x\r")); err == nil {
		t.Fatal("a reply naming the ask was taken")
	}
	s.AskBox(true)
	edited := s.Info().Attention
	if edited.Message != BoxMayHoldWords || edited.ID == ask.ID {
		t.Fatalf("its edited words: %+v", edited)
	}

	drawFrame(t, s, p, claudePlaceholderBox)
	typedAlone(t, s, p, "the box empty, the ask up")
	s.EndBoxAsk()
	if att := s.Info().Attention; att.State != AttentionNone {
		t.Fatalf("after its end: %+v", att)
	}
	q = reported(t, s, "Which name?")
	s.EndBoxAsk()
	if att := s.Info().Attention; att.ID != q.ID {
		t.Fatalf("EndBoxAsk took another wait down: %+v", att)
	}
}

// PersonKeyAt is the time of a person's last key, a viewer's or one
// through the API; Conductor's own line moves it not, nor does a
// terminal's own report.
func TestPersonKeyAtIsAPersonsLastKey(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	if at := s.PersonKeyAt(); !at.IsZero() {
		t.Fatalf("before any key: %v", at)
	}
	sub := controller(t, s, "ann")
	drawFrame(t, s, p, claudePlaceholderBox)
	before := time.Now()
	typeKeys(t, s, p, sub, "p")
	at := s.PersonKeyAt()
	if at.Before(before) {
		t.Fatalf("after a person's key: %v, before it %v", at, before)
	}
	typeKeys(t, s, p, sub, "\x1b[I")
	if got := s.PersonKeyAt(); !got.Equal(at) {
		t.Fatalf("a terminal's own report moved it: %v, was %v", got, at)
	}
	typeKeys(t, s, p, sub, "\x7f")
	at = s.PersonKeyAt()
	drawFrame(t, s, p, claudePlaceholderBox)
	typedAlone(t, s, p, "Conductor's own line")
	if got := s.PersonKeyAt(); !got.Equal(at) {
		t.Fatalf("Conductor's own line moved it: %v, was %v", got, at)
	}
}

// The box's ask is never kept under a hold of the turn, and nothing of it
// comes back (#1205, C3-1), in this order: the ask up; the member's line
// typed and its Enter left out (here its sender withdrawn in its pause),
// so that the hold starts while the ask still shows; the engine ends the
// ask (its line was typed); a person's keys end the hold. Then nothing
// shows, the session keeps no question, and the ask is gone.
func TestABoxAskUnderAHoldNeverComesBack(t *testing.T) {
	s, p := newLocalWith(t, Options{ScrollbackBytes: 4096, InputWait: 5 * time.Second, SubmitPause: time.Hour})
	owner := ownerOf(t, s)
	s.AskBox(false)
	ask := s.Info().Attention
	if ask.Source != SourceBox {
		t.Fatalf("the ask: %+v", ask)
	}
	gone := make(chan struct{})
	line := submitAsync(s, Submission{Text: "Task t1: read the brief", ByName: "crew", Withdrawn: gone})
	if got := written(t, p); got != "Task t1: read the brief" {
		t.Fatalf("written %q", got)
	}
	close(gone)
	if got := returnsWithin(t, 5*time.Second, "the line", func() submitted { return <-line }); !got.res.Typed || got.res.Entered {
		t.Fatalf("the line: %+v, %v", got.res, got.err)
	}
	heldShows(t, s)
	s.EndBoxAsk()
	if err := s.Input(owner, []byte{0x15}); err != nil {
		t.Fatal(err)
	}
	if got := written(t, p); got != "\x15" {
		t.Fatalf("the person's keys: %q", got)
	}
	heldCleared(t, s)
	info := s.Info()
	if info.Attention.State != AttentionNone || slices.Contains(info.Kept, ask.ID) || len(info.Kept) != 0 {
		t.Fatalf("after the hold: %+v, kept %q", info.Attention, info.Kept)
	}
	s.mu.Lock()
	left := s.boxAsk.ID != "" || s.heldOver.ID == ask.ID || s.own.ID == ask.ID
	s.mu.Unlock()
	if left {
		t.Fatal("the box's ask is kept in the session")
	}
}

// The box's ask changes nothing a line meets (#1205, C3-2): a line that
// must not answer a prompt (UnlessWaiting: a run chat's send, the
// palette's) is typed and entered while the ask shows, as with none; and
// an ask raised in a line's pause, as its Enter is taken, leaves the Enter
// as it is: written.
func TestABoxAskChangesNothingALineMeets(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{}))
	s.AskBox(false)
	res, err := s.Submit(t.Context(), Submission{Text: "go on", ByName: "jd", UnlessWaiting: true})
	if err != nil || !res.Entered {
		t.Fatalf("a line that must not answer a prompt: %+v, %v", res, err)
	}
	if got := written(t, p) + written(t, p); got != "go on\r" {
		t.Fatalf("written %q", got)
	}
	s.EndBoxAsk()
	res, err = s.Submit(t.Context(), Submission{Text: "next", ByName: "crew", BeforeEnter: func() { s.AskBox(true) }})
	if err != nil || !res.Entered {
		t.Fatalf("a line whose pause met the ask: %+v, %v", res, err)
	}
	if got := written(t, p) + written(t, p); got != "next\r" {
		t.Fatalf("written %q", got)
	}
	if att := s.Info().Attention; att.Source != SourceBox || att.Message != BoxMayHoldWords {
		t.Fatalf("the ask raised in the pause: %+v", att)
	}
}

// attentionsBefore is the attention frames sink was sent before its first
// control frame of type typ.
func attentionsBefore(t *testing.T, sink *chanSink, typ string) []map[string]any {
	t.Helper()
	if waitControl(sink, func(m map[string]any) bool { return m["t"] == typ }) == nil {
		t.Fatalf("no %s frame", typ)
	}
	var out []map[string]any
	for i := 0; i < sink.count(); i++ {
		f, err := proto.Decode(sink.frame(i))
		if err != nil || f.Type != proto.TypeControl {
			continue
		}
		var m map[string]any
		if json.Unmarshal(f.Payload, &m) != nil {
			continue
		}
		if m["t"] == typ {
			break
		}
		if m["t"] == proto.CtlAttention {
			out = append(out, m)
		}
	}
	return out
}

// A viewer that attaches while the box's ask shows over an attention of
// the session's own that is none is sent the ask, as Info reports it
// (#1205, C4-1); nothing else changed after the ask. Once the session has
// ended, nothing shows: the ask goes with the end.
func TestAViewerAttachingWhileTheBoxAsksIsSentTheAsk(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{}))
	s.AskBox(false)
	ask := s.Info().Attention
	sink := newChanSink(false)
	sub, err := s.AttachWith(AttachOptions{Role: RoleControl, Name: "ann", Cols: 80, Rows: 24}, sink)
	if err != nil {
		t.Fatal(err)
	}
	// After everything the attach sent: a frame of the test's own.
	sub.send(proto.MustControl(proto.Simple{T: "marker"}))
	got := attentionsBefore(t, sink, "marker")
	if len(got) != 1 || got[0]["source"] != SourceBox || got[0]["id"] != ask.ID || got[0]["message"] != BoxHoldsWords || got[0]["state"] != string(AttentionNeedsInput) {
		t.Fatalf("attention frames on attach: %v", got)
	}
	p.exit()
	<-s.Ended()
	if att := s.Info().Attention; att.State != AttentionNone {
		t.Fatalf("an ended session shows %+v", att)
	}
}
