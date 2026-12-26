package backend

import (
	"fmt"
	"strconv"
	"strings"
)

// agentProc is a program running on this computer, as the system lists it.
type agentProc struct {
	PID, Parent int
	Line        string // its command line
}

// runningChat is the programs running a saved conversation outside the app: the
// agent in a terminal and the shell the app opened it in. The app's own agents
// take their messages as JSON and are ended by the app instead.
func runningChat(procs []agentProc, sessionID string) []agentProc {
	var out []agentProc
	for _, p := range procs {
		if strings.Contains(p.Line, sessionID) && !strings.Contains(p.Line, "--input-format") {
			out = append(out, p)
		}
	}
	return out
}

// chatRoots are those of procs not started by another of them: ending each with
// what it started ends them all.
func chatRoots(procs []agentProc) []agentProc {
	pids := map[int]bool{}
	for _, p := range procs {
		pids[p.PID] = true
	}
	var roots []agentProc
	for _, p := range procs {
		if !pids[p.Parent] {
			roots = append(roots, p)
		}
	}
	return roots
}

// readProcs reads lines of "pid parent command line" into programs, skipping
// those that are not.
func readProcs(text string) []agentProc {
	var out []agentProc
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		parent, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			continue
		}
		out = append(out, agentProc{PID: pid, Parent: parent, Line: strings.Join(fields[2:], " ")})
	}
	return out
}

// CloseChatTerminals ends what runs a saved conversation outside the app, such
// as the terminal "Open in terminal" opened, and says how many it ended. The
// conversation's file is kept. A variable so tests can stand in for it.
var CloseChatTerminals = func(sessionID string) (int, error) {
	if !sessionIDRe.MatchString(sessionID) {
		return 0, fmt.Errorf("%q is not a session ID", sessionID)
	}
	procs, err := listProcs(sessionID)
	if err != nil {
		return 0, fmt.Errorf("cannot list what is running: %w", err)
	}
	roots := chatRoots(runningChat(procs, sessionID))
	for _, p := range roots {
		if err := endProc(p.PID); err != nil {
			return 0, fmt.Errorf("cannot end %s: %w", strings.Fields(p.Line)[0], err)
		}
	}
	return len(roots), nil
}
