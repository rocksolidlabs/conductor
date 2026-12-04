package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// cardPartOf reads the card part of the entry seq whole, a piece at a
// time, as a page reads it: never cut, every piece saying the same total.
func cardPartOf(t *testing.T, s *Local, seq uint64) []byte {
	t.Helper()
	var out []byte
	first := -1
	for {
		b, total, cut, err := s.TranscriptPart(seq, PartCard, len(out))
		if err != nil {
			t.Fatalf("the card: %v", err)
		}
		if first < 0 {
			first = total
		}
		if cut || total != first || len(b) == 0 && len(out) < total {
			t.Fatalf("a piece of %d bytes at %d, total %d (first %d), cut %v", len(b), len(out), total, first, cut)
		}
		out = append(out, b...)
		if len(out) >= total {
			return out
		}
	}
}

func sum256(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// handedFor is what the session handed the copied-output check under the
// entry seq's key k (PartHead, PartCard, PartStrings), its bytes counted.
func (k *handedLog) handedFor(seq uint64, part string) (int, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	n, ok := k.pieces[pieceKey(seq, part)]
	return n, ok
}

// inStream is a call's request in the stream, announced first: Codex's way.
func inStream(f *sessiontest.FakeProtocol, ref, call, tool, input string) {
	announce(f, call, tool, input)
	f.Permission(PermissionRequest{Ref: ref, Call: call, Tool: tool, Input: []byte(input)})
}

// A request taken carries its head, made by the session, and its card's
// digest; its card is installed once, read in pieces, its bytes the
// digest's, and a second card for it is refused; the head's, the card's and
// the strings' texts are handed to the copied-output check, each ending in
// a line feed, and counted at the door.
func TestARequestTakenCarriesItsHeadAndItsCard(t *testing.T) {
	var k handedLog
	s, f, _ := permissionSession(t, k.options(Options{}))
	// A command past what one piece of a part carries, a tab in it.
	cmd := "printf 'a\tb'" + strings.Repeat(" && echo step", 9000)
	input := string(mustJSON(t, map[string]string{"command": cmd}))
	inStream(f, "r-1", "c-1", "Bash", input)
	e := openRequest(t, s, "c-1")
	if e.Head == nil || !strings.HasPrefix(e.Head.Text, "Run a command?\nBash\nprintf 'a\\tb' && echo step") {
		t.Fatalf("the head: %+v", e.Head)
	}
	part := cardPartOf(t, s, e.Seq)
	if len(part) <= MaxTranscriptPiece || e.CardSha256 != sum256(part) {
		t.Fatalf("a card of %d bytes, its digest %s, the entry's %s", len(part), sum256(part), e.CardSha256)
	}
	s.mu.Lock()
	err := s.transcript.installCard(e.Seq, []byte("another"))
	s.mu.Unlock()
	if !errors.Is(err, errCardInstalled) {
		t.Fatalf("a second card: %v", err)
	}
	if again := cardPartOf(t, s, e.Seq); !bytes.Equal(again, part) {
		t.Fatal("the card changed")
	}
	_, text, _ := bytes.Cut(part, []byte("\n"))
	head, _ := k.handedFor(e.Seq, PartHead)
	card, _ := k.handedFor(e.Seq, PartCard)
	strs, _ := k.handedFor(e.Seq, PartStrings)
	if head != len(e.Head.Text)+1 || card != len(text)+1 || strs != len(cmd)+1 {
		t.Fatalf("handed on a head of %d, a card of %d, strings of %d", head, card, strs)
	}
	if n := shownCount(s); n != k.shownOfSeq(e.Seq) {
		t.Fatalf("counted %d, handed on %d", n, k.shownOfSeq(e.Seq))
	}
}

// An answer that names a card digest is checked against the request's
// card: another card's is refused stale, the request left open; one that
// names the right one is taken, and so is a deny that names none, held to
// the operator's connection, the request's question and its input's digest
// as any answer is.
func TestAnAnswerNamingAnotherCardIsRefused(t *testing.T) {
	s, f, _ := permissionSession(t, Options{})
	op := operator(t, s)
	inStream(f, "r-1", "c-1", "Bash", bash("ls"))
	e := openRequest(t, s, "c-1")
	a := answerOf(e, proto.PermissionAllowOnce)
	a.CardSha256 = strings.Repeat("0", 64)
	if err := s.AnswerPermission(context.Background(), op, a); !errors.Is(err, ErrStaleRequest) {
		t.Fatalf("another card's digest: %v", err)
	}
	if e := openRequest(t, s, "c-1"); e.State != PermissionOpen {
		t.Fatalf("the request: %+v", e)
	}
	a.CardSha256 = e.CardSha256
	if err := s.AnswerPermission(context.Background(), op, a); err != nil {
		t.Fatalf("the card's digest: %v", err)
	}
	if v := replyTo(t, f, "r-1"); !v.Allow {
		t.Fatalf("told %+v", v)
	}
	inStream(f, "r-2", "c-2", "Bash", bash("pwd"))
	e = openRequest(t, s, "c-2")
	// A deny that names no card is held to the rest as any answer is: the
	// operator's own connection, the request's question.
	viewer, err := s.AttachWith(AttachOptions{Role: RoleControl, Name: "Priya", Cols: 100, Rows: 30}, newChanSink(false))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Detach(viewer) })
	deny := answerOf(e, proto.PermissionDeny)
	deny.CardSha256 = ""
	if err := s.AnswerPermission(context.Background(), viewer, deny); !errors.Is(err, ErrNotAnswerer) {
		t.Fatalf("another connection's deny: %v", err)
	}
	other := deny
	other.Question = "q-another"
	if err := s.AnswerPermission(context.Background(), op, other); !errors.Is(err, ErrQuestionAnswered) {
		t.Fatalf("another question's deny: %v", err)
	}
	stale := deny
	stale.Sha256 = strings.Repeat("0", 64)
	if err := s.AnswerPermission(context.Background(), op, stale); !errors.Is(err, ErrStaleRequest) {
		t.Fatalf("another input's deny: %v", err)
	}
	if err := s.AnswerPermission(context.Background(), op, deny); err != nil {
		t.Fatalf("no card's digest: %v", err)
	}
}

