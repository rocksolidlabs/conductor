package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session"
)

// pageCopies is what the chat's copy spec (web/e2e/chat-card-copy.spec.ts)
// hands this test in the file CARD_COPY_FILE names: a card part's bytes as
// the session sent the page, and what the page's real copy and cut of it
// wrote to the clipboard, read back.
type pageCopies struct {
	Card   string   `json:"card"`
	Copies []string `json:"copies"`
}

// pagePart is a card part whole, read as a page reads it.
func pagePart(t *testing.T, l *session.Local, seq uint64) []byte {
	t.Helper()
	var out []byte
	for {
		b, total, cut, err := l.TranscriptPart(seq, session.PartCard, len(out))
		if err != nil || cut || len(b) == 0 && len(out) < total {
			t.Fatalf("the card at %d of %d: cut %v, %v", len(out), total, cut, err)
		}
		if out = append(out, b...); len(out) >= total {
			return out
		}
	}
}

// What a browser copies off a permission card is judged output from the
// card: the card's text, kept as the session keeps it (<seq>/card, its line
// feed after it), confirms each copy the page wrote. Run by the copy spec,
// the card and the copies are the browser's (CARD_COPY_FILE); alone, the
// card is one the session makes through the real admission and the copy is
// its text whole, as the page writes a selection of the card's stretch.
func TestACardCopiedOffThePageIsOutputFromTheCard(t *testing.T) {
	e, id, l, f := cardChat(t)
	path := os.Getenv("CARD_COPY_FILE")
	if path == "" {
		callAsk(t, f, "req-copied", "Bash", map[string]string{"command": "printf 'col\tval'   \necho step 1 of the shelf label amber 4417\necho done  "}, "", true)
		taken := cardRequestOf(t, l, "req-copied", session.PermissionOpen)
		part := pagePart(t, l, taken.Seq)
		judgedFrom(t, e, id, taken.Seq, session.PartCard, string(part[bytes.IndexByte(part, '\n')+1:]))
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got pageCopies
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		t.Fatal(err)
	}
	part, err := base64.StdEncoding.DecodeString(got.Card)
	nl := bytes.IndexByte(part, '\n')
	if err != nil || nl < 0 || len(got.Copies) == 0 {
		t.Fatalf("a card of %d bytes, %d copies: %v", len(part), len(got.Copies), err)
	}
	// Fed as the session hands the check a card's text.
	const seq = 1
	e.srv.transcriptPiece(id, fmt.Sprintf("%d/%s", seq, session.PartCard), append(bytes.Clone(part[nl+1:]), '\n'))
	for _, c := range got.Copies {
		judgedFrom(t, e, id, seq, session.PartCard, c)
	}
}
