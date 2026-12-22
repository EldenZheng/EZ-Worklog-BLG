package logwork

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
)

// The reminder belongs on the saved bubble; the optional input sits below
// the remarks in both the new-entry form and the saved-entry popup. A link to
// something else than a recording says so under it.
func meetingRecordingField(entry *widget.Entry) fyne.CanvasObject {
	caption := widget.NewLabelWithStyle("Meeting recording link (optional)", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	wrong := canvas.NewText("", theme.Color(theme.ColorNameWarning))
	wrong.TextSize = theme.CaptionTextSize()
	line := container.New(layout.NewCustomPaddedLayout(0, 0, theme.InnerPadding(), 0), wrong)
	box := container.NewVBox(caption, entry, line)
	check := func(link string) {
		say := backend.NotARecording(link)
		line.Hidden = say == ""
		wrong.Text = say
		box.Refresh()
	}
	entry.OnChanged = check
	check(entry.Text)
	return box
}