// A grant names the card the page drew: Allow once and Allow for this chat
// that name no card digest are refused stale, the request left open and
// nothing told the agent; the same grant naming the card is taken.
func TestAGrantThatNamesNoCardIsRefused(t *testing.T) {
	s, f, _ := permissionSession(t, Options{})
	op := operator(t, s)
	inStream(f, "r-1", "c-1", "Bash", bash("ls"))
	e := openRequest(t, s, "c-1")
	for _, choice := range []string{proto.PermissionAllowOnce, proto.PermissionAllowSession} {
		a := answerOf(e, choice)
		a.CardSha256 = ""
		if err := s.AnswerPermission(context.Background(), op, a); !errors.Is(err, ErrStaleRequest) {
			t.Fatalf("%s naming no card: %v", choice, err)
		}
	}
	if e := openRequest(t, s, "c-1"); e.State != PermissionOpen || e.ByName != "" {
		t.Fatalf("the request: %+v", e)
	}
	if n := len(f.Replies()); n != 0 {
		t.Fatalf("the agent was told %d answers", n)
	}
	if err := s.AnswerPermission(context.Background(), op, answerOf(e, proto.PermissionAllowOnce)); err != nil {
		t.Fatalf("the grant naming its card: %v", err)
	}
	if v := replyTo(t, f, "r-1"); !v.Allow {
		t.Fatalf("told %+v", v)
	}
}

