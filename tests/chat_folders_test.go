package tests

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// Settings adds and removes the folders whose chats are listed besides the repo
// folders', and a new chat can start in one. It is no clone, so no copy or
// branch of it is offered.
func TestChatFolders(t *testing.T) {
	ui, agents, clone := sessionsPage(t)
	issueRemote(t, clone)
	folder := filepath.Join(tempDir(t), "ideas")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	ui.Tabs.SelectName(shell.SettingsTabName)
	ui.Win.Resize(fyne.NewSize(1300, 4000))
	if !shows(ui, home) {
		t.Error("Settings does not say the home folder is one")
	}
	pressButton(t, ui, "Add folder")
	field(t, ui, `D:\notes`).SetText(filepath.Join(folder, "nowhere"))
	pressButton(t, ui, "Save")
	if !shownIn(ui.Win.Canvas().Overlays().Top(), "There is no such folder") {
		t.Fatal("a folder that is not there was taken")
	}
	field(t, ui, `D:\notes`).SetText(`"` + folder + `"`)
	pressButton(t, ui, "Save")
	saved := func() []string {
		cfg, _ := ui.Store.LoadConfig()
		return cfg.ChatFolders
	}
	if !slices.Equal(saved(), []string{home, folder}) || !shows(ui, folder) {
		t.Errorf("saved %q", saved())
	}
	snapshot(t, ui, "chat-folders-settings")

	ui.Win.Resize(fyne.NewSize(1300, 800))
	ui.Tabs.SelectName(shell.SessionsTabName)
	shell.Hooks.StartSession(ui, shell.SessionIssue{Title: "Sales applet: total is wrong", URL: "https://github.com/acme/tracker/issues/42"})
	popup := ui.Win.Canvas().Overlays().Top()
	copies := func() bool {
		return findObject(popup, func(o fyne.CanvasObject) bool {
			c, ok := o.(*widget.Check)
			return ok && strings.HasPrefix(c.Text, "Work in a separate copy")
		}) != nil
	}
	repo := choiceWith(t, popup, "ideas")
	repo.SetSelected("sales-applet")
	if !copies() {
		t.Error("no copy of a clone is offered")
	}
	repo.SetSelected("ideas")
	if copies() || !shownIn(popup, "no git repository") {
		t.Error("a copy is offered of a folder that is no repository")
	}
	snapshot(t, ui, "chat-folders-start")
	pressButton(t, ui, "Start chat")
	if len(*agents) != 1 || (*agents)[0].options.Dir != folder {
		t.Fatalf("started %+v", *agents)
	}

	// Removing them all leaves none, rather than the home folder again.
	cfg := ui.Cfg
	cfg.ChatFolders = []string{}
	if err := ui.Store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if got, _ := ui.Store.LoadConfig(); got.ChatFolders == nil || len(backend.ChatFolders(got)) != 0 {
		t.Errorf("an emptied list comes back as %q", backend.ChatFolders(got))
	}
}

// With no clone to work in, one on GitHub can still be picked.
func TestNewChatWithoutClones(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	ui.Cfg.RepoFolders = []string{tempDir(t)}
	shell.Hooks.StartSession(ui, shell.SessionIssue{})
	top := ui.Win.Canvas().Overlays().Top()
	if s := choiceWith(t, top, "Another repository on GitHub…"); s.PlaceHolder != "Pick a repository" {
		t.Errorf("the list says %q", s.PlaceHolder)
	}
}
