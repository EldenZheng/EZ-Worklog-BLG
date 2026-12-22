package tests

import (
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/assemble"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// Settings takes menus off the bar and names the one the app opens on. A menu
// taken off still opens from elsewhere, and is on the bar while it is open.
func TestMenusCanBeHiddenAndOneOpensFirst(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(shell.GoldTheme{Theme: theme.DefaultTheme()})
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: a.NewWindow("menus"), HasCfg: true,
		CalMonth: shell.ThisMonth(), RepMonth: shell.CurrentPeriod(),
		Cfg: backend.Config{Repos: []string{"exampleorg"}, ArchiveDir: tempDir(t),
			HiddenMenus: []string{shell.LogWorkTabName, shell.ReportTabName}, StartMenu: shell.KanbanTabName}}
	assemble.BuildAllTabs(ui)
	ui.Win.SetContent(ui.Tabs)
	ui.Win.Resize(fyne.NewSize(1500, 900))
	ui.Tabs.SelectStart(ui.Cfg.StartMenu)
	if got := ui.Tabs.Selected().Text; got != shell.KanbanTabName {
		t.Fatalf("the app opened on %s", got)
	}
	if ui.Tabs.TabShown(shell.LogWorkTabName) || ui.Tabs.TabShown(shell.ReportTabName) || !ui.Tabs.TabShown(shell.StatusTabName) {
		t.Fatal("the bar shows the wrong menus")
	}
	snapshot(t, ui, "menus-bar")
	// Opened from elsewhere, a hidden menu comes back while it is open.
	ui.Tabs.SelectName(shell.ReportTabName)
	if !ui.Tabs.TabShown(shell.ReportTabName) {
		t.Error("an open menu is not on the bar")
	}
	snapshot(t, ui, "menus-hidden-open")
	ui.Tabs.SelectName(shell.StatusTabName)
	if ui.Tabs.TabShown(shell.ReportTabName) {
		t.Error("a hidden menu stayed after it was left")
	}

	// Settings: untick Status while it is open elsewhere, and pick where the app opens.
	ui.Tabs.SelectName(shell.SettingsTabName)
	snapshot(t, ui, "menus-settings")
	ui.Win.Resize(fyne.NewSize(1500, 4000))
	found := findObject(ui.Win.Content(), func(o fyne.CanvasObject) bool {
		c, ok := o.(*widget.Check)
		return ok && c.Text == shell.StatusTabName
	})
	if found == nil || !found.(*widget.Check).Checked {
		t.Fatal("Settings has no tick for Status")
	}
	status := found.(*widget.Check)
	status.SetChecked(false)
	if ui.Tabs.TabShown(shell.StatusTabName) || !slices.Contains(ui.Cfg.HiddenMenus, shell.StatusTabName) {
		t.Error("unticking did not take the menu off")
	}
	if cfg, _ := ui.Store.LoadConfig(); !slices.Contains(cfg.HiddenMenus, shell.StatusTabName) {
		t.Error("the hidden menu is not saved")
	}
	picker := findObject(ui.Win.Content(), func(o fyne.CanvasObject) bool {
		s, ok := o.(*shell.GoldSelect)
		return ok && slices.Contains(s.Options, shell.KanbanTabName) && slices.Contains(s.Options, shell.SettingsTabName)
	})
	if picker == nil {
		t.Fatal("Settings has no Opens on picker")
	}
	start := picker.(*shell.GoldSelect)
	if slices.Contains(start.Options, shell.StatusTabName) || start.Selected != shell.KanbanTabName {
		t.Fatal("Opens on should offer the menus on the bar, Kanban picked")
	}
	start.SetSelected(shell.ProjectsTabName)
	if cfg, _ := ui.Store.LoadConfig(); cfg.StartMenu != shell.ProjectsTabName {
		t.Errorf("the start menu saved is %q", cfg.StartMenu)
	}
	status.SetChecked(true)
	if !ui.Tabs.TabShown(shell.StatusTabName) {
		t.Error("ticking did not bring the menu back")
	}
}
