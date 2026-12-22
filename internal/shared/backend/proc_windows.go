//go:build windows

package backend

import (
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// hideConsole prevents gh (a console program) from popping a cmd window on
// every invocation, which otherwise flashes hundreds of windows and can crash
// the GUI when many run at once.
func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}

// startWithChildren starts cmd with no console window and in a job of its own,
// so kill ends it with everything it started: an npm program is a .cmd shim
// with the real one below it, and an agent has shells and builds of its own.
// Windows closes the job with the app, so none of them outlive a crash.
func startWithChildren(cmd *exec.Cmd) (kill func(), err error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	hideConsole(cmd)
	if err = cmd.Start(); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		windows.CloseHandle(process)
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		windows.CloseHandle(job)
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = windows.TerminateJobObject(job, 1)
			windows.CloseHandle(job)
		})
	}, nil
}

// MaximizeAppWindow tells Windows to fill the working area with the window
// carrying this title — the same effect as clicking the maximise button.
//
// fyne 2.8 has no Maximise() method; SetFullScreen takes the title bar with it,
// which is not what the user asked for. FindWindow + ShowWindow(SW_MAXIMIZE)
// keeps the frame and honours the taskbar.
//
// The window has to be up before this is called, so it goes in a goroutine
// scheduled a beat after ShowAndRun. A miss (title not found yet) is silent
// rather than an error, because the app is still perfectly usable at the
// default size — this is only a nicety.
func MaximizeAppWindow(title string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	findWindowW := user32.NewProc("FindWindowW")
	showWindow := user32.NewProc("ShowWindow")

	ptr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	hwnd, _, _ := findWindowW.Call(0, uintptr(unsafe.Pointer(ptr)))
	if hwnd == 0 {
		return
	}
	const swMaximize = 3
	showWindow.Call(hwnd, swMaximize)
}
