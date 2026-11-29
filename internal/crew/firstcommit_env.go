package crew

import (
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Every environment variable git documents (git 2.50.1: git(1),
// git-config(1), git-init(1), git-commit(1), gitattributes(5) and git-var(1)
// name them), and every other variable git, or what it starts for an
// init, an add or a commit, reads from the environment, decided once for
// the git that makes a first commit as the person's own (the Person runs:
// init, the add, the commit and its identity questions). A variable git adds later is decided here before
// its test passes (TestEveryGitVariableIsDecided).
//
//   - envPassed: the person's setting, which changes what init, the add or
//     the commit do for them (or what the gits their hooks run do),
//     handed on from the server's environment as it is.
//   - envNever: it says where the repository, its index or its objects
//     are, changes how Conductor's own arguments (its pathspecs) are read,
//     or is git's own way of talking to the gits it starts: the folder,
//     opened by its handle, alone says where the repository is.
//   - envLeftOut: set by Conductor, or of no use where nobody is there (a
//     pager, an editor, a prompt, trace output), or nothing init, add or
//     commit read.
type envGroup int

const (
	envPassed envGroup = iota + 1
	envNever
	envLeftOut
)

// gitEnvironment is the table: a name, or a family's prefix ending in _
// (GIT_CONFIG_KEY_<n>), and its group.
var gitEnvironment = map[string]envGroup{
	// The person's settings files, and the settings and identity they give
	// by environment.
	"GIT_CONFIG_GLOBAL":   envPassed,
	"GIT_CONFIG_SYSTEM":   envPassed,
	"GIT_CONFIG_NOSYSTEM": envPassed,
	"GIT_CONFIG_COUNT":    envPassed,
	"GIT_CONFIG_KEY_":     envPassed,
	"GIT_CONFIG_VALUE_":   envPassed,
	"GIT_AUTHOR_NAME":     envPassed,
	"GIT_AUTHOR_EMAIL":    envPassed,
	"GIT_COMMITTER_NAME":  envPassed,
	"GIT_COMMITTER_EMAIL": envPassed,
	// What a new repository is made with, and what is read into it.
	"GIT_TEMPLATE_DIR":       envPassed,
	"GIT_DEFAULT_HASH":       envPassed,
	"GIT_DEFAULT_REF_FORMAT": envPassed,
	"GIT_INDEX_VERSION":      envPassed,
	"GIT_ATTR_NOSYSTEM":      envPassed,
	"GIT_EXEC_PATH":          envPassed,
	// What the gits the person's hooks run reach, as theirs do.
	"GIT_ALLOW_PROTOCOL":                    envPassed,
	"GIT_PROTOCOL_FROM_USER":                envPassed,
	"GIT_NO_LAZY_FETCH":                     envPassed,
	"GIT_OPTIONAL_LOCKS":                    envPassed,
	"GIT_SSH":                               envPassed,
	"GIT_SSH_COMMAND":                       envPassed,
	"GIT_SSH_VARIANT":                       envPassed,
	"GIT_PROXY_COMMAND":                     envPassed,
	"GIT_PROXY_SSL_CAINFO":                  envPassed,
	"GIT_PROXY_SSL_CERT":                    envPassed,
	"GIT_PROXY_SSL_CERT_PASSWORD_PROTECTED": envPassed,
	"GIT_PROXY_SSL_KEY":                     envPassed,
	"GIT_SSL_CAINFO":                        envPassed,
	"GIT_SSL_CAPATH":                        envPassed,
	"GIT_SSL_CERT":                          envPassed,
	"GIT_SSL_CERT_PASSWORD_PROTECTED":       envPassed,
	"GIT_SSL_CERT_TYPE":                     envPassed,
	"GIT_SSL_CIPHER_LIST":                   envPassed,
	"GIT_SSL_KEY":                           envPassed,
	"GIT_SSL_KEY_TYPE":                      envPassed,
	"GIT_SSL_NO_VERIFY":                     envPassed,
	"GIT_SSL_VERSION":                       envPassed,
	"GIT_HTTP_KEEPALIVE_COUNT":              envPassed,
	"GIT_HTTP_KEEPALIVE_IDLE":               envPassed,
	"GIT_HTTP_KEEPALIVE_INTERVAL":           envPassed,
	"GIT_HTTP_LOW_SPEED_LIMIT":              envPassed,
	"GIT_HTTP_LOW_SPEED_TIME":               envPassed,
	"GIT_HTTP_MAX_REQUESTS":                 envPassed,
	"GIT_HTTP_PROXY_AUTHMETHOD":             envPassed,
	"GIT_HTTP_USER_AGENT":                   envPassed,
	"GIT_CURL_FTP_NO_EPSV":                  envPassed,

	// Where the repository, its index or its objects are.
	"GIT_DIR":                          envNever,
	"GIT_WORK_TREE":                    envNever,
	"GIT_INDEX_FILE":                   envNever,
	"GIT_OBJECT_DIRECTORY":             envNever,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": envNever,
	"GIT_COMMON_DIR":                   envNever,
	"GIT_NAMESPACE":                    envNever,
	"GIT_CEILING_DIRECTORIES":          envNever,
	"GIT_DISCOVERY_ACROSS_FILESYSTEM":  envNever,
	"GIT_SHALLOW_FILE":                 envNever,
	"GIT_GRAFT_FILE":                   envNever,
	"GIT_QUARANTINE_PATH":              envNever,
	"GIT_REPLACE_REF_BASE":             envNever,
	"GIT_NO_REPLACE_OBJECTS":           envNever,
	"GIT_CONFIG":                       envNever, // git config's own file, in place of the repository's
	"GIT_ATTR_SOURCE":                  envNever, // attributes from a tree, not the folder's
	// How Conductor's own arguments are read: its pathspecs mean what it wrote.
	"GIT_LITERAL_PATHSPECS": envNever,
	"GIT_GLOB_PATHSPECS":    envNever,
	"GIT_NOGLOB_PATHSPECS":  envNever,
	"GIT_ICASE_PATHSPECS":   envNever,
	"GIT_PREFIX":            envNever,
	// git's own, to the gits it starts.
	"GIT_CONFIG_PARAMETERS": envNever,
	"GIT_PROTOCOL":          envNever,
	"GIT_REFLOG_ACTION":     envNever,
	"GIT_DIFF_PATH_COUNTER": envNever,
	"GIT_DIFF_PATH_TOTAL":   envNever,
	"GIT_REDIRECT_STDIN":    envNever,
	"GIT_REDIRECT_STDOUT":   envNever,
	"GIT_REDIRECT_STDERR":   envNever,

	// Set by Conductor, or nobody is there.
	"GIT_TERMINAL_PROMPT": envLeftOut,
	"GIT_ASKPASS":         envLeftOut,
	"GIT_EDITOR":          envLeftOut,
	"GIT_SEQUENCE_EDITOR": envLeftOut,
	"GIT_PAGER":           envLeftOut,
	"GIT_GUITOOL":         envLeftOut,
	"GIT_PROGRESS_DELAY":  envLeftOut,
	"GIT_FLUSH":           envLeftOut,
	"GIT_ADVICE":          envLeftOut,
	// The author's and committer's dates: one fixed time stamped on every
	// first commit, none a person keeps in a server's environment.
	"GIT_AUTHOR_DATE":    envLeftOut,
	"GIT_COMMITTER_DATE": envLeftOut,
	// git var's names, which git works out and reads from no variable.
	"GIT_AUTHOR_IDENT":    envLeftOut,
	"GIT_COMMITTER_IDENT": envLeftOut,
	"GIT_DEFAULT_BRANCH":  envLeftOut,
	"GIT_ATTR_GLOBAL":     envLeftOut,
	"GIT_ATTR_SYSTEM":     envLeftOut,
	"GIT_SHELL_PATH":      envLeftOut,
	// Trace output, which nobody reads here.
	"GIT_TRACE":                envLeftOut,
	"GIT_TRACE2":               envLeftOut,
	"GIT_TRACE2_BRIEF":         envLeftOut,
	"GIT_TRACE2_CONFIG_PARAMS": envLeftOut,
	"GIT_TRACE2_DST_DEBUG":     envLeftOut,
	"GIT_TRACE2_ENV_VARS":      envLeftOut,
	"GIT_TRACE2_EVENT":         envLeftOut,
	"GIT_TRACE2_EVENT_BRIEF":   envLeftOut,
	"GIT_TRACE2_EVENT_NESTING": envLeftOut,
	"GIT_TRACE2_PERF":          envLeftOut,
	"GIT_TRACE2_PERF_BRIEF":    envLeftOut,
	"GIT_TRACE_CURL":           envLeftOut,
	"GIT_TRACE_CURL_NO_DATA":   envLeftOut,
	"GIT_TRACE_FSMONITOR":      envLeftOut,
	"GIT_TRACE_PACKET":         envLeftOut,
	"GIT_TRACE_PACKFILE":       envLeftOut,
	"GIT_TRACE_PACK_ACCESS":    envLeftOut,
	"GIT_TRACE_PERFORMANCE":    envLeftOut,
	"GIT_TRACE_REDACT":         envLeftOut,
	"GIT_TRACE_REFS":           envLeftOut,
	"GIT_TRACE_SETUP":          envLeftOut,
	"GIT_TRACE_SHALLOW":        envLeftOut,
	// Nothing init, the add or the commit read.
	"GIT_COMMIT_GRAPH_PARANOIA":         envLeftOut,
	"GIT_REF_PARANOIA":                  envLeftOut,
	"GIT_DIFF_OPTS":                     envLeftOut,
	"GIT_EXTERNAL_DIFF":                 envLeftOut,
	"GIT_EXTERNAL_DIFF_TRUST_EXIT_CODE": envLeftOut,
	"GIT_MERGE_VERBOSITY":               envLeftOut,
	"GIT_NOTES_DISPLAY_REF":             envLeftOut,
	"GIT_NOTES_REF":                     envLeftOut,
	"GIT_NOTES_REWRITE_MODE":            envLeftOut,
	"GIT_NOTES_REWRITE_REF":             envLeftOut,
	"GIT_PRINT_SHA1_ELLIPSIS":           envLeftOut,
	"GIT_PUSH_CERT_NONCE":               envLeftOut,
	"GIT_PUSH_CERT_NONCE_SLOP":          envLeftOut,
	"GIT_PUSH_CERT_NONCE_STATUS":        envLeftOut,

	// Beside git's own: what git, or what it starts for an init, an add or
	// a commit (a hook, a signing program), reads from the environment.
	// The address git takes when user.email is not set, and the commit's
	// time zone: the person's.
	"EMAIL": envPassed,
	"TZ":    envPassed,
	// Where the person's settings are, who they are to git's guess of a
	// name and an address, and which git and which programs their hooks
	// run (the server's PATH, as every child of Conductor gets it), the
	// shell a hook's script names, the temporary folder: the person's, as
	// every child of Conductor gets them.
	"HOME":            envPassed,
	"XDG_CONFIG_HOME": envPassed,
	"USER":            envPassed,
	"LOGNAME":         envPassed,
	"PATH":            envPassed,
	"SHELL":           envPassed,
	"TMPDIR":          envPassed,
	// The person's proxy, which curl, and so git over http and https,
	// takes from the environment (git-config(1), http.proxy; curl(1),
	// ENVIRONMENT: either case, the lower one first, http_proxy in lower
	// case alone), for the gits the person's hooks run: handed on as their
	// shell hands it, HTTP_PROXY too for the other programs a hook runs.
	// An address can carry a name and a password: it is the person's own,
	// handed to the person's own git and hooks alone (personEnvironment,
	// the Person runs: never a check's git nor any other child), and never
	// shown: a refusal that carries git's line has it masked
	// (maskProxies).
	"http_proxy":  envPassed,
	"HTTP_PROXY":  envPassed,
	"https_proxy": envPassed,
	"HTTPS_PROXY": envPassed,
	"all_proxy":   envPassed,
	"ALL_PROXY":   envPassed,
	"no_proxy":    envPassed,
	"NO_PROXY":    envPassed,
	// A signing program's reach to the person's agent, handed to the
	// commit (signerReach): gpg's home, where its agent's socket is, and
	// the ssh agent's socket.
	"GNUPGHOME":     envPassed,
	"SSH_AUTH_SOCK": envPassed,
	// Nobody is there: no terminal for gpg to ask on, no window for an
	// askpass program or a pinentry of the commit's own (the person's
	// gpg-agent asks on the display it was started with), no editor, no
	// pager; gpg 2.1 and later read no GPG_AGENT_INFO; USERNAME is
	// Windows' and git there reads it, not here.
	"GPG_TTY":         envLeftOut,
	"GPG_AGENT_INFO":  envLeftOut,
	"SSH_ASKPASS":     envLeftOut,
	"DISPLAY":         envLeftOut,
	"WAYLAND_DISPLAY": envLeftOut,
	"VISUAL":          envLeftOut,
	"EDITOR":          envLeftOut,
	"PAGER":           envLeftOut,
	"USERNAME":        envLeftOut,
	// Set by Conductor: the C locale (LC_ALL), whatever LANG and LC_* say,
	// since Conductor reads git's words.
	"LANG":   envLeftOut,
	"LC_ALL": envLeftOut,
	"LC_":    envLeftOut,
}

// personEnvironment is what the server's environment gives the git that
// makes a first commit as the person's own: every variable of
// gitEnvironment's envPassed group the server has, as it is, a family
// (GIT_CONFIG_KEY_<n>, GIT_CONFIG_VALUE_<n>) by each of its members.
// GIT_CONFIG_COUNT and the keys and values git reads below it pass
// whatever the count: one git calls bogus is git's to refuse, in its own
// words.
func personEnvironment() map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		name, value, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if passedVariable(name) {
			out[name] = value
		}
	}
	return out
}

