package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// packed is a long text of the card-lines fixture: as it is, or its runs of
// one unit repeated as [unit, count] among pieces as they are.
type packed string

func (p *packed) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*p = packed(s)
		return nil
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(b, &parts); err != nil {
		return err
	}
	var out strings.Builder
	for _, raw := range parts {
		var piece string
		if json.Unmarshal(raw, &piece) == nil {
			out.WriteString(piece)
			continue
		}
		var run []json.RawMessage
		var unit string
		var n int
		if json.Unmarshal(raw, &run) != nil || len(run) != 2 || json.Unmarshal(run[0], &unit) != nil || json.Unmarshal(run[1], &n) != nil || n < 1 {
			return fmt.Errorf("a packed piece %s", raw)
		}
		out.WriteString(strings.Repeat(unit, n))
	}
	*p = packed(out.String())
	return nil
}

// cardCase is one generated input of the fixture and the lines a copy of
// its card yields (web/app/utils/permissionCard.test.ts).
type cardCase struct {
	Name, Kind                                 string
	Taken                                      bool
	Tool, Cwd, Server, Message, Plain, Summary string
	Input                                      packed
	Lines                                      []packed
}

// What the session keeps of the lines a permission's card yields, for the
// copied-output check: for every generated input of the fixture the page's
// test writes (each kind of request, taken and refused; every class of
// character; boxes to each of the card's bounds and past them; values that
// grow when drawn, one past a part; literals; names with marks; summaries
// cut inside their line), every line a copy of its card yields
// (permissionCard.ts copiedLines) that is at least the index's shortest
// whole line (16 bytes), folded as the index folds a value's line, is a
// whole line the index holds of one of the pieces the session keeps for
// that entry, each piece read as the index reads a source (its escapes, its
// folds, its lines), or, for a line too long to be whole in one piece,
// every run of it the index matches is in one. The session's pieces are the
// request's own path's (sessiontest.RequestKept), and the entry the page
// drew from is the session's (its plain words, summary, tool, folder and
// server). It shows nothing of runs of shorter lines.
func TestEveryLineACardCopiesIsKept(t *testing.T) {
	raw, err := os.ReadFile("testdata/card-lines.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Seed  int
		Cases []cardCase
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) < 350 {
		t.Fatalf("the fixture holds %d cases", len(fixture.Cases))
	}
	checked := 0
	var pastCard []string
	for i, c := range fixture.Cases {
		r := session.PermissionRequest{Ref: fmt.Sprintf("req-%d", i), Tool: c.Tool, Input: []byte(c.Input)}
		if c.Kind == "server" {
			r.Kind, r.Server, r.Message = session.PermissionServer, c.Server, c.Message
		} else {
			r.Kind, r.Call, r.Cwd = session.PermissionCall, fmt.Sprintf("call-%d", i), c.Cwd
		}
		k := sessiontest.RequestKept(r, c.Taken)
		if c.Taken && !slices.ContainsFunc(k.Keys, func(key string) bool { return strings.HasSuffix(key, "/"+session.PartCard) }) {
			// Its card would pass MaxCardBytes: the session refuses it, and
			// no card of it is drawn (TestACardPastItsBoundIsStoppedInsideItsLeaf).
			pastCard = append(pastCard, c.Name)
			continue
		}
		if k.Plain != c.Plain || k.Summary != c.Summary || k.Tool != c.Tool || k.Cwd != c.Cwd || k.Server != c.Server {
			t.Fatalf("%s: the page drew from an entry that is not the session's: plain %q/%q, summary %q/%q, tool %q/%q, folder %q/%q, server %q/%q",
				c.Name, k.Plain, c.Plain, k.Summary, c.Summary, k.Tool, c.Tool, k.Cwd, c.Cwd, k.Server, c.Server)
		}
		var sources []*liveSource
		lines := map[uint64][]lineAt{}
		for j, key := range k.Keys {
			if key == "" {
				// Captured under no key: no source the index keeps.
				continue
			}
			if len(k.Pieces[j]) > session.PieceKeep(key) {
				t.Fatalf("%s: the piece %s is %d bytes, past a source's bound", c.Name, key, len(k.Pieces[j]))
			}
			s := &liveSource{picked: -1}
			var out []fpHash
			for _, b := range s.plain.next(k.Pieces[j]) {
				out = s.add(b, out)
			}
			for _, f := range out {
				if f.ref.kind == fpLine {
					lines[f.h] = append(lines[f.h], lineAt{len(sources), f.ref.off, f.ref.n})
				}
			}
			sources = append(sources, s)
		}
		for _, l := range c.Lines {
			f := bytes.TrimRight(foldText([]byte(l)), " ")
			if len(f) < indexLine {
				continue
			}
			checked++
			if wholeLine(sources, lines[hashBytes(f)^lineSalt], f) || len(f) >= indexMatch && everyRun(sources, f) {
				continue
			}
			t.Errorf("%s: the line %q a copy of its card yields is not kept", c.Name, cutForError(string(l)))
		}
	}
	if checked < 1200 || len(pastCard) > 4 {
		t.Fatalf("checked %d lines; %d cases' cards past their bound: %v", checked, len(pastCard), pastCard)
	}
	t.Logf("cases whose cards pass MaxCardBytes, refused: %v", pastCard)
}

// lineAt is a line fingerprint's place: its source, its offset in the
// source's folded text and its length.
type lineAt struct {
	src int
	off int64
	n   int
}

// wholeLine says a line fingerprint of f is confirmed against its source's
// text, as the index confirms a hit.
func wholeLine(sources []*liveSource, at []lineAt, f []byte) bool {
	for _, a := range at {
		s := sources[a.src]
		if a.n == len(f) && a.off+int64(a.n) <= int64(len(s.text)) && bytes.Equal(s.text[a.off:a.off+int64(a.n)], f) {
			return true
		}
	}
	return false
}

// everyRun says every run of indexMatch bytes of f is in one source's
// folded text: walked from its start, each step as far as any source holds
// f on from where the step begins, the next step beginning a run before
// where it ended.
func everyRun(sources []*liveSource, f []byte) bool {
	for pos := 0; ; {
		best := 0
		for _, s := range sources {
			for k := 0; ; {
				j := bytes.Index(s.text[k:], f[pos:pos+indexMatch])
				if j < 0 {
					break
				}
				n := indexMatch
				for pos+n < len(f) && k+j+n < len(s.text) && f[pos+n] == s.text[k+j+n] {
					n++
				}
				best = max(best, n)
				if pos+best >= len(f) {
					return true
				}
				k += j + 1
				if k >= len(s.text) || best > indexMatch*64 {
					break
				}
			}
		}
		if best == 0 {
			return false
		}
		pos += best - indexMatch + 1
		if pos+indexMatch > len(f) {
			return true
		}
	}
}

func cutForError(s string) string {
	if len(s) > 120 {
		return s[:120] + "…"
	}
	return s
}
