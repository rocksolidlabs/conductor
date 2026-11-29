//go:build !darwin

package loginshell

import (
	"context"
	"os"
	"os/exec"
	"strconv"
)

// accountShell asks the system's record of the account for its shell:
// `getent passwd <uid>`, which reads every source the system's name
// service has (a directory service too), and /etc/passwd itself where
// getent is missing or does not answer. "" when neither names one within
// ctx.
func accountShell(ctx context.Context) string {
	uid := strconv.Itoa(os.Getuid())
	cmd := exec.CommandContext(ctx, "getent", "passwd", uid)
	// A helper of getent's that keeps its output open is not waited for
	// past the bound (os/exec's WaitDelay).
	cmd.WaitDelay = lookupWaitDelay
	if out, err := cmd.Output(); err == nil {
		if sh := passwdShell(string(out), uid); sh != "" {
			return sh
		}
	}
	if ctx.Err() != nil {
		return ""
	}
	b, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return ""
	}
	return passwdShell(string(b), uid)
}
