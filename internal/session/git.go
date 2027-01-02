package session

import (
	"os"
	"path/filepath"
	"strings"
)

// MaxBranchLen bounds a reported branch name in bytes.
const MaxBranchLen = 200

// GitBranch returns the checked-out branch of the repository containing dir,
// or "" when dir is not in a repository, HEAD is detached, or anything fails.
// It reads .git/HEAD directly so no git binary is needed; a .git *file*
// (worktrees, submodules) is followed to its gitdir.
func GitBranch(dir string) string {
	gitDir := gitDirAbove(dir)
	if gitDir == "" {
		return ""
	}
	return branchFromHead(rawJoin(gitDir, "HEAD"))
}

// InRepository reports whether dir is in a repository, by the walk GitBranch
// makes: also with no branch checked out.
func InRepository(dir string) bool { return gitDirAbove(dir) != "" }

// gitDirAbove is the git directory of the repository containing dir, "" for
// none. A .git folder without a HEAD is none, as git takes it, which looks on above
// it.
func gitDirAbove(dir string) string {
	if dir == "" {
		return ""
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		gitPath := filepath.Join(dir, ".git")
		if fi, err := os.Stat(gitPath); err == nil {
			if !fi.IsDir() {
				return gitDirFromFile(gitPath, dir)
			}
			if _, err := os.Lstat(filepath.Join(gitPath, "HEAD")); err == nil {
				return gitPath
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// gitDirFromFile resolves a "gitdir: <path>" pointer file, read as git
// reads one (readGitFile), a relative path from base, joined as the
// kernel walks it (rawJoin), not cleaned.
func gitDirFromFile(path, base string) string {
	target, ok := readGitFile(path)
	if !ok {
		return ""
	}
	return rawJoin(base, target)
}

// branchFromHead parses "ref: refs/heads/<branch>"; a bare SHA is detached.
// HEAD is read with readPrefix: a regular file, at most 4 KiB of it.
func branchFromHead(headPath string) string {
	b, whole, ok := readPrefix(headPath, 4096)
	if !ok || !whole {
		return ""
	}
	line := strings.TrimSpace(string(b))
	ref, ok := strings.CutPrefix(line, "ref:")
	if !ok {
		return ""
	}
	ref = strings.TrimSpace(ref)
	branch, ok := strings.CutPrefix(ref, "refs/heads/")
	if !ok || branch == "" {
		return ""
	}
	if len(branch) > MaxBranchLen {
		branch = branch[:MaxBranchLen]
	}
	return branch
}
