package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// The way message: its two ways and its noted move of the closed set, its
// protocol and its words within their bounds (the largest within MaxControl),
// one past either refused; the welcome's noted absent while none is.
func TestWayMessageBounds(t *testing.T) {
	ok := []Way{
		{T: CtlWay, Way: WayTerminal},
		{T: CtlWay, Way: WayProtocol, Protocol: "claude-stream-json"},
		{T: CtlWay, Way: WayTerminal, Noted: WayProtocol, Why: "Moves to Chat when this turn ends."},
		{T: CtlWay, Way: WayProtocol, Protocol: strings.Repeat("p", 32), Noted: WayTerminal, Why: strings.Repeat("é", 100)},
	}
	for _, m := range ok {
		if !m.Valid() {
			t.Errorf("%+v refused", m)
		}
		f, err := EncodeWay(m)
		if err != nil {
			t.Fatalf("%+v: %v", m, err)
		}
		if len(f) > MaxControl {
			t.Fatalf("a way frame of %d bytes", len(f))
		}
		var back Way
		if err := json.Unmarshal(f[1:], &back); err != nil || back != m {
			t.Fatalf("read back %+v (%v), want %+v", back, err, m)
		}
	}
	bad := []Way{
		{T: CtlWay, Way: ""},
		{T: CtlWay, Way: "chat"},
		{T: "status", Way: WayTerminal},
		{T: CtlWay, Way: WayTerminal, Noted: "chat"},
		{T: CtlWay, Way: WayProtocol, Protocol: strings.Repeat("p", 33)},
		{T: CtlWay, Way: WayProtocol, Protocol: "two words"},
		{T: CtlWay, Way: WayTerminal, Why: strings.Repeat("w", 201)},
		{T: CtlWay, Way: WayTerminal, Why: "a line\nbreak"},
		{T: CtlWay, Way: WayTerminal, Why: "\xff"},
	}
	for _, m := range bad {
		if m.Valid() {
			t.Errorf("%+v taken", m)
		}
		if m.T == CtlWay {
			if _, err := EncodeWay(m); err == nil {
				t.Errorf("%+v encoded", m)
			}
		}
	}
	b, _ := json.Marshal(Way{T: CtlWay, Way: WayTerminal})
	if want := `{"t":"way","way":"terminal"}`; string(b) != want {
		t.Fatalf("got %s want %s", b, want)
	}
	// The welcome: nothing noted, nothing said (an older owner's shape).
	w := Welcome{T: CtlWelcome, Proto: ProtoVersion, SessionID: "s1", Role: "view", Status: "running", Transport: TransportWS}
	b, _ = json.Marshal(w)
	if strings.Contains(string(b), "noted") {
		t.Fatalf("a welcome with nothing noted: %s", b)
	}
	w.Noted = WayProtocol
	b, _ = json.Marshal(w)
	if !strings.HasSuffix(string(b), `"fileView":false,"noted":"protocol"}`) {
		t.Fatalf("a welcome with a move noted: %s", b)
	}
}

// A connection whose lines cannot reach the chat is told so by the
// welcome's and the way message's noMessage: absent unless set, said on a
// protocol way alone and never beside expand (a way message that would
// say it elsewhere is refused, never sent).
func TestNoMessageIsSaidOnAChatAlone(t *testing.T) {
	w, _ := json.Marshal(Welcome{T: CtlWelcome, Way: WayProtocol})
	if strings.Contains(string(w), "noMessage") {
		t.Fatalf("a welcome without it: %s", w)
	}
	w, _ = json.Marshal(Welcome{T: CtlWelcome, Way: WayProtocol, NoMessage: true})
	if !strings.HasSuffix(string(w), `,"noMessage":true}`) {
		t.Fatalf("a welcome with it: %s", w)
	}
	way, err := EncodeWay(Way{Way: WayProtocol, Protocol: "codex-app-server", NoMessage: true})
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := Decode(way); string(f.Payload) != `{"t":"way","way":"protocol","protocol":"codex-app-server","noMessage":true}` {
		t.Fatalf("a way message with it: %s", f.Payload)
	}
	for _, m := range []Way{
		{Way: WayTerminal, NoMessage: true},
		{Way: WayProtocol, NoMessage: true, Expands: true},
	} {
		if _, err := EncodeWay(m); err == nil {
			t.Fatalf("%+v was encoded", m)
		}
	}
}

