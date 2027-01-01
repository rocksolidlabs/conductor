//go:build !darwin

package crew

import (
	"os"
	"path/filepath"
	"testing"
)

// What a tree is given is summed up as the tree has it: a package's file
// written in place while it is being shared does not pass for npm's.
func TestAPackageWrittenWhileItIsSharedIsSeen(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "from")
	if err := os.MkdirAll(filepath.Join(from, "left"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(from, "left", "index.js"), "one")
	writeFile(t, filepath.Join(from, npmList), "{}")
	want, err := sharePackages(from, filepath.Join(dir, "set"))
	if err != nil {
		t.Fatal(err)
	}
	link := shareFile
	t.Cleanup(func() { shareFile = link })
	shareFile = func(from, to string) error {
		if err := os.WriteFile(from, []byte("our"), 0o644); err != nil {
			t.Fatal(err)
		}
		return link(from, to)
	}
	got, err := sharePackages(filepath.Join(dir, "set"), filepath.Join(dir, "tree"))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "tree", "left", "index.js")); string(b) != "our" || got == want {
		t.Fatalf("the tree has %q, summed up as npm's: %v", b, got == want)
	}
}
