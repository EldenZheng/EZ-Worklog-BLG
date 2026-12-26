package tests

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/shell"
)

// field is the entry with that placeholder in the popup on top.
func field(t *testing.T, ui *shell.UI, placeholder string) *widget.Entry {
	t.Helper()
	e, _ := findObject(ui.Win.Canvas().Overlays().Top(), func(o fyne.CanvasObject) bool {
		e, ok := o.(*widget.Entry)
		return ok && strings.HasPrefix(e.PlaceHolder, placeholder)
	}).(*widget.Entry)
	if e == nil {
		t.Fatalf("no field for %q", placeholder)
	}
	return e
}

// choiceWith is the drop-down that offers option.
func choiceWith(t *testing.T, root fyne.CanvasObject, option string) *shell.GoldSelect {
	t.Helper()
	s, _ := findObject(root, func(o fyne.CanvasObject) bool {
		s, ok := o.(*shell.GoldSelect)
		return ok && slices.Contains(s.Options, option)
	}).(*shell.GoldSelect)
	if s == nil {
		t.Fatalf("nothing offers %q", option)
	}
	return s
}

func shownIn(root fyne.CanvasObject, text string) bool {
	return findObject(root, func(o fyne.CanvasObject) bool {
		l, ok := o.(*widget.Label)
		return ok && strings.Contains(l.Text, text)
	}) != nil
}

// An answer that says where it put something offers to keep the place under
// Files, for every chat from then on.
func TestAnswerSavesItsPathToFiles(t *testing.T) {
	ui, agents, clone := sessionsPage(t)
	openChat(t, ui, "Fix the sales total")
	test.Type(messageBox(t, ui), "back my saves up")
	pressButton(t, ui, "Send")
	agent := (*agents)[0]
	root := tempDir(t)
	saves, zip, more := filepath.Join(root, "Saves backup"), filepath.Join(root, "saves.zip"), filepath.Join(root, "more")
	for _, dir := range []string{saves, zip, more} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	agent.answer("I changed `" + filepath.Join(clone, "total.ts") + "`.")
	if hasButton(ui, "Save path to Files") {
		t.Error("an answer that names no place offers to save one")
	}
	agent.answer("Backed up to `" + saves + "`.")
	snapshot(t, ui, "chat-save-path")
	pressButton(t, ui, "Save path to Files")
	if !hasButton(ui, "Saved to Files") || !hasText(ui, "Saves backup") {
		t.Error("the path has no button under Files")
	}
	agent.answer("Again in `" + saves + "`.")
	if hasButton(ui, "Save path to Files") {
		t.Error("a path saved already is offered")
	}
	agent.answer("In " + saves + ", " + zip + " and " + more + ".")
	pressButton(t, ui, "Save paths to Files")
	popup := ui.Win.Canvas().Overlays().Top()
	snapshot(t, ui, "chat-save-paths")
	if shownIn(popup, "Saves backup") {
		t.Error("the one saved already is asked about")
	}
	findObject(popup, func(o fyne.CanvasObject) bool {
		c, ok := o.(*widget.Check)
		return ok && c.Text == "more"
	}).(*widget.Check).SetChecked(false)
	pressButton(t, ui, "Save")
	cfg, _ := ui.Store.LoadConfig()
	var names []string
	for _, f := range cfg.SavedPaths {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"Team rules", "Stock notes", "Saves backup", "saves.zip"}) {
		t.Errorf("saved %q", names)
	}
	if !hasButton(ui, "Save paths to Files") {
		t.Error("the path left out can no longer be saved")
	}

	// Settings, laid out before, has them; + Add starts from the clipboard.
	fyne.CurrentApp().Clipboard().SetContent(`"` + more + `"`)
	chip(t, ui, "+ Add")
	if got := field(t, ui, `D:\notes`).Text; got != more {
		t.Errorf("the form starts on %q", got)
	}
	pressButton(t, ui, "Save")
	if !hasText(ui, "more") {
		t.Error("the path added has no button")
	}
	ui.Tabs.SelectName(shell.SettingsTabName)
	ui.Win.Resize(fyne.NewSize(1300, 4000))
	if !shows(ui, saves) || !shows(ui, more) {
		t.Error("Settings does not list what the chat saved")
	}
}
