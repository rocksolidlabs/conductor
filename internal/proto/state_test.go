package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// hello decodes a hello as the owner reads one (internal/api's readHello, a
// host's peer): encoding/json without DisallowUnknownFields.
func hello(t *testing.T, s string) (Hello, error) {
	t.Helper()
	var h Hello
	err := json.Unmarshal([]byte(s), &h)
	return h, err
}

const helloHead = `{"t":"hello","proto":1,"cols":80,"rows":24,"client":"web/1"`

// A hello that does not ask for a state, or asks with null, asks nothing:
// the owner sends what it always sent.
func TestHelloWithoutAStateAsksNothing(t *testing.T) {
	for _, s := range []string{helloHead + `}`, helloHead + `,"state":null}`, helloHead + `,"state":{"format":"xterm-6.0.0","lines":5},"state":null}`} {
		h, err := hello(t, s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if h.State != nil || h.State.Valid() {
			t.Fatalf("%s asks %+v", s, h.State)
		}
	}
	// And a hello made without one encodes as it always did.
	b, _ := json.Marshal(Hello{T: CtlHello, Proto: ProtoVersion, Cols: 80, Rows: 24, Client: "web/1", Name: "Ada"})
	if string(b) != `{"t":"hello","proto":1,"cols":80,"rows":24,"client":"web/1","name":"Ada"}` {
		t.Fatalf("a hello without a state: %s", b)
	}
}

// What a state ask must hold to be taken, each bound at its edge and one
// past: anything else is an ask the owner answers with the raw replay.
func TestStateAskValid(t *testing.T) {
	cases := []struct {
		state string
		valid bool
	}{
		{`{"format":"xterm-6.0.0","lines":5000}`, true},
		{`{"format":"xterm-6.0.0","lines":0}`, true},
		{`{"format":"xterm-6.0.0","lines":1000}`, true},
		{`{"format":"xterm-6.0.0","lines":5001}`, false},
		{`{"format":"xterm-6.0.0","lines":-1}`, false},
		{`{"format":"xterm-6.0.0"}`, false},
		{`{"format":"xterm-6.0.0","lines":null}`, false},
		{`{"lines":5}`, false},
		{`{"format":"","lines":5}`, false},
		{`{"format":"xterm-5.5.0","lines":5}`, false},
		{`{"format":"XTERM-6.0.0","lines":5}`, false},
		{`{"format":"xterm-6.0.0 ","lines":5}`, false},
		{`{"format":"` + strings.Repeat("x", MaxStateFormat) + `","lines":5}`, false},
		{`{"format":"` + StateFormat + strings.Repeat(" ", MaxStateFormat+1-len(StateFormat)) + `","lines":5}`, false},
		{`{}`, false},
		// A field it does not know is ignored, as every field of a hello is.
		{`{"format":"xterm-6.0.0","lines":5,"colours":true}`, true},
		// A key repeated inside it is the last one's.
		{`{"format":"xterm-6.0.0","lines":9999,"lines":7}`, true},
		{`{"format":"xterm-6.0.0","lines":7,"lines":null}`, false},
		{`{"format":"xterm-5.5.0","lines":7,"format":"xterm-6.0.0"}`, true},
	}
	for _, c := range cases {
		h, err := hello(t, helloHead+`,"state":`+c.state+`}`)
		if err != nil {
			t.Fatalf("%s: %v", c.state, err)
		}
		if h.State == nil {
			t.Fatalf("%s: no ask read", c.state)
		}
		if got := h.State.Valid(); got != c.valid {
			t.Errorf("%s: valid %v, want %v", c.state, got, c.valid)
		}
	}
	if (*StateAsk)(nil).Valid() {
		t.Fatal("a nil ask is valid")
	}
	if len(StateFormat) > MaxStateFormat {
		t.Fatalf("the format known is past its own bound: %d bytes", len(StateFormat))
	}
	for _, n := range []int{0, 1, MaxStateLines} {
		if !(&StateAsk{Format: StateFormat, Lines: &n}).Valid() {
			t.Fatalf("lines %d refused", n)
		}
	}
}

// A state of a wrong JSON type fails the hello's decode, as a wrong type for
// any of its fields does: the owner closes on it ("hello expected").
func TestAStateOfTheWrongTypeFailsTheHello(t *testing.T) {
	for _, s := range []string{`"xterm-6.0.0"`, `5000`, `true`, `[]`, `{"format":6,"lines":5}`, `{"format":"xterm-6.0.0","lines":"5"}`, `{"format":"xterm-6.0.0","lines":5.5}`, `{"format":"xterm-6.0.0","lines":1e99}`} {
		if _, err := hello(t, helloHead+`,"state":`+s+`}`); err == nil {
			t.Errorf("state %s decoded", s)
		}
	}
}

// A repeated state object is merged field by field, as encoding/json merges
// a pointer it already holds: the second's fields over the first's.
func TestARepeatedStateIsMergedFieldByField(t *testing.T) {
	h, err := hello(t, helloHead+`,"state":{"format":"xterm-6.0.0"},"state":{"lines":5}}`)
	if err != nil {
		t.Fatal(err)
	}
	if !h.State.Valid() || h.State.Format != StateFormat || *h.State.Lines != 5 {
		t.Fatalf("merged: %+v", h.State)
	}
	h, _ = hello(t, helloHead+`,"state":{"format":"xterm-6.0.0","lines":5},"state":{"format":"xterm-5.5.0"}}`)
	if h.State.Valid() || *h.State.Lines != 5 {
		t.Fatalf("a later format over an earlier one: %+v", h.State)
	}
	h, _ = hello(t, helloHead+`,"state":{"format":"xterm-6.0.0","lines":5},"state":{"lines":null}}`)
	if h.State.Valid() || h.State.Format != StateFormat {
		t.Fatalf("a later null lines: %+v", h.State)
	}
	h, _ = hello(t, helloHead+`,"state":null,"state":{"format":"xterm-6.0.0","lines":3}}`)
	if !h.State.Valid() || *h.State.Lines != 3 {
		t.Fatalf("a state after a null: %+v", h.State)
	}
}

// Names match in any case, as for every field of a hello.
func TestAStateKeyInAnotherCase(t *testing.T) {
	h, err := hello(t, helloHead+`,"STATE":{"Format":"xterm-6.0.0","LINES":12}}`)
	if err != nil || !h.State.Valid() || *h.State.Lines != 12 {
		t.Fatalf("%+v, %v", h.State, err)
	}
	h, _ = hello(t, helloHead+`,"state":{"format":"xterm-6.0.0","lines":12},"State":{"lines":13}}`)
	if !h.State.Valid() || *h.State.Lines != 13 {
		t.Fatalf("merged across cases: %+v", h.State)
	}
	// The value is not read in any case: the format is a name, matched exactly.
	h, _ = hello(t, helloHead+`,"state":{"format":"Xterm-6.0.0","lines":12}}`)
	if h.State.Valid() {
		t.Fatalf("a format in another case taken: %+v", h.State)
	}
}

// A welcome without `replay` is byte for byte the welcome an owner sent
// before the state existed, and one with it says it as the last field.
func TestAWelcomeWithoutReplayIsTodays(t *testing.T) {
	w := Welcome{T: CtlWelcome, Proto: ProtoVersion, SessionID: "s-1", Role: "control", SubscriberID: "sub-1", ViewerID: "v-1", Cols: 120, Rows: 40, Sizer: true, SizedBy: "sub-1", Status: "running", ScrollbackBytes: 262144, Transport: TransportWS, FileView: true, FileEdit: true, Nvim: true, NvimSettled: true, Chat: true, RunChat: true, Answer: true, SubmitAck: true, Cwd: "/home/ada/code/shop-api"}
	const today = `{"t":"welcome","proto":1,"sessionId":"s-1","role":"control","subscriberId":"sub-1","viewerId":"v-1","cols":120,"rows":40,"sizer":true,"sizedBy":"sub-1","status":"running","scrollbackBytes":262144,"transport":"ws","fileView":true,"fileEdit":true,"nvim":true,"nvimSettled":true,"chat":true,"runChat":true,"answer":true,"submitAck":true,"cwd":"/home/ada/code/shop-api"}`
	b, _ := json.Marshal(w)
	if string(b) != today {
		t.Fatalf("a welcome without replay:\n%s\nwant\n%s", b, today)
	}
	for _, r := range []string{ReplayState, ReplayRaw, ReplayNone} {
		w.Replay = r
		b, _ = json.Marshal(w)
		if string(b) != today[:len(today)-1]+`,"replay":"`+r+`"}` {
			t.Fatalf("a welcome with replay %s: %s", r, b)
		}
	}
}

// The widest welcome a terminal's viewer is sent, with `replay` at its
// longest, stays within one CONTROL frame: its every field at its widest,
// the folder at MaxCwd bytes as encoded.
func TestTheWidestWelcomeWithReplayFits(t *testing.T) {
	id := strings.Repeat("v", 64)
	cwd := "/" + strings.Repeat("a", MaxCwd-3) // two quotes: MaxCwd as encoded
	w := Welcome{T: CtlWelcome, Proto: ProtoVersion, SessionID: id, Role: "control", SubscriberID: id, ViewerID: id, Cols: MaxTerminalDimension, Rows: MaxTerminalDimension, Sizer: true, SizedBy: id, Status: "needs_input", ScrollbackBytes: 1 << 30, Transport: TransportRelay, FileView: true, FileEdit: true, Nvim: true, NvimOwnerOnly: true, NvimSettled: true, Chat: true, RunChat: true, Answer: true, SubmitAck: true, Decisions: true, Cwd: cwd, RelayTimeoutMs: 1 << 30, RelayOnly: true, Noted: "protocol", Opens: true, OpensShown: true, Fresh: true, Replay: ReplayState}
	m := fitsControl(t, w)
	if m["replay"] != ReplayState || m["cwd"] != cwd {
		t.Fatalf("the widest welcome lost a field: replay %v", m["replay"])
	}
	if n := len(MustControl(w)) - 1; n > MaxControl-1024 {
		t.Fatalf("the widest welcome is %d bytes, within a KiB of MaxControl", n)
	}
	// Every value Replay takes is a few bytes; nothing else is ever sent in it.
	for _, r := range []string{ReplayState, ReplayRaw, ReplayNone} {
		if len(r) > len(ReplayState) {
			t.Fatalf("%q is longer than the longest counted", r)
		}
	}
}
