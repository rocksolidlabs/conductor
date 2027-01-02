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
// With no file there, none it can read and change, or once still says that dir is
// another folder than the launch's, the question is asked as ever. What others put
// in the file's place meanwhile stays.
func saveClaudeTrust(ctx context.Context, getenv func(string) string, dir, root string, still func() bool) error {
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
	was, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, trusted, err := claudeTrusting(name, was, root); trusted || err != nil {
		return err
	}
	// The lock lies beside the name that a login has for the file: where that is a
	// link, another login has the file's own name.
	file, locks := "", map[string]fs.FileInfo{}
	for next := name; next != file; {
		file = next
		beside, err := os.OpenRoot(filepath.Dir(file)) // the lock is given back there, wherever that is by then
		if err != nil {
			return err
		}
		defer beside.Close()
		lock := filepath.Base(file) + ".lock"
		for err := beside.Mkdir(lock, 0o755); err != nil; err = beside.Mkdir(lock, 0o755) {
			if !errors.Is(err, fs.ErrExist) || ctx.Err() != nil {
				return err
			}
			time.Sleep(20 * time.Millisecond)
		}
		held, err := beside.Open(lock) // while it is open no other lock gets its identity
		if err != nil {
			return errors.Join(err, beside.Remove(lock))
		}
		defer held.Close()
		mine, _ := held.Stat()
		defer func() {
			if now, err := beside.Lstat(lock); err == nil && os.SameFile(now, mine) {
				beside.Remove(lock)
			}
		}()
		locks[file+".lock"] = mine
		if next, err = filepath.EvalSymlinks(file); err != nil {
			return err
		}
	}
	if was, err = os.ReadFile(file); err != nil { // as it is now
		return err
	}
	data, trusted, err := claudeTrusting(file, was, root)
	if trusted || err != nil {
		return err
	}
	_, err = replacing(file, name, data, 0, false, func() bool {
		for at, mine := range locks { // another's, once it was taken over or its folder is another
			if now, err := os.Stat(at); err != nil || !os.SameFile(now, mine) {
				return false
			}
		}
		now, err := filepath.EvalSymlinks(filepath.Join(login, ".claude.json"))
		return err == nil && now == file && still() && ctx.Err() == nil && holds(file, was)
	})
	return err
}

// claudeTrusting is the file, which holds was, with the folder root trusted, and
// whether it says so already.
func claudeTrusting(file string, was []byte, root string) (data []byte, trusted bool, err error) {
	doc, err := parseObject(was)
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
