//go:build !windows

package backend

import (
	"os/exec"
	"strings"
	"syscall"
)

// listProcs lists the programs whose command line holds text.
func listProcs(text string) ([]agentProc, error) {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,command=").Output()
	if err != nil {
		return nil, err
	}
	var held []agentProc
	for _, p := range readProcs(string(out)) {
		if strings.Contains(p.Line, text) {
			held = append(held, p)
		}
	}
	return held, nil
}

// endProc asks a program to end. The shell a Mac's Terminal opened it in stays,
// at its prompt.
func endProc(pid int) error {
	return syscall.Kill(pid, syscall.SIGTERM)
}
