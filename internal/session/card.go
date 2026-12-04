package session

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// The text of a chat's permission card (docs/plans/chat-or-terminal.md,
// design 11): the session makes, once per request, the text of every state
// its card can be drawn in, and the page draws that text as it is. Two
// texts, one format:
//
//   - the HEAD (makeHead), in the entry: the question's words, the tool (a
//     tool server's request: the server that asks) and the one line, for an
//     entry of any state, made first and on its own;
//   - the CARD (makeCard), a part of its own (PartCard), made only for a
//     request that is taken: the head's leaves, the uncut line of a long
//     input, "It says:" over a tool server's words, and the whole input in
//     its box, as the page draws it, member by member.
//
// Each is a header and a text. The text is the leaves' pieces in drawn
// order, one line feed between leaves. The header is a tree in drawn order,
// each node an array: a container [type, child...] (whole, member, object,
// array, item, inset), a leaf [kind, [style, bytes]...] (ask, tool, server,
// line, label, name, place, text, json, canon), each piece's style one of
// plain, mark (a hidden character's mark), spaces (the "·" of spaces at a
// line's end), break (the "⏎ " of a line drawn in one line) and code (a tool
// server's name), its length in UTF-8 bytes. A line feed inside a plain or
// code piece is a line break. Every character a person cannot see is a mark
// of its own (hiddenRune), as the session makes it: the page makes none.
//
// What the copied-output check keeps of a request, each source ending in a
// line feed: the card's text (<seq>/card), the head's text (<seq>/head), and
// every name and string of the input as received, with the tool as
// announced and the folder as received (<seq>/strings), less a string a
// leaf of the card holds whole as one plain piece, whose exact bytes the
// card's text holds on lines of their own.

// The names a request's card and its sources are kept under: the card's
// part ("<seq>/card", read as a transcript part, its text the card's source
// too), its head's text ("<seq>/head") and its strings as received
// ("<seq>/strings").
const (
	PartCard    = "card"
	PartHead    = "head"
	PartStrings = "strings"
)

// The bounds of a card.
const (
	// MaxCardBytes bounds the card part whole: its header line and its text.
	// A request whose card would pass it is not taken: refused as one whose
	// input passes the bound a card reads (TooLargeWords; a tool server's
	// ServerNotShownWords). An ordinary diff at the input's bound, its tabs
	// and line ends marked, makes a card of about 1 MiB: the bound is twice
	// that.
	MaxCardBytes = 2 << 20
	// MaxCardHead bounds a head as the entry encodes it (its JSON). The line
	// is shortened, with its cut mark, until the head fits; a head that
	// passes it with no line is not made.
	MaxCardHead = 1 << 10
	// MaxStringsBytes bounds what <seq>/strings keeps of a request, every
	// record with its line feed: past it the request is refused as one whose
	// card passes its bound.
	MaxStringsBytes = 1 << 20
)

// cardVersion is the card part's header's "v".
const cardVersion = 1

// The page's words in a card: the head of a tool server's request, the
// mark over its own words, the folder's name and an item's place.
const (
	cardServerBefore = "Tool server "
	cardServerAfter  = " asks"
	cardServerNone   = "A tool server asks"
	cardSays         = "It says:"
	cardFolder       = "folder"
)

// The card's bounds as the page draws it: a box deeper than cardDepth (a
// row's value is at 1) or of more than cardMembers members is drawn as its
// canonical line, and so is a nested string past cardString bytes.
const (
	cardDepth   = 3
	cardMembers = 100
	cardString  = 256 << 10
)

// A short input is drawn whole as its question arrives: its rows, a row
// counted by cardRowChars characters of a value, a member's name a row of its
// own, at most cardShortRows.
const (
	cardShortRows = 8
	cardRowChars  = 80
)

// CardHead is a request's head as its entry carries it: its tree (an array
// of at most three leaves: ask, tool or server, line), its text, and
// whether a piece of it is a hidden character's mark.
type CardHead struct {
	Tree   json.RawMessage `json:"tree"`
	Text   string          `json:"text"`
	Hidden bool            `json:"hidden"`
}

// cardRequest is what the makers are handed of the bound request: its tool
// as announced, its folder as received, and the bytes its input part
// keeps (a call's as received, a tool server's canonical).
type cardRequest struct {
	tool  string
	cwd   string
	input []byte
	// written, a test's seam, is handed the card's writer once the walk
	// of its tree has ended.
	written func(w *cardWriter)
}

