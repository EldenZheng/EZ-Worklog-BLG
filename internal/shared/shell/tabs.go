package shell

import "slices"

// The tabs, named once. AppTabs offers no way to reach a tab except by name or
// by position, so both are spelled out here rather than written out again at
// each place that needs one — a rename or a new tab in the middle used to
// silently break whichever switch or SelectIndex was left behind.
const (
	LogWorkTabName    = "Log Work"
	LogListTabName    = "Log List"
	CommitListTabName = "Commit List"
	MeetingTabName    = "Meeting update"
	StatusTabName     = "Status"
	ReportTabName     = "Report"
	SettingsTabName   = "Settings"

	StatusTabIndex   = 4
	SettingsTabIndex = 6
)

const KanbanTabName = "Kanban"

// SessionsTabName stands in the middle of the bar, edged in gold: the chats
// with Claude and Codex.
const SessionsTabName = "EZ Chats"

// EnhancementTabName stands beside it: the chats that change the app itself.
// Only a copy with the app's source beside it has the menu.
const EnhancementTabName = "EZ Worklog Enhancement"

const PlannerTabName = "Sprint Calendar"

// ProjectsTabName stands beside the Sprint Calendar, at the right of the bar.
const ProjectsTabName = "Projects"

// NotificationsTabName is the bell left of the Settings gear: the Discord
// posts the app makes.
const NotificationsTabName = "Notifications"

// Menus are the tabs Settings can take off the bar, in the bar's order. The
// gear stays, so Settings can always bring them back; EZ Worklog Enhancement
// is there only where the app's source is.
var Menus = []string{LogWorkTabName, LogListTabName, CommitListTabName, MeetingTabName, StatusTabName,
	ReportTabName, SessionsTabName, EnhancementTabName, KanbanTabName, PlannerTabName, ProjectsTabName, NotificationsTabName}

// MenuShown says Settings leaves the menu called name on the bar.
func (ui *UI) MenuShown(name string) bool {
	switch name {
	case SettingsTabName:
		return true
	case EnhancementTabName:
		if ui.Cfg.EnhancementOff {
			return false
		}
	}
	return !slices.Contains(ui.Cfg.HiddenMenus, name)
}

// ShowMenus puts on the bar the menus Settings leaves there, and takes the
// others off.
func (ui *UI) ShowMenus() {
	if ui.Tabs == nil {
		return
	}
	for _, item := range ui.Tabs.Items {
		ui.Tabs.ShowTab(item.Text, ui.MenuShown(item.Text))
	}
}