// settingsByEnvironment is the server's settings given by environment
// (GIT_CONFIG_COUNT and every GIT_CONFIG_KEY_<n> and GIT_CONFIG_VALUE_<n>),
// as they are: what the looks at a folder before a first commit, and the
// launch's own look after it, read beside the settings files' places
// (personSettings), so that they judge the folder by the settings the
// person's git has. Their own -c settings (gitcli's safeConfig), which
// git reads after these, still win.
func settingsByEnvironment() map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		name, value, ok := strings.Cut(kv, "=")
		if ok && (name == "GIT_CONFIG_COUNT" || isMember(name, "GIT_CONFIG_KEY_") || isMember(name, "GIT_CONFIG_VALUE_")) {
			out[name] = value
		}
	}
	return out
}

// isMember says name is prefix and a number.
func isMember(name, prefix string) bool {
	n, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return false
	}
	_, err := strconv.Atoi(n)
	return err == nil
}

// passedVariable says name is in gitEnvironment's envPassed group, by
// itself or as a member of a family (a prefix ending in _ and a number).
func passedVariable(name string) bool {
	if g, ok := gitEnvironment[name]; ok {
		return g == envPassed && !strings.HasSuffix(name, "_")
	}
	for prefix, g := range gitEnvironment {
		if g != envPassed || !strings.HasSuffix(prefix, "_") {
			continue
		}
		if isMember(name, prefix) {
			return true
		}
	}
	return false
}

