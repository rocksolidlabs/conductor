package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/dispatch"
	"github.com/rocksolidlabs/conductor/internal/tracker/github/githubtest"
)

// twoTickets is externalEnv with two projects, AAA and BBB, each with the
// ticket of an issue (octo/app#81, #82) whose two images could not be
// downloaded (pending): their ids.
func twoTickets(t *testing.T) (e *testEnv, g *ghItems, x, y string) {
	t.Helper()
	e, g = externalEnv(t)
	for _, n := range []int{81, 82} {
		g.set(n, issue(fmt.Sprintf("I_kwDOitem%d", n), fmt.Sprintf("Item %d", n), t0))
	}
	e.newDispatchProject(t, "AAA", nil)
	e.newDispatchProject(t, "BBB", nil)
	x = entityOf(t, e.importItem(t, "AAA", "https://github.com/octo/app/issues/81", opID(), http.StatusCreated, nil), "ticket")["id"].(string)
	y = entityOf(t, e.importItem(t, "BBB", "https://github.com/octo/app/issues/82", opID(), http.StatusCreated, nil), "ticket")["id"].(string)
	return e, g, x, y
}

// serveImages serves the images issue() names.
func serveImages(g *ghItems) {
	g.image("/1/a.png", []byte(pngBytes))
	g.image("/1/b.svg", []byte(svgBytes))
}

// rekeyTwice gives AAA's key to BBB (AAA becomes CCC, then BBB becomes
// AAA): AAA-1 names BBB's ticket from then on, CCC-1 AAA's. It reports a
// failure with t.Error, so a server's goroutine may call it.
func rekeyTwice(t *testing.T, e *testEnv) {
	for _, r := range [][2]string{{"AAA", "CCC"}, {"BBB", "AAA"}} {
		if status, data, _ := e.call(t, "POST", "/api/dispatch/projects/"+r[0]+"/rekey", map[string]any{"opId": opID(), "key": r[1]}); status != http.StatusOK {
			t.Errorf("the rekey of %s: %d %s", r[0], status, data)
		}
	}
}

// ticketOf is the ticket the key names now.
func ticketOf(t *testing.T, e *testEnv, key string) dispatch.TicketView {
	t.Helper()
	tv, err := e.srv.dispatch.Ticket(context.Background(), key)
	if err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	return tv
}

// pendingOf is how many images of the key's ticket are pending, and how
// many attachments it has.
func pendingOf(t *testing.T, e *testEnv, key string) (pending, attached int) {
	t.Helper()
	tv := ticketOf(t, e, key)
	for _, im := range manifestOf(tv.Ticket) {
		if im.Pending {
			pending++
		}
	}
	return pending, len(tv.Attachments)
}

