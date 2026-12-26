package shell

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/backend"
)

// Mica is Windows 11's own window background: the wallpaper, blurred and
// tinted. Windows draws it behind the window, and it shows in the gaps between
// panels, where the app paints nothing. Without the tick in Settings > Window
// the window is solid, as it always was.

// micaWindow is a window that can have Mica behind it, as one made by the
// app's own Fyne can (_fynepatch/internal/driver/glfw/worklog_mica_windows.go).
type micaWindow interface {
	WorklogMicaReady() bool
	WorklogMica()
}

// HasMica says w can have Mica behind it. It takes Windows 11 22H2.
func HasMica(w fyne.Window) bool {
	m, ok := w.(micaWindow)
	return ok && m.WorklogMicaReady()
}

// ShowMica puts Mica behind w when the settings ask for it. It comes before w
// is shown: a window is made see-through, or solid, for good.
func ShowMica(w fyne.Window, cfg backend.Config) {
	if cfg.Mica && !cfg.BlackTheme && HasMica(w) {
		w.(micaWindow).WorklogMica()
	}
}

// micaShows says the window of c leaves its background to Mica, so a picture
// of it has gaps in it, and its alpha says where.
func micaShows(c fyne.Canvas) bool {
	b, ok := c.(interface{ WorklogBackdrop() bool })
	return ok && b.WorklogBackdrop()
}

// WindowBackground is the fill for what hides content by looking like the bare
// window, such as the strip above a pinned day heading. On Mica it clears what
// is under it, where the theme's background would be painted as a solid patch.
func WindowBackground() color.Color {
	return windowBackground{theme.Color(theme.ColorNameBackground)}
}

type windowBackground struct{ color.Color }

// WorklogWindowBackground marks the fill for the app's own Fyne
// (_fynepatch/internal/painter/gl/worklog_see_through.go).
func (windowBackground) WorklogWindowBackground() {}