// proxyVariables are the proxy variables of gitEnvironment.
var proxyVariables = []string{"http_proxy", "HTTP_PROXY", "https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY", "no_proxy", "NO_PROXY"}

// maskProxies is words with every part of each proxy address of the
// server's environment put as [proxy] (proxyParts): git's line in a
// refusal, curl's ("Could not resolve proxy: <host>", "Failed to connect
// to <host> port <port>") or a hook's, never shows the person's proxy.
// The longest part is put first, so that a shorter one leaves nothing of
// a longer behind; a part is never looked for inside a [proxy] already
// put. no_proxy's entries are the hosts the person does not send through
// the proxy, no part of its address, and are left as they are.
func maskProxies(words string) string {
	var parts []proxyPart
	for _, name := range proxyVariables {
		if v := os.Getenv(name); v != "" && !strings.HasPrefix(strings.ToLower(name), "no_") {
			parts = append(parts, proxyParts(v)...)
		}
	}
	slices.SortStableFunc(parts, func(a, b proxyPart) int { return len(b.text) - len(a.text) })
	for _, p := range parts {
		words = maskOutside(words, p)
	}
	return words
}

// proxyPart is a part of a proxy's address and how it is found: as it
// stands (whole), or only where it stands as a whole host, name or
// password (bounded, by what cannot be part of one: hostChars).
type proxyPart struct {
	text    string
	whole   bool
	hostish string
}