// A call whose tool the entry would show otherwise than the agent
// announced it is refused, in the stream and through the prompt tool
// alike: its entry holds the fixed words alone (no head, no tool, no
// summary), nothing of it is handed to the copied-output check or counted,
// and nothing of it can be answered.
func TestAToolTheEntryShowsOtherwiseIsRefusedWithFixedWordsAlone(t *testing.T) {
	var k handedLog
	s, f, _ := permissionSession(t, k.options(Options{}))
	unshown := func(t *testing.T, e TranscriptEntry) {
		t.Helper()
		if e.Kind != EntryPermission || e.State != PermissionDenied || e.Why != NotExactWords || e.Head != nil || e.Tool != "" || e.Summary != "" || e.Question != "" {
			t.Fatalf("the entry: %+v", e)
		}
		if n := k.shownOfSeq(e.Seq); n != 0 || shownCount(s) != 0 {
			t.Fatalf("handed on %d, counted %d", n, shownCount(s))
		}
		k.mu.Lock()
		defer k.mu.Unlock()
		for key := range k.pieces {
			if strings.HasPrefix(key, pieceKey(e.Seq, "")) {
				t.Fatalf("handed on %s", key)
			}
		}
	}
	inStream(f, "r-1", "c-1", "Bash\x01", bash("ls"))
	if v := replyTo(t, f, "r-1"); v.Allow || v.Message != NotExactWords {
		t.Fatalf("told %+v", v)
	}
	unshown(t, lastEntry(t, s))
	announce(f, "c-2", "Bash\t", bash("ls"))
	a := ask(s, "c-2", "Bash\t", bash("ls"))
	if v := a.returned(t); v.Allow || v.Message != NotExactWords {
		t.Fatalf("told %+v", v)
	}
	unshown(t, lastEntry(t, s))
	if o, _ := s.OpenPermissions(); o != 0 {
		t.Fatalf("%d open", o)
	}
}

// A tool server's tool is drawn from its input, whole, to its own bound: a
// printable tool of 101 bytes is shown on its card and can be allowed.
func TestAToolServersToolOf101BytesIsShownAndAllowed(t *testing.T) {
	s, f, _ := permissionSession(t, Options{})
	tool := strings.Repeat("t", 101)
	f.Permission(serverAsk("srv-1", "notes", "May I?", tool, `{"q":1}`))
	e := lastEntry(t, s)
	if e.State != PermissionOpen || e.CardSha256 == "" {
		t.Fatalf("the request: %+v", e)
	}
	if part := cardPartOf(t, s, e.Seq); !bytes.Contains(part, []byte("\n"+tool+"\n")) {
		t.Fatal("the card does not draw the tool")
	}
	a := answerOf(e, proto.PermissionAllowOnce)
	a.CardSha256 = e.CardSha256
	if err := s.AnswerPermission(context.Background(), operator(t, s), a); err != nil {
		t.Fatal(err)
	}
	if v := replyTo(t, f, "srv-1"); !v.Allow {
		t.Fatalf("told %+v", v)
	}
}

// A request whose card is not made (its bound passed inside a leaf, or its
// maker's panic) is refused with its head: the head handed on and counted,
// no card, no strings. One whose head is not made (its maker's panic) is
// refused with fixed words alone, nothing handed on or counted. A maker is
// run once for a request.
func TestARequestWhoseCardOrHeadIsNotMadeIsRefused(t *testing.T) {
	withHead := func(t *testing.T, s *Local, k *handedLog, why string) {
		t.Helper()
		e := lastEntry(t, s)
		if e.State != PermissionDenied || e.Why != why || e.Head == nil || e.CardSha256 != "" {
			t.Fatalf("the entry: %+v", e)
		}
		head, ok := k.handedFor(e.Seq, PartHead)
		_, card := k.handedFor(e.Seq, PartCard)
		_, strs := k.handedFor(e.Seq, PartStrings)
		if !ok || head != len(e.Head.Text)+1 || card || strs {
			t.Fatalf("handed on a head of %d (%v), a card %v, strings %v", head, ok, card, strs)
		}
		if n := shownCount(s); n != k.shownOfSeq(e.Seq) {
			t.Fatalf("counted %d, handed on %d", n, k.shownOfSeq(e.Seq))
		}
		if _, _, _, err := s.TranscriptPart(e.Seq, PartCard, 0); !errors.Is(err, ErrTranscriptGone) {
			t.Fatalf("a card read: %v", err)
		}
	}
	t.Run("past its bound", func(t *testing.T) {
		var k handedLog
		s, f, _ := permissionSession(t, k.options(Options{}))
		inStream(f, "r-1", "c-1", "Bash", string(mustJSON(t, map[string]string{"command": strings.Repeat("\t", 120000)})))
		if v := replyTo(t, f, "r-1"); v.Message != TooLargeWords {
			t.Fatalf("told %+v", v)
		}
		withHead(t, s, &k, TooLargeWords)
	})
	t.Run("its card's maker panics", func(t *testing.T) {
		var k handedLog
		s, f, _ := permissionSession(t, k.options(Options{}))
		runs := 0
		seam := func(what string) {
			if what == PartCard {
				runs++
				panic("a maker's failure")
			}
		}
		s.cardMaker.Store(&seam)
		inStream(f, "r-1", "c-1", "Bash", bash("ls"))
		if v := replyTo(t, f, "r-1"); v.Message != NotExactWords || runs != 1 {
			t.Fatalf("told %+v, the maker run %d times", v, runs)
		}
		withHead(t, s, &k, NotExactWords)
	})
	t.Run("its head's maker panics", func(t *testing.T) {
		var k handedLog
		s, f, _ := permissionSession(t, k.options(Options{}))
		seam := func(what string) {
			if what == PartHead {
				panic("a maker's failure")
			}
		}
		s.cardMaker.Store(&seam)
		inStream(f, "r-1", "c-1", "Bash", bash("ls"))
		if v := replyTo(t, f, "r-1"); v.Message != NotExactWords {
			t.Fatalf("told %+v", v)
		}
		e := lastEntry(t, s)
		if e.State != PermissionDenied || e.Head != nil || e.Tool != "" || e.Summary != "" || shownCount(s) != 0 || k.shownOfSeq(e.Seq) != 0 {
			t.Fatalf("the entry %+v, counted %d", e, shownCount(s))
		}
	})
}

