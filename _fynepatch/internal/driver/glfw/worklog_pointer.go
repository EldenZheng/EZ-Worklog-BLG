//go:build !wasm && !test_web_driver

package glfw

// Worklog patch, copied into the private Fyne build by tools/patchfyne, which also
// has each window call it. The go tool skips folders that start with "_", so
// this file only builds there.

import "github.com/go-gl/glfw/v3.4/glfw"

// worklogPointer hears the pointer come into the window and leave it. Fyne
// hears only where it moves inside the window, so whatever it was on as it left
// stayed lit until it came back.
func (w *window) worklogPointer(view *glfw.Window, inside bool) {
	if inside {
		// GLFW does not report a pointer that is back where it last saw it, as
		// when a window that covered this one goes away.
		x, y := view.GetCursorPos()
		w.mouseMoved(view, x, y)
		return
	}
	if w.mouseDragged != nil {
		return // a drag goes on outside the window, and is followed there
	}
	w.mousePosUpdateProcessed = true // a move not handled yet would light it again
	w.mouseOut()
	// A tooltip stays up when it loses the pointer to something inside it, so
	// it is told apart from that.
	if tip, ok := w.canvas.Overlays().Top().(interface{ PointerGone() }); ok {
		tip.PointerGone()
	}
}
