package session

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// A request the agent's program passes on from a tool server
// (PermissionServer: Codex's driver alone makes one, for a request that
// passed its whole table). It names no call: it is not bound to one, the
// skill rule and the floor judge nothing of it, and nothing records it as a
// call allowed. It takes the list's place, claim, kept result, timers and
// attention as a call's request does, within a quota of its own
// (MaxServerRequests), and the operator alone answers it, by the same
// check.

// The words of a request a tool server passes on: the question's, a
// close's, and a refusal's before it is shown. None rests on what the
// server claims. One refused for the bound of requests open says
// TooManyRequestsWords, as a call's does.
const (
	// ServerAsksWords are its question's words (its attention, its kept
	// result).
	ServerAsksWords = "Allow a tool server's request?"
	// ServerTurnEndedWords close one whose turn ended unanswered.
	ServerTurnEndedWords = "The turn ended before this request was answered."
	// ServerWithdrawnWords close one the program took back.
	ServerWithdrawnWords = "Withdrawn before it was answered."
	// ServerNotShownWords refuse one Conductor cannot show whole.
	ServerNotShownWords = "Conductor cannot show its request whole; it was denied."
	// ServerNotNowWords refuse one while the chat takes none (starting,
	// restarting or moving).
	ServerNotNowWords = "The chat was not ready; this one was denied."
)

// plainServer is the plain words' kind of a request a tool server passes
// on: never one read off the tool it claims.
const plainServer = "server"

// serverRequest takes a request a tool server passes on, judged at once
// under the session's lock: the sort and its fields consistent (no call,
// no folder, no answer for the session, a server and a message), the
// session ready, not stopping, restarting or moving, its input one
// canonical object within its bound whose server, message and tool are the
// request's, and a place in the list and in the quota. Refused otherwise,
// its entry denied with why, the program told no (a Verdict that is no
// person's). Then it is the session's question.
func (e protocolEvents) serverRequest(r PermissionRequest) {
	if !e.begin() {
		return
	}
	s, p := e.s, e.p
	out := applied{event: "permission"}
	canon, clean := strictCanonical(r.Input)
	digest := inputDigest(r.Tool, r.Input)
	if clean {
		digest = digestOf(r.Tool, canon)
	}
	entry := s.permissionEntryLocked(p, "", r.Tool, r.Input, digest, "")
	entry.Ref = cutAt(r.Ref, MaxEntryRef)
	entry.Plain = plainServer
	entry.PermissionKind = PermissionKindServer
	servers := 0
	for _, o := range p.perms {
		if o.kind == PermissionServer {
			servers++
		}
	}
	why := ""
	switch {
	case r.Kind != PermissionServer || r.Call != "" || r.Cwd != "" || r.OffersSession || r.DenyStopsTurn:
		// A sort the session does not know, or one whose fields do not fit
		// it: no call's request is taken for a server's, nor the reverse.
		why = NotACallWords
	case p.stopping:
		why = EndedBeforeAnswerWords
	case !p.isReady || p.restarting || s.moveDone != nil:
		why = ServerNotNowWords
	case len(r.Input) > MaxTranscriptPart || !clean || !serverObject(canon, r):
		why = ServerNotShownWords
	case p.requests+p.inStreamLocked() >= MaxPendingPermissions || servers >= MaxServerRequests:
		why = TooManyRequestsWords
	}
	if why != "" {
		entry.State, entry.Why = PermissionDenied, why
		if why == ServerNotShownWords || why == NotACallWords {
			// Nothing of it shown: its server and message are not drawn.
			entry.Tool = ""
		} else {
			entry.Server, entry.Message = r.Server, r.Message
		}
		seq := s.addEntryLocked(entry, &out)
		// What the entry keeps is output as a refused call's is: its input
		// to the copied-output check, its summary under the entry's words.
		out.captured = append(out.captured, capturedPiece{key: "", b: r.Input}, capturedPiece{key: pieceKey(seq, "text"), b: []byte(entry.Summary), again: true})
		out.captured = append(out.captured, serverKept(seq, entry)...)
		out.replies = append(out.replies, verdictReply{d: p.driver, ref: r.Ref, v: Verdict{Message: why}})
		s.mu.Unlock()
		s.sendApplied(out)
		return
	}
	entry.Server, entry.Message = r.Server, r.Message
	entry.DenyNoMessage = r.DenyNoMessage
	// The tool as the request claims it, whole: the page's digest is of it.
	entry.Tool = r.Tool
	taken := s.takeLocked(p, entry, "", r.Ref, canon, nil, &out)
	taken.kind, taken.server = PermissionServer, r.Server
	out.captured = append(out.captured, serverKept(taken.seq, entry)...)
	s.mu.Unlock()
	s.sendApplied(out)
}

// serverKept is what the entry at seq of a request a tool server passes on
// keeps as text of its own beside its input: the server's name, its
// message and the tool it claims, captured and kept under the entry's
// words as it is and as the card draws them (keptAsShown), each on lines
// of its own (the words before them ended, the message's own line breaks
// kept, the last line ended), so that the copied-output check knows every
// string and every line the transcript holds of it and the card shows,
// whatever the input's JSON escapes and the card's marks.
func serverKept(seq uint64, e TranscriptEntry) []capturedPiece {
	var b []byte
	for _, s := range []string{e.Server, e.Message, e.Tool} {
		b = keptAsShown(b, s)
	}
	if b == nil {
		return nil
	}
	return []capturedPiece{{key: pieceKey(seq, "text"), b: b}}
}

// serverObject says canon (an input's canonical JSON) is the one object a
// request a tool server passes on is: exactly server, message, tool and,
// where the request carries them, arguments (an object), each string
// within its bound, valid UTF-8, and equal to the request's own fields.
func serverObject(canon []byte, r PermissionRequest) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(canon, &m) != nil || m == nil {
		return false
	}
	for k := range m {
		switch k {
		case "server", "message", "tool", "arguments":
		default:
			return false
		}
	}
	str := func(k string, max int, min int) (string, bool) {
		var v string
		raw, ok := m[k]
		if !ok || json.Unmarshal(raw, &v) != nil || len(v) < min || len(v) > max || !utf8.ValidString(v) {
			return "", false
		}
		return v, true
	}
	server, ok1 := str("server", MaxRequestServer, 1)
	message, ok2 := str("message", MaxRequestMessage, 0)
	tool, ok3 := str("tool", MaxRequestTool, 1)
	if !ok1 || !ok2 || !ok3 || server != r.Server || message != r.Message || tool != r.Tool || !noControlRunes(server) || !noControlRunes(tool) {
		return false
	}
	if raw, ok := m["arguments"]; ok {
		t := bytes.TrimSpace(raw)
		if len(t) == 0 || t[0] != '{' {
			return false
		}
	}
	return true
}

// permissionChoicesOf is a request's entry's choices: allow once, allow for
// the session where it offers it, deny.
func permissionChoicesOf(offersSession bool) []string {
	if offersSession {
		return []string{proto.PermissionAllowOnce, proto.PermissionAllowSession, proto.PermissionDeny}
	}
	return []string{proto.PermissionAllowOnce, proto.PermissionDeny}
}

// noControlRunes says s holds no control character.
func noControlRunes(s string) bool {
	for _, c := range s {
		if c < 0x20 || c == 0x7f || c >= 0x80 && c < 0xa0 {
			return false
		}
	}
	return true
}
