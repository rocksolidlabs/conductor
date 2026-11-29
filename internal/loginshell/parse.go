package loginshell

import "strings"

// dsclShell reads the shell out of dscl's answer ("UserShell: /bin/zsh").
func dsclShell(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(line, "UserShell:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// passwdShell returns the shell of the passwd line whose uid is uid.
func passwdShell(text, uid string) string {
	for _, line := range strings.Split(text, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), ":")
		if len(f) == 7 && f[2] == uid {
			return f[6]
		}
	}
	return ""
}
