//go:build !windows

package backend

import (
	"errors"
	"os/exec"
	"runtime"
	"strings"
)

// openTerminal uses Terminal on a Mac, and the usual command elsewhere.
func openTerminal(dir, line string) error {
	quoted := "'" + strings.ReplaceAll(dir, "'", `'\''`) + "'"
	script := "cd " + quoted + " && " + line
	if runtime.GOOS == "darwin" {
		text := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(script)
		return exec.Command("osascript", "-e", `tell application "Terminal" to do script "`+text+`"`,
			"-e", `tell application "Terminal" to activate`).Run()
	}
	path, err := exec.LookPath("x-terminal-emulator")
	if err != nil {
		return errors.New("no terminal was found to open")
	}
	cmd := exec.Command(path, "-e", "sh", "-c", script+"; exec sh")
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
