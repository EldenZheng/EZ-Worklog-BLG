//go:build windows

package backend

import (
	"os/exec"
	"strconv"
)

// listProcs lists the programs whose command line holds text, without the
// PowerShell that looks. text is a checked session ID.
func listProcs(text string) ([]agentProc, error) {
	script := `Get-CimInstance Win32_Process | Where-Object { $_.ProcessId -ne $PID -and $_.CommandLine -and $_.CommandLine.Contains('` + text + `') } | ` +
		`ForEach-Object { "$($_.ProcessId) $($_.ParentProcessId) $($_.CommandLine -replace '\s+', ' ')" }`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	hideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return readProcs(string(out)), nil
}

// endProc ends a program and what it started. Ending the shell a terminal
// window runs closes the window.
func endProc(pid int) error {
	cmd := exec.Command("taskkill.exe", "/PID", strconv.Itoa(pid), "/T", "/F")
	hideConsole(cmd)
	return cmd.Run()
}
