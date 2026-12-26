//go:build !windows

package glfw

// Mica is Windows' own (worklog_mica_windows.go): elsewhere a window is made
// as Fyne makes it.

func (w *window) worklogAskForMica() {}

func (w *window) worklogShowMica() {}
