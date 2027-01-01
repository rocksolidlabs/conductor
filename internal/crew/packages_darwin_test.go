package crew

import (
	"os"
	"path/filepath"
	"testing"
)

// On macOS a shared package file is each tree's own: what is written into one
// in place reaches no other.
func TestASharedPackageFileIsEachTreesOwn(t *testing.T) {
	dir := t.TempDir()
	set, tree := filepath.Join(dir, "set.js"), filepath.Join(dir, "tree.js")
	writeFile(t, set, "one")
	if err := shareFile(set, tree); err != nil {
		t.Fatal(err)
	}
	writeFile(t, tree, "mended here")
	if got, _ := os.ReadFile(set); string(got) != "one" {
		t.Fatalf("the set has %q", got)
	}
	if err := shareFile(set, tree); err == nil {
		t.Fatal("a file that cannot be cloned is said to be shared")
	}
}