// The makers' failures: a card or its strings past its bound, a head that
// cannot fit or whose tool the entry shows otherwise than announced, and
// any other.
var (
	errCardBound  = errors.New("session: a card past its bound")
	errHeadBound  = errors.New("session: a head past its bound")
	errToolShown  = errors.New("session: a tool the entry shows otherwise than announced")
	errCardFailed = errors.New("session: a card that cannot be made")
)

// cardInput is a request's input as the makers read it: its value as an
// ordered tree (nil for an input past MaxTranscriptPart or not one the
// session takes), and the one line the head and the card draw of it.
type cardInput struct {
	root    *jnode
	line    string
	hasLine bool
}

// The kinds of a jnode.
const (
	jString = iota
	jNumber
	jTrue
	jFalse
	jNull
	jObject
	jArray
)

// jnode is a JSON value in the order received: a string's text or a
// number's literal, an object's keys and values, an array's items.
type jnode struct {
	kind int
	str  string
	keys []string
	kids []*jnode
}

// boxLen is how many members or items n has (0 but for a box).
func (n *jnode) boxLen() int {
	if n.kind == jObject || n.kind == jArray {
		return len(n.kids)
	}
	return 0
}

// parseOrdered reads input, one JSON value strictCanonical took (keys once,
// depth at most maxInputDepth, valid UTF-8), into its ordered tree. Its
// work is bounded by the input: an input of MaxTranscriptPart bytes holds
// at most 131,073 values, each a node of fixed size and its decoded text,
// no more than the input's own bytes.
func parseOrdered(input []byte) (*jnode, error) {
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	n, err := readNode(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err == nil {
		return nil, errCardFailed
	}
	return n, nil
}

func readNode(dec *json.Decoder, depth int) (*jnode, error) {
	if depth > maxInputDepth {
		return nil, errCardFailed
	}
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch v := t.(type) {
	case json.Delim:
		n := &jnode{kind: jArray}
		if v == '{' {
			n.kind = jObject
		} else if v != '[' {
			return nil, errCardFailed
		}
		for dec.More() {
			if n.kind == jObject {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := k.(string)
				if !ok {
					return nil, errCardFailed
				}
				n.keys = append(n.keys, key)
			}
			kid, err := readNode(dec, depth+1)
			if err != nil {
				return nil, err
			}
			n.kids = append(n.kids, kid)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return n, nil
	case string:
		return &jnode{kind: jString, str: v}, nil
	case json.Number:
		return &jnode{kind: jNumber, str: string(v)}, nil
	case bool:
		if v {
			return &jnode{kind: jTrue}, nil
		}
		return &jnode{kind: jFalse}, nil
	case nil:
		return &jnode{kind: jNull}, nil
	}
	return nil, errCardFailed
}

// limitBuf is bytes written up to max: past it a write writes nothing and
// over says so.
type limitBuf struct {
	b    []byte
	max  int
	over bool
}

func (l *limitBuf) str(s string) {
	if l.over || len(l.b)+len(s) > l.max {
		l.over = true
		return
	}
	l.b = append(l.b, s...)
}

// canonTo writes n as canonical JSON (strictCanonical's form: an object's
// keys sorted by their bytes, numbers as written, a string as Go's encoder
// writes it with HTML escaping off) to l, stopping at its bound.
func canonTo(l *limitBuf, n *jnode) {
	if l.over {
		return
	}
	switch n.kind {
	case jString:
		quoteTo(l, n.str)
	case jNumber:
		l.str(n.str)
	case jTrue:
		l.str("true")
	case jFalse:
		l.str("false")
	case jNull:
		l.str("null")
	case jArray:
		l.str("[")
		for i, k := range n.kids {
			if i > 0 {
				l.str(",")
			}
			canonTo(l, k)
		}
		l.str("]")
	case jObject:
		order := make([]int, len(n.keys))
		for i := range order {
			order[i] = i
		}
		slices.SortFunc(order, func(a, b int) int { return strings.Compare(n.keys[a], n.keys[b]) })
		l.str("{")
		for i, j := range order {
			if i > 0 {
				l.str(",")
			}
			quoteTo(l, n.keys[j])
			l.str(":")
			canonTo(l, n.kids[j])
		}
		l.str("}")
	}
}

// quoteTo writes s as a JSON string as Go's encoder writes it with HTML
// escaping off: a quotation mark and a backslash escaped, a control
// character as \b, \f, \n, \r, \t or its \u00xx, U+2028 and U+2029 as
// their \u escapes.
func quoteTo(l *limitBuf, s string) {
	const hex = "0123456789abcdef"
	l.str(`"`)
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x20 && c != '"' && c != '\\' && c < utf8.RuneSelf {
			i++
			continue
		}
		if c >= utf8.RuneSelf {
			r, size := utf8.DecodeRuneInString(s[i:])
			if r != 0x2028 && r != 0x2029 {
				i += size
				continue
			}
			l.str(s[start:i])
			l.str(`\u202` + string(hex[r&0xf]))
			i += size
			start = i
			continue
		}
		l.str(s[start:i])
		switch c {
		case '"', '\\':
			l.str(`\` + string(c))
		case '\b':
			l.str(`\b`)
		case '\f':
			l.str(`\f`)
		case '\n':
			l.str(`\n`)
		case '\r':
			l.str(`\r`)
		case '\t':
			l.str(`\t`)
		default:
			l.str(`\u00` + string(hex[c>>4]) + string(hex[c&0xf]))
		}
		i++
		start = i
	}
	l.str(s[start:])
	l.str(`"`)
}

// canonLine is n's canonical JSON, at most max bytes; false past them.
func canonLine(n *jnode, max int) (string, bool) {
	l := limitBuf{max: max}
	canonTo(&l, n)
	return string(l.b), !l.over
}

// readCardInput reads a request's input for its head and its card: within
// MaxTranscriptPart and one the session takes (strictCanonical), as its
// ordered tree and its one line, read by the entry's plain words
// (lineKeys) from the FIRST of the input's own members that is a string, or
// an array of strings joined by one space, else the input's canonical line;
// none for a tool server's request, whose card draws no line. An input past
// the bound or not clean has no tree and no line.
func readCardInput(input []byte, plain string, server bool) (*cardInput, error) {
	in := &cardInput{}
	if len(input) > MaxTranscriptPart {
		return in, nil
	}
	if _, clean := strictCanonical(input); !clean {
		return in, nil
	}
	root, err := parseOrdered(input)
	if err != nil {
		return nil, err
	}
	in.root = root
	if server {
		return in, nil
	}
	if root.kind == jObject {
		for _, k := range lineKeys[plain] {
			i := slices.Index(root.keys, k)
			if i < 0 {
				continue
			}
			v := root.kids[i]
			if v.kind == jString {
				in.line, in.hasLine = v.str, true
				return in, nil
			}
			if v.kind != jArray || slices.ContainsFunc(v.kids, func(x *jnode) bool { return x.kind != jString }) {
				continue
			}
			words := make([]string, len(v.kids))
			for j, x := range v.kids {
				words[j] = x.str
			}
			in.line, in.hasLine = strings.Join(words, " "), true
			return in, nil
		}
	}
	// The input's canonical line, at most twice the input's bytes (an
	// escape is never longer than twice what it stands for).
	line, ok := canonLine(root, 2*len(input)+2)
	if !ok {
		return nil, errCardFailed
	}
	in.line, in.hasLine = line, true
	return in, nil
}

// short says the input is drawn whole as its question arrives: a tool
// server's always; a call's when its rows (every member's name, each line
// of a value by cardRowChars characters, a value that is no string by its
// canonical line) and the folder its entry names (unless the input's own
// cwd holds those very bytes) fit in cardShortRows.
func (in *cardInput) short(cwd string, server bool) bool {
	if server {
		return true
	}
	count := 0
	rows := func(text string) {
		for line := range strings.SplitSeq(text, "\n") {
			count += max(1, (utf8.RuneCountInString(line)+cardRowChars-1)/cardRowChars)
		}
	}
	// A canonical line read only as far as the bound can count.
	const enough = cardShortRows*cardRowChars*utf8.UTFMax + 1
	canonRows := func(n *jnode) {
		line, ok := canonLine(n, enough)
		if !ok {
			count = cardShortRows + 1
			return
		}
		rows(line)
	}
	said := false
	if r := in.root; r.kind == jObject {
		for i, k := range r.keys {
			if k != "" {
				count++
			}
			if v := r.kids[i]; v.kind == jString {
				rows(v.str)
				said = said || cwd != "" && k == "cwd" && v.str == cwd
			} else {
				canonRows(v)
			}
			if count > cardShortRows {
				return false
			}
		}
	} else {
		canonRows(r)
	}
	if cwd != "" && !said {
		count++
		rows(cwd)
	}
	return count <= cardShortRows
}

// cwdSaid says the input's own cwd member holds exactly the folder cwd.
func (in *cardInput) cwdSaid(cwd string) bool {
	if r := in.root; cwd != "" && r != nil && r.kind == jObject {
		if i := slices.Index(r.keys, "cwd"); i >= 0 {
			return r.kids[i].kind == jString && r.kids[i].str == cwd
		}
	}
	return false
}

// cardWriter writes a card's (or a head's) header tree and its text, each
// node, piece and byte counted against its bound before it is appended:
// past it nothing more is written (over), and neither buffer ever grows
// past the bound.
type cardWriter struct {
	hdr, txt []byte
	// room bounds the header and the text together.
	room   int
	over   bool
	hidden bool
	// depth is how deep in containers the writer is; top counts the nodes
	// at the top, leaves every leaf (a line feed goes between two).
	depth, top, leaves int
	// The piece under way: its style ("" for none) and where it begins in
	// the text; pieces counts the leaf's pieces and plain says each was
	// plain.
	style  string
	at     int
	pieces int
	plain  bool
	// held is every string a leaf holds whole as one plain piece.
	held map[string]bool
	// handed counts every byte the writer was handed, written or not.
	handed int
}

// grow says n more bytes fit in b, b's capacity grown to hold them, never
// past the bound.
func (w *cardWriter) grow(b *[]byte, n int) bool {
	w.handed += n
	if w.over || len(w.hdr)+len(w.txt)+n > w.room {
		w.over = true
		return false
	}
	if len(*b)+n > cap(*b) {
		nb := make([]byte, len(*b), min(w.room, max(2*cap(*b), len(*b)+n, 256)))
		copy(nb, *b)
		*b = nb
	}
	return true
}

func (w *cardWriter) head(s string) {
	if w.grow(&w.hdr, len(s)) {
		w.hdr = append(w.hdr, s...)
	}
}

func (w *cardWriter) text(s string) {
	if w.grow(&w.txt, len(s)) {
		w.txt = append(w.txt, s...)
	}
}

func (w *cardWriter) rune1(r rune) {
	if w.grow(&w.txt, utf8.RuneLen(r)) {
		w.txt = utf8.AppendRune(w.txt, r)
	}
}

// node begins a node of type t: one more at the top, or one more child.
func (w *cardWriter) node(t string) {
	if w.depth > 0 || w.top > 0 {
		w.head(",")
	}
	if w.depth == 0 {
		w.top++
	}
	w.head(`["` + t + `"`)
}

func (w *cardWriter) open(t string) {
	w.node(t)
	w.depth++
}

func (w *cardWriter) close() {
	w.depth--
	w.head("]")
}

// leaf begins a leaf of kind k: a line feed before its text when it is not
// the first.
func (w *cardWriter) leaf(k string) {
	w.node(k)
	if w.leaves > 0 {
		w.text("\n")
	}
	w.leaves++
	w.style, w.pieces, w.plain = "", 0, true
}

// endPiece closes the piece under way: its style and its length in the
// header.
func (w *cardWriter) endPiece() {
	if w.style == "" {
		return
	}
	w.head(`,["` + w.style + `",` + strconv.Itoa(len(w.txt)-w.at) + `]`)
	w.pieces++
	w.plain = w.plain && w.style == "plain"
	w.style = ""
}

// begin starts a piece of style st where one of it is not under way: a
// mark and a break are each a piece of their own.
func (w *cardWriter) begin(st string) {
	if w.style == st && st != "mark" && st != "break" {
		return
	}
	w.endPiece()
	w.style, w.at = st, len(w.txt)
}

func (w *cardWriter) endLeaf() {
	w.endPiece()
	w.head("]")
}

// words writes s, the page's words, as one plain piece.
func (w *cardWriter) words(s string) {
	if s == "" {
		return
	}
	w.begin("plain")
	w.text(s)
}

// marked writes s's characters as pieces: a hidden character its mark
// (hiddenMark); a line feed a line break kept in the piece (breaks) or a
// break "⏎ "; with whole (a value's), a run of spaces at a line's end the
// spaces "·" each; every other character as it is, in a piece of style st
// (plain, or code for a tool server's name).
func (w *cardWriter) marked(s, st string, whole, breaks bool) {
	spaces := 0
	spaced := func(atEnd bool) {
		if spaces == 0 {
			return
		}
		if whole && atEnd {
			w.begin("spaces")
			for ; spaces > 0 && !w.over; spaces-- {
				w.text("·")
			}
		} else {
			w.begin(st)
			for ; spaces > 0 && !w.over; spaces-- {
				w.text(" ")
			}
		}
		spaces = 0
	}
	for _, r := range s {
		switch {
		case r == '\n':
			spaced(true)
			if breaks {
				w.begin(st)
				w.text("\n")
			} else {
				w.begin("break")
				w.text("⏎ ")
			}
		case r == ' ':
			spaces++
		default:
			spaced(false)
			if hiddenRune(r) {
				w.begin("mark")
				w.text(hiddenMark(r))
				w.hidden = true
			} else {
				w.begin(st)
				w.rune1(r)
			}
		}
		if w.over {
			return
		}
	}
	spaced(true)
}

// leafString writes a leaf of kind k that draws the string s (marked), and
// notes s as held where the leaf is s whole, as one plain piece.
func (w *cardWriter) leafString(k, s string, whole, breaks bool) {
	w.leaf(k)
	w.marked(s, "plain", whole, breaks)
	w.endPiece()
	if s != "" && w.pieces == 1 && w.plain && !w.over && w.held != nil {
		w.held[s] = true
	}
	w.head("]")
}

// leafCanon writes a leaf of kind k that draws n's canonical line, marked
// as a value is; the line is read through the writer's own bound.
func (w *cardWriter) leafCanon(k string, n *jnode) {
	line, ok := canonLine(n, max(w.room-len(w.hdr)-len(w.txt), 0))
	if !ok {
		w.over = true
		return
	}
	w.leaf(k)
	w.marked(line, "plain", true, true)
	w.endLeaf()
}

// hiddenMark is the mark a hidden character r is drawn as (hiddenMarks.ts
// hiddenMark): a carriage return `\r`, a tab `\t`, any other its `\u`
// escape in capitals, four digits at least, braced past U+FFFF.
func hiddenMark(r rune) string {
	switch r {
	case '\r':
		return `\r`
	case '\t':
		return `\t`
	}
	hex := strings.ToUpper(strconv.FormatInt(int64(r), 16))
	if r > 0xffff {
		return `\u{` + hex + `}`
	}
	return `\u` + strings.Repeat("0", max(4-len(hex), 0)) + hex
}

// headLeaves writes the head's leaves: the question's words and the tool
// (a tool server's request: the server that asks, by the name its entry
// keeps), and the line when there is one.
func (w *cardWriter) headLeaves(e TranscriptEntry, line string, hasLine bool) {
	if e.PermissionKind == PermissionKindServer {
		w.leaf("server")
		if e.Server == "" {
			w.words(cardServerNone)
		} else {
			w.words(cardServerBefore)
			w.marked(e.Server, "code", false, true)
			w.words(cardServerAfter)
		}
		w.endLeaf()
		return
	}
	w.leaf("ask")
	w.words(permissionWords(e.Plain))
	w.endLeaf()
	w.leafString("tool", e.Tool, false, true)
	if hasLine && line != "" {
		w.leafString("line", line, false, false)
	}
}

// headWith is the head of e with the line given, encoded as its entry
// encodes it.
func headWith(e TranscriptEntry, line string, hasLine bool) (*CardHead, []byte) {
	w := cardWriter{room: 64 << 10}
	w.headLeaves(e, line, hasLine)
	if w.over {
		return nil, nil
	}
	h := &CardHead{Tree: json.RawMessage("[" + string(w.hdr) + "]"), Text: string(w.txt), Hidden: w.hidden}
	b, err := proto.MarshalRaw(h)
	if err != nil {
		return nil, nil
	}
	return h, b
}

// makeHead makes the head of the request r whose entry is e, the first of
// a request's texts, on its own: its tool as announced must be, byte for
// byte, the tool the entry shows (a call's, as the page is sent it;
// errToolShown otherwise), and the head fits MaxCardHead as encoded, its
// line shortened with its cut mark until it does (errHeadBound where it
// passes the bound with no line). It returns the input as read, for the
// card.
func makeHead(r cardRequest, e TranscriptEntry) (*CardHead, *cardInput, error) {
	server := e.PermissionKind == PermissionKindServer
	if !server && wireText(e.Tool) != r.tool {
		return nil, nil, errToolShown
	}
	in, err := readCardInput(r.input, e.Plain, server)
	if err != nil {
		return nil, nil, err
	}
	line, hasLine := in.line, in.hasLine
	// A line is drawn at a byte at least for each of its own: past the
	// bound it is cut before it is tried.
	cut := len(line) > MaxCardHead
	if cut {
		line = cutAt(line, MaxCardHead)
	}
	try := func(n int) (*CardHead, bool) {
		l := line
		if n < len(line) || cut {
			l = cutAt(line, n) + SummaryCutMark
		}
		h, b := headWith(e, l, hasLine)
		return h, h != nil && len(b) <= MaxCardHead
	}
	if h, ok := try(len(line)); ok {
		return h, in, nil
	}
	if hasLine {
		// The longest line that fits: a head's encoding grows with its line.
		lo, hi := 0, len(line)-1
		var best *CardHead
		for lo <= hi {
			mid := (lo + hi) / 2
			if h, ok := try(mid); ok {
				best, lo = h, mid+1
			} else {
				hi = mid - 1
			}
		}
		if best != nil {
			return best, in, nil
		}
		if h, b := headWith(e, "", false); h != nil && len(b) <= MaxCardHead {
			return h, in, nil
		}
	}
	return nil, nil, errHeadBound
}

// cardMade is what makeCard makes of a request: the card part's bytes
// (its header line, a line feed, its text), the card's text, and the
// records of <seq>/strings.
type cardMade struct {
	part    []byte
	text    []byte
	strings []byte
}

// makeCard makes the card of the request r whose entry is e and whose head
// is h (makeHead's, with the input it read): the tree the page draws, in
// its order and containment (PermissionQuestion.vue, PermissionValue.vue),
// its text, under MaxCardBytes, and the strings kept as received, under
// MaxStringsBytes (errCardBound past either).
func makeCard(r cardRequest, e TranscriptEntry, h *CardHead, in *cardInput) (cardMade, error) {
	if h == nil || in == nil || in.root == nil {
		return cardMade{}, errCardFailed
	}
	server := e.PermissionKind == PermissionKindServer
	short := in.short(e.Cwd, server)
	headJSON, err := proto.MarshalRaw(h)
	if err != nil {
		return cardMade{}, errCardFailed
	}
	prefix := `{"v":` + strconv.Itoa(cardVersion) + `,"inputSha256":` + strconv.Quote(e.InputSha256) + `,"short":` + strconv.FormatBool(short)
	envelope := len(prefix) + len(`,"hidden":false,"head":`) + len(headJSON) + len(`,"tree":[]}`) + 1
	w := cardWriter{room: MaxCardBytes - envelope, held: map[string]bool{}}
	w.headLeaves(e, in.line, in.hasLine && !server && !short)
	if server {
		w.leaf("label")
		w.words(cardSays)
		w.endLeaf()
	}
	w.open("whole")
	if e.Cwd != "" && !in.cwdSaid(e.Cwd) {
		w.open("member")
		w.leaf("label")
		w.words(cardFolder)
		w.endLeaf()
		w.leafString("text", e.Cwd, true, true)
		w.close()
	}
	root := in.root
	switch {
	case server:
		// A tool server's words, in the card's order: the tool it claims,
		// its message, its arguments (its name is in the head).
		for _, k := range []string{"tool", "message", "arguments"} {
			if i := slices.Index(root.keys, k); i >= 0 {
				w.row(k, root.kids[i])
			}
		}
	case root.kind == jObject:
		for i, k := range root.keys {
			w.row(k, root.kids[i])
		}
	default:
		// Not an object: one row with no name, its canonical line.
		w.open("member")
		w.leafCanon("canon", root)
		w.close()
	}
	w.close()
	if r.written != nil {
		r.written(&w)
	}
	if w.over {
		return cardMade{}, errCardBound
	}
	var part bytes.Buffer
	part.Grow(envelope + len(w.hdr) + len(w.txt))
	part.WriteString(prefix)
	part.WriteString(`,"hidden":` + strconv.FormatBool(w.hidden) + `,"head":`)
	part.Write(headJSON)
	part.WriteString(`,"tree":[`)
	part.Write(w.hdr)
	part.WriteString("]}\n")
	part.Write(w.txt)
	if part.Len() > MaxCardBytes {
		return cardMade{}, errCardBound
	}
	strs, ok := stringsKept(r, root, w.held)
	if !ok {
		return cardMade{}, errCardBound
	}
	return cardMade{part: part.Bytes(), text: w.txt, strings: strs}, nil
}

// row writes a member of the input itself: its name (none for an empty
// one), then its value: a string as text, a number, true, false, null or an
// empty box as its JSON, a box past cardMembers as its canonical line, any
// other box member by member.
func (w *cardWriter) row(k string, v *jnode) {
	w.open("member")
	if k != "" {
		w.leafString("name", k, false, true)
	}
	switch n := v.boxLen(); {
	case v.kind == jString:
		w.leafString("text", v.str, true, true)
	case n == 0:
		w.leafCanon("json", v)
	case n > cardMembers:
		w.leafCanon("canon", v)
	default:
		w.box(v, 1)
	}
	w.close()
}

// box writes v, an object or an array at depth (a row's value at 1): an
// object as its members (those drawn on one line first, then the boxes,
// then the text of several lines, each in the order received), each its
// name over its value; an array as its items, each its place over it.
func (w *cardWriter) box(v *jnode, depth int) {
	if v.kind == jArray {
		w.open("array")
		for i, x := range v.kids {
			w.open("item")
			w.leaf("place")
			w.words(strconv.Itoa(i+1) + " of " + strconv.Itoa(len(v.kids)))
			w.endLeaf()
			w.value(x, depth+1)
			w.close()
			if w.over {
				return
			}
		}
		w.close()
		return
	}
	w.open("object")
	for k := range 3 {
		for i, x := range v.kids {
			if drawnKind(x, depth+1) != k {
				continue
			}
			w.open("member")
			w.leafString("name", v.keys[i], false, true)
			w.value(x, depth+1)
			w.close()
			if w.over {
				return
			}
		}
	}
	w.close()
}

// value writes v inside a box, at depth: a string, and a value past a
// bound as its canonical line, in an inset of its own; a number, true,
// false, null and an empty box as its JSON; any other box member by member.
func (w *cardWriter) value(v *jnode, depth int) {
	switch n := v.boxLen(); {
	case v.kind == jString && len(v.str) > cardString:
		w.open("inset")
		w.leafCanon("canon", v)
		w.close()
	case v.kind == jString:
		w.open("inset")
		w.leafString("text", v.str, true, true)
		w.close()
	case n == 0:
		w.leafCanon("json", v)
	case n > cardMembers || depth > cardDepth:
		w.open("inset")
		w.leafCanon("canon", v)
		w.close()
	default:
		w.box(v, depth)
	}
}

// drawnKind is how v, at depth, is drawn in a box: on one line (0), as a
// box of its own (1), or as text of several lines (2).
func drawnKind(v *jnode, depth int) int {
	n := v.boxLen()
	switch {
	case v.kind == jString && len(v.str) <= cardString && strings.Contains(v.str, "\n"):
		return 2
	case n > 0 && n <= cardMembers && depth <= cardDepth:
		return 1
	}
	return 0
}

// stringsKept is the records of <seq>/strings: the tool as announced, the
// folder as received, and every name and string of the input, at any
// depth, in the order received, each with its line feed (and the end of an
// escape sequence after one holding an ESC: escEnd), but those a leaf of
// the card holds whole as one plain piece (held) and the empty ones; false
// past MaxStringsBytes.
func stringsKept(r cardRequest, root *jnode, held map[string]bool) ([]byte, bool) {
	l := limitBuf{max: MaxStringsBytes}
	add := func(s string) {
		if s == "" || held[s] {
			return
		}
		l.str(s)
		if strings.IndexByte(s, 0x1b) >= 0 {
			l.str(escEnd)
		}
		l.str("\n")
	}
	add(r.tool)
	add(r.cwd)
	var walk func(n *jnode)
	walk = func(n *jnode) {
		if l.over {
			return
		}
		switch n.kind {
		case jString:
			add(n.str)
		case jObject:
			for i, k := range n.keys {
				add(k)
				walk(n.kids[i])
			}
		case jArray:
			for _, k := range n.kids {
				walk(k)
			}
		}
	}
	walk(root)
	return l.b, !l.over
}

// headSafely is makeHead under a caught panic: a panic is a failure
// (errCardFailed), and the maker is not run again for the request. seam, a
// test's, runs inside it.
func headSafely(r cardRequest, e TranscriptEntry, seam *func(string)) (h *CardHead, in *cardInput, err error) {
	defer func() {
		if recover() != nil {
			h, in, err = nil, nil, errCardFailed
		}
	}()
	if seam != nil {
		(*seam)(PartHead)
	}
	return makeHead(r, e)
}

// cardSafely is makeCard under a caught panic, as headSafely is makeHead.
func cardSafely(r cardRequest, e TranscriptEntry, h *CardHead, in *cardInput, seam *func(string)) (c *cardMade, err error) {
	defer func() {
		if recover() != nil {
			c, err = nil, errCardFailed
		}
	}()
	if seam != nil {
		(*seam)(PartCard)
	}
	made, err := makeCard(r, e, h, in)
	if err != nil {
		return nil, err
	}
	return &made, nil
}

// cardRefusal is the words a request whose card was not made is refused
// with: past a bound TooLargeWords, else NotExactWords; a tool server's
// ServerNotShownWords.
func cardRefusal(err error, server bool) string {
	switch {
	case server:
		return ServerNotShownWords
	case errors.Is(err, errCardBound):
		return TooLargeWords
	}
	return NotExactWords
}

// headRefusal is the words a request whose head was not made is refused
// with: why, where it is refused anyway, else NotExactWords (a tool
// server's ServerNotShownWords).
func headRefusal(why string, server bool) string {
	switch {
	case why != "":
		return why
	case server:
		return ServerNotShownWords
	}
	return NotExactWords
}

// unshownEntry is the entry of a request whose head was not made, refused
// with why: its place, its sort and its digests, and nothing of what it
// asks (no tool, summary, folder, server or message). Nothing of it is kept
// for the copied-output check, and nothing is counted at the door.
func unshownEntry(e TranscriptEntry, why string) TranscriptEntry {
	return TranscriptEntry{Kind: e.Kind, Turn: e.Turn, Ref: e.Ref, Call: e.Call, Plain: e.Plain, PermissionKind: e.PermissionKind,
		InputBytes: e.InputBytes, InputSha256: e.InputSha256, Choices: e.Choices, State: PermissionDenied, Why: why}
}

// cardTexts is what a request's path made of its texts: its head, and, for
// a request taken, its card.
type cardTexts struct {
	head *CardHead
	card *cardMade
}

// digest is the card part's SHA-256, lowercase hex ("" for none).
func (t cardTexts) digest() string {
	if t.card == nil {
		return ""
	}
	sum := sha256.Sum256(t.card.part)
	return hex.EncodeToString(sum[:])
}

// pieces is what the copied-output check keeps of t under the keys of the
// entry seq, each source ending in a line feed: the head's text, the card's
// text and the strings as received.
func (t cardTexts) pieces(seq uint64) []capturedPiece {
	var out []capturedPiece
	if t.head != nil {
		out = append(out, capturedPiece{key: pieceKey(seq, PartHead), b: []byte(t.head.Text + "\n"), again: true})
	}
	if c := t.card; c != nil {
		text := make([]byte, 0, len(c.text)+1)
		out = append(out, capturedPiece{key: pieceKey(seq, PartCard), b: append(append(text, c.text...), '\n'), again: true})
		if len(c.strings) > 0 {
			out = append(out, capturedPiece{key: pieceKey(seq, PartStrings), b: c.strings, again: true})
		}
	}
	return out
}

// size is what t counts at the door (MaxShownKept): the card part's bytes,
// header and text, which the ring entry holds for the entry's life; the
// head's text and the strings, as the copied-output index is handed them.
func (t cardTexts) size() int {
	n := 0
	if t.head != nil {
		n += len(t.head.Text) + 1
	}
	if c := t.card; c != nil {
		n += len(c.part) + len(c.strings)
	}
	return n
}

// PieceKeep is how many bytes of the transcript's piece under key the
// session hands on and the copied-output index holds: a card's text
// MaxCardBytes and a request's strings MaxStringsBytes, each whole; any
// other MaxTranscriptPart.
func PieceKeep(key string) int {
	switch {
	case strings.HasSuffix(key, "/"+PartCard):
		return MaxCardBytes
	case strings.HasSuffix(key, "/"+PartStrings):
		return MaxStringsBytes
	}
	return MaxTranscriptPart
}