// A card leaves with its entry alone: the input part let go by the parts'
// bound leaves it readable; the entry let go takes it, and every source
// under the entry's key, with it.
func TestACardLeavesWithItsEntryAlone(t *testing.T) {
	var k handedLog
	s, f, _ := permissionSession(t, k.options(Options{}))
	inStream(f, "r-1", "c-1", "Bash", bash("ls"))
	e := openRequest(t, s, "c-1")
	s.mu.Lock()
	s.transcript.dropPart(partKey{e.Seq, PartInput})
	s.mu.Unlock()
	if part := cardPartOf(t, s, e.Seq); sum256(part) != e.CardSha256 {
		t.Fatal("the card changed")
	}
	s.mu.Lock()
	i := 0
	for s.transcript.entries[i].e.Seq != e.Seq {
		i++
	}
	s.transcript.dropEntry(i)
	dropped := s.transcript.takeDropped()
	s.mu.Unlock()
	if !containsKey(dropped, strconv.FormatUint(e.Seq, 10)) {
		t.Fatalf("let go %v", dropped)
	}
	if _, _, _, err := s.TranscriptPart(e.Seq, PartCard, 0); !errors.Is(err, ErrTranscriptGone) {
		t.Fatalf("a card read: %v", err)
	}
}

// What a permission entry's frame carries at its largest: the worst head
// the session makes (1 KiB encoded, of many short pieces) beside a call's
// every field at its bound is sent whole, its card's digest with it; a tool
// server's request whose message is 2,000 control characters, and every
// one just below the length at which its frame once held its place alone,
// keeps its state, its question, its tool and both digests, its message
// let go first, then its head, before its words are cut.
func TestAPermissionEntryKeepsWhatItsPageAnswersBy(t *testing.T) {
	digest := strings.Repeat("a", 64)
	worst := worstHead(t)
	call := TranscriptEntry{Seq: 1, Mark: 1, Kind: EntryPermission, Turn: 1, Ref: strings.Repeat("r", MaxEntryRef), Call: strings.Repeat("c", MaxEntryRef),
		Tool: strings.Repeat("t", MaxEventTool), Plain: "command", Summary: strings.Repeat(`"`, MaxEntrySummary), Cwd: strings.Repeat(`"`, MaxEventPath),
		InputBytes: MaxTranscriptPart, InputSha256: digest, CardSha256: digest, Question: NewID(), Choices: permissionChoicesOf(true),
		State: PermissionOpen, Head: worst}
	var got TranscriptEntry
	if err := json.Unmarshal(entryJSON(call), &got); err != nil {
		t.Fatal(err)
	}
	a, _ := proto.MarshalRaw(worst)
	b, _ := proto.MarshalRaw(got.Head)
	if !bytes.Equal(a, b) || got.CardSha256 != digest || got.InputSha256 != digest || got.Question != call.Question {
		t.Fatalf("sent %s", entryJSON(call))
	}
	for n := 1900; n <= MaxRequestMessage; n += 10 {
		server := TranscriptEntry{Seq: 2, Mark: 2, Kind: EntryPermission, Turn: 1, Ref: strings.Repeat("r", MaxEntryRef), Tool: strings.Repeat(`"`, MaxRequestTool),
			Plain: plainServer, PermissionKind: PermissionKindServer, Server: strings.Repeat(`"`, MaxRequestServer), Message: strings.Repeat("\x01", n),
			Summary: strings.Repeat(`"`, MaxEntrySummary), InputBytes: MaxTranscriptPart, InputSha256: digest, CardSha256: digest,
			Question: NewID(), Choices: permissionChoicesOf(false), State: PermissionOpen, Head: worst}
		raw := entryJSON(server)
		if len(raw) > proto.MaxTranscriptEntry-entryEnvelope {
			t.Fatalf("a message of %d: an entry of %d bytes", n, len(raw))
		}
		got = TranscriptEntry{}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.State != PermissionOpen || got.Question != server.Question || got.InputSha256 != digest || got.CardSha256 != digest ||
			got.Tool != server.Tool || got.PermissionKind != PermissionKindServer || len(got.Choices) != 2 {
			t.Fatalf("a message of %d: sent %s", n, raw)
		}
	}
}

