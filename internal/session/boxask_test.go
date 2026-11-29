package session

import (
	"slices"
	"testing"
	"time"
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
