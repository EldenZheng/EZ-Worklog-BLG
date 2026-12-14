package shell

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
)

// A Setting is one field in Settings that a feature needs. Name is the field
// as Settings labels it; Why says what the feature does with it.
//
// A feature cannot run without a required setting. Without an optional one
// it runs, but skips a step the team relies on: a push without Repo folders
// leaves the commits without their Worklog's reference.
type Setting struct {
	Name, Why string
	Optional  bool
	Missing   func(backend.Config) bool
}

func blankSetting(s string) bool { return strings.TrimSpace(s) == "" }

var (
	WorklogOwnerSetting = Setting{Name: "Worklog owner",
		Why:     "A Worklog is assigned to it on the board; without one it is pushed unassigned, and Status and Report do not count it.",
		Missing: func(c backend.Config) bool { return blankSetting(c.WorklogOwner) }}
	OwnerOrNameSetting = Setting{Name: "Worklog owner (or Display name)",
		Why:     "Meeting and support issues are titled with your name.",
		Missing: func(c backend.Config) bool { return blankSetting(backend.DisplayName(c)) }}
	RepoFoldersSetting = Setting{Name: "Repo folders", Optional: true,
		Why:     "The app adds each Worklog's reference to its commits in your clones. Without them the commits are left without it, and you add it by hand.",
		Missing: func(c backend.Config) bool { return len(c.RepoFolders) == 0 }}
	ReposSetting = Setting{Name: "Repos and orgs",
		Why:     "Your commits, pull requests and meetings are read from these.",
		Missing: func(c backend.Config) bool { return len(c.Repos) == 0 }}
	ProjectBoardsSetting = Setting{Name: "Project board URLs",
		Why:     "Your week's Worklogs are read from these boards.",
		Missing: func(c backend.Config) bool { return len(backend.ProjectURLs(c)) == 0 }}
	KanbanBoardsSetting = Setting{Name: "Kanban boards and filters",
		Why:     "Kanban and the Sprint Calendar show the sprints and issues of these boards.",
		Missing: func(c backend.Config) bool { return len(backend.KanbanSources(c)) == 0 }}
	MeetingRepoSetting = Setting{Name: "Meeting repository",
		Why:     "A meeting's issue is created there (owner/repo).",
		Missing: func(c backend.Config) bool { return !backend.ValidRepo(c.MeetingRepo) }}
	AISetting = Setting{Name: "AI for titles",
		Why:     "The email's summary is written by it, from your worklogs, commits and project issues.",
		Missing: func(c backend.Config) bool { return blankSetting(c.TitleCLI) }}
	ReviewRepoSetting = Setting{Name: "Bulk review repository",
		Why:     "The day's code review issue is created there (owner/repo).",
		Missing: func(c backend.Config) bool { return !backend.ValidRepo(c.BulkCodeReviewRepo) }}
)

// MissingSettings is the needs cfg does not fill, in the order given.
func MissingSettings(cfg backend.Config, needs ...Setting) []Setting {
	var out []Setting
	for _, s := range needs {
		if s.Missing != nil && s.Missing(cfg) {
			out = append(out, s)
		}
	}
	return out
}

// NeedSettings checks Settings before a feature runs, so a missing field is
// met with a warning first rather than a failure halfway, or a step quietly
// skipped. feature names what is about to happen ("Pushing a worklog").
//
// With every need filled, run runs at once. A required one missing: the
// warning names each missing field and what it is for, with Open Settings, and
// held runs instead of run (held may be nil). Only optional ones missing: the
// warning also offers anyway, a button that runs run. Optional settings guard
// pushes, so that button writes to GitHub and wears the green pill.
func (ui *UI) NeedSettings(feature, anyway string, needs []Setting, run, held func()) {
	missing := MissingSettings(ui.Cfg, needs...)
	if len(missing) == 0 {
		run()
		return
	}
	required := false
	for _, s := range missing {
		required = required || !s.Optional
	}
	if !required && anyway == "" {
		run()
		return
	}
	if held == nil {
		held = func() {}
	}
	intro := feature + " needs these in Settings first:"
	title := "Finish Settings first"
	if !required {
		intro = feature + " skips a step without these in Settings:"
		title = "Settings not finished"
	}
	body := container.NewVBox(settingsNoteText(intro))
	for _, s := range missing {
		name := widget.NewLabelWithStyle(s.Name, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		body.Add(container.NewVBox(name, settingsNoteText(s.Why)))
	}
	var popup *widget.PopUp
	// OpenSettings closes this warning along with any popup under it.
	open := widget.NewButton("Open Settings", func() {
		held()
		ui.OpenSettings()
	})
	if required {
		later := widget.NewButton("Not now", func() {
			ClosePopUp(popup)
			held()
		})
		popup = ui.ShowConfirmation(title, body, DialogButtons(later, open))
		return
	}
	body.Add(settingsNoteText(anyway + " goes ahead without them."))
	proceed := widget.NewButton(anyway, func() {
		ClosePopUp(popup)
		run()
	})
	popup = ui.ShowConfirmation(title, body, DialogButtons(open, GitHubButton(proceed)))
}

// OpenSettings brings up Settings, closing any popup over the page first: an
// editor the warning came from has already saved its entry.
func (ui *UI) OpenSettings() {
	if ui.Win != nil {
		for _, o := range ui.Win.Canvas().Overlays().List() {
			if p, ok := o.(*widget.PopUp); ok {
				ClosePopUp(p)
			}
		}
	}
	if ui.Tabs != nil {
		ui.Tabs.SelectName(SettingsTabName)
	}
}

func settingsNoteText(text string) *widget.Label {
	l := widget.NewLabel(text)
	l.Wrapping = fyne.TextWrapWord
	return l
}