// A replayed refresh completes images only for the ticket its operation
// refreshed (the first row of its changes, by the ticket's id), while the
// key names it still and it was not linked since; after two rekeys gave
// its key to another ticket, a resend reads and writes nothing of either;
// a receipt pruned does no image work; a key that names no ticket now
// downloads nothing (docs/plans/tracker-linking.md, "Sync", rule 16).
func TestARefreshReplayActsOnlyOnItsTicket(t *testing.T) {
	// first refreshes AAA-1 with a change, its images left pending
	// (images false), under op, and then serves the images.
	first := func(t *testing.T, e *testEnv, g *ghItems) string {
		t.Helper()
		g.edit(81, func(i *ghItem) { i.Title, i.Updated = "Item 81, renamed", t0.Add(time.Hour) })
		op := opID()
		if out := e.refresh(t, "AAA-1", http.StatusOK, map[string]any{"opId": op, "images": false}); out["changed"] != true {
			t.Fatalf("the first send: %v", out)
		}
		serveImages(g)
		return op
	}
	t.Run("its own ticket", func(t *testing.T) {
		e, g, _, _ := twoTickets(t)
		op := first(t, e, g)
		downloads := g.count(imageHost, "/1/")
		if out := e.refresh(t, "AAA-1", http.StatusOK, map[string]any{"opId": op}); rcOf(out)["repeat"] != true {
			t.Fatalf("the resend: %v", out)
		}
		// The PNG attached, the SVG's skip recorded (a type the store does
		// not take).
		if p, a := pendingOf(t, e, "AAA-1"); p != 0 || a != 1 || g.count(imageHost, "/1/") != downloads+2 {
			t.Fatalf("the resend's images: %d pending, %d attached, %d downloads", p, a, g.count(imageHost, "/1/")-downloads)
		}
	})
	t.Run("two rekeys reuse its key", func(t *testing.T) {
		e, g, x, y := twoTickets(t)
		op := first(t, e, g)
		rekeyTwice(t, e)
		downloads, reads := g.count(imageHost, "/1/"), g.count("api.github.com", itemsRepo+"/issues/82")
		out := e.refresh(t, "AAA-1", http.StatusOK, map[string]any{"opId": op})
		if rcOf(out)["repeat"] != true || entityOf(t, out, "ticket")["id"] != y {
			t.Fatalf("the resend: %v", out)
		}
		if g.count(imageHost, "/1/") != downloads || g.count("api.github.com", itemsRepo+"/issues/82") != reads {
			t.Fatalf("the resend asked GitHub: %d downloads, %d reads", g.count(imageHost, "/1/")-downloads, g.count("api.github.com", itemsRepo+"/issues/82")-reads)
		}
		for key, id := range map[string]string{"AAA-1": y, "CCC-1": x} {
			if p, a := pendingOf(t, e, key); p != 2 || a != 0 || ticketOf(t, e, key).ID != id {
				t.Fatalf("%s after the resend: %d pending, %d attached", key, p, a)
			}
		}
	})
	t.Run("rekeyed during its resend's wait", func(t *testing.T) {
		// The replay is looked for before the pin is judged: a finished
		// operation's resend that a rekey met during its wait is answered
		// its receipt, never ticket_changed, and does no image work.
		e, g, x, y := twoTickets(t)
		op := first(t, e, g)
		waits := heldWaits(e)
		release, ok := e.srv.external.lock(context.Background(), "ticket:"+x, 0)
		if !ok {
			t.Fatal("the lock")
		}
		downloads := g.count(imageHost, "/1/")
		resend := sending(t, e, "/api/dispatch/tickets/AAA-1/external/refresh", map[string]any{"opId": op})
		waitBehind(t, waits, "ticket:"+x, resend)
		rekeyTwice(t, e)
		release()
		got := <-resend
		if rc := rcOf(got.out); got.status != http.StatusOK || rc["repeat"] != true || rc["status"] != "done" || got.out["changed"] != true || entityOf(t, got.out, "ticket")["id"] != y {
			t.Fatalf("the resend: %d %v", got.status, got.out)
		}
		if g.count(imageHost, "/1/") != downloads {
			t.Fatalf("the resend downloaded %d images", g.count(imageHost, "/1/")-downloads)
		}
	})
	t.Run("its receipt pruned", func(t *testing.T) {
		e, g, _, _ := twoTickets(t)
		op := first(t, e, g)
		raw := openRaw(t, filepath.Join(e.srv.dispatch.Dir(), dispatch.File))
		if _, err := raw.Exec("DELETE FROM ops"); err != nil {
			t.Fatal(err)
		}
		downloads := g.count(imageHost, "/1/")
		if out := e.refresh(t, "AAA-1", http.StatusOK, map[string]any{"opId": op}); rcOf(out)["repeat"] != true {
			t.Fatalf("the resend: %v", out)
		}
		if p, _ := pendingOf(t, e, "AAA-1"); p != 2 || g.count(imageHost, "/1/") != downloads {
			t.Fatalf("a pruned receipt's resend: %d pending, %d downloads", p, g.count(imageHost, "/1/")-downloads)
		}
	})
	t.Run("a key that names no ticket", func(t *testing.T) {
		e, g, _, _ := twoTickets(t)
		op := first(t, e, g)
		e.expect(t, "POST", "/api/dispatch/projects/AAA/rekey", map[string]any{"opId": opID(), "key": "CCC"}, http.StatusOK, "")
		downloads := g.count(imageHost, "/1/")
		e.refresh(t, "AAA-1", http.StatusNotFound, map[string]any{"opId": op})
		if p, _ := pendingOf(t, e, "CCC-1"); p != 2 || g.count(imageHost, "/1/") != downloads {
			t.Fatalf("a resend under a key that names no ticket: %d pending, %d downloads", p, g.count(imageHost, "/1/")-downloads)
		}
	})
}

// An import's resend is answered with the ticket it made, under its key
// now, and completes images only while its receipt's key names that
// ticket: after two rekeys gave the key to another, it reads and writes
// nothing of either.
func TestAnImportReplayActsOnlyOnItsTicket(t *testing.T) {
	e, g := externalEnv(t)
	for _, n := range []int{81, 82} {
		g.set(n, issue(fmt.Sprintf("I_kwDOitem%d", n), fmt.Sprintf("Item %d", n), t0))
	}
	e.newDispatchProject(t, "AAA", nil)
	e.newDispatchProject(t, "BBB", nil)
	// BBB's ticket first: linked before the import, so that nothing but
	// the binding (LinkedSince asked of it says no) keeps the resend off it.
	y := entityOf(t, e.importItem(t, "BBB", "https://github.com/octo/app/issues/82", opID(), http.StatusCreated, nil), "ticket")["id"].(string)
	op := opID()
	x := entityOf(t, e.importItem(t, "AAA", "https://github.com/octo/app/issues/81", op, http.StatusCreated, nil), "ticket")["id"].(string)
	serveImages(g)
	rekeyTwice(t, e)
	downloads, reads := g.count(imageHost, "/1/"), g.count("api.github.com", itemsRepo+"/issues/82")+g.count("api.github.com", itemsRepo+"/issues/81")
	out := e.importItem(t, "AAA", "https://github.com/octo/app/issues/81", op, http.StatusOK, nil)
	if tk := entityOf(t, out, "ticket"); tk["id"] != x || tk["key"] != "CCC-1" || rcOf(out)["repeat"] != true {
		t.Fatalf("the resend's answer: %v", out)
	}
	if g.count(imageHost, "/1/") != downloads || g.count("api.github.com", itemsRepo+"/issues/82")+g.count("api.github.com", itemsRepo+"/issues/81") != reads {
		t.Fatalf("the resend asked GitHub: %d downloads", g.count(imageHost, "/1/")-downloads)
	}
	for key, id := range map[string]string{"AAA-1": y, "CCC-1": x} {
		if p, a := pendingOf(t, e, key); p != 2 || a != 0 || ticketOf(t, e, key).ID != id {
			t.Fatalf("%s after the resend: %d pending, %d attached", key, p, a)
		}
	}
}

