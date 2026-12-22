package tests

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"

	"worklog/internal/menus/logwork"
)

const parentHint = "Leave blank to create one, or paste an issue link"

// labelStarting is the first text in o that starts with prefix, "" for none.
func labelStarting(o fyne.CanvasObject, prefix string) string {
	for _, text := range labels(o) {
		if strings.HasPrefix(text, prefix) {
			return text
		}
	}
	return ""
}

// A meeting names the issue its Worklog goes under, or says the title of the
// Task a push makes for it. A title copied from a calendar loses the spaces
// and marks that do not show, and a link that is not a recording is called
// out under its field.
func TestMeetingFormNamesItsParent(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	manualKindPicker(t, ui.Win.Content()).SetSelected("Meeting")
	form := ui.Win.Content()
	parent := entryByPlaceholder(form, parentHint)
	if parent == nil {
		t.Fatal("a meeting needs the Parent issue field")
	}
	title := entryByPlaceholder(form, "Meeting title (e.g. Sprint planning)")
	title.SetText("Sprint\u00a0planning\u200b \u2022 week\u202f2\ufe0f")
	if title.Text != "Sprint planning \u2022 week 2" {
		t.Fatalf("pasted title kept what does not show: %q", title.Text)
	}
	note := labelStarting(form, "New parent Task: ")
	if !strings.Contains(note, "Meeting: ") || !strings.Contains(note, "Sprint planning") {
		t.Fatalf("the line under the field should name the new Task, got %q", note)
	}

	parent.SetText("not a link")
	if labelStarting(form, "Not an issue link yet.") == "" {
		t.Fatal("a parent that is no issue should be called out")
	}
	parent.SetText("https://github.com/acme/tracker/issues/7")
	if labelStarting(form, "Goes under acme/tracker#7") == "" {
		t.Fatal("a named parent should be the one used")
	}

	recording := entryByPlaceholder(form, "https://… (meeting recording)")
	recording.SetText("https://meet.google.com/abc-defg-hij")
	joins := "This link joins the meeting. Paste the link to its recording."
	if !contains(labels(form), joins) {
		t.Fatal("a join link should be called out as no recording")
	}
	recording.SetText("https://drive.google.com/file/d/abc/view")
	if contains(labels(form), joins) {
		t.Fatal("a recording should clear the warning")
	}

	entryByPlaceholder(form, "minutes").SetText("30")
	entryByPlaceholder(form, "- one bullet per thing done; this becomes the worklog remarks").SetText("- planned the sprint")
	tapButton(t, form, "Save draft")
	rows, err := ui.Store.ReadRows()
	if err != nil || len(rows) != 1 {
		t.Fatalf("meeting draft missing: %v %v", rows, err)
	}
	if rows[0]["parent_issue"] != "acme/tracker#7" || rows[0]["meeting_title"] != "Sprint planning \u2022 week 2" {
		t.Fatalf("parent or title not saved: %v", rows[0])
	}

	editor := logwork.RowEditor(ui, rows[0], func() {}, func() {}).All()
	again := entryByPlaceholder(editor, parentHint)
	if again == nil || again.Text != "acme/tracker#7" {
		t.Fatal("the editor should reopen with the parent named")
	}
	again.SetText("")
	if labelStarting(editor, "New parent Task: ") == "" {
		t.Fatal("cleared, the editor should say the Task a push makes")
	}
	tapButton(t, editor, "Save")
	rows, _ = ui.Store.ReadRows()
	if rows[0]["parent_issue"] != "" {
		t.Fatalf("clearing the parent was not saved: %v", rows[0])
	}

	// Where the last push filed it shows on the saved bubble.
	rows[0]["parent_ref"] = "acme/tracker#9"
	if !contains(labels(logwork.RowTile(ui, rows[0], func() {})), "Parent #9") {
		t.Fatal("the saved meeting should link its parent")
	}
}
