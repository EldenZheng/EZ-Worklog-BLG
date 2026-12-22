package logwork

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// parentField is the issue a meeting's or bulk review's Worklog goes under:
// one the user names, or none for a Task of its own. The line below says which,
// with the title a new Task would get.
type parentField struct {
	ui    *shell.UI
	entry *widget.Entry
	note  *widget.Label
	View  fyne.CanvasObject
	row   func() backend.Row
}

// newParentField builds the field. row is the entry as it stands in the form,
// read each time the line below is written.
func newParentField(ui *shell.UI, ref string, row func() backend.Row) *parentField {
	f := &parentField{ui: ui, entry: widget.NewEntry(), note: widget.NewLabel(""), row: row}
	f.entry.SetText(ref)
	f.entry.SetPlaceHolder("Leave blank to create one, or paste an issue link")
	f.entry.OnChanged = func(string) { f.refresh() }
	f.note.Wrapping = fyne.TextWrapWord
	f.note.SizeName = theme.SizeNameCaptionText
	f.View = container.NewVBox(shell.Labeled("Parent issue (optional)", f.entry), f.note)
	return f
}

// Ref is the issue named, "" for none.
func (f *parentField) Ref() (string, error) { return issueFieldRef(f.entry.Text) }

// refresh writes what the Worklog will go under.
func (f *parentField) refresh() {
	r := f.row()
	ref, err := f.Ref()
	say := ""
	switch {
	case err != nil:
		say = "Not an issue link yet."
	case ref != "":
		say = "Goes under " + ref + "."
		if title := strings.TrimSpace(f.ui.IssueInfo[ref].Title); title != "" {
			say = "Goes under " + ref + ": " + title
		}
	case r["parent_ref"] != "":
		say = "Goes under " + r["parent_ref"] + "."
	case r["date"] != "" && !backend.SOPApplies(r["date"]):
		say = "No parent is added for this date."
	default:
		say = "New parent Task: " + backend.WorklogParentTitle(f.ui.Cfg, r)
	}
	if say != f.note.Text {
		f.note.SetText(say)
	}
}

// keepTitlePlain takes out what a pasted title holds that does not show, as it
// is pasted, keeping the cursor after the same text. then, if set, runs once
// the title has settled.
func keepTitlePlain(e *widget.Entry, then func()) {
	e.OnChanged = func(text string) {
		if plain := backend.PlainTitle(text); plain != text {
			runes := []rune(text)
			before := string(runes[:min(e.CursorColumn, len(runes))])
			e.SetText(plain) // comes back here with the plain text
			e.CursorColumn = len([]rune(backend.PlainTitle(before)))
			e.Refresh()
			return
		}
		if then != nil {
			then()
		}
	}
}