// A rekey between an image's download and its import gives the ticket's
// key to another: the import is refused (ticket_changed), nothing is
// written to either ticket, and the pass stops, its next image never
// downloaded.
func TestARekeyBetweenADownloadAndItsImport(t *testing.T) {
	e, g, x, y := twoTickets(t)
	serveImages(g)
	var once sync.Once
	e.srv.external.beforeImport = func(string) { once.Do(func() { rekeyTwice(t, e) }) }
	downloads := g.count(imageHost, "/1/")
	op := opID()
	e.refresh(t, "AAA-1", http.StatusOK, map[string]any{"opId": op})
	e.srv.external.beforeImport = nil
	if n := g.count(imageHost, "/1/") - downloads; n != 1 {
		t.Fatalf("%d downloads: the pass went on past the refusal", n)
	}
	for key, id := range map[string]string{"AAA-1": y, "CCC-1": x} {
		if p, a := pendingOf(t, e, key); p != 2 || a != 0 || ticketOf(t, e, key).ID != id {
			t.Fatalf("%s: %d pending, %d attached", key, p, a)
		}
	}
	// The key given back to the ticket and the same refresh sent again (it
	// changed nothing, so kept no receipt: a new read): the first image's
	// refusal is its import's receipt, a repeat, skipped; the pass goes on
	// to the next.
	for _, r := range [][2]string{{"AAA", "DDD"}, {"CCC", "AAA"}} {
		e.expect(t, "POST", "/api/dispatch/projects/"+r[0]+"/rekey", map[string]any{"opId": opID(), "key": r[1]}, http.StatusOK, "")
	}
	out := e.refresh(t, "AAA-1", http.StatusOK, map[string]any{"opId": op})
	ims := imagesOf(t, out)
	if ticketOf(t, e, "AAA-1").ID != x || ims[pngID]["pending"] != true || ims[svgID]["skipped"] == nil {
		t.Fatalf("the resend after the key came back: %v", ims)
	}
}

