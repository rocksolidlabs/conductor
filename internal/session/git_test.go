package session

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGitBranchReadsHeadRef(t *testing.T) {
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/feat/oauth-device\n")
	if got := GitBranch(repo); got != "feat/oauth-device" {
		t.Fatalf("got %q", got)
	}
	nested := filepath.Join(repo, "internal", "api")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := GitBranch(nested); got != "feat/oauth-device" {
		t.Fatalf("nested: got %q", got)
	}
}

func TestGitBranchDetachedAndMissing(t *testing.T) {
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), "0123456789abcdef0123456789abcdef01234567\n")
	if got := GitBranch(repo); got != "" {
		t.Fatalf("detached: got %q", got)
	}
	if !InRepository(repo) {
		t.Fatal("detached: not in a repository")
	}
	none := t.TempDir()
	if got := GitBranch(none); got != "" {
		t.Fatalf("no repo: got %q", got)
	}
	if InRepository(none) || InRepository("") {
		t.Fatal("no repo: in a repository")
	}
	if got := GitBranch(""); got != "" {
		t.Fatalf("empty dir: got %q", got)
	}
}

// An empty .git folder, as a program that was stopped leaves one, is no repository:
// what is below it belongs to the one above, or to none.
func TestAnEmptyGitFolderIsNoRepository(t *testing.T) {
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	below := filepath.Join(repo, "a", "b")
	for _, dir := range []string{filepath.Join(repo, "a", ".git"), below} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := GitBranch(below); got != "main" || !InRepository(below) {
		t.Errorf("below an empty .git folder in a repository: %q, in one: %v", got, InRepository(below))
	}
	if err := os.RemoveAll(filepath.Join(repo, ".git")); err != nil {
		t.Fatal(err)
	}
	if got := GitBranch(below); got != "" || InRepository(below) {
		t.Errorf("below an empty .git folder in no repository: %q, in one: %v", got, InRepository(below))
	}
}

func TestGitBranchFollowsWorktreeGitFile(t *testing.T) {
	main := t.TempDir()
	writeFile(t, filepath.Join(main, ".git", "worktrees", "wt", "HEAD"), "ref: refs/heads/wt-branch\n")
	wt := t.TempDir()
	writeFile(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.Join(main, ".git", "worktrees", "wt")+"\n")
	if got := GitBranch(wt); got != "wt-branch" {
		t.Fatalf("worktree: got %q", got)
	}
}

func TestGitBranchTruncatesAbsurdNames(t *testing.T) {
	repo := t.TempDir()
	long := make([]byte, 1000)
	for i := range long {
		long[i] = 'b'
	}
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/"+string(long)+"\n")
	if got := GitBranch(repo); len(got) != MaxBranchLen {
		t.Fatalf("len %d, want %d", len(got), MaxBranchLen)
	}
}
