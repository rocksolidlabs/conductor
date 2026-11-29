package loginshell

import (
	"context"
	"os/exec"
	"os/user"
)

// accountShell asks Directory Services for the account's UserShell
// (`dscl . -read /Users/<name> UserShell`, which prints "UserShell:
// /bin/zsh"): macOS keeps its accounts there, not in /etc/passwd. "" when
// it does not answer within ctx.
func accountShell(ctx context.Context) string {
	u, err := user.Current()
	if err != nil || u.Username == "" {
		return ""
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/dscl", ".", "-read", "/Users/"+u.Username, "UserShell")
	// A helper that keeps its output open is not waited for past the
	// bound (os/exec's WaitDelay).
	cmd.WaitDelay = lookupWaitDelay
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return dsclShell(string(out))
}