// worstHead is the largest head the session makes as the entry encodes it:
// 1 KiB of one-byte pieces, a letter and a zero-width space by turns.
func worstHead(t *testing.T) *CardHead {
	t.Helper()
	var worst *CardHead
	for n := 1; ; n++ {
		h, b := headWith(TranscriptEntry{Kind: EntryPermission, Plain: "command", Tool: "Bash"}, strings.Repeat("a\u200b", n), true)
		if h == nil || len(b) > MaxCardHead {
			break
		}
		worst = h
	}
	if b, _ := proto.MarshalRaw(worst); len(b) < MaxCardHead-64 {
		t.Fatalf("the worst head is %d bytes", len(b))
	}
	return worst
}

// An entry that names no card keeps its head on the wire, the only place
// its words are drawn: a call's and a tool server's refusal, their place,
// state, question, tool, server and head at their largest and a message
// of every length to its bound, have the message let go and their words
// cut, and what is left fits with the head whole.
func TestAnEntryWithNoCardKeepsItsHead(t *testing.T) {
	digest := strings.Repeat("a", 64)
	worst := worstHead(t)
	want, _ := proto.MarshalRaw(worst)
	refused := TranscriptEntry{Seq: 1, Mark: 1, Rev: 3, Kind: EntryPermission, Turn: 1, Ref: strings.Repeat(`"`, MaxEntryRef), Call: strings.Repeat(`"`, MaxEntryRef),
		Tool: strings.Repeat(`"`, MaxRequestTool), Plain: "command", Summary: strings.Repeat(`"`, MaxEntrySummary), Cwd: strings.Repeat(`"`, MaxEventPath),
		Why: strings.Repeat(`"`, MaxEntrySummary), InputBytes: MaxTranscriptPart, InputSha256: digest, Question: NewID(), Choices: permissionChoicesOf(true),
		State: PermissionDenied, Head: worst}
	server := refused
	server.Call, server.Plain, server.PermissionKind, server.Server = "", plainServer, PermissionKindServer, strings.Repeat(`"`, MaxRequestServer)
	for _, e := range []TranscriptEntry{refused, server} {
		for n := 0; n <= MaxRequestMessage; n += 10 {
			if e.PermissionKind == PermissionKindServer {
				e.Message = strings.Repeat("\x01", n)
			}
			raw := entryJSON(e)
			if len(raw) > proto.MaxTranscriptEntry-entryEnvelope {
				t.Fatalf("a message of %d: an entry of %d bytes", n, len(raw))
			}
			var got TranscriptEntry
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			b, _ := proto.MarshalRaw(got.Head)
			if !bytes.Equal(b, want) || got.State != e.State || got.Question != e.Question || got.Tool != e.Tool || got.Server != e.Server ||
				got.InputSha256 != digest || got.CardSha256 != "" || len(got.Choices) != len(e.Choices) {
				t.Fatalf("a %q request, a message of %d: sent %s", e.PermissionKind, n, raw)
			}
		}
	}
}

