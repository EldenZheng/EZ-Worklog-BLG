package backend

import (
	"os/exec"
	"strings"
	"syscall"
)

// openTerminal uses Windows Terminal, or a plain console window without it.
// The window stays open after the program ends, so its last words are read.
func openTerminal(dir, line string) error {
	if wt, err := exec.LookPath("wt.exe"); err == nil {
		// Windows Terminal reads ; as the start of another tab's command.
		safe := strings.NewReplacer(";", `\;`)
		cmd := exec.Command(wt)
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `wt.exe -d "` + safe.Replace(strings.TrimSuffix(dir, `\`)) + `" cmd.exe /k ` + safe.Replace(line)}
		if err := cmd.Start(); err == nil {
			go func() { _ = cmd.Wait() }()
			return nil
		}
	}
	cmd := exec.Command("cmd.exe")
	cmd.Dir = dir
	const newConsole = 0x00000010 // CREATE_NEW_CONSOLE
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /k ` + line, CreationFlags: newConsole}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
