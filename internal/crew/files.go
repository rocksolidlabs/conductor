package crew

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"

	"github.com/rocksolidlabs/conductor/internal/gitcli"
)

// A project needs files that git does not keep: its .env, a key, this machine's
// settings. A fresh folder of the project has none of them, so nothing starts there.
// A person names them with a ticket's plan (Crew.Files), and no agent does. They are
// read once from the project's folder, as a run starts or goes on, and every folder
// that the run makes gets its own copy before anything runs there: what the person
// changes meanwhile changes nothing for the run, and what an agent does to its copy
// nothing for the others. They are the person's, so no commit of a result may hold one.

const (
	// maxFilesBytes bounds what they hold together, which the run keeps in memory.
	maxFilesBytes = 4 << 20
	// maxNamed bounds their names, and the tests left to the CI, as a task file has
	// them: that part of it is never cut (fitTaskFile).
	maxNamed = 4 << 10
)

// checkFiles checks the files git does not keep and the tests left to the project's
// CI: both are for a crew with tasks.
func (c Crew) checkFiles() error {
	if len(c.Files)+len(c.CI) == 0 {
		return nil
	}
	if len(c.Tasks) == 0 {
		return invalidf("files and ci are only set with tasks")
	}
	if b, _ := json.Marshal([]any{c.Files, c.CI}); len(b) > maxNamed {
		return invalidf("the names of the files git does not keep, with the tests left to the CI, are %d bytes, more than %d", len(b), maxNamed)
	}
	for i, f := range c.Files {
		own := slices.ContainsFunc(strings.Split(f, "/"), func(part string) bool {
			return strings.EqualFold(part, ".git") || strings.EqualFold(part, taskDir)
		})
		if f == "." || path.Clean(f) != f || !filepath.IsLocal(f) || own || strings.ContainsFunc(f, unicode.IsControl) {
			return invalidf("the file %s: name it by a path in the project's folder, such as .env or config/local.json", quote(f))
		}
		if slices.Contains(c.Files[:i], f) {
			return invalidf("the file %s is named twice", quote(f))
		}
	}
	for _, l := range c.CI {
		if strings.TrimSpace(l) == "" || strings.ContainsFunc(l, unicode.IsControl) {
			return invalidf("a test left to the CI is one line of words")
		}
	}
	return nil
}

// aFile is a file of Crew.Files as a run has it.
type aFile struct {
	path string
	mode fs.FileMode
	data []byte
}

// CheckFiles reads the files c names as a run of it from base would, and lets go of
// them: an error that matches ErrInvalid says in words which cannot come along, any
// other is git's. With no base, what git keeps is not asked.
func CheckFiles(ctx context.Context, c Crew, base, prefix string) error {
	err := c.checkFiles()
	if err == nil {
		_, _, err = readFiles(ctx, c, base, prefix)
	}
	return err
}