// proxyParts are the parts of a proxy's address v, read as git and curl
// read it (a scheme or none, a name and a password or not, a port or
// not, an IPv6 host in brackets): the whole value, name:password,
// host:port, the host (in brackets too, for an IPv6 one), the name and
// the password.
func proxyParts(v string) []proxyPart {
	parts := []proxyPart{{text: v, whole: true}}
	raw := v
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return parts
	}
	rest := strings.SplitN(strings.SplitN(raw, "://", 2)[1], "/", 2)[0]
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		parts = append(parts, proxyPart{text: rest[:at], whole: true})
	}
	host := u.Hostname()
	chars := hostChars
	if strings.Contains(host, ":") {
		chars = ipv6Chars
		parts = append(parts, proxyPart{text: "[" + host + "]", hostish: chars})
	}
	if u.Host != "" && u.Host != host {
		parts = append(parts, proxyPart{text: u.Host, hostish: chars})
	}
	if host != "" {
		parts = append(parts, proxyPart{text: host, hostish: chars})
	}
	if u.User != nil {
		if name := u.User.Username(); name != "" {
			parts = append(parts, proxyPart{text: name, hostish: userChars})
		}
		if pw, ok := u.User.Password(); ok && pw != "" {
			parts = append(parts, proxyPart{text: pw, hostish: userChars})
		}
	}
	return parts
}