// feedLog is the copied-output check as the session's callbacks make it,
// in the order they are called: each piece appended to its source, and a
// key let go taking every source under it, as internal/api's
// transcriptDropped does.
type feedLog struct {
	mu   sync.Mutex
	live map[string][]byte
	ops  []string
}

func (k *feedLog) options(o Options) Options {
	k.live = map[string][]byte{}
	o.OnTranscriptPiece = func(_, key string, b []byte) {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.live[key] = append(k.live[key], b...)
		k.ops = append(k.ops, "fed "+key)
	}
	o.OnTranscriptDropped = func(_ string, keys []string) {
		k.mu.Lock()
		defer k.mu.Unlock()
		for _, d := range keys {
			for key := range k.live {
				if key == d || strings.HasPrefix(key, d+"/") {
					delete(k.live, key)
				}
			}
			k.ops = append(k.ops, "dropped "+d)
		}
	}
	return o
}

// source is what the check holds under key.
func (k *feedLog) source(key string) ([]byte, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	b, ok := k.live[key]
	return bytes.Clone(b), ok
}

// A tool server's request refused with its head and no card (four held
// open, the quota full), with the longest name, a tool of 100 bytes and a
// message of 2,000 control characters, an entry past the wire's bound as
// it is, is sent with its head and its words of why, whole (the message
// goes first); what the copied-output check holds for the head is the
// head's text the page draws.
func TestARefusalWithNoCardIsSentWithItsHead(t *testing.T) {
	var k feedLog
	s, f, _ := permissionSession(t, k.options(Options{}))
	for i := range MaxServerRequests {
		f.Permission(serverAsk("srv-"+strconv.Itoa(i), "notes", "May I?", "search", `{"q":1}`))
	}
	if o, _ := s.OpenPermissions(); o != MaxServerRequests {
		t.Fatalf("%d open", o)
	}
	f.Permission(serverAsk("srv-x", strings.Repeat("s", MaxRequestServer), strings.Repeat("\x01", MaxRequestMessage), strings.Repeat("t", MaxEventTool), ""))
	if v := replyTo(t, f, "srv-x"); v.Allow || v.Message != TooManyRequestsWords {
		t.Fatalf("told %+v", v)
	}
	e := lastEntry(t, s)
	if e.State != PermissionDenied || e.Head == nil || e.CardSha256 != "" || e.Why == "" {
		t.Fatalf("the entry: %+v", e)
	}
	if whole, _ := proto.MarshalRaw(wireEntry(e)); len(whole) <= proto.MaxTranscriptEntry-entryEnvelope {
		t.Fatalf("an entry of %d bytes fits the wire as it is", len(whole))
	}
	var got TranscriptEntry
	if err := json.Unmarshal(entryJSON(e), &got); err != nil {
		t.Fatal(err)
	}
	a, _ := proto.MarshalRaw(e.Head)
	b, _ := proto.MarshalRaw(got.Head)
	if got.Head == nil || !bytes.Equal(a, b) || got.State != PermissionDenied || got.Question != e.Question || got.Why != wireText(e.Why) {
		t.Fatalf("sent %s", entryJSON(e))
	}
	if fed, ok := k.source(pieceKey(e.Seq, PartHead)); !ok || string(fed) != got.Head.Text+"\n" {
		t.Fatalf("the check holds %q for a head drawn %q", fed, got.Head.Text)
	}
}

// under is every source the check holds under the entry seq.
func (k *feedLog) under(seq uint64) []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	var keys []string
	for key := range k.live {
		if strings.HasPrefix(key, pieceKey(seq, "")) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// at is where op first stands in the order of the calls, -1 when nowhere.
func (k *feedLog) at(op string) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Index(k.ops, op)
}