// readFiles reads the files c names from its folder, prefix its place in its
// repository, and sum is the hash of them all. One that git keeps at base is refused,
// as is one that is not there, or is no file. A link is followed, as the project's own
// programs follow it.
func readFiles(ctx context.Context, c Crew, base, prefix string) (files []aFile, sum string, err error) {
	if len(c.Files) == 0 {
		return nil, "", nil
	}
	if base != "" {
		args := []string{"ls-tree", "-z", "--full-tree", "--name-only", base, "--"}
		for _, f := range givenAt(c.Files, prefix) {
			args = append(args, ":(literal)"+f)
		}
		kept, err := gitcli.Run(ctx, c.Cwd, args...)
		if err != nil {
			return nil, "", fmt.Errorf("reading what git keeps: %w", err)
		}
		if kept != "" {
			return nil, "", invalidf("git keeps %s already, so every folder has it: leave it out of the files git does not keep", quote(splitNUL(kept)[0]))
		}
	}
	all, left := sha256.New(), maxFilesBytes
	for _, f := range c.Files {
		// Opened once, and then looked at: what is read is what was judged. A pipe is
		// not waited for.
		r, err := os.OpenFile(filepath.Join(c.Cwd, filepath.FromSlash(f)), os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "", invalidf("the file %s is not in the project's folder: put it there, or leave it out of the plan", quote(f))
		}
		var fi fs.FileInfo
		var data []byte
		if err == nil {
			if fi, err = r.Stat(); err == nil && fi.Mode().IsRegular() {
				data, err = io.ReadAll(io.LimitReader(r, int64(left)+1))
			}
			r.Close()
		}
		if err != nil {
			return nil, "", invalidf("the file %s cannot be read: %v", quote(f), err)
		}
		if !fi.Mode().IsRegular() {
			return nil, "", invalidf("%s is no file: name the files in it, or have a setup command bring it", quote(f))
		}
		if left -= len(data); left < 0 {
			return nil, "", invalidf("the files git does not keep are more than %d MB with %s: have a setup command bring a large one", maxFilesBytes>>20, quote(f))
		}
		files = append(files, aFile{f, fi.Mode().Perm(), data})
		fmt.Fprintf(all, "%q %o %d\n", f, fi.Mode().Perm(), len(data))
		all.Write(data)
	}
	return files, hex.EncodeToString(all.Sum(nil)), nil
}

// crewFolder makes the crew's directory in root, a checkout or a worktree just made,
// and puts the run's files there. A commit may hold a link or a file in that
// directory's place (checkMemberDir).
func (r *run) crewFolder(root string) error {
	if err := checkMemberDir(root, r.prefix); err != nil {
		return err
	}
	cwd := filepath.Join(root, r.prefix)
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		return err
	}
	return r.give(cwd)
}

// give puts the run's files into cwd: none in place of what is there, which git or an
// earlier opening of the folder put there, and none outside of it.
func (r *run) give(cwd string) error {
	if len(r.brought) == 0 {
		return nil
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range r.brought {
		err := root.MkdirAll(path.Dir(f.path), 0o755)
		if err == nil {
			var w *os.File
			if w, err = root.OpenFile(f.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, f.mode); errors.Is(err, fs.ErrExist) {
				continue
			} else if err == nil {
				_, err = w.Write(f.data)
				err = errors.Join(err, w.Close())
			}
		}
		if err != nil {
			return fmt.Errorf("the file %s, which git does not keep, could not be put there: %w", quote(f.path), err)
		}
	}
	return nil
}

// givenAt is where git finds the files, named from the top of the crew's repository:
// prefix is the crew's place in it.
func givenAt(files []string, prefix string) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = path.Join(filepath.ToSlash(prefix), f)
	}
	return out
}

// notGiven is paths without those of given: a file the crew was given is no change of
// its own.
func notGiven(paths, given []string) []string {
	return slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return slices.Contains(given, p) })
}

// givenFileError is a result, or a checkpoint, whose commits, since start, hold files
// that were given to the crew.
type givenFileError struct {
	commits, files []string
	start          string
}

func (e *givenFileError) Error() string {
	return fmt.Sprintf("%s came with the project for your work and may be in no commit, also none that a later one undoes: %s has it. Take it out of your commits (git reset --soft %s, git restore --staged, commit again), then try again",
		strings.Join(e.files, ", "), strings.Join(e.commits, ", "), e.start)
}

func (e *givenFileError) Is(target error) bool { return target == ErrReservedPath }

// givenCommitted says which commits from start to head hold a file of the crew's.
func (r *run) givenCommitted(ctx context.Context, dir, start, head string) error {
	if len(r.given) == 0 || start == "" {
		return nil
	}
	e := &givenFileError{files: r.given, start: short(start)}
	args := []string{"log", "--full-history", "--format=%h", start + ".." + head, "--"}
	for _, f := range r.given {
		args = append(args, ":(top,literal)"+f)
	}
	out, err := gitcli.Run(ctx, dir, args...)
	if err != nil {
		return err
	}
	if e.commits = strings.Fields(out); len(e.commits) > 0 {
		return e
	}
	return nil
}
