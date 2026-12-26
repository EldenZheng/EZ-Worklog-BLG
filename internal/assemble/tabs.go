package assemble

import (
	_ "embed"

	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/menus/commitlist"
	"worklog/internal/menus/kanban"
	"worklog/internal/menus/loglist"
	"worklog/internal/menus/logwork"
	"worklog/internal/menus/meeting"
	"worklog/internal/menus/notifications"
	"worklog/internal/menus/projects"
	"worklog/internal/menus/report"
	"worklog/internal/menus/sessions"
	"worklog/internal/menus/settings"
	"worklog/internal/menus/status"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// BuildAllTabs assembles the tab bar. Kept apart from main so the wiring
// between tabs — a bar on the report opening a day on the calendar — can be
// exercised without a window manager.
func BuildAllTabs(ui *shell.UI) {
	tabs := []*container.TabItem{
		container.NewTabItem(shell.LogWorkTabName, logwork.BuildLogTab(ui)),
		container.NewTabItem(shell.LogListTabName, loglist.BuildLogListTab(ui)),
		container.NewTabItem(shell.CommitListTabName, commitlist.BuildCommitListTab(ui)),
		container.NewTabItem(shell.MeetingTabName, meeting.BuildMeetingTab(ui)),
		container.NewTabItem(shell.StatusTabName, status.BuildStatusTab(ui)),
		container.NewTabItem(shell.ReportTabName, report.BuildReportTab(ui)),
		container.NewTabItemWithIcon(shell.SettingsTabName, theme.SettingsIcon(), settings.BuildSettingsTab(ui)),
		container.NewTabItem(shell.SessionsTabName, sessions.BuildSessionsTab(ui)),
		container.NewTabItem(shell.KanbanTabName, kanban.BuildKanbanTab(ui)),
		container.NewTabItem(shell.PlannerTabName, kanban.BuildPlannerTab(ui)),
		container.NewTabItem(shell.ProjectsTabName, projects.BuildProjectsTab(ui)),
		container.NewTabItemWithIcon(shell.NotificationsTabName, shell.BellIcon(), notifications.BuildNotificationsTab(ui)),
	}
	if source, ok := backend.FindAppSource(); ok {
		tabs = append(tabs, container.NewTabItem(shell.EnhancementTabName, sessions.BuildEnhancementTab(ui, source)))
	}
	ui.Tabs = shell.NewPillTabs(tabs...)
	ui.Tabs.SetAccount(ui.AccountBadge())
	ui.ShowMenus()
	sessions.ShowEnhancement(ui)
	// Kanban and the Sprint Calendar share one redraw, which skips whichever
	// of the two is out of sight; opening it draws what it missed.
	ui.Tabs.WhenShown(shell.KanbanTabName, func() { kanban.CatchUp(ui.Kanban) })
	ui.Tabs.WhenShown(shell.PlannerTabName, func() { kanban.CatchUp(ui.Kanban) })
}
