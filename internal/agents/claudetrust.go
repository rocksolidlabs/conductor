package agents

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Claude Code keeps which folders are trusted in its .claude.json: under
// projects, a repository by the path of its main checkout, whose subfolders and
// worktrees it covers, and any other folder by its own, which covers the plain
// folders below it. It takes no trust for one start alone (2.1.358), so what its
// own question's Yes writes there is written before it starts.

// saveClaudeTrust marks the repository root trusted for the Claude Code that starts
// in its folder dir, in the environment of getenv. It changes that one key of the
// file and keeps the rest as it is, under the lock with which Claude Code guards
// its own changes, which it waits for until ctx ends. Never for the home folder or
// one above it, whose trust Claude Code does not remember either, as it would cover
// every plain folder below: of a home that is a repository, dir alone is trusted.
// With no file there, or none it can read and change, the question is asked as ever.
func saveClaudeTrust(ctx context.Context, getenv func(string) string, dir, root string) error {
	resolved := func(p string) string {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			return real
		}
		return p
	}
	home := resolved(homeOf(getenv))
	holdsHome := func(p string) bool {
		rel, err := filepath.Rel(p, home)
		return err == nil && filepath.IsLocal(rel)
	}
	if holdsHome(root) {
		root = dir
	}
	if holdsHome(root) {
		return nil
	}
	login := cmp.Or(getenv("CLAUDE_CONFIG_DIR"), home)
	if !filepath.IsAbs(login) {
		login = filepath.Join(dir, login)
	}
	name := filepath.Join(resolved(login), ".claude.json")
	file, err := filepath.EvalSymlinks(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, trusted, err := claudeTrusting(file, root); trusted || err != nil {
		return err
	}
	// The lock lies beside the name that a login has for the file: where that is a
	// link, another login has the file's own name.
	for _, n := range slices.Compact([]string{name, file}) {
		lock := n + ".lock"
		for err := os.Mkdir(lock, 0o755); err != nil; err = os.Mkdir(lock, 0o755) {
			if !errors.Is(err, fs.ErrExist) || ctx.Err() != nil {
				return err
			}
			time.Sleep(20 * time.Millisecond)
		}
		defer os.Remove(lock)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	data, trusted, err := claudeTrusting(file, root) // as it is now
	if trusted || err != nil {
		return err
	}
	_, err = replaceFile(file, name, data, 0)
	return err
}

// claudeTrusting is what the file holds with the folder root trusted, and whether
// it says so already.
func claudeTrusting(file, root string) (data []byte, trusted bool, err error) {
	if data, err = os.ReadFile(file); err != nil {
		return nil, false, err
	}
	doc, err := parseObject(data)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", file, err)
	}
	projects, ok := objectOf(doc, "projects")
	if !ok {
		return nil, false, fmt.Errorf("%s: its projects are no object", file)
	}
	project, ok := objectOf(projects, root)
	if !ok {
		return nil, false, fmt.Errorf("%s: its entry of %s is no object", file, root)
	}
	const key = "hasTrustDialogAccepted"
	if raw, _ := project.get(key); string(raw) == "true" {
		return nil, true, nil
	}
	project.set(key, json.RawMessage("true"))
	projects.set(root, project.encode())
	doc.set("projects", projects.encode())
	data, err = indentJSON(doc.encode())
	return data, false, err
}
