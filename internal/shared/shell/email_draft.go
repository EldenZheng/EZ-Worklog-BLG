package shell

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
)

// ShowEmailDraft opens an email the AI drafted, to edit and copy: Log List's
// weekly email and each project's update. again asks the AI for another one.
// Nothing is sent or saved.
func (ui *UI) ShowEmailDraft(title, text string, again func()) {
	body := widget.NewMultiLineEntry()
	body.Wrapping = fyne.TextWrapWord
	body.SetMinRowsVisible(18)
	body.SetText(text)

	var popup *widget.PopUp
	closeBtn := widget.NewButton("Close", func() { ClosePopUp(popup) })
	askAgain := AIButton(widget.NewButton("Ask again", func() {
		ClosePopUp(popup)
		again()
	}))
	copyBtn := widget.NewButtonWithIcon("Copy", theme.ContentCopyIcon(), nil)
	copyBtn.OnTapped = func() {
		app := fyne.CurrentApp()
		app.Clipboard().SetContent(body.Text)
		copyBtn.SetText("Copied")
		time.AfterFunc(backend.CopiedFlash, func() {
			if fyne.CurrentApp() != app {
				return
			}
			fyne.Do(func() {
				if fyne.CurrentApp() == app {
					copyBtn.SetText("Copy")
				}
			})
		})
	}
	popup = ui.ShowLongNotice(title, body, DialogButtons(closeBtn, askAgain, copyBtn))
}
