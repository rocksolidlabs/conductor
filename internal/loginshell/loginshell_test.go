package loginshell

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// script writes an executable file named name in a folder of its own.
func script(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func noAccount(context.Context) string { return "" }

func TestAGoodShellInTheEnvironmentIsTaken(t *testing.T) {
	zsh := script(t, "zsh")
	asked := false
	got := choose(zsh, func(context.Context) string { asked = true; return "/bin/sh" }, Runnable)
	if got != zsh {
		t.Fatalf("chose %q, want SHELL's %q", got, zsh)
	}
	if asked {
		t.Fatal("the account's record was asked although SHELL named a shell that runs")
	}
}

func TestAShellInTheEnvironmentThatIsNotThereOrNotAbsoluteGoesToTheAccount(t *testing.T) {
	fish := script(t, "fish")
	notRunnable := filepath.Join(t.TempDir(), "zsh")
	if err := os.WriteFile(notRunnable, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"", "zsh", "./zsh", filepath.Join(t.TempDir(), "missing"), notRunnable, t.TempDir()} {
		if got := choose(env, func(context.Context) string { return fish }, Runnable); got != fish {
			t.Errorf("SHELL=%q: chose %q, want the account's %q", env, got, fish)
		}
	}
}

func TestAnAccountShellThatCannotRunIsNotTaken(t *testing.T) {
	// A relative name from the record is no shell, even with a zsh in the
	// folder the server runs in.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "zsh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	onlySh := func(p string) bool { return p != fallbackBash && Runnable(p) }
	if got := choose("", func(context.Context) string { return "zsh" }, onlySh); got != fallbackSh {
		t.Fatalf("chose %q, want %q: a relative shell from the record is no shell", got, fallbackSh)
	}
	got := choose("", func(context.Context) string { return "/nowhere/zsh" }, func(p string) bool { return p == fallbackBash })
	if got != fallbackBash {
		t.Fatalf("chose %q, want %q", got, fallbackBash)
	}
}

func TestWithNothingAnsweringBashThenSh(t *testing.T) {
	if got := choose("", noAccount, func(p string) bool { return p == fallbackBash }); got != fallbackBash {
		t.Fatalf("chose %q, want %q", got, fallbackBash)
	}
	if got := choose("", noAccount, func(string) bool { return false }); got != fallbackSh {
		t.Fatalf("chose %q, want %q when even bash is missing", got, fallbackSh)
	}
}

func TestTheAccountIsAskedWithABound(t *testing.T) {
	var had bool
	choose("", func(ctx context.Context) string {
		_, had = ctx.Deadline()
		return ""
	}, func(string) bool { return false })
	if !had {
		t.Fatal("the account's record was asked with no deadline")
	}
}

func TestEachShellGetsItsLoginFlag(t *testing.T) {
	for _, name := range []string{"bash", "zsh", "fish", "ksh", "mksh", "dash", "sh", "ash", "tcsh", "csh"} {
		path := "/usr/local/bin/" + name
		if got, want := Login(path), []string{path, "-l"}; !slices.Equal(got, want) {
			t.Errorf("Login(%q) = %q, want %q", path, got, want)
		}
	}
	for _, path := range []string{"/usr/bin/nu", "/opt/xonsh", "/bin/zsh-5.9", "/bin/elvish"} {
		if got := Login(path); !slices.Equal(got, []string{path}) {
			t.Errorf("Login(%q) = %q, want the shell alone: it is not one this package knows", path, got)
		}
	}
}

func TestArgvTakesTheEnvironmentsShellAtEachCall(t *testing.T) {
	zsh := script(t, "zsh")
	t.Setenv("SHELL", zsh)
	if got := Argv(); !slices.Equal(got, []string{zsh, "-l"}) {
		t.Fatalf("Argv() = %q, want %q", got, []string{zsh, "-l"})
	}
	other := script(t, "ksh")
	t.Setenv("SHELL", other)
	if got := Argv(); !slices.Equal(got, []string{other, "-l"}) {
		t.Fatalf("Argv() after SHELL changed = %q, want %q", got, []string{other, "-l"})
	}
}

func TestArgvWithoutAShellInTheEnvironmentIsTheAccountsOrAFallback(t *testing.T) {
	t.Setenv("SHELL", "")
	got := Argv()
	if len(got) == 0 || !Runnable(got[0]) && got[0] != fallbackSh {
		t.Fatalf("Argv() = %q: not a shell that runs", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookupWait)
	defer cancel()
	if want := accountShell(ctx); Runnable(want) && got[0] != want {
		t.Fatalf("Argv() = %q, want the account's own %q", got, want)
	}
}

func TestTheRecordsAreRead(t *testing.T) {
	passwd := "root:x:0:0:root:/root:/bin/bash\nada:x:1000:1000:Ada,,,:/home/ada:/usr/bin/zsh\r\nbad:line\n"
	if got := passwdShell(passwd, "1000"); got != "/usr/bin/zsh" {
		t.Fatalf("passwdShell = %q, want /usr/bin/zsh", got)
	}
	if got := passwdShell(passwd, "1001"); got != "" {
		t.Fatalf("passwdShell for an unknown uid = %q, want none", got)
	}
	if got := dsclShell("UserShell: /bin/zsh\n"); got != "/bin/zsh" {
		t.Fatalf("dsclShell = %q, want /bin/zsh", got)
	}
	if got := dsclShell("No such key: UserShell\n"); got != "" {
		t.Fatalf("dsclShell of a refusal = %q, want none", got)
	}
}

// The account's lookup ends within its bound and WaitDelay even when a
// helper of getent's keeps its output open, and answers nothing then.
func TestTheAccountsLookupIsNotHeldByAHelperThatKeepsItsOutput(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS asks dscl by its path; the bound is the same code")
	}
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "helper.pid")
	// getent starts a helper that holds the output, and waits itself.
	fake := "#!/bin/sh\nsleep 300 &\necho $! > " + pidFile + "\nwait\n"
	if err := os.WriteFile(filepath.Join(dir, "getent"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Cleanup(func() {
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	const bound = 200 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	done := make(chan string, 1)
	go func() { done <- accountShell(ctx) }()
	select {
	case got := <-done:
		if got != "" {
			t.Fatalf("a lookup cut off by its bound answered %q", got)
		}
	case <-time.After(bound + lookupWaitDelay + 20*time.Second): // the caps, and room for a loaded machine
		t.Fatal("the lookup was held past its bound by a helper that kept its output open")
	}
}
