// Package loginshell chooses the shell a Shell agent's session and an
// agent's side shell start: the account's own, as a login shell. It is
// chosen each time one starts, never once for the server's life: a
// person who changes their shell gets the new one at the next start.
package loginshell

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// lookupWait bounds the question to the system's record of the account
// (getent, dscl). A record that did not answer in time is no answer: the
// choice goes on to bash, then sh.
const lookupWait = 2 * time.Second

// lookupWaitDelay is how long the lookup's command is waited for past its
// bound once it is killed: a helper of its own that still holds its
// output open is let go then, so the lookup ends within lookupWait and
// this.
const lookupWaitDelay = 500 * time.Millisecond

// Fallbacks, in order, when neither SHELL nor the account's record names a
// shell that can be run.
const (
	fallbackBash = "/bin/bash"
	fallbackSh   = "/bin/sh"
)

// loginFlag is the flag each known shell takes to start as a login shell,
// by the base name of its path. Each was run with it (bash, zsh, dash, sh
// on Linux; bash, zsh, ksh, dash, sh, tcsh and csh on macOS, tcsh and csh
// taking -l only as their one flag, as here) or takes it by its own manual
// (fish, mksh, ash). A shell not named here starts with no flag.
var loginFlag = map[string]string{
	"bash": "-l",
	"zsh":  "-l",
	"fish": "-l",
	"ksh":  "-l",
	"mksh": "-l",
	"dash": "-l",
	"sh":   "-l",
	"ash":  "-l",
	"tcsh": "-l",
	"csh":  "-l",
}

// Argv returns the account's login shell as the argv that starts it: the
// server environment's SHELL when it is an absolute path to a file that
// can be run; else the shell the system's record of the account names
// (getent passwd on Linux, dscl on macOS), held to the same rule; else
// /bin/bash when it is there; else /bin/sh. The shell gets its login flag
// when it is one Login knows.
func Argv() []string {
	return Login(choose(os.Getenv("SHELL"), accountShell, Runnable))
}

// choose is Argv's order with its sources handed in: env is SHELL's value,
// account asks the system's record, runnable says a path may be started.
func choose(env string, account func(context.Context) string, runnable func(string) bool) string {
	if runnable(env) {
		return env
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookupWait)
	defer cancel()
	if sh := account(ctx); runnable(sh) {
		return sh
	}
	if runnable(fallbackBash) {
		return fallbackBash
	}
	return fallbackSh
}

// Login returns the argv that starts shell as a login shell: shell and its
// login flag, or shell alone when its name is not one this package knows.
func Login(shell string) []string {
	if flag, ok := loginFlag[filepath.Base(shell)]; ok {
		return []string{shell, flag}
	}
	return []string{shell}
}

// Runnable reports whether path is absolute and names a regular file (a
// link followed) that someone may execute.
func Runnable(path string) bool {
	if path == "" || !filepath.IsAbs(path) {
		return false
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	return fi.Mode().Perm()&0o111 != 0
}