// What can be part of a host name (letters, digits, '.' and '-'; and ':'
// for an IPv6 address), and of a name or a password as a line shows it:
// a part is masked only where the characters on either side of it are
// none of these (a host may be followed by a sentence's last '.').
const (
	hostChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-"
	ipv6Chars = hostChars + ":"
	userChars = hostChars + "_~%+!$&'*="
)

// maskOutside puts p as [proxy] in words, outside the [proxy] already put.
func maskOutside(words string, p proxyPart) string {
	segments := strings.Split(words, "[proxy]")
	for i, seg := range segments {
		if p.whole {
			segments[i] = strings.ReplaceAll(seg, p.text, "[proxy]")
		} else {
			segments[i] = maskBounded(seg, p.text, p.hostish)
		}
	}
	return strings.Join(segments, "[proxy]")
}

// maskBounded puts part as [proxy] in s wherever it stands whole: the
// character before it and the one after it are not in chars (a '.' after
// it counts as none when what follows the '.' is not in chars either).
// A host is found whatever its case.
func maskBounded(s, part, chars string) string {
	if part == "" {
		return s
	}
	in := func(i int) bool { return i >= 0 && i < len(s) && strings.IndexByte(chars, s[i]) >= 0 }
	lower, find := strings.ToLower(s), strings.ToLower(part)
	if len(lower) != len(s) {
		lower, find = s, part
	}
	var b strings.Builder
	from := 0
	for {
		at := strings.Index(lower[from:], find)
		if at < 0 {
			b.WriteString(s[from:])
			return b.String()
		}
		at += from
		end := at + len(find)
		after := in(end) && !(s[end] == '.' && !in(end+1))
		if in(at-1) || after {
			b.WriteString(s[from : at+1])
			from = at + 1
			continue
		}
		b.WriteString(s[from:at])
		b.WriteString("[proxy]")
		from = end
	}
}
