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
	entry := serverEntry(r, digest)
	entry.Turn = p.turns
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
	var shown [][]byte
	if why == "" {
		// What its card draws, kept as drawn, built under its bound before
		// the entry is published: past it the request is not shown.
		var fits bool
		if shown, fits = shownOf(serverTaken(entry, r), canon); !fits {
			why = ServerNotShownWords
		}
	}
	// Its head, then, for a request to be taken, its card: a request whose
	// head is not made is refused with fixed words alone, one whose card is
	// not made with the head of its refusal.
	judged := entry
	final, req := serverTaken(entry, r), cardRequest{tool: r.Tool, input: canon}
	if why != "" {
		final, req = serverRefused(entry, r, why), cardRequest{tool: r.Tool, input: r.Input}
	}
	head, in, err := headSafely(req, final, s.cardMaker.Load())
	var texts cardTexts
	if err == nil {
		texts.head = head
		if why == "" {
			if texts.card, err = cardSafely(req, final, head, in, s.cardMaker.Load()); err != nil {
				why = ServerNotShownWords
				final = serverRefused(judged, r, why)
				head, _, err = headSafely(cardRequest{tool: r.Tool, input: r.Input}, final, s.cardMaker.Load())
				texts.head = head
			}
		}
	}
	if err != nil {
		why = headRefusal(why, true)
		s.addEntryLocked(unshownEntry(final, why), &out)
		out.replies = append(out.replies, verdictReply{d: p.driver, ref: r.Ref, v: Verdict{Message: why}})
		s.mu.Unlock()
		s.sendApplied(out)
		return
	}
	entry = final
	entry.Head = head
	if why != "" {
		shown, _ = shownOf(entry, nil)
	}
	// The budget's door, before anything of it is kept, taken or refused.
	if !s.shownFitsLocked(shown, texts) {
		s.notShownLocked(p, &out)
		out.replies = append(out.replies, verdictReply{d: p.driver, ref: r.Ref, v: Verdict{Message: ShownFullWords}})
		s.mu.Unlock()
		s.sendApplied(out)
		return
	}
	if why != "" {
		seq := s.addEntryLocked(entry, &out)
		// What the entry keeps is output as a refused call's is: its input
		// to the copied-output check, its summary under the entry's words,
		// its card's words as they are and as drawn.
		s.keepRequestLocked(seq, entry, r.Input, false, shown, texts, &out)
		out.replies = append(out.replies, verdictReply{d: p.driver, ref: r.Ref, v: Verdict{Message: why}})
		s.mu.Unlock()
		s.sendApplied(out)
		return
	}
	taken := s.takeLocked(p, entry, "", r.Ref, canon, shown, texts, nil, &out)
	taken.kind, taken.server = PermissionServer, r.Server
	s.mu.Unlock()
	s.sendApplied(out)
}

// serverEntry is the entry of a request a tool server passes on before it
// is judged: a request's, with the server's plain words and kind.
func serverEntry(r PermissionRequest, digest string) TranscriptEntry {
	e := requestEntry("", r.Tool, r.Input, digest, "")
	e.Ref = cutAt(r.Ref, MaxEntryRef)
	e.Plain = plainServer
	e.PermissionKind = PermissionKindServer
	return e
}

// serverRefused is e refused with why: its server and message kept, or,
// where it is not shown (its input not one the card reads, or past the
// bound a card reads), neither, nor its tool.
func serverRefused(e TranscriptEntry, r PermissionRequest, why string) TranscriptEntry {
	e.State, e.Why = PermissionDenied, why
	if why == ServerNotShownWords || why == NotACallWords || len(r.Input) > MaxTranscriptPart || len(r.Server)+len(r.Message) > MaxTranscriptPart {
		e.Tool = ""
	} else {
		e.Server, e.Message = r.Server, r.Message
	}
	return e
}

// serverTaken is e taken: its server and message, and the tool as the
// request claims it, whole (the page's digest is of it).
func serverTaken(e TranscriptEntry, r PermissionRequest) TranscriptEntry {
	e.Server, e.Message = r.Server, r.Message
	e.DenyNoMessage = r.DenyNoMessage
	e.Tool = r.Tool
	return e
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
