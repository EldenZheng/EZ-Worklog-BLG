package tests

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/settings"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// settingsField is the self-saving field whose placeholder starts with start.
func settingsField(t *testing.T, view fyne.CanvasObject, start string) *settings.SavedField {
	t.Helper()
	fields := settingsFields(view, start)
	if len(fields) == 0 {
		t.Fatalf("no settings field for %q", start)
	}
	return fields[0]
}

func settingsFields(view fyne.CanvasObject, start string) (found []*settings.SavedField) {
	walk(view, func(o fyne.CanvasObject) {
		if f, ok := o.(*settings.SavedField); ok && strings.HasPrefix(f.PlaceHolder, start) {
			found = append(found, f)
		}
	})
	return found
}

func openSettings(t *testing.T, cfg backend.Config) (*shell.UI, fyne.CanvasObject) {
	t.Helper()
	a := test.NewApp()
	t.Cleanup(a.Quit)
	test.ApplyTheme(t, theme.DefaultTheme())
	cfg.GithubAuthor = "sample-user" // no profile detection is needed
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: a.NewWindow("settings"), Cfg: cfg}
	view := settings.BuildSettingsTab(ui)
	ui.Win.SetContent(view)
	ui.Win.Resize(fyne.NewSize(1400, 1000))
	return ui, view
}

func countReloads(t *testing.T, ui *shell.UI) *int {
	t.Helper()
	before := shell.Hooks.KanbanUISourcesChanged
	t.Cleanup(func() { shell.Hooks.KanbanUISourcesChanged = before })
	reloads := 0
	ui.Kanban = &shell.KanbanUI{Ui: ui}
	shell.Hooks.KanbanUISourcesChanged = func(*shell.KanbanUI) { reloads++ }
	return &reloads
}

// A text field saves as it is left, not while it is typed in, and only itself.
func TestSettingsFieldSavesOnceLeft(t *testing.T) {
	ui, view := openSettings(t, backend.Config{Currency: "RM", DisplayCurrency: "USD"})
	owner := settingsField(t, view, "team-alex")
	meeting := settingsField(t, view, "owner/repository")
	ui.Win.Canvas().Focus(meeting)
	test.Type(meeting, "exampleorg")
	ui.Win.Canvas().Focus(owner) // left with a value that cannot be saved
	test.Type(owner, "sample-owner")
	if _, exists := ui.Store.LoadConfig(); exists {
		t.Fatal("half a name was saved")
	}
	if !hasRenderedText(view, "Not saved: enter owner/repo, or leave it blank") {
		t.Fatal("the field does not say why it was not saved")
	}
	ui.Win.Canvas().Unfocus() // as closing the app does
	got, exists := ui.Store.LoadConfig()
	if !exists || got.WorklogOwner != "sample-owner" || got.MeetingRepo != "" || !ui.HasCfg {
		t.Fatalf("leaving the field saved %q and %q", got.WorklogOwner, got.MeetingRepo)
	}

	// Enter saves too, and the warning goes once the value is right.
	ui.Win.Canvas().Focus(meeting)
	test.Type(meeting, "/meetings")
	meeting.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if got, _ := ui.Store.LoadConfig(); got.MeetingRepo != "exampleorg/meetings" || got.WorklogOwner != "sample-owner" {
		t.Fatalf("Enter saved %q", got.MeetingRepo)
	}
	shown := false
	walk(view, func(o fyne.CanvasObject) {
		if box, ok := o.(*fyne.Container); ok && len(box.Objects) == 2 && box.Objects[0] == fyne.CanvasObject(meeting) {
			shown = box.Objects[1].Visible()
		}
	})
	if shown {
		t.Fatal("the warning stayed under a value that was saved")
	}
}

// A field left as it was writes nothing: what it shows may be a default that
// is not in the settings.
func TestSettingsLeftAloneWriteNothing(t *testing.T) {
	ui, view := openSettings(t, backend.Config{Currency: "RM", ProjectURL: "https://github.com/orgs/exampleorg/projects/1"})
	reloads := countReloads(t, ui)
	walk(view, func(o fyne.CanvasObject) {
		if f, ok := o.(*settings.SavedField); ok {
			f.FocusLost()
		}
	})
	if _, exists := ui.Store.LoadConfig(); exists || *reloads != 0 {
		t.Fatalf("saved %v, %d reloads", exists, *reloads)
	}
}

// Dropdowns save as they change, and Settings has no button for it.
func TestSettingsDropdownsSaveAtOnce(t *testing.T) {
	ui, view := openSettings(t, backend.Config{Currency: "RM", DisplayCurrency: "USD"})
	walkRendered(view, func(o fyne.CanvasObject) {
		if s, ok := o.(*shell.GoldSelect); ok && slices.Contains(s.Options, "Reported and Approved") {
			s.SetSelected("Approved")
		}
		if b, ok := o.(*widget.Button); ok && strings.HasPrefix(b.Text, "Save") {
			t.Errorf("Settings has a %q button", b.Text)
		}
	})
	if got, _ := ui.Store.LoadConfig(); got.PushMinutesTo != backend.PushMinutesApproved {
		t.Fatalf("saved %q", got.PushMinutesTo)
	}
}

