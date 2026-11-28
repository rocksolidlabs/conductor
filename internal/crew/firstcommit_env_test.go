package crew

import (
	"bufio"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// documentedFor is the git the documented list below was written for, and
// documented the variables its git(1), git-config(1), git-init(1),
// git-commit(1), gitattributes(5) and git-var(1) name, kept by hand: the
// manual pages are not installed everywhere the tests run.
const documentedFor = "2.50.1"

var documented = strings.Fields("GIT_ADVICE GIT_ALLOW_PROTOCOL GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_ASKPASS GIT_ATTR_GLOBAL GIT_ATTR_SOURCE GIT_ATTR_SYSTEM GIT_AUTHOR_DATE GIT_AUTHOR_EMAIL GIT_AUTHOR_IDENT GIT_AUTHOR_NAME GIT_CEILING_DIRECTORIES GIT_COMMITTER_DATE GIT_COMMITTER_EMAIL GIT_COMMITTER_IDENT GIT_COMMITTER_NAME GIT_COMMIT_GRAPH_PARANOIA GIT_COMMON_DIR GIT_CONFIG GIT_CONFIG_ GIT_CONFIG_COUNT GIT_CONFIG_GLOBAL GIT_CONFIG_KEY_ GIT_CONFIG_NOSYSTEM GIT_CONFIG_SYSTEM GIT_CONFIG_VALUE_ GIT_CURL_FTP_NO_EPSV GIT_DEFAULT_BRANCH GIT_DEFAULT_HASH GIT_DEFAULT_REF_FORMAT GIT_DIFF_OPTS GIT_DIFF_PATH_COUNTER GIT_DIFF_PATH_TOTAL GIT_DIR GIT_DISCOVERY_ACROSS_FILESYSTEM GIT_EDITOR GIT_EXEC_PATH GIT_EXTERNAL_DIFF GIT_EXTERNAL_DIFF_TRUST_EXIT_CODE GIT_FLUSH GIT_GLOB_PATHSPECS GIT_GUITOOL GIT_HTTP_KEEPALIVE_COUNT GIT_HTTP_KEEPALIVE_IDLE GIT_HTTP_KEEPALIVE_INTERVAL GIT_HTTP_LOW_SPEED_LIMIT GIT_HTTP_LOW_SPEED_TIME GIT_HTTP_MAX_REQUESTS GIT_HTTP_PROXY_AUTHMETHOD GIT_HTTP_USER_AGENT GIT_ICASE_PATHSPECS GIT_INDEX_FILE GIT_INDEX_VERSION GIT_LITERAL_PATHSPECS GIT_MERGE_VERBOSITY GIT_NAMESPACE GIT_NOGLOB_PATHSPECS GIT_NOTES_DISPLAY_REF GIT_NOTES_REF GIT_NOTES_REWRITE_MODE GIT_NOTES_REWRITE_REF GIT_NO_LAZY_FETCH GIT_NO_REPLACE_OBJECTS GIT_OBJECT_DIRECTORY GIT_OPTIONAL_LOCKS GIT_PAGER GIT_PREFIX GIT_PRINT_SHA1_ELLIPSIS GIT_PROGRESS_DELAY GIT_PROTOCOL GIT_PROTOCOL_FROM_USER GIT_PROXY_COMMAND GIT_PROXY_SSL_CAINFO GIT_PROXY_SSL_CERT GIT_PROXY_SSL_CERT_PASSWORD_PROTECTED GIT_PROXY_SSL_KEY GIT_PUSH_CERT_NONCE GIT_PUSH_CERT_NONCE_SLOP GIT_PUSH_CERT_NONCE_STATUS GIT_REDIRECT_STDERR GIT_REDIRECT_STDIN GIT_REDIRECT_STDOUT GIT_REFLOG_ACTION GIT_REF_PARANOIA GIT_SEQUENCE_EDITOR GIT_SHELL_PATH GIT_SSH GIT_SSH_COMMAND GIT_SSH_VARIANT GIT_SSL_CAINFO GIT_SSL_CAPATH GIT_SSL_CERT GIT_SSL_CERT_PASSWORD_PROTECTED GIT_SSL_CERT_TYPE GIT_SSL_CIPHER_LIST GIT_SSL_KEY GIT_SSL_KEY_TYPE GIT_SSL_NO_VERIFY GIT_SSL_VERSION GIT_TEMPLATE_DIR GIT_TERMINAL_PROMPT GIT_TRACE GIT_TRACE2 GIT_TRACE2_BRIEF GIT_TRACE2_CONFIG_PARAMS GIT_TRACE2_DST_DEBUG GIT_TRACE2_ENV_VARS GIT_TRACE2_EVENT GIT_TRACE2_EVENT_BRIEF GIT_TRACE2_EVENT_NESTING GIT_TRACE2_PERF GIT_TRACE2_PERF_BRIEF GIT_TRACE_CURL GIT_TRACE_CURL_NO_DATA GIT_TRACE_FSMONITOR GIT_TRACE_PACKET GIT_TRACE_PACKFILE GIT_TRACE_PACK_ACCESS GIT_TRACE_PERFORMANCE GIT_TRACE_REDACT GIT_TRACE_REFS GIT_TRACE_SETUP GIT_TRACE_SHALLOW GIT_WORK_TREE ")

// manPages are the pages the documented list is read from.
var manPages = []string{"git", "git-config", "git-init", "git-commit", "gitattributes", "git-var"}

// decided says name is in gitEnvironment, by itself or as a family's
// member (GIT_CONFIG_KEY_ for GIT_CONFIG_KEY_<n>); a bare fragment of a
// family's name (GIT_CONFIG_) is the family.
func decided(name string) bool {
	if _, ok := gitEnvironment[name]; ok {
		return true
	}
	for k := range gitEnvironment {
		if strings.HasSuffix(k, "_") && (strings.HasPrefix(name, k) || strings.HasPrefix(k, name)) {
			return true
		}
	}
	return false
}

// Every environment variable git documents is decided once: in exactly
// one group of gitEnvironment (a map holds each name once). The list kept
// here by hand is the one git 2.50.1 documents (documentedFor). Where the
// git that runs the test has its manual pages, they are read too: a
// variable they name that the table does not decide is noted in the
// test's log, with the git that names it, and fails nothing. A variable
// no one has decided is not passed on, which is the safe side, and a
// newer git must not fail a build.
func TestEveryGitVariableIsDecided(t *testing.T) {
	for _, name := range documented {
		if !decided(name) {
			t.Errorf("git %s documents %s, which gitEnvironment does not decide", documentedFor, name)
		}
	}
	for name, g := range gitEnvironment {
		if g != envPassed && g != envNever && g != envLeftOut {
			t.Errorf("%s is in no group", name)
		}
	}
	if _, err := exec.LookPath("man"); err != nil {
		t.Logf("no man: only the list for git %s is checked", documentedFor)
		return
	}
	version, _ := exec.Command("git", "version").Output()
	re := regexp.MustCompile(`GIT_[A-Z0-9_]+`)
	read := 0
	for _, page := range manPages {
		where, err := exec.Command("man", "-w", page).Output()
		if err != nil {
			continue
		}
		text, err := manText(strings.TrimSpace(string(where)))
		if err != nil {
			continue
		}
		read++
		for _, name := range re.FindAllString(text, -1) {
			if !decided(name) {
				t.Logf("%s documents %s in %s, which gitEnvironment (written for git %s) does not decide yet: it is not passed on", strings.TrimSpace(string(version)), name, page, documentedFor)
			}
		}
	}
	if read == 0 {
		t.Logf("no manual pages of git here: only the list for git %s is checked", documentedFor)
	}
}

// manText is a manual page's text, gzipped or not.
func manText(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var r io.Reader = bufio.NewReader(f)
	if strings.HasSuffix(path, ".gz") {
		z, err := gzip.NewReader(r)
		if err != nil {
			return "", err
		}
		defer z.Close()
		r = z
	}
	b, err := io.ReadAll(r)
	return string(b), err
}

// The variables the person's git takes from the server's environment are
// the table's passed ones, and never one that says where the repository
// is.
func TestThePersonsEnvironmentIsTheTablesPassedGroup(t *testing.T) {
	for name, g := range gitEnvironment {
		if strings.HasSuffix(name, "_") {
			name += "7"
		}
		t.Setenv(name, "x")
		_, got := personEnvironment()[name]
		if got != (g == envPassed) {
			t.Errorf("%s (group %d) handed on: %v", name, g, got)
		}
	}
}

// A template given by the environment alone (GIT_TEMPLATE_DIR) is the new
// repository's: its pre-commit hook runs, and what its info/exclude
// leaves out is not committed; a hook of it that says no refuses the
// commit with its line.
func TestATemplateByTheEnvironmentIsUsed(t *testing.T) {
	for _, says := range []string{"yes", "no"} {
		t.Run(says, func(t *testing.T) {
			template := t.TempDir()
			mark := filepath.Join(t.TempDir(), "ran")
			for _, d := range []string{"hooks", "info"} {
				if err := os.Mkdir(filepath.Join(template, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			script := "#!/bin/sh\ntouch " + mark + "\n"
			if says == "no" {
				script += "echo 'the template hook says no' >&2\nexit 1\n"
			}
			writeFile(t, filepath.Join(template, "hooks", "pre-commit"), script)
			if err := os.Chmod(filepath.Join(template, "hooks", "pre-commit"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(template, "info", "exclude"), "secret.txt\n")
			t.Setenv("GIT_TEMPLATE_DIR", template)
			dir, in := project(t, ada)
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			writeFile(t, filepath.Join(dir, "secret.txt"), "s\n")
			if says == "no" {
				refused(t, in, "the template hook says no")
				noCommit(t, dir)
			} else {
				mustFirstCommit(t, in)
				if got := committed(t, dir); !slices.Equal(got, []string{"a.txt"}) {
					t.Fatalf("committed %v", got)
				}
			}
			if _, err := os.Stat(mark); err != nil {
				t.Fatalf("the template's hook did not run: %v", err)
			}
		})
	}
}

// The person's object format and reference format given by the
// environment are the new repository's.
func TestTheFormatsByTheEnvironmentAreTheRepositorys(t *testing.T) {
	for _, c := range []struct{ name, value, ask string }{
		{"GIT_DEFAULT_HASH", "sha256", "--show-object-format"},
		{"GIT_DEFAULT_REF_FORMAT", "reftable", "--show-ref-format"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(c.name, c.value)
			dir, in := project(t, ada)
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			fc := mustFirstCommit(t, in)
			if got := gitOf(t, dir, "rev-parse", c.ask); got != c.value {
				t.Fatalf("%s is %q", c.ask, got)
			}
			if !IsFirstCommit(t.Context(), dir, fc.Commit) {
				t.Fatal("not known as Conductor's first commit")
			}
		})
	}
}

// Settings by environment pass whatever their count: 1,001 of them, one
// requiring a signature, sign the commit; a count git calls bogus is
// git's to refuse, in its words, nothing made.
func TestSettingsByEnvironmentPassWhateverTheirCount(t *testing.T) {
	t.Run("1,001", func(t *testing.T) {
		sign, mark := fakeSigner(t)
		dir, in := project(t, ada)
		for i := range 1001 {
			t.Setenv("GIT_CONFIG_KEY_"+strconv.Itoa(i), "conductor.test"+strconv.Itoa(i))
			t.Setenv("GIT_CONFIG_VALUE_"+strconv.Itoa(i), "x")
		}
		t.Setenv("GIT_CONFIG_KEY_999", "commit.gpgSign")
		t.Setenv("GIT_CONFIG_VALUE_999", "true")
		t.Setenv("GIT_CONFIG_KEY_1000", "gpg.program")
		t.Setenv("GIT_CONFIG_VALUE_1000", sign)
		t.Setenv("GIT_CONFIG_COUNT", "1001")
		fc := mustFirstCommit(t, in)
		if _, err := os.Lstat(mark); err != nil {
			t.Fatalf("the signer did not run: %v", err)
		}
		signed(t, dir, fc.Commit)
	})
	t.Run("not a number", func(t *testing.T) {
		dir, in := project(t, ada)
		t.Setenv("GIT_CONFIG_COUNT", "many")
		writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
		refused(t, in, "bogus count in GIT_CONFIG_COUNT")
		noCommit(t, dir)
	})
}

// A bare repository inside the folder (HEAD, objects and refs, no .git
// of its own) is no repository git sees there: its files are added as
// git's own add -A adds them, by hand, and are in the commit.
func TestABareRepositoryInsideTheFolderIsAddedAsGitAddsIt(t *testing.T) {
	dir, in := project(t, ada)
	byHand := t.TempDir()
	for _, d := range []string{dir, byHand} {
		gitOf(t, d, "init", "-q", "--bare", filepath.Join("vendor", "cache.git"))
		writeFile(t, filepath.Join(d, "main.go"), "package main\n")
	}
	gitOf(t, byHand, "init", "-q")
	gitOf(t, byHand, "add", "-A")
	want := strings.Split(gitOf(t, byHand, "ls-files"), "\n")
	mustFirstCommit(t, in)
	got := committed(t, dir)
	if !slices.Equal(got, want) || !slices.Contains(got, "vendor/cache.git/HEAD") {
		t.Fatalf("committed %v, by hand %v", got, want)
	}
}