// A session that opens in Chat is told by the way message's and the
// welcome's two booleans: each round-trips, absent unless set; opens and
// opensShown are said on a terminal way alone, and opensShown only beside
// opens (a way message otherwise is refused, never sent).
func TestWayOpensValid(t *testing.T) {
	for _, m := range []Way{
		{T: CtlWay, Way: WayTerminal, Opens: true},
		{T: CtlWay, Way: WayTerminal, Opens: true, OpensShown: true},
		{T: CtlWay, Way: WayTerminal, Opens: true, Moving: true},
	} {
		f, err := EncodeWay(m)
		if err != nil {
			t.Fatalf("%+v: %v", m, err)
		}
		var back Way
		if err := json.Unmarshal(f[1:], &back); err != nil || back != m {
			t.Fatalf("read back %+v (%v), want %+v", back, err, m)
		}
	}
	f, _ := EncodeWay(Way{Way: WayTerminal, Opens: true, OpensShown: true})
	if fr, _ := Decode(f); string(fr.Payload) != `{"t":"way","way":"terminal","opens":true,"opensShown":true}` {
		t.Fatalf("a way message with both: %s", fr.Payload)
	}
	f, _ = EncodeWay(Way{Way: WayTerminal})
	if strings.Contains(string(f), "opens") {
		t.Fatalf("a way message without them: %s", f)
	}
	for _, m := range []Way{
		{T: CtlWay, Way: WayProtocol, Opens: true},
		{T: CtlWay, Way: WayProtocol, Opens: true, OpensShown: true},
		{T: CtlWay, Way: WayProtocol, OpensShown: true},
		{T: CtlWay, Way: WayTerminal, OpensShown: true},
	} {
		if m.Valid() {
			t.Errorf("%+v taken", m)
		}
		if _, err := EncodeWay(m); err == nil {
			t.Errorf("%+v encoded", m)
		}
	}
	w, _ := json.Marshal(Welcome{T: CtlWelcome, Way: ""})
	if strings.Contains(string(w), "opens") {
		t.Fatalf("a welcome without them: %s", w)
	}
	var back Welcome
	w, _ = json.Marshal(Welcome{T: CtlWelcome, Opens: true, OpensShown: true})
	if err := json.Unmarshal(w, &back); err != nil || !back.Opens || !back.OpensShown || !strings.Contains(string(w), `"opens":true,"opensShown":true`) {
		t.Fatalf("a welcome with both: %s (%v)", w, err)
	}
}

// A session that can still take a fresh move to Chat is told by one
// boolean on the way message and the welcome: it round-trips, absent
// unless set, and the largest way message carrying it fits MaxControl; it
// is said on a terminal way at rest alone (a way message otherwise is
// refused, never sent).
func TestWayFreshValid(t *testing.T) {
	for _, m := range []Way{
		{T: CtlWay, Way: WayTerminal, Fresh: true},
		{T: CtlWay, Way: WayTerminal, Opens: true, OpensShown: true, Fresh: true},
		{T: CtlWay, Way: WayTerminal, Noted: WayProtocol, Why: strings.Repeat("é", 100), Fresh: true},
	} {
		f, err := EncodeWay(m)
		if err != nil {
			t.Fatalf("%+v: %v", m, err)
		}
		if len(f) > MaxControl {
			t.Fatalf("a way frame of %d bytes", len(f))
		}
		var back Way
		if err := json.Unmarshal(f[1:], &back); err != nil || back != m {
			t.Fatalf("read back %+v (%v), want %+v", back, err, m)
		}
	}
	f, _ := EncodeWay(Way{Way: WayTerminal, Fresh: true})
	if fr, _ := Decode(f); string(fr.Payload) != `{"t":"way","way":"terminal","fresh":true}` {
		t.Fatalf("a fresh way message: %s", fr.Payload)
	}
	f, _ = EncodeWay(Way{Way: WayTerminal})
	if strings.Contains(string(f), "fresh") {
		t.Fatalf("a way message without it: %s", f)
	}
	for _, m := range []Way{
		{T: CtlWay, Way: WayProtocol, Fresh: true},
		{T: CtlWay, Way: WayTerminal, Moving: true, Fresh: true},
		{T: CtlWay, Way: WayTerminal, Opens: true, Moving: true, Fresh: true},
	} {
		if m.Valid() {
			t.Errorf("%+v taken", m)
		}
		if _, err := EncodeWay(m); err == nil {
			t.Errorf("%+v encoded", m)
		}
	}
	w, _ := json.Marshal(Welcome{T: CtlWelcome})
	if strings.Contains(string(w), "fresh") {
		t.Fatalf("a welcome without it: %s", w)
	}
	var back Welcome
	w, _ = json.Marshal(Welcome{T: CtlWelcome, Fresh: true})
	if err := json.Unmarshal(w, &back); err != nil || !back.Fresh || !strings.Contains(string(w), `"fresh":true`) {
		t.Fatalf("a welcome with it: %s (%v)", w, err)
	}
}

// The fresh message says the fact alone, either way, and reads back as it
// was sent; it is never larger than its false form, far within MaxControl.
// Only its own type is a fresh message.
func TestFreshMessage(t *testing.T) {
	for _, m := range []FreshMsg{{T: CtlFresh, Fresh: false}, {T: CtlFresh, Fresh: true}} {
		f := MustControlRaw(m)
		fr, err := Decode(f)
		if err != nil || fr.Type != TypeControl || len(f) > MaxControl {
			t.Fatalf("%+v: %v, %d bytes", m, err, len(f))
		}
		var back FreshMsg
		if err := json.Unmarshal(fr.Payload, &back); err != nil || back != m || !back.Valid() {
			t.Fatalf("read back %+v (%v), want %+v", back, err, m)
		}
		if t2, _ := ParseHeader(fr.Payload); t2 != CtlFresh {
			t.Fatalf("its type: %q", t2)
		}
	}
	if fr, _ := Decode(MustControlRaw(FreshMsg{T: CtlFresh})); string(fr.Payload) != `{"t":"fresh","fresh":false}` {
		t.Fatalf("the fresh message: %s", fr.Payload)
	}
	if (FreshMsg{T: CtlWay}).Valid() {
		t.Fatal("a way message's type taken for a fresh message")
	}
}
