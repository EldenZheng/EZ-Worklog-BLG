package backend

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var (
	sessionIDRe = regexp.MustCompile(`^[0-9a-zA-Z-]{8,64}$`)
	modelRe     = regexp.MustCompile(`^[0-9a-zA-Z][0-9a-zA-Z._:/\[\]-]{0,79}$`)
)

// terminalCommand is the command line that opens a chat in a terminal. A
// session ID and a model are checked first, as they go on a command line.
func terminalCommand(o ChatOptions) (string, error) {
	if o.SessionID != "" && !sessionIDRe.MatchString(o.SessionID) {
		return "", fmt.Errorf("%q is not a session ID", o.SessionID)
	}
	if o.Model != "" && !modelRe.MatchString(o.Model) {
		return "", fmt.Errorf("%q is not a model", o.Model)
	}
	var args []string
	switch o.Agent {
	case AgentClaude:
		args = []string{"claude"}
		if o.SessionID != "" {
			args = append(args, "--resume", o.SessionID)
		}
		if !o.Limited {
			args = append(args, "--dangerously-skip-permissions")
		}
		if o.Remote {
			args = append(args, "--remote-control")
		}
	case AgentCodex:
		args = []string{"codex"}
		if o.SessionID != "" {
			args = append(args, "resume", o.SessionID)
		}
		if !o.Limited {
			args = append(args, "--dangerously-bypass-approvals-and-sandbox")
		}
	default:
		return "", fmt.Errorf("%s cannot be opened in a terminal", o.Agent)
	}
	if o.Model != "" && o.Model != claudeDefaultModel {
		args = append(args, "--model", o.Model)
	}
	return strings.Join(args, " "), nil
}

// OpenChatInTerminal opens a chat in a terminal window, in its folder.
func OpenChatInTerminal(o ChatOptions) error {
	line, err := terminalCommand(o)
	if err != nil {
		return err
	}
	return OpenInTerminal(o.Dir, line)
}

// OpenInTerminal runs a command line in a new terminal window, in dir. The
// line is one of the app's own or one the user typed in Settings: never text
// from an issue. A variable so tests can stand in for it.
var OpenInTerminal = func(dir, line string) error {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("the folder %s is not there any more", dir)
	}
	return openTerminal(dir, line)
}
