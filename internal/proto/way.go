package proto

import (
	"fmt"
	"unicode/utf8"
)

// The move between ways (docs/protocol.md, Chat sessions;
// docs/plans/chat-or-terminal.md, design 9): a person's own server session
// runs its agent in its terminal or as a chat, and the operator moves it
// from one to the other once a turn has ended. The owner tells every viewer
// with a way message when the session's way has changed, and when a move is
// noted (pressed during a turn: made at its end), replaced or pressed away;
// the welcome carries the noted move too (Welcome.Noted), so another window
// or a reload shows it.

// CtlWay is the way message's type (owner -> client).
const CtlWay = "way"

// The ways a session runs (Way.Way, Way.Noted).
const (
	WayTerminal = "terminal"
	WayProtocol = "protocol"
)

// The move's error codes (ErrorMsg.Code).
const (
	// ErrCodeMoving refuses a submission, an answer or an interrupt while
	// the session moves between ways.
	ErrCodeMoving = "moving"
	// ErrCodeMoveRefused is a move whose conditions do not hold: its words
	// say which.
	ErrCodeMoveRefused = "move_refused"
)

// OlderSwitchyardWords say why a chat is not published: the switchyard's
// registered did not say transcript (Registered.Transcript), so its frames
// would close a viewer there.
const OlderSwitchyardWords = "Chats are not published: the switchyard is older than this server."

// The way message's bounds, in bytes.
const (
	// MaxWayProtocol bounds Way.Protocol, as the session cuts a driver's
	// name.
	MaxWayProtocol = 32
	// MaxWayWhy bounds Way.Why: one of the plan's sentences, or a start's
	// failure in a person's words.
	MaxWayWhy = 200
)

// Way says how the session runs its agent now (owner -> client): Way is
// "terminal" or "protocol", Protocol the protocol a chat speaks (absent in
// the terminal), Noted the way a move pressed during a turn goes to at the
// turn's end (absent when none is noted), and Why one sentence: why a
// noted move waits, or why the session is back the way it came from.
type Way struct {
	T        string `json:"t"`
	Way      string `json:"way"`
	Protocol string `json:"protocol,omitempty"`
	Noted    string `json:"noted,omitempty"`
	Why      string `json:"why,omitempty"`
	// Expands is the welcome's expand said again (Welcome.Expands): sent to
	// the operator's own chat connection alone, while the session is a chat
	// whose driver has a mark, so a page never stands in with a word of
	// its own after a move.
	Expands bool `json:"expand,omitempty"`
	// NoMessage is the welcome's noMessage said again (Welcome.NoMessage):
	// sent, while the session is a chat whose driver takes the operator's
	// own chat connection's lines alone, to every connection but that one.
	// Only on a protocol way, never beside Expands.
	NoMessage bool `json:"noMessage,omitempty"`
	// Moving says a move between ways is under way: sent to every viewer
	// as the move begins, whoever or whatever began it (a press, a move
	// noted until it could be made, a chat going back by itself), and on
	// every way message until the one at its end, which does not say it.
	// Never beside Noted.
	Moving bool `json:"moving,omitempty"`
	// Opens says the session opens in Chat (a person's launch as Chat that
	// carried no first message): it runs in its terminal until the agent's
	// own program draws its prompt, and then moves to a fresh chat by
	// itself. Sent while the opening lives; a way message without it says
	// the opening is over. Only on a terminal way.
	Opens bool `json:"opens,omitempty"`
	// OpensShown says the terminal is shown while the session still opens
	// (the agent's own program asks its own question first, or shows a
	// screen that is neither its prompt nor a question): never cleared while
	// the opening lives. Only beside Opens.
	OpensShown bool `json:"opensShown,omitempty"`
	// Fresh says the session can still take a fresh move to Chat: nothing
	// written to its terminal yet and no turn begun, of an agent and a
	// launch that could start one (session.Local's fresh fact). A page
	// keeps a pointer's moves with no button held from the program while
	// it is true. A way message without it says it no longer can. Only on
	// a terminal way, never beside Moving. Between way messages, a fresh
	// message (Fresh) says it alone.
	Fresh bool `json:"fresh,omitempty"`
}

// CtlFresh is the fresh message's type (owner -> client).
const CtlFresh = "fresh"

// FreshMsg says the session's fresh fact alone (Way.Fresh), when nothing
// else a way message says changed: its first write, a turn begun, a crew
// formed, its end. A page takes Fresh from it and nothing else; a page
// that does not know it leaves it, and keeps everything it shows. It is
// always that size: {"t":"fresh","fresh":false} at most.
type FreshMsg struct {
	T     string `json:"t"`
	Fresh bool   `json:"fresh"`
}

// Valid reports whether m is a fresh message.
func (m FreshMsg) Valid() bool { return m.T == CtlFresh }

// ValidWay reports whether w is a way a session runs: "terminal" or
// "protocol".
func ValidWay(w string) bool { return w == WayTerminal || w == WayProtocol }

// Valid reports whether m is within its bounds: its way one of the two, its
// noted move one of them or none, its protocol at most MaxWayProtocol bytes
// and its words at most MaxWayWhy, each valid UTF-8 with no control
// character, NoMessage only on a protocol way and never beside Expands,
// Moving never beside Noted, Opens and OpensShown only on a terminal way,
// OpensShown only beside Opens, and Fresh only on a terminal way and never
// beside Moving.
func (m Way) Valid() bool {
	if m.T != CtlWay || !ValidWay(m.Way) || (m.Noted != "" && !ValidWay(m.Noted)) {
		return false
	}
	if m.NoMessage && (m.Way != WayProtocol || m.Expands) {
		return false
	}
	if m.Moving && m.Noted != "" {
		return false
	}
	if (m.Opens || m.OpensShown) && m.Way != WayTerminal || m.OpensShown && !m.Opens {
		return false
	}
	if m.Fresh && (m.Way != WayTerminal || m.Moving) {
		return false
	}
	if len(m.Protocol) > MaxWayProtocol || !printable(m.Protocol) {
		return false
	}
	return len(m.Why) <= MaxWayWhy && utf8.ValidString(m.Why) && noControl(m.Why)
}

// EncodeWay builds the way message's frame (without HTML escaping, so it
// is at most MaxControl whatever its words), refusing one past its bounds.
func EncodeWay(m Way) ([]byte, error) {
	m.T = CtlWay
	if !m.Valid() {
		return nil, fmt.Errorf("proto: a way message past its bounds")
	}
	return MustControlRaw(m), nil
}

// noControl reports whether s holds no control character.
func noControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return false
		}
	}
	return true
}
