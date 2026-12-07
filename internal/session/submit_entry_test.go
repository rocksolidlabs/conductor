package session

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// A chat's submit with Entry (a socket's for a submit asking wantEntry):
// called once with the seq of the entry the line made, before that entry's
// frame is queued to any subscription, so the sender's own has the word
// first; never for a line
// refused, nor for a submit without it; the welcome says submitEntry.
func TestASubmitIsToldTheEntryItMade(t *testing.T) {
	s, f := markedChat(t)
	op, sink := attachAs(t, s, operatorChat)
	sink.waitFrames(t, 1)
	var w proto.Welcome
	if fr, err := proto.Decode(sink.frame(0)); err != nil || json.Unmarshal(fr.Payload, &w) != nil || w.T != proto.CtlWelcome || !w.SubmitEntry {
		t.Fatalf("the welcome %+v (%v)", w, err)
	}
	ctx := context.Background()
	var told []uint64
	// As a socket tells its sender (entryWord): on the sender's own queue.
	entry := func(seq uint64) {
		told = append(told, seq)
		s.Send(op, SubmitEntryWord("r1", seq))
	}
	if _, err := s.Submit(ctx, Submission{Text: "Add a route", By: op, Entry: entry}); !errors.Is(err, ErrSubmitPending) {
		t.Fatalf("Submit = %v", err)
	}
	if e := lastPrompt(t, s); len(told) != 1 || told[0] != e.Seq || e.Text != "Add a route" {
		t.Fatalf("told %v for the entry %+v", told, e)
	}
	// On the sender's own connection the entry's frame comes before the word.
	wordAt := func() int {
		for i := range sink.count() {
			if fr, err := proto.Decode(sink.frame(i)); err == nil && fr.Type == proto.TypeControl {
				var m proto.SubmitEntry
				if json.Unmarshal(fr.Payload, &m) == nil && m.T == proto.CtlSubmitEntry {
					return i
				}
			}
		}
		return -1
	}
	// The sink records the sender's frames in the order its queue hands
	// them over: the word, then the entry's frame.
	entryAt := func() int {
		for i := range sink.count() {
			if fr, err := proto.Decode(sink.frame(i)); err == nil && fr.Type == proto.TypeTranscript {
				var m struct {
					T     string `json:"t"`
					Entry struct {
						Seq uint64 `json:"seq"`
					} `json:"entry"`
				}
				if json.Unmarshal(fr.Payload, &m) == nil && m.T == proto.TranscriptEntryT && m.Entry.Seq == told[0] {
					return i
				}
			}
		}
		return -1
	}
	if !waitFor(30*time.Second, func() bool { return wordAt() >= 0 && entryAt() >= 0 }) {
		t.Fatalf("the sender was never handed its word (%d) and its entry (%d)", wordAt(), entryAt())
	}
	if w, e := wordAt(), entryAt(); w > e {
		t.Fatalf("the entry's frame (frame %d) came before its word (frame %d)", e, w)
	}
	// Refused before it is queued (a guest asking for the word): never told.
	guest, _ := attachAs(t, s, AttachOptions{Role: RoleControl, LinkID: "link-1", Name: "Guest", ViewerSocket: true})
	if _, err := s.Submit(ctx, Submission{Text: "/compact", By: guest, Expand: true, Entry: entry}); !errors.Is(err, ErrNoExpand) {
		t.Fatalf("Submit = %v", err)
	}
	// A view-only connection: refused, never told.
	viewer, _ := attachAs(t, s, AttachOptions{Role: RoleView, LinkID: "link-2", Name: "Watcher", ViewerSocket: true})
	if _, err := s.Submit(ctx, Submission{Text: "hello", By: viewer, Entry: entry}); err == nil || errors.Is(err, ErrSubmitPending) {
		t.Fatalf("a view-only submit: %v", err)
	}
	if len(told) != 1 {
		t.Fatalf("told for a refused line: %v", told)
	}
	// The run of the agent goes on: nothing more told.
	waitCalls(t, f, "the write", sends(1))
	turnOf(f, f.Sent()[0].Ref)
	if !waitFor(30*time.Second, func() bool { return lastPrompt(t, s).State == PromptAccepted }) {
		t.Fatalf("never accepted: %+v", lastPrompt(t, s))
	}
	if len(told) != 1 {
		t.Fatalf("told again: %v", told)
	}
}

// In its terminal a submit makes no entry, and Entry is never called.
func TestATerminalSubmitIsToldNoEntry(t *testing.T) {
	s, _ := newLocalWith(t, Options{ScrollbackBytes: 4096})
	sub, _ := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Ada", Owner: true, ViewerSocket: true})
	called := false
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.Submit(ctx, Submission{Text: "ls", By: sub, Entry: func(uint64) { called = true }})
	if called {
		t.Fatal("a terminal's submit was told an entry")
	}
	if es := allEntries(t, s); len(es) != 0 {
		t.Fatalf("a terminal's submit made entries: %+v", es)
	}
}
