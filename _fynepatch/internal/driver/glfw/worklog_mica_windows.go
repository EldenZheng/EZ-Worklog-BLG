package glfw

import (
	"fmt"
	"syscall"
	"unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/internal/painter/gl"

	"github.com/go-gl/glfw/v3.4/glfw"
	"golang.org/x/sys/windows"
)

// Mica is a window background Windows 11 draws itself: the desktop's wallpaper,
// blurred and tinted, plain while another window is in front. It shows through
// wherever the window paints nothing, so a window with Mica is made
// see-through and leaves its background unpainted. A window that does not ask
// for it is made and painted as Fyne does.

const (
	// Windows 11 22H2, the first to give Mica to any window that asks.
	worklogMicaBuild = 22621

	dwmSystemBackdropType = 38 // DWMWA_SYSTEMBACKDROP_TYPE
	// DWMSBT_TABBEDWINDOW, Mica Alt: more of the wallpaper's colour than plain
	// Mica, on a darker base. Plain Mica's, #202020, is all but the grey of the
	// app's panels, which would no longer stand out.
	dwmMicaAlt = 4
)

// WorklogMicaReady says this Windows can put Mica behind the window.
func (w *window) WorklogMicaReady() bool {
	_, _, build := windows.RtlGetNtVersionNumbers()
	return gl.WorklogSeesThrough && build >= worklogMicaBuild
}

// WorklogMica asks for Mica behind the window. It comes before the window is
// first shown: only as it is made can a window be made see-through.
func (w *window) WorklogMica() {
	w.worklogMica = w.WorklogMicaReady()
}

// worklogAskForMica comes just before the window is made. GLFW keeps what it
// is asked for one window for the next, so a solid window says so too.
func (w *window) worklogAskForMica() {
	seeThrough := glfw.False
	if w.worklogMica {
		seeThrough = glfw.True
	}
	glfw.WindowHint(glfw.TransparentFramebuffer, seeThrough)
}

// worklogShowMica puts Mica behind the window just made, and has the painter
// leave the background to it. Should Windows refuse, the background is painted.
func (w *window) worklogShowMica() {
	if !w.worklogMica || w.viewport.GetAttrib(glfw.TransparentFramebuffer) != glfw.True {
		return
	}
	backdrop := int32(dwmMicaAlt)
	answer, _, _ := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute").Call(
		uintptr(unsafe.Pointer(w.viewport.GetWin32Window())), dwmSystemBackdropType,
		uintptr(unsafe.Pointer(&backdrop)), unsafe.Sizeof(backdrop))
	result := uint32(answer) // an HRESULT, 0 for done
	if result != 0 {
		fyne.LogError("Windows refused the window Mica", fmt.Errorf("HRESULT %#x", result))
	}
	w.canvas.Painter().(interface{ WorklogSeeThrough(bool) }).WorklogSeeThrough(result == 0)
}
