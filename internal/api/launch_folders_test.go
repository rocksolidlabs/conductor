package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/config"
	"github.com/rocksolidlabs/conductor/internal/journal"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// usedIn records a session started in cwd, each a minute after the one before.
func usedIn(t *testing.T, e *testEnv, cwd string, with func(*journal.Record)) {
	t.Helper()
	page, err := e.srv.sessionRecords.List("", journal.MaxPage)
	if err != nil {
		t.Fatal(err)
	}
	r := journal.Record{ID: session.NewID(), Name: "work", Kind: string(session.KindServer), Agent: journal.Agent{ID: "cat"}, Where: "native", Cwd: cwd,
		StartedAt: time.Date(2026, 1, 2, 3, len(page.Records), 0, 0, time.UTC)}
	if with != nil {
		with(&r)
	}
	if _, err := e.srv.sessionRecords.Begin(r); err != nil {
		t.Fatal(err)
	}
}

// foldersOf reads GET /api/launch/folders as the admin.
func foldersOf(t *testing.T, e *testEnv) []launchFolder {
	t.Helper()
	req, _ := http.NewRequest("GET", e.http.URL+"/api/launch/folders", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Folders []launchFolder }
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK || out.Folders == nil {
		t.Fatalf("folders: %d %v %v", resp.StatusCode, err, out)
	}
	return out.Folders
}

func folderNames(fs []launchFolder) (names []string) {
	for _, f := range fs {
		names = append(names, f.Name)
	}
	return names
}

func TestLaunchFoldersAreTheOnesAPersonUsedLast(t *testing.T) {
	e := newTestEnv(t, nil)
	if got := foldersOf(t, e); len(got) != 0 {
		t.Fatalf("no records: %v", got)
	}
	at := func(name string) string { return mkdir(t, filepath.Join(e.root, name)) }
	for _, n := range []string{"one", "two", "three", "four", "five", "six", "seven"} {
		usedIn(t, e, at(n), nil)
	}
	headAt(t, at("seven"), "ref: refs/heads/feat/pay")
	usedIn(t, e, at("three"), nil)
	// No choice of a person's, or not one of this server's.
	usedIn(t, e, at("member"), func(r *journal.Record) { r.Crew = &journal.Crew{RunID: "x-00000001", Member: "a"} })
	usedIn(t, e, at("brakeman"), func(r *journal.Record) { r.Crew = &journal.Crew{RunID: "x-00000001", Brakeman: "b"} })
	usedIn(t, e, at("hosted"), func(r *journal.Record) { r.Kind = string(session.KindHosted) })
	usedIn(t, e, at("two/.conductor/worktrees/x/a"), nil)
	// Gone since, and never allowed.
	usedIn(t, e, at("gone"), nil)
	if err := os.Remove(filepath.Join(e.root, "gone")); err != nil {
		t.Fatal(err)
	}
	usedIn(t, e, realRoot(t, t.TempDir()), nil)
	// Another name for one that stands already.
	if err := os.Symlink(at("six"), filepath.Join(e.root, "link")); err != nil {
		t.Fatal(err)
	}
	usedIn(t, e, filepath.Join(e.root, "link"), nil)

	got := foldersOf(t, e)
	if want := []string{"six", "three", "seven", "five", "four"}; !slices.Equal(folderNames(got), want) {
		t.Fatalf("folders %v, want %v", folderNames(got), want)
	}
	if got[2].Branch != "feat/pay" || got[0].Branch != "" || got[0].Path != at("six") {
		t.Fatalf("what is said of them: %+v", got)
	}
}

// A session started through the API counts, and a folder no longer allowed
// does not.
func TestLaunchFoldersFollowTheSessionsAndTheRoots(t *testing.T) {
	outside := realRoot(t, t.TempDir())
	e := newTestEnv(t, func(c *config.Config) { c.AllowedRoots = append(c.AllowedRoots, outside) })
	launchFor(t, e, map[string]any{"agentId": "cat", "cwd": outside})
	launchFor(t, e, map[string]any{"agentId": "cat", "cwd": mkdir(t, filepath.Join(e.root, "shop"))})
	if got := folderNames(foldersOf(t, e)); !slices.Equal(got, []string{"shop", filepath.Base(outside)}) {
		t.Fatalf("folders %v", got)
	}
	left := slices.DeleteFunc(slices.Clone(e.srv.roots.list()), func(r allowedRoot) bool { real, _, _ := r.resolve(); return real == outside })
	e.srv.roots.held.Store(&left)
	if got := folderNames(foldersOf(t, e)); !slices.Equal(got, []string{"shop"}) {
		t.Fatalf("once it is not allowed: %v", got)
	}
}

// A reply with each of its texts at its bound, every byte escaped.
func TestLaunchFoldersReplyIsBounded(t *testing.T) {
	f := launchFolder{Path: strings.Repeat("\x01", 4096), Name: strings.Repeat("\x01", 255), Branch: strings.Repeat("\x01", session.MaxBranchLen)}
	b, err := json.Marshal(map[string]any{"folders": slices.Repeat([]launchFolder{f}, maxLaunchFolders)})
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > 160<<10 {
		t.Errorf("%d bytes", len(b))
	}
}

func TestLaunchFoldersDocumented(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "protocol.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "| `GET /api/launch/folders` | admin |") {
		t.Error("docs/protocol.md has no row for GET /api/launch/folders")
	}
}
