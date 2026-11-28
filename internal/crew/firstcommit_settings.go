package crew

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// A first commit is made with the git settings the folder's own repository
// would get from the person's files: git chooses a conditional include by
// where the repository is (includeIf "gitdir:~/work/", often holding an
// identity, commit.gpgSign, a signing key, core.excludesFile), and the
// repository is built in the server's place, where those conditions are
// judged for that place instead. So the settings are read in the folder's
// name (destinationSettings) and the build reads exactly those, from a file
// of the server's own.

// msgNoSettings is the refusal of a first commit whose settings could not
// be read as the folder's own repository would get them.
const msgNoSettings = "Conductor could not read the git settings this folder's repository would get. Make the folder's first commit yourself, then launch"

// The bound of the settings read: entries and bytes of each scope's list.
const (
	maxSettings      = 4096
	maxSettingsBytes = 1 << 20
)

// setting is one entry of git's settings as git config --list -z gives it:
// its key (section, subsection, name) and its value; bare for an entry
// with no value at all (an implicit true), which is not an empty value.
type setting struct {
	key   string
	value string
	bare  bool
}

// skeletonHead is what the probe's git-dir names as HEAD.
const skeletonHead = "ref: refs/heads/main\n"

// destinationSettings reads the settings a repository at the folder gets
// from the person's files and makes the build read exactly those: it
// returns the environment every git of the measure and the build is given
// over the rest. With a git that reads its global settings from a file it
// is told (GIT_CONFIG_GLOBAL), the entries are written to a file of the
// server's own in work, its path alone in the environment. With an older
// git, nothing is written and the person's files are read as they are,
// but only when the place's own repository gets the same entries as the
// folder's would; else, as when the read fails, passes its bound or the
// probe's git-dir changed under it, the first commit is refused
// (msgNoSettings).
func (f *firstCommitter) destinationSettings(ctx context.Context, at *staging, work string) (map[string]string, error) {
	entries, err := f.probe(ctx, at)
	if err != nil {
		return nil, err
	}
	if !f.readsGlobalFile(ctx) {
		place := filepath.Join(work, "settings-probe")
		if err := makeSkeleton(place); err != nil {
			return nil, err
		}
		g := f.g
		g.a.GitDir = place
		there, err := f.scopes(ctx, g)
		if err != nil {
			return nil, err
		}
		if !slices.Equal(entries, there) {
			return nil, &firstCommitError{msgNoSettings}
		}
		return nil, nil
	}
	file := filepath.Join(work, "settings")
	if err := writeSettings(file, entries); err != nil {
		return nil, &firstCommitError{msgNoSettings}
	}
	return map[string]string{"GIT_CONFIG_GLOBAL": file, "GIT_CONFIG_NOSYSTEM": "1"}, nil
}