// Kanban fetches its boards again for a change to them, and for nothing else.
// Without boards of its own it follows the project boards, in Settings too.
func TestSettingsKanbanBoardsSaveThemselves(t *testing.T) {
	const one, two = "https://github.com/orgs/exampleorg/projects/1", "https://github.com/orgs/exampleorg/projects/2"
	ui, view := openSettings(t, backend.Config{Currency: "RM"})
	reloads := countReloads(t, ui)
	projects := settingsField(t, view, "https://github.com/orgs/exampleorg/projects/9")
	projects.SetText("not a board")
	projects.FocusLost()
	if _, exists := ui.Store.LoadConfig(); exists {
		t.Fatal("a line that is no project URL was saved")
	}
	projects.SetText(one)
	projects.FocusLost()
	urls := func() []*settings.SavedField {
		return settingsFields(view, "https://github.com/orgs/organization/projects/1")
	}
	if ui.Cfg.ProjectURL != one || ui.Cfg.KanbanBoards != nil || *reloads != 1 || len(urls()) != 1 || urls()[0].Text != one {
		t.Fatalf("project %q, boards %v, %d reloads, %d rows", ui.Cfg.ProjectURL, ui.Cfg.KanbanBoards, *reloads, len(urls()))
	}

	// A row just added waits for its URL. Its filter alone is not a board.
	tapButton(t, view, "Add Kanban board")
	added := urls()[1]
	settingsFields(view, "assignee:@me")[1].FocusLost()
	added.FocusLost()
	if ui.Cfg.KanbanBoards != nil || *reloads != 1 {
		t.Fatalf("a blank row was saved: %v", ui.Cfg.KanbanBoards)
	}
	added.SetText(two)
	added.FocusLost()
	added.FocusLost()
	if got, _ := ui.Store.LoadConfig(); len(got.KanbanBoards) != 2 || got.KanbanBoards[1].URL != two || *reloads != 2 {
		t.Fatalf("saved %v after %d reloads", got.KanbanBoards, *reloads)
	}

	// Cut out to be pasted elsewhere, a board's URL does not take the board off.
	added.SetText("")
	added.FocusLost()
	if len(ui.Cfg.KanbanBoards) != 2 || !hasRenderedText(view, "Not saved: Kanban board 2 has no URL; press Remove to take it off") {
		t.Fatalf("boards %v", ui.Cfg.KanbanBoards)
	}
	added.SetText(two)
	added.FocusLost()

	// Another field is no reason to fetch them again.
	owner := settingsField(t, view, "team-alex")
	owner.SetText("sample-owner")
	owner.FocusLost()
	if *reloads != 2 {
		t.Fatalf("%d reloads", *reloads)
	}

	// Remove asks first, as one press now is all it takes.
	tapButton(t, view, "Remove")
	if len(ui.Cfg.KanbanBoards) != 2 {
		t.Fatal("removed without asking")
	}
	tapStoragePopupButton(t, ui.Win.Canvas().Overlays().Top(), "Remove")
	if got, _ := ui.Store.LoadConfig(); len(got.KanbanBoards) != 1 || got.KanbanBoards[0].URL != one || *reloads != 3 {
		t.Fatalf("left %v after %d reloads", got.KanbanBoards, *reloads)
	}
}

// A settings file that cannot be written is said once, and tried again.
func TestSettingsSayWhenTheyCannotBeWritten(t *testing.T) {
	ui, view := openSettings(t, backend.Config{Currency: "RM"})
	file := filepath.Join(ui.Store.Dir, "config.json")
	if err := os.Mkdir(file, 0o755); err != nil {
		t.Fatal(err)
	}
	owner := settingsField(t, view, "team-alex")
	ui.Win.Canvas().Focus(owner)
	test.Type(owner, "sample-owner")
	ui.Win.Canvas().Unfocus()
	if n := len(ui.Win.Canvas().Overlays().List()); n != 1 || ui.Cfg.WorklogOwner != "" {
		t.Fatalf("%d popups, owner %q", n, ui.Cfg.WorklogOwner)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	owner.FocusLost()
	if got, _ := ui.Store.LoadConfig(); got.WorklogOwner != "sample-owner" {
		t.Fatalf("saved %q", got.WorklogOwner)
	}
}

// Currencies changed again while a rate is fetched: the late answer belongs to
// the old pair, so the new pair's is fetched.
func TestCurrencyChangedDuringAFetch(t *testing.T) {
	previous := backend.FetchRate
	t.Cleanup(func() { backend.FetchRate = previous })
	f := openCurrencySettings(t, backend.Config{Currency: "RM", DisplayCurrency: "IDR", FxRate: 3800, FxUpdated: "2026-11-06"})
	var asked []string
	backend.FetchRate = func(_, to string) (float64, error) {
		asked = append(asked, to)
		if to == "USD" {
			f.disp.SetSelected("EUR")
			return 0.21, nil
		}
		return 0.2, nil
	}
	f.disp.SetSelected("USD")
	if !slices.Equal(asked, []string{"USD", "EUR"}) || f.ui.Cfg.DisplayCurrency != "EUR" || f.ui.Cfg.FxRate != 0.2 {
		t.Fatalf("asked for %v, left %s at %v", asked, f.ui.Cfg.DisplayCurrency, f.ui.Cfg.FxRate)
	}
}
