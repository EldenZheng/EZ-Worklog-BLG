package main

import (
	_ "embed"
	"fmt"
	"os"
	"runtime"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/assemble"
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
	"worklog/internal/menus/sprintcalendar"
	"worklog/internal/menus/status"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == notifications.DiscordReminderArg {
		if err := notifications.RunDiscordReminder(backend.NewStore(os.Args[2])); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == notifications.DiscordExportReminderArg {
		if err := notifications.RunDiscordExportReminder(backend.NewStore(os.Args[2])); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	assemble.WireHooks()
	// The binary the last update replaced was kept running until this one
	// started; nothing uses it now.
	if exe, err := backend.ExecutablePath(); err == nil {
		backend.RemovePreviousBinary(exe)
	}
	store := backend.NewStore(shell.DataDir())
	cfg, has := store.LoadConfig()
	a := app.NewWithID("com.eldenz.worklog")
	a.Settings().SetTheme(shell.GoldTheme{Theme: theme.DefaultTheme(), Black: cfg.BlackTheme})
	a.SetIcon(fyne.NewStaticResource("icon.png", shell.AppIconPNG))
	w := a.NewWindow(shell.WindowTitle)
	// The size to come back to if the window is un-maximised. Only Windows gets
	// maximised below, so elsewhere this is the size it opens at: small enough
	// for a laptop's screen, since Fyne cannot say how big the screen is.
	size := fyne.NewSize(1440, 920)
	if runtime.GOOS != "windows" {
		size = fyne.NewSize(1200, 720)
	}
	w.Resize(size)
	w.CenterOnScreen()

	shell.ShowMica(w, cfg)
	// Once, on the first start after the worklog SOP: entries already waiting
	// to be pushed, with commits on GitHub, are tagged legacy (see
	// backend.TagLegacyDrafts). A failure leaves the flag off to try again.
	if has && !cfg.SOPLegacyTagged {
		if _, err := store.TagLegacyDrafts(); err == nil {
			cfg.SOPLegacyTagged = true
			_ = store.SaveConfig(cfg)
		}
	}
	ui := &shell.UI{
		Store:    store,
		Cfg:      cfg,
		HasCfg:   has,
		Win:      w,
		CalMonth: shell.ThisMonth(),
		RepMonth: shell.CurrentPeriod(),
	}

	startDay := shell.Today()
	ui.TrackActivity()
	assemble.BuildAllTabs(ui)
	// Matched against the tab names, so the names and these have to stay in
	// step: renaming "Log work" to "Log Work" quietly stopped the commit list
	// refreshing when its tab was opened, because nothing matched any more.
	ui.Tabs.OnSelected = func(ti *container.TabItem) {
		if ui.Kanban != nil {
			ui.Kanban.CalendarActive = ti.Text == shell.PlannerTabName
		}
		ui.FinishProgress()
		ui.SyncLoading()
		switch ti.Text {
		case shell.KanbanTabName:
			sprintcalendar.PruneSupportWeeks(ui)
			ui.Kanban.PrunePlan()
			// Opening the tab brings the cards in again, top to bottom. Boards
			// still loading bring them in when they land.
			ui.Kanban.CardsShown = ""
			ui.Kanban.Load(false)
			if ui.Kanban.Loaded {
				kanban.Draw(ui.Kanban)
			}
		case shell.PlannerTabName:
			sprintcalendar.PruneSupportWeeks(ui)
			sprintcalendar.Maintain(ui.Kanban)
			ui.Kanban.Load(false)
			ui.ReplayArrival("planner") // its days arrive again
			kanban.Draw(ui.Kanban)
		case shell.LogWorkTabName:
			// Both week tabs carry the support checkbox: drop finished weeks
			// before it is read, then show the current calendar.
			sprintcalendar.PruneSupportWeeks(ui)
			ui.ReplayArrival("week")
			logwork.DrawWeekStrip(ui)
			if ui.PendingLoaded {
				ui.ReplayArrival("pending")
				ui.ReplayArrival("ignored")
				logwork.RenderPending(ui)
			}
			ui.LoadPending(false)
		case shell.LogListTabName:
			if sprintcalendar.PruneSupportWeeks(ui) {
				logwork.DrawWeekStrip(ui)
			}
			ui.LoadPending(false)
			ui.ReplayArrival("loglist")
			loglist.DrawLogList(ui)
		case shell.CommitListTabName:
			ui.ReplayArrival("commits")
			ui.LoadWeekCommits(false)
			commitlist.DrawCommitList(ui)
		case shell.MeetingTabName:
			ui.ReplayArrival("meeting")
			meeting.LoadMeetingCommits(ui, false)
			meeting.DrawMeeting(ui)
		case shell.StatusTabName:
			// Opening the tab plays the month's arrival again, and the day's.
			ui.ReplayArrival("status")
			ui.ReplayArrival("statusday")
			status.DrawCalendar(ui)
			ui.LoadStatus(false)
		case shell.ReportTabName:
			ui.RefreshRate(false)
			ui.ReplayArrival("report")
			report.DrawReport(ui)
			ui.LoadReport(false)
		case shell.ProjectsTabName:
			projects.Open(ui)
		case shell.SessionsTabName:
			sessions.Open(ui)
		case shell.EnhancementTabName:
			sessions.OpenEnhancement(ui)
		case shell.SettingsTabName:
			settings.LoadGitHubProfile(ui, false)
			ui.ReadAccounts()
		}
	}
	shell.FitScreen(w, ui.Tabs)
	// Kanban changes still queued for GitHub are lost if the app quits, and
	// chats at work are cut short, so ask first.
	w.SetCloseIntercept(func() {
		w.Canvas().Unfocus() // a field of Settings is saved as it is left
		sessions.AskToClose(ui, "Close anyway", w.Close)
	})

	// The limits beside a chat are kept up to date while the app is in front.
	a.Lifecycle().SetOnEnteredForeground(func() {
		sessions.InFront(ui, true)
		ui.CheckAccount()
	})
	a.Lifecycle().SetOnExitedForeground(func() { sessions.InFront(ui, false) })

	logwork.DrawRecent(ui)
	if !has {
		ui.Tabs.SelectIndex(shell.SettingsTabIndex) // Settings first run
	} else {
		ui.Tabs.SelectStart(ui.Cfg.StartMenu)
	}
	// Log Work, the tab open as the bar is built, never fires OnSelected.
	// Kick the first fetch off here, after a beat, so the window is up before
	// the list starts changing under it.
	go func() {
		time.Sleep(750 * time.Millisecond)
		fyne.Do(func() {
			ui.CheckAccount()
			ui.LoadSavedIssueInfos()
			ui.LoadPending(false)
			sessions.Prepare(ui)
			// Quiet: it only shows itself if there is an update to offer.
			settings.CheckForUpdates(ui, false)
			// Until the user ticks "Don't show this again".
			shell.ShowPatchNotes(ui)
			if sprintcalendar.PruneSupportWeeks(ui) {
				logwork.DrawWeekStrip(ui)
			}
			if ui.Kanban != nil {
				sprintcalendar.Maintain(ui.Kanban)
				// Future plans also need issue details before either planning tab opens.
				if len(ui.Kanban.Plan.Tasks) > 0 {
					ui.Kanban.Load(false)
				}
			}
		})
	}()
	// Maximise once the window is up. fyne 2.8 has no Maximise method, so this
	// asks Windows directly by title — the same effect as clicking the box in
	// the title bar. Left as the ordinary un-maximised size everywhere else,
	// where the platform's own gesture already does the job.
	go func() {
		time.Sleep(200 * time.Millisecond)
		fyne.Do(func() { backend.MaximizeAppWindow(shell.WindowTitle) })
	}()
	closed := make(chan struct{})
	defer close(closed)
	go logwork.WatchDay(ui, startDay, closed)
	w.ShowAndRun()
	backend.CloseAgents()
}