// Every write made under a ticket's lock is for the ticket pinned: a key a
// rekey gave to another ticket after the lock is refused ticket_changed
// (a refresh, an authority move, an unlink; the read on opening reads
// nothing and names no ticket), and refused by the store inside the write
// where the rekey lands later (a link), nothing written to either ticket.
// A rekey during the lock's wait is never followed: the refresh is refused
// ticket_changed, kept under its operation (its resend gets the same
// refusal), and reads neither ticket's issue.
func TestTheLockedTicketIsTheOneWritten(t *testing.T) {
	// rekeyAt rekeys once, as the lock of the ticket with the id is taken.
	rekeyAt := func(t *testing.T, e *testEnv, id string) {
		var once sync.Once
		e.srv.external.locked = func(name string) {
			if name == "ticket:"+id {
				once.Do(func() { rekeyTwice(t, e) })
			}
		}
		t.Cleanup(func() { e.srv.external.locked = nil })
	}
	reads := func(g *ghItems) int {
		return g.count("api.github.com", itemsRepo+"/issues/81") + g.count("api.github.com", itemsRepo+"/issues/82")
	}
	for _, c := range []struct {
		name, path string
		body       map[string]any
		status     int
		code       string
	}{
		{"a refresh", "/external/refresh", map[string]any{}, http.StatusConflict, dispatch.RefusalTicketChanged},
		{"the read on opening", "/external/refresh", map[string]any{"quiet": true}, http.StatusOK, ""},
		{"an authority move", "/external/authority", map[string]any{"field": "title", "owner": "github"}, http.StatusConflict, dispatch.RefusalTicketChanged},
		{"an unlink", "/external/delete", map[string]any{}, http.StatusConflict, dispatch.RefusalTicketChanged},
	} {
		t.Run(c.name+", rekeyed after its lock", func(t *testing.T) {
			e, g, x, y := twoTickets(t)
			// Eleven minutes on, by the server's clock: the read on opening
			// finds either ticket due, so what keeps it from reading is the
			// lock's check alone.
			e.srv.external.now = func() time.Time { return time.Now().Add(11 * time.Minute) }
			rekeyAt(t, e, x)
			before := reads(g)
			body := map[string]any{"opId": opID()}
			for k, v := range c.body {
				body[k] = v
			}
			status, data, out := e.call(t, "POST", "/api/dispatch/tickets/AAA-1"+c.path, body)
			code, _ := errorCode(out).(string)
			if rc, _ := out["receipt"].(map[string]any); rc != nil && code == "" {
				code, _ = rc["refusal"].(string)
			}
			if status != c.status || code != c.code || c.code == "" && (out["skipped"] != true || out["ticket"] != nil) {
				t.Fatalf("%d %s", status, data)
			}
			if reads(g) != before {
				t.Fatalf("GitHub read %d times", reads(g)-before)
			}
			for key, id := range map[string]string{"AAA-1": y, "CCC-1": x} {
				if tv := ticketOf(t, e, key); tv.ID != id || tv.ExternalID == "" {
					t.Fatalf("%s: %+v", key, tv.Ticket)
				}
			}
		})
	}
	t.Run("a link, rekeyed before its write", func(t *testing.T) {
		e, g, x, y := twoTickets(t)
		e.expect(t, "POST", "/api/dispatch/tickets/AAA-1/external/delete", map[string]any{"opId": opID()}, http.StatusOK, "")
		gate := g.f.Hold("GET", "api.github.com", itemsRepo+"/issues/81")
		defer gate.Open()
		done := make(chan map[string]any, 1)
		go func() {
			_, _, out := e.call(t, "POST", "/api/dispatch/tickets/AAA-1/external", map[string]any{"opId": opID(), "url": "https://github.com/octo/app/issues/81"})
			done <- out
		}()
		select {
		case <-gate.Reached():
		case out := <-done:
			t.Fatalf("the link ended before its read: %v", out)
		}
		rekeyTwice(t, e)
		gate.Open()
		out := <-done
		if rcOf(out)["refusal"] != dispatch.RefusalTicketChanged {
			t.Fatalf("the link: %v", out)
		}
		if tv := ticketOf(t, e, "CCC-1"); tv.ID != x || tv.ExternalID != "" {
			t.Fatalf("the unlinked ticket: %+v", tv.Ticket)
		}
		if tv := ticketOf(t, e, "AAA-1"); tv.ID != y || tv.ExternalID != dispatch.ExternalIdentity("github", "github.com", "I_kwDOitem82") {
			t.Fatalf("the other ticket: %+v", tv.Ticket)
		}
	})
	t.Run("a refresh, rekeyed during its wait", func(t *testing.T) {
		e, g, x, y := twoTickets(t)
		waits := heldWaits(e)
		release, ok := e.srv.external.lock(context.Background(), "ticket:"+x, 0)
		if !ok {
			t.Fatal("the lock")
		}
		before := reads(g)
		body := map[string]any{"opId": opID()}
		done := make(chan reply, 1)
		// No t.Fatal off the test's goroutine: the answer is judged below.
		go func() {
			status, _, out := e.call(t, "POST", "/api/dispatch/tickets/AAA-1/external/refresh", body)
			done <- reply{status, out}
		}()
		waitLock(t, waits, "ticket:"+x)
		rekeyTwice(t, e)
		release()
		got := <-done
		if rc := rcOf(got.out); got.status != http.StatusConflict || rc["refusal"] != dispatch.RefusalTicketChanged {
			t.Fatalf("the refresh after the wait: %d %v", got.status, got.out)
		}
		// Its reply lost: the resend gets the same refusal, kept under its
		// operation, and reads nothing either.
		out := e.expect(t, "POST", "/api/dispatch/tickets/AAA-1/external/refresh", body, http.StatusConflict, "")
		if rc := rcOf(out); rc["refusal"] != dispatch.RefusalTicketChanged || rc["repeat"] != true {
			t.Fatalf("the resend: %v", out)
		}
		if reads(g) != before {
			t.Fatalf("GitHub read %d times", reads(g)-before)
		}
		for key, id := range map[string]string{"AAA-1": y, "CCC-1": x} {
			if tv := ticketOf(t, e, key); tv.ID != id || tv.ExternalID == "" {
				t.Fatalf("%s: %+v", key, tv.Ticket)
			}
		}
	})
}

