//go:build !windows

package backend

import (
	"os/exec"
	"sync"
	"syscall"
)

// hideConsole is a no-op off Windows.
func hideConsole(cmd *exec.Cmd) {}

// startWithChildren starts cmd in a process group of its own, so kill ends it
// with everything it started.
func startWithChildren(cmd *exec.Cmd) (kill func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	}, nil
}

// MaximizeAppWindow is a no-op off Windows. Other platforms already have a
// working maximise gesture from their own window manager.
func MaximizeAppWindow(string) {}
