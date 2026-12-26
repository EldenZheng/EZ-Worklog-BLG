//go:build !no_glfw && !mobile

package glfw

import (
	"image/color"
	"syscall"
	"testing"
	"unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Windows says when the pointer has left, and the window hears it.
func TestWorklogWindowsReportsThePointerGone(t *testing.T) {
	w := createWindow("Worklog pointer messages")
	h := &hoverableObject{Rectangle: canvas.NewRectangle(color.White)}
	h.SetMinSize(fyne.NewSize(20, 20))
	w.SetContent(container.NewHBox(h))
	w.Resize(fyne.NewSize(60, 40))
	repaintWindow(w)
	const wmMouseMove, wmMouseLeave = 0x0200, 0x02A3
	send := syscall.NewLazyDLL("user32.dll").NewProc("SendMessageW")
	runOnMain(func() {
		window := uintptr(unsafe.Pointer(w.viewport.GetWin32Window()))
		_, _, _ = send.Call(window, wmMouseMove, 0, 9<<16|9)
		require.False(t, w.mousePosUpdateProcessed, "the move was not heard")
		w.processMouseMoved(w.newMousePosX, w.newMousePosY)
		w.mousePosUpdateProcessed = true
		require.NotNil(t, h.popMouseInEvent())

		_, _, _ = send.Call(window, wmMouseLeave, 0, 0)
		assert.NotNil(t, h.popMouseOutEvent(), "still lit with the pointer gone")

		// Back on the very spot it left: the window looks where it is.
		_, _, _ = send.Call(window, wmMouseMove, 0, 9<<16|9)
		assert.False(t, w.mousePosUpdateProcessed, "a pointer that is back is not looked for")
	})
}