// A prepare to the linked issue is pinned to the ticket its first
// judgement read: a rekey during its wait that gives its key to another
// linked ticket is refused (409 ticket_changed, kept under its
// operation: a resend gets the same refusal), never followed; and the
// store refuses the pin inside the write when the rekey lands after the
// lock, before the target is resolved.
func TestAPrepareIsPinnedToItsTicket(t *testing.T) {
	// pinEnv is pubEnv with a second project, QQQ, whose ticket is linked
	// to another issue a prepare may target.
	pinEnv := func(t *testing.T) (*testEnv, *pubGH, string) {
		e, p := pubEnv(t)
		p.g.set(13, ghItem{Node: "I_kwDOpub13", Title: "Another", Body: "It breaks too.", Updated: t0, Labels: []string{}})
		p.node("I_kwDOpub13", "Issue", "octo/app", 13, 4000001)
		e.newDispatchProject(t, "QQQ", nil)
		e.importItem(t, "QQQ", "https://github.com/octo/app/issues/13", opID(), http.StatusCreated, map[string]any{"images": false})
		return e, p, ticketOf(t, e, "PUB-1").ID
	}
	// swap gives PUB's key to QQQ: PUB-1 names QQQ's ticket from then on.
	swap := func(t *testing.T, e *testEnv) {
		for _, r := range [][2]string{{"PUB", "PUX"}, {"QQQ", "PUB"}} {
			if status, data, _ := e.call(t, "POST", "/api/dispatch/projects/"+r[0]+"/rekey", map[string]any{"opId": opID(), "key": r[1]}); status != http.StatusOK {
				t.Errorf("the rekey of %s: %d %s", r[0], status, data)
			}
		}
	}
	none := func(t *testing.T, e *testEnv) {
		t.Helper()
		for _, key := range []string{"PUB-1", "PUX-1"} {
			if page, _, err := e.srv.dispatch.Publications(t.Context(), key, "", false); err != nil || len(page) != 0 {
				t.Fatalf("%s's publications: %v %v", key, page, err)
			}
		}
	}
	t.Run("rekeyed during its wait", func(t *testing.T) {
		e, _, x := pinEnv(t)
		waits := heldWaits(e)
		release, ok := e.srv.external.lock(context.Background(), "ticket:"+x, 0)
		if !ok {
			t.Fatal("the lock")
		}
		body := map[string]any{"opId": opID(), "target": "linked", "body": "Fixed in v2."}
		reply := preparing(t, e, body)
		waitLock(t, waits, "ticket:"+x)
		swap(t, e)
		release()
		got := <-reply
		rc, _ := got.out["receipt"].(map[string]any)
		if got.status != http.StatusConflict || rc["refusal"] != dispatch.RefusalTicketChanged {
			t.Fatalf("the prepare after the wait: %d %v", got.status, got.out)
		}
		none(t, e)
		// Its reply lost: the resend gets the same refusal, kept under its
		// operation.
		status, _, out := e.call(t, "POST", "/api/dispatch/tickets/PUB-1/publications", body)
		if again, _ := out["receipt"].(map[string]any); status != http.StatusConflict || again["refusal"] != dispatch.RefusalTicketChanged || again["repeat"] != true {
			t.Fatalf("the resend: %d %v", status, out)
		}
		none(t, e)
	})
	t.Run("rekeyed before its target is resolved", func(t *testing.T) {
		e, _, _ := pinEnv(t)
		var once sync.Once
		e.srv.external.publishStep = func(_ context.Context, at, _ string) {
			if at == "resolving" {
				once.Do(func() { swap(t, e) })
			}
		}
		defer func() { e.srv.external.publishStep = nil }()
		out := e.prepare(t, "PUB-1", nil, http.StatusConflict, "")
		if rcOf(out)["refusal"] != dispatch.RefusalTicketChanged {
			t.Fatalf("the prepare: %v", out)
		}
		none(t, e)
	})
}

// twoTicketsApart is twoTickets with BBB's issue (#82) naming two images of
// its own (/2/c.png, /2/d.png), so that an attachment says whose image it
// is; every image served, all four pending until a pass downloads them.
func twoTicketsApart(t *testing.T) (e *testEnv, g *ghItems, x, y string) {
	t.Helper()
	e, g = externalEnv(t)
	g.set(81, issue("I_kwDOitem81", "Item 81", t0))
	other := issue("I_kwDOitem82", "Item 82", t0)
	other.Images = []string{"/2/c.png", "/2/d.png"}
	g.set(82, other)
	e.newDispatchProject(t, "AAA", nil)
	e.newDispatchProject(t, "BBB", nil)
	x = entityOf(t, e.importItem(t, "AAA", "https://github.com/octo/app/issues/81", opID(), http.StatusCreated, map[string]any{"images": false}), "ticket")["id"].(string)
	y = entityOf(t, e.importItem(t, "BBB", "https://github.com/octo/app/issues/82", opID(), http.StatusCreated, map[string]any{"images": false}), "ticket")["id"].(string)
	serveImages(g)
	g.image("/2/c.png", []byte(pngBytes))
	g.image("/2/d.png", []byte(pngBytes))
	return e, g, x, y
}

// attachedOf is the image ids whose attachments the ticket with the id
// holds, by its manifest.
func attachedOf(t *testing.T, e *testEnv, id string) []string {
	t.Helper()
	key, err := e.srv.dispatch.TicketKeyByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, im := range manifestOf(ticketOf(t, e, key).Ticket) {
		if im.AttachmentID != "" {
			out = append(out, im.ID)
		}
	}
	return out
}

// sending posts body to the path on another goroutine (no t.Fatal off the
// test's): the channel its answer arrives on.
func sending(t *testing.T, e *testEnv, path string, body map[string]any) chan reply {
	done := make(chan reply, 1)
	go func() {
		status, _, out := e.call(t, "POST", path, body)
		done <- reply{status, out}
	}()
	return done
}

// waitBehind waits until a request waits on the lock named name, failing
// at once when the request answers first.
func waitBehind(t *testing.T, waits <-chan string, name string, done <-chan reply) {
	t.Helper()
	deadline := time.After(testWait)
	for {
		select {
		case k := <-waits:
			if k == name {
				return
			}
		case got := <-done:
			t.Fatalf("answered before it waited on %s: %d %v", name, got.status, got.out)
		case <-deadline:
			t.Fatalf("nothing waits on %s", name)
		}
	}
}