// A request's pieces reach the copied-output check only while the
// transcript keeps its entry, and handing them on never interleaves with
// letting keys go. A request to the prompt tool is held after its entry
// is published and before its pieces are handed on (beforePieces): its
// entry closed, let go and its key handed on by the events after, its
// pieces are not handed on once it goes on. Its entry closed and still
// kept when it goes on, they are handed on, and go with the entry after.
func TestARequestsPiecesReachTheCheckOnlyWhileItsEntryIsKept(t *testing.T) {
	for _, letGo := range []bool{true, false} {
		t.Run(map[bool]string{true: "its entry let go while it is held", false: "its entry kept while it is held"}[letGo], func(t *testing.T) {
			var k feedLog
			s, f, _ := permissionSession(t, k.options(Options{}))
			arrived, release := make(chan struct{}), make(chan struct{})
			var held, released sync.Once
			hold := func(event string) {
				if event == "permission" {
					held.Do(func() { close(arrived); <-release })
				}
			}
			s.beforePieces.Store(&hold)
			let := func() { released.Do(func() { close(release) }) }
			t.Cleanup(let)
			// A string drawn with a mark: kept in the request's strings too.
			input := `{"command":"ls","description":"two\tparts"}`
			announce(f, "c-1", "Bash", input)
			a := ask(s, "c-1", "Bash", input)
			select {
			case <-arrived:
			case <-time.After(30 * time.Second):
				t.Fatal("the request never reached the hand-over of its pieces")
			}
			e := openRequest(t, s, "c-1")
			seq := strconv.FormatUint(e.Seq, 10)
			// The call's result closes the request.
			f.ToolEnded("c-1", ToolResult{Status: ToolOK})
			evict := func() {
				for i := range MaxTranscriptEntries {
					f.Text("x-"+strconv.Itoa(i), "x", true)
				}
				if k.at("dropped "+seq) < 0 {
					t.Fatalf("the entry's key was not handed on: %v", k.under(e.Seq))
				}
			}
			if letGo {
				evict()
			}
			let()
			if v := a.returned(t); v.Allow {
				t.Fatalf("told %+v", v)
			}
			if letGo {
				if got := k.under(e.Seq); len(got) != 0 {
					t.Fatalf("the check holds %v of an entry let go", got)
				}
				return
			}
			for _, part := range []string{PartHead, PartCard, PartStrings} {
				if _, ok := k.source(pieceKey(e.Seq, part)); !ok {
					t.Fatalf("no %s handed on: %v", part, k.under(e.Seq))
				}
			}
			evict()
			if got := k.under(e.Seq); len(got) != 0 {
				t.Fatalf("the check holds %v of an entry let go", got)
			}
			if fed, gone := k.at("fed "+pieceKey(e.Seq, PartHead)), k.at("dropped "+seq); fed < 0 || fed > gone {
				t.Fatalf("handed on at %d, let go at %d", fed, gone)
			}
		})
	}
}