// probe asks git for the settings a repository in the folder gets from the
// person's system and global files, and those alone. The staging folder
// under .conductor/ is made a git-dir for it (skeleton, through the handle
// alone), git is given it by its path in the folder, and then the skeleton
// is taken out again; one that is not as it was left refuses.
//
// The two commands only read: git config --list writes nothing. The
// folder's own scope is never asked for, so nothing of a config file a
// writer puts in the skeleton reaches the entries (git may read it as it
// sets the repository up, and follow its includes to read, but lists only
// the scope asked); such a file, left there, refuses the commit at the
// skeleton's check.
func (f *firstCommitter) probe(ctx context.Context, at *staging) ([]setting, error) {
	made, err := skeletonIn(at.stage)
	if err != nil {
		return nil, &firstCommitError{msgNoSettings}
	}
	f.hold("probe")
	g := f.g
	g.a.GitDir, g.a.WorkTree = filepath.Join(".conductor", at.name), ""
	entries, err := f.scopes(ctx, g)
	f.hold("probed")
	if !skeletonAsMade(at.stage, made) || !at.still() {
		return nil, &firstCommitError{msgNoSettings}
	}
	for _, name := range []string{"HEAD", "objects", "refs"} {
		if err := at.stage.Remove(name); err != nil {
			return nil, &firstCommitError{msgNoSettings}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &firstCommitError{msgNoSettings}
	}
	return entries, nil
}

// skeletonIn makes stage the least git takes as a git-dir (HEAD naming
// refs/heads/main, empty objects/ and refs/), with calls through its
// handle alone, and returns what it made.
func skeletonIn(stage *os.Root) (map[string]fs.FileInfo, error) {
	head, err := stage.OpenFile("HEAD", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	_, err = io.WriteString(head, skeletonHead)
	if cerr := head.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	for _, d := range []string{"objects", "refs"} {
		if err := stage.Mkdir(d, 0o755); err != nil {
			return nil, err
		}
	}
	made := map[string]fs.FileInfo{}
	for _, name := range []string{"HEAD", "objects", "refs"} {
		fi, err := stage.Lstat(name)
		if err != nil {
			return nil, err
		}
		made[name] = fi
	}
	return made, nil
}

// skeletonAsMade says stage holds the skeleton as skeletonIn left it and
// nothing more: the same HEAD with the same words, the same two folders,
// each empty, nothing else.
func skeletonAsMade(stage *os.Root, made map[string]fs.FileInfo) bool {
	dir, err := stage.Open(".")
	if err != nil {
		return false
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil || len(names) != len(made) {
		return false
	}
	for _, name := range names {
		was, ok := made[name]
		now, err := stage.Lstat(name)
		if !ok || err != nil || !os.SameFile(was, now) || was.Mode().Type() != now.Mode().Type() {
			return false
		}
	}
	head, err := stage.Open("HEAD")
	if err != nil {
		return false
	}
	words, err := io.ReadAll(io.LimitReader(head, int64(len(skeletonHead))+1))
	head.Close()
	if err != nil || string(words) != skeletonHead {
		return false
	}
	for _, d := range []string{"objects", "refs"} {
		sub, err := stage.Open(d)
		if err != nil {
			return false
		}
		inside, err := sub.Readdirnames(1)
		sub.Close()
		if len(inside) != 0 || err != nil && !errors.Is(err, io.EOF) {
			return false
		}
	}
	return true
}

// makeSkeleton makes dir, in the server's place, the least git takes as a
// git-dir.
func makeSkeleton(dir string) error {
	for _, d := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, "HEAD"), []byte(skeletonHead), 0o600)
}

// scopes is the system and then the global settings as g's git-dir gets
// them, includes followed, in git's own order. A scope git cannot read is
// none only when no file of it is there (scopeFiles); else it refuses.
func (f *firstCommitter) scopes(ctx context.Context, g gitAt) ([]setting, error) {
	var all []setting
	for _, scope := range []string{"system", "global"} {
		got, err := listScope(ctx, g, scope)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errors.Is(err, errPastSettings) {
				return nil, err
			}
			files, ferr := f.scopeFiles(ctx, g, scope)
			if ferr != nil || slices.ContainsFunc(files, there) {
				return nil, err
			}
			got = nil
		}
		all = append(all, got...)
	}
	return all, nil
}

// errPastSettings is a scope's list past its bound.
var errPastSettings = errors.New("the git settings are past their bound")

// listScope is git config --<scope> --includes --list -z where g runs,
// within maxSettings entries and maxSettingsBytes bytes.
func listScope(ctx context.Context, g gitAt, scope string) ([]setting, error) {
	var out []setting
	size := 0
	past := false
	_, err := g.each(ctx, func(rec []byte) bool {
		size += len(rec) + 1
		if len(out) >= maxSettings || size > maxSettingsBytes {
			past = true
			return false
		}
		key, value, ok := strings.Cut(string(rec), "\n")
		out = append(out, setting{key: key, value: value, bare: !ok})
		return true
	}, "config", "--"+scope, "--includes", "--list", "-z")
	switch {
	case past:
		return nil, errPastSettings
	case err != nil:
		return nil, err
	}
	return out, nil
}