// refusedChanged fails unless the answer is the operation's ticket_changed
// refusal (409, its receipt's), a repeat when repeat.
func refusedChanged(t *testing.T, what string, got reply, repeat bool) {
	t.Helper()
	rc := rcOf(got.out)
	if got.status != http.StatusConflict || rc["refusal"] != dispatch.RefusalTicketChanged || (rc["repeat"] == true) != repeat {
		t.Fatalf("%s: %d %v", what, got.status, got.out)
	}
}

// An unlink, and a field given to GitHub and taken for Dispatch, each
// queued behind a refresh of its ticket held at its read of GitHub, are
// pinned to the ticket their key named as they came: two rekeys during the
// wait give the key to another ticket, and each is refused ticket_changed,
// kept under its operation (its resend gets the same refusal), the other
// ticket's link and owners untouched, and its own too (GPT's round 7
// finding 1).
func TestAQueuedOperationIsPinnedToItsTicket(t *testing.T) {
	for _, c := range []struct {
		name, path string
		body       map[string]any
		dispatched bool
	}{
		{"an unlink", "/external/delete", nil, false},
		{"a field given to GitHub", "/external/authority", map[string]any{"field": "title", "owner": "github"}, true},
		{"a field taken for Dispatch", "/external/authority", map[string]any{"field": "title", "owner": "dispatch"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, g, x, _ := twoTickets(t)
			if c.dispatched {
				// Both titles Dispatch's first, so that the move is one either
				// ticket would take.
				for _, key := range []string{"AAA-1", "BBB-1"} {
					e.expect(t, "POST", "/api/dispatch/tickets/"+key+"/external/authority", map[string]any{"opId": opID(), "field": "title", "owner": "dispatch"}, http.StatusOK, "")
				}
			}
			waits := heldWaits(e)
			gate := g.f.Hold("GET", "api.github.com", itemsRepo+"/issues/81")
			defer gate.Open()
			refreshed := sending(t, e, "/api/dispatch/tickets/AAA-1/external/refresh", map[string]any{"opId": opID()})
			<-gate.Reached()
			body := map[string]any{"opId": opID()}
			for k, v := range c.body {
				body[k] = v
			}
			queued := sending(t, e, "/api/dispatch/tickets/AAA-1"+c.path, body)
			waitBehind(t, waits, "ticket:"+x, queued)
			rekeyTwice(t, e)
			before := map[string]dispatch.TicketView{"AAA-1": ticketOf(t, e, "AAA-1"), "CCC-1": ticketOf(t, e, "CCC-1")}
			gate.Open()
			<-refreshed
			refusedChanged(t, "the queued "+c.name, <-queued, false)
			refusedChanged(t, "its resend", <-sending(t, e, "/api/dispatch/tickets/AAA-1"+c.path, body), true)
			for key, was := range before {
				if tv := ticketOf(t, e, key); tv.ID != was.ID || tv.ExternalID != was.ExternalID || string(tv.Authority) != string(was.Authority) || tv.Rev != was.Rev {
					t.Fatalf("%s: %+v, was %+v", key, tv.Ticket, was.Ticket)
				}
			}
		})
	}
}

