package shell

import (
	"context"

	"fyne.io/fyne/v2"

	"worklog/internal/shared/backend"
)

// SessionIssue is the issue a chat with an AI agent is about.
type SessionIssue struct{ Title, URL string }

// WorklogDraft is a worklog an AI agent wrote in a chat.
type WorklogDraft struct {
	Link    string // the issue or pull request it is for, "" when not known
	Minutes int    // 0 when the answer did not say
	Table   string // where the time went, in Markdown
	Points  string // what was done, in Markdown
}

// Hooks lets shared code reach functions that live in a menu package
// without importing it. main wires every hook before the window opens.
var Hooks struct {
	// AskAI runs work, a request to the AI, under Log Work's progress popup
	// with Cancel; done runs on the UI thread when it ends or is cancelled.
	AskAI                             func(ui *UI, label string, work func(context.Context, func(backend.FetchProgress)), done func(cancelled bool))
	ClearProjectHistory               func(*backend.Store) error
	ReloadProjectHistory              func(*UI)
	DrawCalendar                      func(*UI)
	DrawCommitList                    func(*UI)
	DrawDayPanel                      func(*UI)
	DrawLogLegend                     func(*UI)
	DrawLogList                       func(*UI)
	DrawMeeting                       func(*UI)
	DrawRecent                        func(*UI)
	DrawReport                        func(*UI)
	DrawWeekStrip                     func(*UI)
	OpenPendingIssue                  func(*UI, []backend.Row, []backend.Group)
	DropLoggedSupportWeek             func(*UI, string, map[string][]backend.WorklogItem, string)
	ExportWeekForEmail                func(*UI, []string, map[string][]backend.WorklogItem, string)
	DraftWeekEmail                    func(*UI, []string, map[string][]backend.WorklogItem, string)
	KanbanUIBubbleContents            func(*KanbanUI, fyne.CanvasObject, fyne.CanvasObject, string) fyne.CanvasObject
	KanbanUIBubbleSurface             func(*KanbanUI, backend.SprintBoard, backend.SprintItem, fyne.CanvasObject) fyne.CanvasObject
	KanbanUICalendar                  func(*KanbanUI) fyne.CanvasObject
	KanbanUIDraw                      func(*KanbanUI)
	KanbanKick                        func(*KanbanUI)
	KanbanUIDrawKeepingCalendarScroll func(*KanbanUI)
	KanbanUIEditor                    func(*KanbanUI, backend.SprintBoard, backend.SprintItem)
	KanbanUIMatchesIssueFilter        func(*KanbanUI, backend.SprintBoard, backend.SprintItem) bool
	KanbanUIMove                      func(*KanbanUI, backend.SprintBoard, backend.SprintItem, string, string)
	KanbanUIOpenCandidate             func(*KanbanUI, backend.SprintCandidate)
	KanbanUIPlace                     func(*KanbanUI, backend.SprintBoard, backend.SprintItem, string, KanbanSlot)
	KanbanUIRefreshCalendarSources    func(*KanbanUI)
	KanbanUIShowDropSlot              func(*KanbanUI, *SprintDragCard, *KanbanTarget, fyne.Position)
	KanbanUISourcesChanged            func(*KanbanUI)
	KanbanUIStartPlannedToday         func(*KanbanUI)
	MarkDropTargets                   func(*UI)
	PlannedMinutes                    func(*UI, string, []backend.WorklogItem, []backend.Row) int
	// EntryPushed is told of each entry pushed in full, its issue titled title.
	EntryPushed func(ui *UI, r backend.Row, title string)
	// PlannedLines lists what a day's planned minutes are made of.
	PlannedLines  func(*UI, string, []backend.WorklogItem, []backend.Row) []PlannedLine
	RenderPending func(*UI)
	// AgentSettingsChanged brings open chats in line with Settings, and
	// ChatListsChanged Settings with what was saved from a chat.
	AgentSettingsChanged func(*UI)
	ChatListsChanged     func(*UI)
	// EditSavedPath opens Settings' form for a new file button.
	EditSavedPath func(ui *UI, path string)
	SetSupport    func(*UI, bool, ...string)
	// FillWorklog opens Log Work with its form filled in from a chat.
	FillWorklog func(*UI, WorklogDraft)
	// StartSession opens the form that starts a chat with an AI agent about
	// issue. OpenChat opens the latest chat held about it, or that form when
	// HasChat says there is none.
	StartSession    func(ui *UI, issue SessionIssue)
	OpenChat        func(ui *UI, issue SessionIssue)
	HasChat         func(ui *UI, link string) bool
	SupportOn       func(*UI, string) bool
	WeekBoardsPanel func(*UI, string, string) fyne.CanvasObject
	WeekIssuesPanel func(*UI, []backend.WorklogItem, string, *Arrival) fyne.CanvasObject
	WeekWorklogs    func(*UI, []string) (map[string][]backend.WorklogItem, string)
}
