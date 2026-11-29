package catalog

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// shellAt writes an executable file named name and makes it SHELL.
func shellAt(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", p)
	return p
}

func TestTheBuiltInShellIsChosenAsASessionStarts(t *testing.T) {
	zsh := shellAt(t, "zsh")
	c := Default()
	a, _ := c.Get(ShellID)
	if !slices.Equal(a.Command, []string{zsh, "-l"}) {
		t.Fatalf("the catalog shows %q, want %q", a.Command, []string{zsh, "-l"})
	}
	// The account's shell changes after the catalog was read: the next
	// session starts the new one, and the catalog's entry is not changed.
	fish := shellAt(t, "fish")
	got := c.AtLaunch(a)
	if !slices.Equal(got.Command, []string{fish, "-l"}) {
		t.Fatalf("a launch starts %q, want %q", got.Command, []string{fish, "-l"})
	}
	if again, _ := c.Get(ShellID); !slices.Equal(again.Command, []string{zsh, "-l"}) {
		t.Fatalf("AtLaunch changed the catalog's entry to %q", again.Command)
	}
}

func TestAPersonsOwnShellAgentIsLaunchedAsTheySetIt(t *testing.T) {
	shellAt(t, "zsh")
	own := Agent{ID: ShellID, Name: "Shell", Command: []string{"/bin/bash", "-l"}, Icon: "i-lucide-terminal"}
	// In the config file.
	c, err := Load(File{Agents: []Agent{own}})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := c.Get(ShellID)
	if got := c.AtLaunch(a); !slices.Equal(got.Command, own.Command) {
		t.Fatalf("the config's Shell agent launches %q, want %q", got.Command, own.Command)
	}
	// Saved from the Agents page over the built-in.
	d := Default()
	if err := d.ApplyOverlay(Overlay{Agents: []Agent{{ID: ShellID, Name: "Mine", Command: []string{"/usr/bin/fish"}, Icon: "i-lucide-terminal"}}}); err != nil {
		t.Fatal(err)
	}
	b, _ := d.Get(ShellID)
	if got := d.AtLaunch(b); !slices.Equal(got.Command, []string{"/usr/bin/fish"}) {
		t.Fatalf("the saved Shell agent launches %q, want /usr/bin/fish as saved", got.Command)
	}
	// Another built-in is never touched.
	cl, _ := d.Get("claude")
	if got := d.AtLaunch(cl); !slices.Equal(got.Command, []string{"claude"}) {
		t.Fatalf("claude launches %q", got.Command)
	}
}