// A link queued behind its ticket's lock is pinned the same: two rekeys
// during the wait give its key to another unlinked ticket, and the link is
// refused ticket_changed, kept (its resend gets the same refusal), GitHub
// not asked and neither ticket linked.
func TestAQueuedLinkIsPinnedToItsTicket(t *testing.T) {
	e, g, x, _ := twoTickets(t)
	for _, key := range []string{"AAA-1", "BBB-1"} {
		e.expect(t, "POST", "/api/dispatch/tickets/"+key+"/external/delete", map[string]any{"opId": opID()}, http.StatusOK, "")
	}
	waits := heldWaits(e)
	release, ok := e.srv.external.lock(context.Background(), "ticket:"+x, 0)
	if !ok {
		t.Fatal("the lock")
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	before := g.count("api.github.com", itemsRepo+"/issues/81")
	body := map[string]any{"opId": opID(), "url": "https://github.com/octo/app/issues/81"}
	queued := sending(t, e, "/api/dispatch/tickets/AAA-1/external", body)
	waitBehind(t, waits, "ticket:"+x, queued)
	rekeyTwice(t, e)
	release()
	release = nil
	refusedChanged(t, "the queued link", <-queued, false)
	refusedChanged(t, "its resend", <-sending(t, e, "/api/dispatch/tickets/AAA-1/external", body), true)
	if n := g.count("api.github.com", itemsRepo+"/issues/81") - before; n != 0 {
		t.Fatalf("GitHub read %d times", n)
	}
	for _, key := range []string{"AAA-1", "CCC-1"} {
		if tv := ticketOf(t, e, key); tv.ExternalID != "" {
			t.Fatalf("%s linked: %+v", key, tv.Ticket)
		}
	}
}

// Two sends of one refresh, the first held at its read of GitHub while two
// rekeys give its key to another ticket: the second, sent after them,
// waits for the first to end and answers its refusal (ticket_changed),
// never reading or refreshing the ticket the key names now; no image goes
// to either ticket. When another send of the operation commits first (one
// on another server over the store: the test's own write), the first's
// write returns that send's receipt, which binds the operation to the
// other ticket: it is answered as a replay is, and no image goes to a
// ticket the operation does not name (GPT's round 7 finding 2).
func TestTwoSendsOfARefreshAcrossARekey(t *testing.T) {
	// start renames both issues (each ticket's refresh would write), holds
	// the read of #81, sends the first refresh of AAA-1 under op and waits
	// for it at the fake, then rekeys twice.
	start := func(t *testing.T, e *testEnv, g *ghItems, op string) (*githubtest.Gate, chan reply) {
		t.Helper()
		for _, n := range []int{81, 82} {
			g.edit(n, func(i *ghItem) { i.Title, i.Updated = i.Title+", renamed", t0.Add(time.Hour) })
		}
		gate := g.f.Hold("GET", "api.github.com", itemsRepo+"/issues/81")
		t.Cleanup(gate.Open)
		first := sending(t, e, "/api/dispatch/tickets/AAA-1/external/refresh", map[string]any{"opId": op})
		<-gate.Reached()
		rekeyTwice(t, e)
		return gate, first
	}
	// none fails unless neither ticket has an attachment, both titles as
	// imported.
	none := func(t *testing.T, e *testEnv, x, y string) {
		t.Helper()
		for id, title := range map[string]string{x: "Item 81", y: "Item 82"} {
			key, _ := e.srv.dispatch.TicketKeyByID(t.Context(), id)
			if a := attachedOf(t, e, id); len(a) != 0 || ticketOf(t, e, key).Title != title {
				t.Fatalf("%s: attached %v, titled %q", key, a, ticketOf(t, e, key).Title)
			}
		}
	}
	t.Run("the second waits for the first", func(t *testing.T) {
		e, g, x, y := twoTicketsApart(t)
		waits := heldWaits(e)
		op := opID()
		gate, first := start(t, e, g, op)
		reads := g.count("api.github.com", itemsRepo+"/issues/82")
		second := sending(t, e, "/api/dispatch/tickets/AAA-1/external/refresh", map[string]any{"opId": op})
		waitBehind(t, waits, opLockName(dispatch.Op{Actor: adminActor, ID: op}), second)
		gate.Open()
		refusedChanged(t, "the first send", <-first, false)
		refusedChanged(t, "the second send", <-second, true)
		if n := g.count("api.github.com", itemsRepo+"/issues/82") - reads; n != 0 {
			t.Fatalf("the other ticket's issue read %d times", n)
		}
		none(t, e, x, y)
	})
	t.Run("another server's send commits first", func(t *testing.T) {
		e, g, x, y := twoTicketsApart(t)
		op := opID()
		gate, first := start(t, e, g, op)
		// The other server's send: the same operation, resolved after the
		// rekeys, refreshing the ticket AAA-1 names now.
		tv := ticketOf(t, e, "AAA-1")
		sn, ok := dispatch.ParseSnapshot(string(tv.ExternalSnapshot))
		if !ok || tv.ID != y {
			t.Fatalf("AAA-1: %+v", tv.Ticket)
		}
		sn.Title, sn.UpdatedAt = "Item 82, renamed", t0.Add(time.Hour)
		rc, err := e.srv.dispatch.RefreshExternal(t.Context(), dispatch.Op{Actor: adminActor, ID: op}, "AAA-1", dispatch.ExternalRead{Snapshot: sn, Body: tv.Description})
		if err != nil || rc.Status != dispatch.StatusDone {
			t.Fatalf("the other send: %+v %v", rc, err)
		}
		gate.Open()
		got := <-first
		if rc := rcOf(got.out); got.status != http.StatusOK || rc["repeat"] != true || got.out["changed"] != true || entityOf(t, got.out, "ticket")["id"] != y {
			t.Fatalf("the first send: %d %v", got.status, got.out)
		}
		for _, id := range []string{x, y} {
			if a := attachedOf(t, e, id); len(a) != 0 {
				t.Fatalf("%s attached %v", id, a)
			}
		}
	})
}

// The reservation of an operation id lives while a send of it is alive
// here: a resend meanwhile waits for it to end, then looks for its
// receipt, and only then resolves the key. A queued unlink resent after
// two rekeys answers the first's refusal; a refresh that changed nothing,
// paused before its images, holds its resend back, which changes nothing
// of the other ticket while it is alive, and the first's images go to no
// ticket its key no longer names. A resend after the first ended with no
// receipt
// resolves the key afresh, as main does (#1327) (Claude's and GPT's
// second paper reads, F5).
func TestAResendWaitsForItsFirstSend(t *testing.T) {
	t.Run("a queued unlink", func(t *testing.T) {
		e, g, x, _ := twoTickets(t)
		waits := heldWaits(e)
		gate := g.f.Hold("GET", "api.github.com", itemsRepo+"/issues/81")
		defer gate.Open()
		refreshed := sending(t, e, "/api/dispatch/tickets/AAA-1/external/refresh", map[string]any{"opId": opID()})
		<-gate.Reached()
		body := map[string]any{"opId": opID()}
		first := sending(t, e, "/api/dispatch/tickets/AAA-1/external/delete", body)
		waitBehind(t, waits, "ticket:"+x, first)
		rekeyTwice(t, e)
		before := map[string]dispatch.TicketView{"AAA-1": ticketOf(t, e, "AAA-1"), "CCC-1": ticketOf(t, e, "CCC-1")}
		second := sending(t, e, "/api/dispatch/tickets/AAA-1/external/delete", body)
		waitBehind(t, waits, opLockName(dispatch.Op{Actor: adminActor, ID: body["opId"].(string)}), second)
		gate.Open()
		<-refreshed
		refusedChanged(t, "the first unlink", <-first, false)
		refusedChanged(t, "its resend", <-second, true)
		for key, was := range before {
			if tv := ticketOf(t, e, key); tv.ID != was.ID || tv.ExternalID != was.ExternalID || tv.Rev != was.Rev {
				t.Fatalf("%s: %+v, was %+v", key, tv.Ticket, was.Ticket)
			}
		}
	})
	t.Run("an unchanged refresh paused before its images", func(t *testing.T) {
		e, g, x, y := twoTicketsApart(t)
		waits := heldWaits(e)
		// #82 renamed: a refresh of BBB's ticket would write; #81 not.
		g.edit(82, func(i *ghItem) { i.Title, i.Updated = "Item 82, renamed", t0.Add(time.Hour) })
		paused, resume := make(chan struct{}), make(chan struct{})
		var once sync.Once
		e.srv.external.beforeImport = func(string) { once.Do(func() { close(paused); <-resume }) }
		defer once.Do(func() {})
		op := opID()
		first := sending(t, e, "/api/dispatch/tickets/AAA-1/external/refresh", map[string]any{"opId": op})
		select {
		case <-paused:
		case got := <-first:
			t.Fatalf("the first send ended before its images: %d %v", got.status, got.out)
		}
		rekeyTwice(t, e)
		reads := g.count("api.github.com", itemsRepo+"/issues/82")
		second := sending(t, e, "/api/dispatch/tickets/AAA-1/external/refresh", map[string]any{"opId": op})
		waitBehind(t, waits, opLockName(dispatch.Op{Actor: adminActor, ID: op}), second)
		// While the first is alive, the resend has read and changed nothing.
		if tv := ticketOf(t, e, "AAA-1"); tv.ID != y || tv.Title != "Item 82" || len(attachedOf(t, e, y)) != 0 || g.count("api.github.com", itemsRepo+"/issues/82") != reads {
			t.Fatalf("the other ticket while the first is alive: %+v", tv.Ticket)
		}
		close(resume)
		if got := <-first; got.status != http.StatusOK || got.out["changed"] != false || got.out["receipt"] != nil {
			t.Fatalf("the first send: %d %v", got.status, got.out)
		}
		e.srv.external.beforeImport = nil
		// The first's image went to no ticket: its import named the ticket
		// pinned, which its key no longer names (ticket_changed), and the
		// pass stopped. What the other ticket has is looked at once the
		// resend, which goes on by now, has attached its own.
		if a := attachedOf(t, e, x); len(a) != 0 {
			t.Fatalf("attached after the first send: %v", a)
		}
		// It ended with no receipt: the resend resolves the key afresh, as
		// main does (#1327), and refreshes the ticket AAA-1 names now with
		// that ticket's own images.
		got := <-second
		if got.status != http.StatusOK || entityOf(t, got.out, "ticket")["id"] != y {
			t.Fatalf("the resend: %d %v", got.status, got.out)
		}
		for _, id := range attachedOf(t, e, y) {
			if !strings.Contains(id, "/2/") {
				t.Fatalf("the other ticket attached %s", id)
			}
		}
		if a := attachedOf(t, e, x); len(a) != 0 {
			t.Fatalf("the first's ticket attached %v after the resend", a)
		}
	})
}

// A store's failure as an operation resolves its ticket's key pins
// nothing and fails the operation, nothing kept: only a key that names no
// ticket pins none. The same operation sent again resolves the key and
// runs (an unlink of the ticket it names).
func TestAPinThatCouldNotBeReadFailsTheOperation(t *testing.T) {
	e, _, x, _ := twoTickets(t)
	var once sync.Once
	e.srv.external.pinRead = func(key, id string, err error) (string, error) {
		once.Do(func() { id, err = "", errors.New("the store failed") })
		return id, err
	}
	defer func() { e.srv.external.pinRead = nil }()
	body := map[string]any{"opId": opID()}
	status, data, _ := e.call(t, "POST", "/api/dispatch/tickets/AAA-1/external/delete", body)
	if status != http.StatusInternalServerError {
		t.Fatalf("the unlink: %d %s", status, data)
	}
	if tv := ticketOf(t, e, "AAA-1"); tv.ID != x || tv.ExternalID == "" {
		t.Fatalf("AAA-1 after the failure: %+v", tv.Ticket)
	}
	out := e.expect(t, "POST", "/api/dispatch/tickets/AAA-1/external/delete", body, http.StatusOK, "")
	if rc := rcOf(out); rc["status"] != "done" || rc["repeat"] == true || ticketOf(t, e, "AAA-1").ExternalID != "" {
		t.Fatalf("the unlink sent again: %v", out)
	}
}
