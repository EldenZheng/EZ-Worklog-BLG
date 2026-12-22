package widget

// Worklog patch, copied into the private Fyne build by tools/patchfyne. The go tool
// skips folders that start with "_", so this file only builds there.

import "fyne.io/fyne/v2"

// worklogWrapSpacing is the room a RichText leaves between the rows one
// paragraph wraps onto: what its theme gives with a WorklogWrapSpacing method,
// 0 for any other theme, which leaves the text as Fyne draws it.
func worklogWrapSpacing(th fyne.Theme) float32 {
	if spaced, ok := worklogTheme(th).(interface{ WorklogWrapSpacing() float32 }); ok {
		return spaced.WorklogWrapSpacing()
	}
	return 0
}

// worklogTheme is the theme a ThemeOverride was given: the override wraps it
// (featureTheme), which hides the theme's own methods from a type assertion.
func worklogTheme(th fyne.Theme) fyne.Theme {
	for {
		inner, ok := th.(interface{ WorklogInner() fyne.Theme })
		if !ok {
			return th
		}
		th = inner.WorklogInner()
	}
}
