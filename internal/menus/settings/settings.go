package settings

import (
	_ "embed"
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// ============================ Settings ============================

func BuildSettingsTab(ui *shell.UI) fyne.CanvasObject {
	toast := shell.NewToast()
	var redrawBubbles func()
	var refreshStorage func()
	user := widget.NewEntry()
	user.SetPlaceHolder("auto-detected from gh — leave blank")
	owner := widget.NewEntry()
	owner.SetPlaceHolder("team-alex")
	// The name a meeting issue is titled with. Left blank it comes off the
	// worklog owner, which is right for a handle that is a name.
	dispName := widget.NewEntry()
	// Folders holding the user's clones, for giving commits their Worklog's
	// reference (they are rewritten in the clone, then force-pushed).
	repoFolders := widget.NewMultiLineEntry()
	repoFolders.SetMinRowsVisible(3)
	repoFolders.SetPlaceHolder(`D:\code\backend` + "\n" + `D:\code  (a folder of clones)`)
	repos := widget.NewMultiLineEntry()
	repos.SetMinRowsVisible(3)
	repos.SetPlaceHolder("exampleorg  (whole org)\nexampleorg/repository\none per line, or comma-separated")
	sal := widget.NewEntry()
	supportPay := widget.NewEntry()
	newSupportPay := widget.NewEntry()
	supportMins := widget.NewEntry()
	newSupportMins := widget.NewEntry()
	meetingDest := widget.NewEntry()
	meetingDest.SetPlaceHolder("owner/repository")
	reviewDest := widget.NewEntry()
	reviewDest.SetPlaceHolder("owner/repository")
	boardViews := widget.NewMultiLineEntry()
	boardViews.SetMinRowsVisible(2)
	boardViews.SetPlaceHolder("https://github.com/orgs/exampleorg/projects/1/views/1")
	kanbanFields, readKanbanSources := backend.KanbanSourceEditor(backend.KanbanSources(ui.Cfg))
	savedCurrency := backend.OrDefault(ui.Cfg.Currency, "RM")
	cur := currencyPicker(savedCurrency)
	disp := currencyPicker(backend.OrDefault(ui.Cfg.DisplayCurrency, "USD"))
	// Unticked, the Report drops its converted figures. A blank currency saved
	// earlier meant the same thing, so it opens unticked.
	showDisp := widget.NewCheck("Show", nil)
	showDisp.SetChecked(!ui.Cfg.HideConversion && strings.TrimSpace(ui.Cfg.DisplayCurrency) != "")
	if !showDisp.Checked {
		disp.Disable()
	}
	pushMinutes := pushMinutesPicker(ui.Cfg.PushMinutesTo)
	titleCLI := titleCLIPicker(ui.Cfg.TitleCLI)
	greeting := widget.NewEntry()
	greeting.SetPlaceHolder(backend.DefaultEmailGreeting)
	back := widget.NewEntry()
	cleanup := widget.NewEntry()
	cleanup.SetPlaceHolder("Blank keeps everything")
	// Any number of months, typed in, rather than a few fixed choices.
	reportRange := widget.NewEntry()
	reportRange.SetPlaceHolder("1")
	nextSprints := widget.NewEntry()
	nextSprints.SetPlaceHolder(strconv.Itoa(backend.DefaultKanbanNextSprints))
	// One board per org, one per line. Status and Report read the union of
	// them, so work logged against a second org's project still counts.
	projURL := widget.NewMultiLineEntry()
	projURL.SetMinRowsVisible(3)
	projURL.SetPlaceHolder("https://github.com/orgs/exampleorg/projects/9")
	msg := widget.NewLabel("")

	// preload
	c := ui.Cfg
	user.SetText(c.GithubAuthor)
	if strings.TrimSpace(c.GithubAuthor) == "" {
		// Show who gh is logged in as, so the field can stay blank.
		//
		// A placeholder is not worth a crash: gh takes a moment, and if the app
		// is closed inside that moment the answer comes back to a window that is
		// gone. fyne.Do panics there rather than no-opping, so this catches it
		// and drops the hint — which is all that is lost.
		go func() {
			defer func() { _ = recover() }()
			if u, err := backend.GhCurrentUser(); err == nil {
				fyne.Do(func() {
					user.SetPlaceHolder("gh user: " + u + " — leave blank to use it")
					user.Refresh()
				})
			}
		}()
	}
	owner.SetText(c.WorklogOwner)
	dispName.SetText(c.DisplayName)
	dispName.SetPlaceHolder(backend.OrDefault(backend.DisplayName(c), "Your name") + "  — from your worklog owner")
	repos.SetText(strings.Join(c.Repos, "\n"))
	repoFolders.SetText(strings.Join(c.RepoFolders, "\n"))
	// Left blank when unset rather than pre-filled with a number: a figure
	// already in the box is a figure that gets saved without being read, and
	// nobody else's salary is a sensible starting guess for yours.
	if c.BaseSalary != 0 {
		sal.SetText(strconv.FormatFloat(c.BaseSalary, 'f', -1, 64))
	}
	if c.SupportSetPay != 0 {
		supportPay.SetText(strconv.FormatFloat(c.SupportSetPay, 'f', -1, 64))
	}
	newSupportPay.SetText(strconv.FormatFloat(c.SupportSetPayFromNov30, 'f', -1, 64))
	supportMins.SetText(strconv.Itoa(c.WeekdaySupportMinutes("2026-11-29")))
	newSupportMins.SetText(strconv.Itoa(c.WeekdaySupportMinutes("2026-11-30")))
	meetingDest.SetText(c.MeetingRepo)
	greeting.SetText(c.EmailGreeting)
	reviewDest.SetText(c.BulkCodeReviewRepo)
	boardViews.SetText(strings.Join(c.BoardViewURLs, "\n"))
	if c.LookbackDays > 0 {
		back.SetText(strconv.Itoa(c.LookbackDays))
	} else {
		back.SetText("7")
	}
	if c.CleanupDays > 0 {
		cleanup.SetText(strconv.Itoa(c.CleanupDays))
	}
	reportRange.SetText(strconv.Itoa(backend.FinishedReportMonths(c)))
	nextSprints.SetText(strconv.Itoa(backend.KanbanNextSprints(c)))
	projURL.SetText(strings.Join(backend.ProjectURLs(c), "\n"))
	if !ui.HasCfg {
		msg.SetText("Fill this in once to get started.")
	}

	// Live readout of the last fetched rate — sits next to the buttons so the
	// answer to "did the fetch land" is visible without hunting for the msg
	// label at the bottom. Rendered in gold so it reads as the same accent as
	// the Converted receivable figure on the Report tab.
	rateReadout := canvas.NewText("", widgets.LogoGold)
	rateReadout.TextSize = theme.TextSize()
	rateReadout.TextStyle = fyne.TextStyle{Bold: true}
	// With the conversion unticked there is no rate to read or fetch. This follows
	// the tick rather than the saved setting, so they go as soon as it is unticked.
	var rate *widget.Button
	var actions *fyne.Container
	refreshRateReadout := func() {
		switch {
		case !showDisp.Checked:
			rateReadout.Text = ""
		case ui.Cfg.FxRate > 0:
			rateReadout.Text = fmt.Sprintf("1 %s = %s %s (%s)",
				backend.OrDefault(ui.Cfg.Currency, "RM"), shell.CommaAmount(ui.Cfg.FxRate),
				backend.OrDefault(ui.Cfg.DisplayCurrency, "USD"), ui.Cfg.FxUpdated)
		default:
			rateReadout.Text = "Exchange rate not set — press Fetch exchange rate."
		}
		rateReadout.Refresh()
		shell.ShowIf(rate, showDisp.Checked)
		actions.Refresh()
	}
	showDisp.OnChanged = func(on bool) {
		if on {
			disp.Enable()
		} else {
			disp.Disable()
			msg.SetText("") // it may still be saying what the last fetch found
		}
		refreshRateReadout()
	}

	save := widget.NewButton("Save settings", func() {
		salF, err := backend.ParsePaySetting(sal.Text)
		if err != nil {
			msg.SetText("Base salary: " + err.Error())
			return
		}
		supportF, err := backend.ParsePaySetting(supportPay.Text)
		if err != nil {
			msg.SetText("Support payment before 30 Nov 2026: " + err.Error())
			return
		}
		newSupportF, err := backend.ParsePaySetting(newSupportPay.Text)
		if err != nil {
			msg.SetText("Support payment from 30 Nov 2026: " + err.Error())
			return
		}
		const minutesPerDay = 24 * 60
		oldMinutes, err := strconv.Atoi(strings.TrimSpace(supportMins.Text))
		if err != nil || oldMinutes < 1 || oldMinutes > minutesPerDay {
			msg.SetText("Enter 1 to 1440 whole minutes for weekday support before 30 Nov 2026.")
			return
		}
		newMinutes, err := strconv.Atoi(strings.TrimSpace(newSupportMins.Text))
		if err != nil || newMinutes < 1 || newMinutes > minutesPerDay {
			msg.SetText("Enter 1 to 1440 whole minutes for weekday support from 30 Nov 2026.")
			return
		}
		for _, field := range []struct{ name, value string }{
			{"Meeting repository", meetingDest.Text}, {"Bulk review repository", reviewDest.Text},
		} {
			if strings.TrimSpace(field.value) != "" && !backend.ValidRepo(field.value) {
				msg.SetText(field.name + ": enter owner/repo, or leave blank.")
				return
			}
		}
		views := backend.ConfiguredLines(boardViews.Text)
		kanbanBoards, kanbanErr := readKanbanSources()
		if kanbanErr != nil {
			msg.SetText(kanbanErr.Error())
			return
		}
		for _, view := range views {
			if _, err := backend.ParseProjectRef(view); err != nil {
				msg.SetText("Board view URLs: enter a GitHub project or saved view URL on each line.")
				return
			}
		}
		backN, _ := strconv.Atoi(strings.TrimSpace(back.Text))
		if backN < 1 {
			backN = 7
		}
		cleanupN := 0
		if text := strings.TrimSpace(cleanup.Text); text != "" {
			n, err := strconv.Atoi(text)
			if err != nil || n < 1 {
				msg.SetText("Clean up after: enter a number of days, or leave it blank to keep everything.")
				return
			}
			cleanupN = n
		}
		reportN := 0
		if text := strings.TrimSpace(reportRange.Text); text != "" {
			n, err := strconv.Atoi(text)
			if err != nil || n < 1 || n > backend.MaxReportMonths {
				msg.SetText(fmt.Sprintf("Finished report range: enter a number of months from 1 to %d.", backend.MaxReportMonths))
				return
			}
			reportN = n
		}
		nextN := backend.DefaultKanbanNextSprints
		if text := strings.TrimSpace(nextSprints.Text); text != "" {
			n, err := strconv.Atoi(text)
			if err != nil || n < 1 || n > backend.MaxKanbanNextSprints {
				msg.SetText(fmt.Sprintf("Next sprints shown: enter a number from 1 to %d.", backend.MaxKanbanNextSprints))
				return
			}
			nextN = n
		}
		var repoList []string
		for _, x := range strings.FieldsFunc(repos.Text, func(r rune) bool {
			return r == '\n' || r == '\r' || r == ','
		}) {
			if s := strings.TrimSpace(x); s != "" {
				repoList = append(repoList, s)
			}
		}
		newCfg := ui.Cfg
		newCfg.GithubAuthor = strings.TrimSpace(user.Text)
		newCfg.WorklogOwner = strings.TrimSpace(owner.Text)
		newCfg.DisplayName = strings.TrimSpace(dispName.Text)
		newCfg.Repos = repoList
		newCfg.RepoFolders = nil
		for _, line := range strings.Split(repoFolders.Text, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				newCfg.RepoFolders = append(newCfg.RepoFolders, line)
			}
		}
		newCfg.BaseSalary = salF
		newCfg.SupportSetPay = supportF
		newCfg.SupportSetPayFromNov30 = newSupportF
		newCfg.WeekdaySupportMins = oldMinutes
		newCfg.WeekdayMinsFromNov30 = newMinutes
		newCfg.MeetingRepo = strings.TrimSpace(meetingDest.Text)
		newCfg.BulkCodeReviewRepo = strings.TrimSpace(reviewDest.Text)
		newCfg.BoardViewURLs = views
		newCfg.KanbanBoards = kanbanBoards
		// The dropdown says MYR where the saved label may say RM. Leaving a label
		// alone unless another currency is picked keeps the Report reading as it did.
		newCfg.Currency = cur.Selected
		if cur.Selected == backend.CurrencyCode(savedCurrency) {
			newCfg.Currency = savedCurrency
		}
		newCfg.DisplayCurrency = disp.Selected
		newCfg.HideConversion = !showDisp.Checked
		// A rate belongs to one pair of currencies. Kept after a switch, it would
		// print the old pair's figure beside the new code as if it were converted.
		pairChanged := backend.CurrencyCode(newCfg.Currency) != backend.CurrencyCode(ui.Cfg.Currency) ||
			newCfg.DisplayCurrency != backend.CurrencyCode(ui.Cfg.DisplayCurrency)
		if pairChanged {
			newCfg.FxRate, newCfg.FxUpdated = 0, ""
		}
		newCfg.LookbackDays = backN
		newCfg.CleanupDays = cleanupN
		newCfg.PushMinutesTo = pushMinutesValue(pushMinutes.Selected)
		newCfg.TitleCLI = titleCLIValue(titleCLI.Selected)
		// The default is saved as nothing, so a later default reaches it.
		newCfg.EmailGreeting = strings.TrimSpace(greeting.Text)
		if newCfg.EmailGreeting == backend.DefaultEmailGreeting {
			newCfg.EmailGreeting = ""
		}
		newCfg.DefaultMode = "subissue"
		// One month is the default, saved as nothing.
		newCfg.ReportMonths = 0
		if reportN > 1 {
			newCfg.ReportMonths = reportN
		}
		// The default is saved as nothing, so a later default reaches it.
		newCfg.KanbanNextSprints = 0
		if nextN != backend.DefaultKanbanNextSprints {
			newCfg.KanbanNextSprints = nextN
		}
		// First line stays the main board so an older build of this app, and
		// anything reading project_url, still finds the one it expects.
		var projList []string
		for _, line := range strings.FieldsFunc(projURL.Text, func(r rune) bool {
			return r == '\n' || r == '\r' || r == ',' || r == ' '
		}) {
			if line = strings.TrimSpace(line); line != "" {
				projList = append(projList, line)
			}
		}
		newCfg.ProjectURL, newCfg.ExtraProjectURLs = "", nil
		if len(projList) > 0 {
			newCfg.ProjectURL, newCfg.ExtraProjectURLs = projList[0], projList[1:]
		}
		if err := ui.Store.SaveConfig(newCfg); err != nil {
			ui.Errf(err)
			return
		}
		ui.Cfg = newCfg
		if refreshStorage != nil {
			refreshStorage()
		}
		if ui.Kanban != nil {
			shell.Hooks.KanbanUISourcesChanged(ui.Kanban)
		}
		ui.HasCfg = true
		ui.ProjItems = nil // reload against the saved project and owner
		ui.EnsureProjectCache()
		refreshRateReadout()
		msg.SetText("")
		if redrawBubbles != nil {
			redrawBubbles()
		}
		toast.Show("Settings saved")
		if pairChanged && !newCfg.HideConversion {
			rate.OnTapped()
		}
	})

	rate = widget.NewButton("Fetch exchange rate", func() {
		if !ui.HasCfg {
			msg.SetText("Save settings first.")
			return
		}
		msg.SetText("Fetching rate…")
		_, finish := ui.BeginFetch("settings-rate", "Fetching exchange rate")
		base := backend.CurrencyCode(ui.Cfg.Currency)
		disp := backend.OrDefault(ui.Cfg.DisplayCurrency, "USD")
		var r float64
		var fetchErr error
		ui.Async(func() error {
			v, err := backend.FetchRate(base, disp)
			r = v
			fetchErr = err
			return nil
		}, func() {
			defer finish()
			if fetchErr != nil {
				ui.Errf(fetchErr)
				return
			}
			ui.Cfg.FxRate = r
			ui.Cfg.FxUpdated = shell.Today()
			_ = ui.Store.SaveConfig(ui.Cfg)
			refreshRateReadout()
			// The header's readout shows the new rate; the message line under
			// the page has nothing more to add.
			msg.SetText("")
		})
	})

	ui.SettingsProgress = shell.NewLoadingIndicator()
	profileNote := widget.NewLabel("GitHub profile loads when Settings opens.")
	profileNote.Wrapping = fyne.TextWrapWord
	ui.ProfileBox = container.NewVBox(profileNote)

	// Header row: Worklog / Settings on the left, action buttons on the right
	// stacked over the exchange rate readout. Border pins the buttons to the
	// top-right so they render at their own natural height rather than
	// stretching to match the tall logo block.
	actionRow := container.NewHBox(layout.NewSpacer(), rate, save)
	actions = container.NewVBox(actionRow, container.NewHBox(layout.NewSpacer(), rateReadout))
	refreshRateReadout()
	header := container.NewBorder(nil, nil, nil, actions, settingsHeading())

	// Only the GitHub profile card carries a bubble in the sidebar, and it is
	// tinted gold to match the primary accent. The identity text fields sit
	// beneath the bubble on plain background — the profile card is what needs
	// visual weight, the fields do not.
	sidebarContent := container.NewVBox(
		shell.Bold("Identity"),
		goldPanel(ui.ProfileBox),
		sidebarField("GitHub username (optional — auto from gh)", user),
		sidebarField("Worklog owner", owner),
		sidebarField("Display name (optional)", dispName),
	)

	// Color chips share the app's org mapping. Their three-dot controls open
	// the picker; clicking the chip never changes its color accidentally.
	bubbleBox := container.NewVBox()
	redrawBubbles = func() {
		bubbleBox.Objects = nil
		var chips []fyne.CanvasObject
		var menus []*shell.Tappable
		var entries []string
		for _, x := range strings.FieldsFunc(repos.Text, func(r rune) bool {
			return r == '\n' || r == '\r' || r == ','
		}) {
			if s := strings.TrimSpace(x); s != "" {
				entries = append(entries, s)
			}
		}
		tmp := ui.Cfg
		tmp.Repos = entries
		tmp.ExtraProjectURLs = append([]string{}, tmp.ExtraProjectURLs...)
		tmp.ExtraProjectURLs = append(tmp.ExtraProjectURLs, backend.ConfiguredLines(projURL.Text)...)
		if sources, err := readKanbanSources(); err == nil {
			for _, source := range sources {
				tmp.ExtraProjectURLs = append(tmp.ExtraProjectURLs, source.URL)
			}
		}
		orgs := shell.OrgOrder(tmp)
		if len(orgs) == 0 {
			chips = append(chips, widget.NewLabelWithStyle(
				"Add a repo or org above; each one will show a colour chip here.",
				fyne.TextAlignLeading, fyne.TextStyle{Italic: true}))
		}
		for _, org := range orgs {
			org := org
			chip, menu := settingsOrgChip(org, shell.OrgColor(tmp, org), func() {
				OrgColorPicker(ui, org, shell.OrgColor(tmp, org), func() { redrawBubbles(); toast.Show("Color saved") })
			})
			chips = append(chips, chip)
			menus = append(menus, menu)
		}
		bubbleBox.Objects = []fyne.CanvasObject{shell.HoverRowsWithPill(container.NewVBox(chips...), menus,
			widgets.NewHoverPillWithOpacity(0.42, 0.95))}
		bubbleBox.Refresh()
	}
	repos.OnChanged = func(string) { redrawBubbles() }
	projURL.OnChanged = func(string) { redrawBubbles() }
	redrawBubbles()

	// Section-based layout: each section has a gold heading, a divider under
	// it, and its fields below. Spacers between sections distribute vertical
	// slack so the panel fills the full column height rather than stacking at
	// the top with a lot of dead space underneath.
	//
	// Sources merges the repo/org list with the project board URLs. Both are
	// read from the same set of orgs, so one bubble legend on the left names
	// each colour once. The two textareas stack on the right: repos on top,
	// project boards on the bottom.
	fieldsCol := container.NewVBox(
		shell.LabeledHint("Repos and orgs", "One per line, or comma-separated. A bare org name scans every repo it owns.", repos),
		shell.LabeledHint("Repo folders", "Your clones, one folder per line: a clone, or a folder of clones (clones nested up to four folders down count too). The app adds each Worklog's reference to its commits there and force-pushes the branch.", repoFolders),
		shell.LabeledHint("Project board URLs", "One per line. Status and Report read every board on the list, filtered to the worklog owner above.", projURL),
		shell.LabeledHint("Board view URLs", "Optional saved views for weekly links. Blank uses the project boards above.", boardViews),
		shell.LabeledHint("Email greeting", "Opens the weekly email Log List's Draft email writes. Blank uses \""+backend.DefaultEmailGreeting+"\".", greeting),
		shell.LabeledHint("Kanban boards and filters", "Project URLs are read directly; shared view changes do not affect these filters. Applies to Kanban and Sprint Calendar.", kanbanFields),
		container.NewGridWithColumns(2,
			shell.LabeledHint("Meeting repository", "Destination for meeting issues (owner/repo).", meetingDest),
			shell.LabeledHint("Bulk review repository", "Destination for daily bulk review issues (owner/repo).", reviewDest),
		),
	)
	legendCol := container.NewVBox(
		widget.NewLabelWithStyle("Orgs", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		bubbleBox,
	)
	sourcesSection := container.NewVBox(
		settingsTitle("Sources"),
		container.New(widgets.NewFluidRow(0.72, 0.28), fieldsCol, legendCol),
	)
	salarySection := container.NewVBox(
		settingsTitle("Salary"),
		container.NewGridWithColumns(3,
			shell.LabeledHint("Base salary", "Paid per 21 working days.", sal),
			shell.LabeledHint("Currency", "Currency the salary is paid in.", outlined(cur)),
			shell.LabeledHint("Display in", "Also show pay in this currency. Untick to hide the conversion.",
				container.NewBorder(nil, nil, shell.GoldChoice(showDisp), nil, outlined(disp))),
		),
	)
	salarySection.Add(container.NewVBox(pairRows([]fyne.CanvasObject{
		shell.LabeledHint("Weekend support from 30 Nov 2026", "Payment per set of seven issues in the salary currency. Defaults to 400.", newSupportPay),
		shell.LabeledHint("Weekday support from 30 Nov 2026", "Minutes per shift for previews and new drafts. Defaults to 270.", newSupportMins),
		shell.LabeledHint("Weekend support before 30 Nov 2026", "Payment per set completed before this date.", supportPay),
		shell.LabeledHint("Weekday support before 30 Nov 2026", "Minutes per shift for earlier previews and new drafts. Defaults to 180.", supportMins),
	})...))
	worklogFields := []fyne.CanvasObject{
		shell.LabeledHint("Look back", "Days back the commit sweep scans for unlogged work.", back),
		shell.LabeledHint("Push minutes to", "Which Worklog field a push fills with its minutes: Worklog Reported(mins), Worklog Approved(mins), or both.", pushMinutes),
		shell.AILabeledHint("AI for titles", "The AI CLI that Suggest asks for a Worklog title, and Draft email (Log List and each project) for the email's summary, from the ones installed here. It runs on that CLI's own sign-in: Claude Code on a subscription uses your plan, not API credit.", titleCLI),
		shell.LabeledHint("Clean up after (days)", "Forgets ignored commits, and the commit list on pushed entries, after this many days, or the look back if longer. The entries themselves stay. Blank keeps everything.", cleanup),
	}
	projectsSection := container.NewVBox(
		settingsTitle("Projects"),
		shell.LabeledHint("Finished report range (months)", "How many months the finished report shows at a time. Its month opens every week since the start.", reportRange),
	)
	kanbanSection := container.NewVBox(
		settingsTitle("Kanban"),
		shell.LabeledHint("Next sprints shown", "How many sprints after the current one the sprint list shows. The rest wait under Show More.", nextSprints),
	)
	worklogSection := container.NewVBox(append([]fyne.CanvasObject{settingsTitle("Worklog")},
		pairRows(worklogFields, projectsSection, kanbanSection)...)...)

	mainInner := container.NewVBox(
		sourcesSection,
		layout.NewSpacer(),
		salarySection,
		worklogSection,
		menusSection(ui, toast),
		agentSection(ui, toast),
		msg,
	)
	// Chunky theme bumps input padding so entries and the dropdown read as
	// larger controls — filling more of the panel — without needing a per-widget
	// wrapper on each one.
	// The panel stays on screen; only the fields scroll inside it. Discord
	// posts have a page of their own, behind the bell beside the gear.
	mainBubble, _ := shell.ScrollPanel(container.NewThemeOverride(mainInner,
		chunkySettingsTheme{Theme: theme.Current()}))

	// Both columns are wrapped in Stack so their contents render at natural
	// height while the column itself stretches to whatever height ratioRow
	// hands it. The padding around each column adds a real gap between the
	// two cards on top of ratioRow's own inter-column spacing.
	// Identity is fixed above; Updates floats over the bottom of the storage
	// scroll, like a Kanban column capsule over its scrolling cards.
	updates := updatePanel(ui)
	storageScroll := container.NewVScroll(container.NewVBox())
	storage, refreshStorage := storagePanel(ui, storageScroll)
	inset := &shell.ColumnInset{}
	storageScroll.Content = container.New(inset, storage)
	foot := container.New(&sidebarFooterLayout{inset: inset, gap: theme.InnerPadding() + 2}, shell.NoScrollShadow(storageScroll), updates)
	sidebar := container.NewBorder(sidebarContent, nil, nil, nil, foot)
	ui.Update.Frame = sidebar
	body := container.New(widgets.NewFluidRow(0.2, 0.8),
		container.NewPadded(sidebar),
		container.NewPadded(mainBubble),
	)
	top := container.NewVBox(header, ui.SettingsProgress.View)
	// Border pins the header on top and hands every remaining pixel to the
	// body — the Settings tab now fills to the bottom of the window instead
	// of hugging its natural content height.
	return container.NewStack(container.NewBorder(top, nil, nil, nil, body), toast.Layer)
}

// pairRows lays fields two to a row, each row as tall as its taller field.
// last follows them, paired on in the same way: the first beside the odd
// field out, or at the start of a row of its own when the fields pair up
// evenly.
func pairRows(fields []fyne.CanvasObject, last ...fyne.CanvasObject) []fyne.CanvasObject {
	cells := append(append([]fyne.CanvasObject(nil), fields...), last...)
	var rows []fyne.CanvasObject
	for i := 0; i < len(cells); i += 2 {
		right := fyne.CanvasObject(layout.NewSpacer())
		if i+1 < len(cells) {
			right = cells[i+1]
		}
		gap := theme.Padding() * 3 // the same room the two old columns had between them
		rows = append(rows, container.New(widgets.NewFluidRow(0.5, 0.5),
			container.New(layout.NewCustomPaddedLayout(0, 0, 0, gap), cells[i]),
			container.New(layout.NewCustomPaddedLayout(0, 0, gap, 0), right)))
	}
	return rows
}

// settingsTitle is a section's heading with room above it, so each section
// reads as starting fresh rather than running on from the last one's fields.
func settingsTitle(title string) fyne.CanvasObject {
	return container.New(layout.NewCustomPaddedLayout(theme.Padding()*4, 0, 0, 0), shell.SectionTitle(title))
}

// sidebarField is a field whose label wraps, so the longest label does not set
// how narrow the sidebar can get.
func sidebarField(label string, field fyne.CanvasObject) fyne.CanvasObject {
	caption := widget.NewLabel(label)
	caption.Wrapping = fyne.TextWrapWord
	return container.NewVBox(caption, field)
}

// Push minutes to: the labels Settings shows, by the value saved in config.
// Reported is the default and is saved as blank.
var pushMinutesLabels = []struct{ value, label string }{
	{"", "Reported"},
	{backend.PushMinutesApproved, "Approved"},
	{backend.PushMinutesBoth, "Reported and Approved"},
}

func pushMinutesPicker(saved string) *shell.GoldSelect {
	var options []string
	for _, o := range pushMinutesLabels {
		options = append(options, o.label)
	}
	picker := shell.NewGoldSelect(options, nil)
	picker.SetSelected(options[0])
	reported, approved := backend.PushMinutesFields(saved)
	switch {
	case reported && approved:
		picker.SetSelected(options[2])
	case approved:
		picker.SetSelected(options[1])
	}
	return picker
}

func pushMinutesValue(label string) string {
	for _, o := range pushMinutesLabels {
		if o.label == label {
			return o.value
		}
	}
	return ""
}

// titleCLINone is the AI picker's "off" choice.
const titleCLINone = "None"

// titleCLIPicker lists the AI CLIs found on this machine. A saved one that is
// no longer installed stays listed, marked, so saving does not silently drop it.
func titleCLIPicker(saved string) *shell.GoldSelect {
	options := []string{titleCLINone}
	selected := titleCLINone
	for _, c := range backend.AvailableTitleCLIs() {
		options = append(options, c.Label)
		if strings.EqualFold(c.Command, saved) {
			selected = c.Label
		}
	}
	if c, ok := backend.TitleCLIByCommand(saved); ok && selected == titleCLINone {
		selected = c.Label + " (not found)"
		options = append(options, selected)
	}
	picker := shell.NewGoldSelect(options, nil)
	picker.SetSelected(selected)
	return picker
}

func titleCLIValue(label string) string {
	label = strings.TrimSuffix(label, " (not found)")
	for _, c := range backend.TitleCLIs {
		if c.Label == label {
			return c.Command
		}
	}
	return ""
}

func outlined(control fyne.CanvasObject) fyne.CanvasObject {
	border := canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	border.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	border.StrokeWidth = 1
	border.CornerRadius = theme.InputRadiusSize()
	return container.NewStack(border, control)
}

// goldPanel is a rounded panel with a low-alpha gold background, for content
// that should read as accented rather than as another neutral card.
func goldPanel(content fyne.CanvasObject) fyne.CanvasObject {
	bg := canvas.NewRectangle(color.NRGBA{R: widgets.LogoGold.R, G: widgets.LogoGold.G, B: widgets.LogoGold.B, A: 48})
	bg.CornerRadius = shell.CellCornerRadius
	return container.NewStack(bg, container.NewPadded(content))
}

// chunkySettingsTheme grows inner padding so text fields and the dropdown
// render taller — filling more of the Settings main panel without needing
// a per-widget size wrapper on each one.
type chunkySettingsTheme struct{ fyne.Theme }

func (t chunkySettingsTheme) Size(name fyne.ThemeSizeName) float32 {
	if name == theme.SizeNameInnerPadding {
		return 10
	}
	return t.Theme.Size(name)
}

// Lines on the main panel are gold, matching its section headings.
func (t chunkySettingsTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	if name == theme.ColorNameSeparator {
		return widgets.LogoGold
	}
	return t.Theme.Color(name, variant)
}

// settingsOrgChip uses an explicit menu control to open the color picker.
func settingsOrgChip(name string, fill color.NRGBA, onPick func()) (fyne.CanvasObject, *shell.Tappable) {
	bg := canvas.NewRectangle(fill)
	bg.CornerRadius = 12
	label := canvas.NewText(name, color.White)
	label.TextSize = theme.TextSize()
	label.TextStyle = fyne.TextStyle{Bold: true}
	more := widget.NewButton("...", onPick)
	// HoverRows owns one gold pill across every org's menu control. Keep the
	// button's own hover clear so it cannot leave a second wash behind.
	menu := shell.NewTappable(container.NewThemeOverride(shell.QuietButton(more), orgMenuTheme{Theme: theme.Current()}), onPick)
	return container.NewStack(bg, container.NewPadded(container.NewBorder(nil, nil, nil, menu, container.NewCenter(label)))), menu
}

type orgMenuTheme struct{ fyne.Theme }

func (t orgMenuTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	switch name {
	case theme.ColorNameButton, theme.ColorNameHover, theme.ColorNameFocus:
		return color.Transparent
	}
	return t.Theme.Color(name, variant)
}

// nextOrgPaletteColor advances the current colour to the next slot in the
// palette. An unrecognised colour resets to the first palette entry so the
// cycle stays predictable — clicking a chip always changes it to something.
func nextOrgPaletteColor(current color.NRGBA) color.NRGBA {
	for i, p := range shell.OrgPalette {
		if p == current {
			return shell.OrgPalette[(i+1)%len(shell.OrgPalette)]
		}
	}
	return shell.OrgPalette[0]
}
