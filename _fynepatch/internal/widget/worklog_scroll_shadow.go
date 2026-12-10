package widget

// Worklog patch, copied into the private Fyne build by tools/patchfyne. The go tool
// skips folders that start with "_", so this file only builds there.

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/internal/cache"
)

// worklogShowShadow shows one of a scroll's edge shades, first giving it the
// scroll's theme again if it lost it. A shade stays hidden while its edge is
// at rest, so nothing draws it and its renderer expires after a minute, and
// Fyne forgets an expired widget's theme override with it. Shown again, it
// was built in the app's theme: a scroll whose override drops the shade
// (shell.NoScrollShadow, as in a Kanban column) grew a dark line along that
// edge once it had sat at rest for a while.
func (r *scrollContainerRenderer) worklogShowShadow(shade fyne.CanvasObject) {
	if shade.Visible() {
		return
	}
	if cache.WidgetTheme(shade) == nil {
		cache.OverrideThemeMatchingScope(shade, r.scroll)
	}
	shade.Show()
}
