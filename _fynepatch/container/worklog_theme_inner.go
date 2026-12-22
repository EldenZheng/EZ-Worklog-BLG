package container

// Worklog patch, copied into the private Fyne build by tools/patchfyne. The go tool
// skips folders that start with "_", so this file only builds there.

import "fyne.io/fyne/v2"

// WorklogInner is the theme an override was given, which it wraps to add its
// features. A method of that theme's own beyond fyne.Theme (the chat's
// WorklogTextFont and WorklogWrapSpacing) is reached through it.
func (f *featureTheme) WorklogInner() fyne.Theme { return f.Theme }