// A session that is removed hands the copied-output check nothing after:
// a request held after its entry is published and before its pieces are
// handed on (beforePieces) across the session's removal (StopPieces) hands
// on no piece once it goes on, and an entry let go after it hands on no
// key.
func TestARemovedSessionHandsTheCheckNothing(t *testing.T) {
	var k feedLog
	s, f, _ := permissionSession(t, k.options(Options{}))
	arrived, release := make(chan struct{}), make(chan struct{})
	var held, released sync.Once
	hold := func(event string) {
		if event == "permission" {
			held.Do(func() { close(arrived); <-release })
		}
	}
	s.beforePieces.Store(&hold)
	let := func() { released.Do(func() { close(release) }) }
	t.Cleanup(let)
	input := `{"command":"ls","description":"two\tparts"}`
	announce(f, "c-1", "Bash", input)
	a := ask(s, "c-1", "Bash", input)
	select {
	case <-arrived:
	case <-time.After(30 * time.Second):
		t.Fatal("the request never reached the hand-over of its pieces")
	}
	e := openRequest(t, s, "c-1")
	s.StopPieces()
	k.mu.Lock()
	before := len(k.ops)
	k.mu.Unlock()
	let()
	f.ToolEnded("c-1", ToolResult{Status: ToolOK})
	if v := a.returned(t); v.Allow {
		t.Fatalf("told %+v", v)
	}
	for i := range MaxTranscriptEntries {
		f.Text("x-"+strconv.Itoa(i), "x", true)
	}
	s.mu.Lock()
	kept := s.transcript.find(e.Seq) != nil
	s.mu.Unlock()
	if kept {
		t.Fatal("the entry is still kept")
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if after := k.ops[before:]; len(after) != 0 {
		t.Fatalf("handed on after the removal: %d, the last %v", len(after), after[max(len(after)-4, 0):])
	}
}

// A hand-over of pieces holds every other: a request held inside it, once
// it has looked at what the transcript keeps (inPieces), keeps a second
// send (the call's result, then the texts that let its entry go) from
// letting the entry's key go until it has handed its pieces on; the
// order the check is told is the feed, then the key let go, and nothing
// of the entry is held after.
func TestAHandOverOfPiecesHoldsEveryOther(t *testing.T) {
	var k feedLog
	s, f, _ := permissionSession(t, k.options(Options{}))
	arrived, release := make(chan struct{}), make(chan struct{})
	waiting := make(chan struct{})
	var held, released, waited sync.Once
	hold := func(event string) {
		if event == "permission" {
			held.Do(func() { close(arrived); <-release })
		}
	}
	wait := func() { waited.Do(func() { close(waiting) }) }
	s.inPieces.Store(&hold)
	s.piecesWait.Store(&wait)
	let := func() { released.Do(func() { close(release) }) }
	t.Cleanup(let)
	input := `{"command":"ls","description":"two\tparts"}`
	announce(f, "c-1", "Bash", input)
	a := ask(s, "c-1", "Bash", input)
	select {
	case <-arrived:
	case <-time.After(30 * time.Second):
		t.Fatal("the request never reached the hand-over of its pieces")
	}
	e := openRequest(t, s, "c-1")
	seq := strconv.FormatUint(e.Seq, 10)
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.ToolEnded("c-1", ToolResult{Status: ToolOK})
		for i := range MaxTranscriptEntries {
			f.Text("x-"+strconv.Itoa(i), "x", true)
		}
	}()
	// The second send waits for the hand-over held, or, were nothing to
	// hold it, has let the entry go and ended.
	select {
	case <-waiting:
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the second send neither waited nor ended")
	}
	if got := k.at("dropped " + seq); got >= 0 {
		t.Fatalf("the entry's key was let go while its pieces were held, at %d", got)
	}
	let()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the second send never ended")
	}
	if v := a.returned(t); v.Allow {
		t.Fatalf("told %+v", v)
	}
	fed, gone := k.at("fed "+pieceKey(e.Seq, PartHead)), k.at("dropped "+seq)
	if fed < 0 || gone < 0 || fed > gone {
		t.Fatalf("handed on at %d, let go at %d", fed, gone)
	}
	if got := k.under(e.Seq); len(got) != 0 {
		t.Fatalf("the check holds %v of an entry let go", got)
	}
}

// keptPart is the part name of the entry seq as the transcript keeps it,
// whole, read past the reads a viewer is served: its bytes, its size as
// received, and whether it is kept.
func keptPart(s *Local, seq uint64, name string) ([]byte, int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.transcript.parts[partKey{seq, name}]
	if p == nil {
		return nil, 0, false
	}
	return bytes.Clone(p.data), p.total, true
}

// A permission entry's input is drawn from its card, and a read of it is
// answered as a part the transcript no longer keeps, though its bytes are
// kept; the same call's tool step serves its input as before.
func TestAPermissionEntrysInputIsReadFromItsCardAlone(t *testing.T) {
	s, f, _ := permissionSession(t, Options{})
	input := bash("ls -la")
	announce(f, "c-1", "Bash", input)
	ask(s, "c-1", "Bash", input)
	e := openRequest(t, s, "c-1")
	if _, _, _, err := s.TranscriptPart(e.Seq, PartInput, 0); !errors.Is(err, ErrTranscriptGone) {
		t.Fatalf("the request's input read: %v", err)
	}
	if b, _, ok := keptPart(s, e.Seq, PartInput); !ok || string(b) != input {
		t.Fatalf("the request's input kept: %q, %v", b, ok)
	}
	if part := cardPartOf(t, s, e.Seq); sum256(part) != e.CardSha256 {
		t.Fatal("the card is not the entry's")
	}
	entries, err := s.Transcript(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(entries, func(x TranscriptEntry) bool { return x.Kind == EntryTool && x.Ref == "c-1" })
	if i < 0 {
		t.Fatalf("no tool step in %+v", entries)
	}
	if b, total, cut, err := s.TranscriptPart(entries[i].Seq, PartInput, 0); err != nil || string(b) != input || total != len(input) || cut {
		t.Fatalf("the tool step's input: %q of %d, cut %v: %v", b, total, cut, err)
	}
}
