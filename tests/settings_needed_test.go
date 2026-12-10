package tests

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"worklog/internal/menus/logwork"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// settingsUI is a Log Work UI with cfg and one saved entry, and GitHub shut:
// nothing in these tests may reach it.
func settingsUI(t *testing.T, cfg backend.Config, row backend.Row) (*shell.UI, fyne.Window, backend.Row) {
	t.Helper()
	a := test.NewApp()
	t.Cleanup(a.Quit)
	w := a.NewWindow("t")
	w.Resize(fyne.NewSize(1200, 900))
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w, Cfg: cfg}
	made, err := ui.Store.AppendRows([]backend.Row{row})
	if err != nil {
		t.Fatal(err)
	}
	oldGh := backend.Gh
	t.Cleanup(func() { backend.Gh = oldGh })
	backend.Gh = func(args []string, _ ...string) (string, error) {
		t.Fatalf("nothing should reach GitHub before Settings are filled in: gh %v", args)
		return "", nil
	}
	return ui, w, made[0]
}

// A push that needs a field Settings lack warns first and sends nothing; Not
// now leaves the entry saved.
func TestPushWithoutWorklogOwnerWarnsFirst(t *testing.T) {
	ui, w, row := settingsUI(t, backend.Config{Repos: []string{"exampleorg"}},
		backend.Row{"date": "2026-11-20", "minutes": "60", "issue": "exampleorg/repo#5", "remarks": "work"})
	refreshed := false
	test.Tap(buttonNamed(logwork.RowTile(ui, row, func() { refreshed = true }), "Push"))
	top := w.Canvas().Overlays().Top()
	if top == nil || !hasCanvasText(top, "Finish Settings first") && !hasLabel(top, "Finish Settings first") {
		t.Fatal("pushing without a Worklog owner should warn first")
	}
	if !hasLabel(top, "Worklog owner") || buttonIn(top, "Open Settings") == nil || buttonIn(top, "Push anyway") != nil {
		t.Fatal("a required setting names the field and offers Open Settings, never a way past it")
	}
	test.Tap(buttonIn(top, "Not now"))
	if !refreshed {
		t.Fatal("Not now should leave the entry saved and redraw the list")
	}
}

// Repo folders are only a step skipped: the warning names them and lets the
// push go ahead anyway.
func TestPushWithoutRepoFoldersOffersPushAnyway(t *testing.T) {
	ui, w, row := settingsUI(t, backend.Config{Repos: []string{"exampleorg"}, WorklogOwner: "team-alex"},
		backend.Row{"date": "2026-11-25", "commit_date": "2026-11-25", "minutes": "60", "issue": "exampleorg/repo#5",
			"remarks": "work", "type": backend.KindCommit, "mode": "subissue", "refs": "exampleorg/repo@abc1234"})
	test.Tap(buttonNamed(logwork.RowTile(ui, row, func() {}), "Push"))
	top := w.Canvas().Overlays().Top()
	if top == nil || !hasLabel(top, "Repo folders") {
		t.Fatal("pushing commits without Repo folders should warn first")
	}
	if buttonIn(top, "Open Settings") == nil || buttonIn(top, "Push anyway") == nil {
		t.Fatal("an optional setting offers Open Settings and Push anyway")
	}
}

// With every field filled the feature runs at once; with one missing it does
// not, and Open Settings brings Settings up.
func TestNeedSettingsRunsOnlyWhenFilled(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	w.Resize(fyne.NewSize(1000, 700))
	ui := &shell.UI{Win: w, Cfg: backend.Config{Repos: []string{"exampleorg"}}}
	ran := false
	ui.NeedSettings("Reading your commits from GitHub", "", []shell.Setting{shell.ReposSetting}, func() { ran = true }, nil)
	if !ran || w.Canvas().Overlays().Top() != nil {
		t.Fatal("filled settings should run the feature without a warning")
	}
	ui.Cfg = backend.Config{}
	ran = false
	held := false
	ui.NeedSettings("Loading Kanban", "", []shell.Setting{shell.KanbanBoardsSetting}, func() { ran = true }, func() { held = true })
	top := w.Canvas().Overlays().Top()
	if ran || top == nil || !hasLabel(top, "Kanban boards and filters") {
		t.Fatal("a missing board list should warn instead of loading")
	}
	test.Tap(buttonIn(top, "Open Settings"))
	if ran || !held {
		t.Fatal("Open Settings should hold the feature back")
	}
}