// scopeFiles are the files git reads for scope where g runs: as git var
// names them (from git 2.42), else as git's documentation does (the global
// file GIT_CONFIG_GLOBAL names, else $XDG_CONFIG_HOME/git/config and
// ~/.gitconfig; the system file GIT_CONFIG_SYSTEM names, else
// /etc/gitconfig; none with GIT_CONFIG_NOSYSTEM).
func (f *firstCommitter) scopeFiles(ctx context.Context, g gitAt, scope string) ([]string, error) {
	env := func(name string) string {
		if v, ok := g.a.Env[name]; ok {
			return v
		}
		return os.Getenv(name)
	}
	if scope == "system" {
		if on, err := strconv.ParseBool(env("GIT_CONFIG_NOSYSTEM")); err == nil && on {
			return nil, nil
		}
	}
	if out, err := g.run(ctx, "var", "GIT_CONFIG_"+strings.ToUpper(scope)); err == nil {
		return strings.FieldsFunc(out, func(r rune) bool { return r == '\n' }), nil
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if scope == "system" {
		if p := env("GIT_CONFIG_SYSTEM"); p != "" {
			return []string{p}, nil
		}
		return []string{"/etc/gitconfig"}, nil
	}
	if p := env("GIT_CONFIG_GLOBAL"); p != "" {
		return []string{p}, nil
	}
	home := env("HOME")
	xdg := env("XDG_CONFIG_HOME")
	if xdg == "" && home != "" {
		xdg = filepath.Join(home, ".config")
	}
	var files []string
	if xdg != "" {
		files = append(files, filepath.Join(xdg, "git", "config"))
	}
	if home != "" {
		files = append(files, filepath.Join(home, ".gitconfig"))
	}
	return files, nil
}

// there says something is at path, or that it cannot be told.
func there(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// readsGlobalFile says the installed git reads its global settings from a
// file GIT_CONFIG_GLOBAL names: git 2.32 and later. in.gitVersion, when
// set, is the tests' version in place of git's own.
func (f *firstCommitter) readsGlobalFile(ctx context.Context) bool {
	v := f.in.gitVersion
	if v == "" {
		out, err := f.g.run(ctx, "version")
		if err != nil {
			return false
		}
		v = out
	}
	major, minor, ok := gitVersion(v)
	return ok && (major > 2 || major == 2 && minor >= 32)
}

// gitVersion reads the major and minor numbers of git version's answer
// ("git version 2.50.1", "git version 2.39.5 (Apple Git-154)").
func gitVersion(out string) (major, minor int, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(out), "git version ")
	if !found {
		return 0, 0, false
	}
	parts := strings.SplitN(strings.Fields(rest + " ")[0], ".", 3)
	if len(parts) < 2 {
		return 0, 0, false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	return major, minor, err1 == nil && err2 == nil
}

// writeSettings writes entries, in their order, to path (made 0600, never
// over anything) in git's config syntax, so that git config --file path
// --list -z gives the same list back. An include (include.path,
// includeif.<condition>.path) is left out: git has already put what it
// includes in its place in the list, and would read it a second time. An
// entry the syntax cannot carry is refused.
func writeSettings(path string, entries []setting) error {
	var b strings.Builder
	type header struct {
		section, sub string
		hasSub       bool
	}
	var last *header
	for _, e := range entries {
		sec, subsection, hasSub, name, err := splitKey(e.key)
		if err != nil {
			return err
		}
		if name == "path" && (sec == "include" || sec == "includeif") {
			continue
		}
		if h := (header{sec, subsection, hasSub}); last == nil || *last != h {
			if hasSub {
				fmt.Fprintf(&b, "[%s \"%s\"]\n", sec, escapeSubsection(subsection))
			} else {
				fmt.Fprintf(&b, "[%s]\n", sec)
			}
			last = &h
		}
		if e.bare {
			fmt.Fprintf(&b, "\t%s\n", name)
			continue
		}
		if strings.ContainsRune(e.value, 0) {
			return errors.New("a setting's value holds a NUL")
		}
		fmt.Fprintf(&b, "\t%s = \"%s\"\n", name, escapeValue(e.value))
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, b.String())
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// splitKey splits a key as git config --list gives it: its section up to
// the first dot, its name after the last, a subsection between them (with
// dots of its own, and empty for [section ""]); refused when a part is not
// one git's syntax carries.
func splitKey(key string) (section, sub string, hasSub bool, name string, err error) {
	first, last := strings.IndexByte(key, '.'), strings.LastIndexByte(key, '.')
	if first <= 0 || last == len(key)-1 {
		return "", "", false, "", fmt.Errorf("a setting's key %q cannot be written", key)
	}
	section, name = key[:first], key[last+1:]
	if first != last {
		sub, hasSub = key[first+1:last], true
	}
	plain := func(s string, dot bool) bool {
		for _, r := range s {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || dot && r == '.') {
				return false
			}
		}
		return s != ""
	}
	if !plain(section, false) || !plain(name, false) || strings.ContainsAny(sub, "\n\x00") || !(name[0] >= 'a' && name[0] <= 'z' || name[0] >= 'A' && name[0] <= 'Z') {
		return "", "", false, "", fmt.Errorf("a setting's key %q cannot be written", key)
	}
	return section, sub, hasSub, name, nil
}

// escapeSubsection writes a subsection as git reads one between quotes:
// a backslash and a quote escaped, everything else as it is.
func escapeSubsection(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}

// escapeValue writes a value as git reads one between quotes: a backslash,
// a quote, a newline, a tab and a backspace escaped; a comment character
// and spaces at either end are kept by the quotes.
func escapeValue(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`, "\b", `\b`).Replace(s)
}
