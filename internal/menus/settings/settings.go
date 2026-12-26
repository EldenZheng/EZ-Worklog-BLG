package settings

import (
	_ "embed"
	"fmt"
	"image/color"
	"math"
	"slices"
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
	var redrawBubbles, refreshStorage func()
	form := &selfSaving{ui: ui}
	c := ui.Cfg

	user := form.line(c.GithubAuthor, "auto-detected from gh — leave blank",
		func(c *backend.Config, text string) error { c.GithubAuthor = text; return nil })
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
	owner := form.line(c.WorklogOwner, "team-alex",
		func(c *backend.Config, text string) error { c.WorklogOwner = text; return nil })
	// The name a meeting issue is titled with. Left blank it comes off the
	// worklog owner, which is right for a handle that is a name.
	nameHint := func() string {
		return backend.OrDefault(backend.DisplayName(ui.Cfg), "Your name") + "  — from your worklog owner"
	}
	dispName := form.line(c.DisplayName, nameHint(),
		func(c *backend.Config, text string) error { c.DisplayName = text; return nil })
	// Folders holding the user's clones, for giving commits their Worklog's
	// reference (they are rewritten in the clone, then force-pushed).
	repoFolders := form.lines(3, strings.Join(c.RepoFolders, "\n"), `D:\code\backend`+"\n"+`D:\code  (a folder of clones)`,
		func(c *backend.Config, text string) error { c.RepoFolders = listed(text, ""); return nil })
	repos := form.lines(3, strings.Join(c.Repos, "\n"), "exampleorg  (whole org)\nexampleorg/repository\none per line, or comma-separated",
		func(c *backend.Config, text string) error { c.Repos = listed(text, ","); return nil })
	// One board per org, one per line. Status and Report read the union of
	// them, so work logged against a second org's project still counts.
	projURL := form.lines(3, strings.Join(backend.ProjectURLs(c), "\n"), "https://github.com/orgs/exampleorg/projects/9",
		func(c *backend.Config, text string) error {
			urls := listed(text, ", ")
			if err := projectLines(urls); err != nil {
				return err
			}
			// First line stays the main board so an older build of this app, and
			// anything reading project_url, still finds the one it expects.
			c.ProjectURL, c.ExtraProjectURLs = "", nil
			if len(urls) > 0 {
				c.ProjectURL, c.ExtraProjectURLs = urls[0], urls[1:]
			}
			return nil
		})
	boardViews := form.lines(2, strings.Join(c.BoardViewURLs, "\n"), "https://github.com/orgs/exampleorg/projects/1/views/1",
		func(c *backend.Config, text string) error {
			urls := listed(text, "")
			c.BoardViewURLs = urls
			return projectLines(urls)
		})
	boards, kanbanFields := newBoardList(ui, func(sources []backend.KanbanSource) error {
		return form.save(func(c *backend.Config) error { c.KanbanBoards = sources; return nil })
	})
	meetingDest := form.line(c.MeetingRepo, "owner/repository",
		repoField(func(c *backend.Config) *string { return &c.MeetingRepo }))
	reviewDest := form.line(c.BulkCodeReviewRepo, "owner/repository",
		repoField(func(c *backend.Config) *string { return &c.BulkCodeReviewRepo }))
	greeting := form.line(c.EmailGreeting, backend.DefaultEmailGreeting,
		func(c *backend.Config, text string) error {
			// The default is saved as nothing, so a later default reaches it.
			if text == backend.DefaultEmailGreeting {
				text = ""
			}
			c.EmailGreeting = text
			return nil
		})

	// Left blank when unset rather than pre-filled with a number: nobody else's
	// salary is a sensible starting guess for yours.
	amount := func(v float64) string {
		if v == 0 {
			return ""
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	sal := form.line(amount(c.BaseSalary), "",
		payField(func(c *backend.Config) *float64 { return &c.BaseSalary }))
	supportPay := form.line(amount(c.SupportSetPay), "",
		payField(func(c *backend.Config) *float64 { return &c.SupportSetPay }))
	newSupportPay := form.line(strconv.FormatFloat(c.SupportSetPayFromNov30, 'f', -1, 64), "",
		payField(func(c *backend.Config) *float64 { return &c.SupportSetPayFromNov30 }))
	supportMins := form.line(strconv.Itoa(c.WeekdaySupportMinutes("2026-11-29")), "",
		shiftField(func(c *backend.Config) *int { return &c.WeekdaySupportMins }))
	newSupportMins := form.line(strconv.Itoa(c.WeekdaySupportMinutes("2026-11-30")), "",
		shiftField(func(c *backend.Config) *int { return &c.WeekdayMinsFromNov30 }))

	savedCurrency := backend.OrDefault(c.Currency, "RM")
	cur := currencyPicker(savedCurrency)
	disp := currencyPicker(backend.OrDefault(c.DisplayCurrency, "USD"))
	// Unticked, the Report drops its converted figures. A blank currency saved
	// earlier meant the same thing, so it opens unticked.
	showDisp := widget.NewCheck("Show", nil)
	showDisp.SetChecked(!c.HideConversion && strings.TrimSpace(c.DisplayCurrency) != "")
	if !showDisp.Checked {
		disp.Disable()
	}

	pushMinutes := pushMinutesPicker(c.PushMinutesTo)
	pushMinutes.OnChanged = func(label string) {
		_ = form.save(func(c *backend.Config) error { c.PushMinutesTo = pushMinutesValue(label); return nil })
	}
	titleCLI := titleCLIPicker(c.TitleCLI)
	titleCLI.OnChanged = func(label string) {
		_ = form.save(func(c *backend.Config) error { c.TitleCLI = titleCLIValue(label); return nil })
	}

	lookBack := 7
	if c.LookbackDays > 0 {
		lookBack = c.LookbackDays
	}
	back := form.line(strconv.Itoa(lookBack), "7", func(c *backend.Config, text string) error {
		n, err := wholeNumber(text, 1, math.MaxInt32, 7, "enter a number of days, or leave it blank for 7")
		if err == nil {
			c.LookbackDays = n
		}
		return err
	})
	keep := ""
	if c.CleanupDays > 0 {
		keep = strconv.Itoa(c.CleanupDays)
	}
	cleanup := form.line(keep, "Blank keeps everything", func(c *backend.Config, text string) error {
		n, err := wholeNumber(text, 1, math.MaxInt32, 0, "enter a number of days, or leave it blank to keep everything")
		if err == nil {
			c.CleanupDays = n
		}
		return err
	})
	// Any number of months, typed in, rather than a few fixed choices. The
	// default of this one and the next is saved as nothing, so a later default
	// reaches it.
	reportRange := form.line(strconv.Itoa(backend.FinishedReportMonths(c)), "1", func(c *backend.Config, text string) error {
		n, err := wholeNumber(text, 1, backend.MaxReportMonths, 0, fmt.Sprintf("enter a number of months from 1 to %d", backend.MaxReportMonths))
		if err == nil {
			c.ReportMonths = n
			if n == 1 {
				c.ReportMonths = 0
			}
		}
		return err
	})
	nextSprints := form.line(strconv.Itoa(backend.KanbanNextSprints(c)), strconv.Itoa(backend.DefaultKanbanNextSprints), func(c *backend.Config, text string) error {
		n, err := wholeNumber(text, 1, backend.MaxKanbanNextSprints, 0, fmt.Sprintf("enter a number from 1 to %d", backend.MaxKanbanNextSprints))
		if err == nil {
			c.KanbanNextSprints = n
			if n == backend.DefaultKanbanNextSprints {
				c.KanbanNextSprints = 0
			}
		}
		return err
	})

	// Said where Save settings used to be.
	const savesItself = "Changes save on their own"
	hint := widget.NewLabel(savesItself)
	hint.SizeName = theme.SizeNameCaptionText
	if !ui.HasCfg {
		hint.SetText("Fill this in once. It saves on its own.")
	}

	// Live readout of the last fetched rate, under the button that fetches it.
	// Rendered in gold so it reads as the same accent as the Converted
	// receivable figure on the Report tab.
	rateReadout := canvas.NewText("", widgets.LogoGold)
	rateReadout.TextSize = theme.TextSize()
	rateReadout.TextStyle = fyne.TextStyle{Bold: true}
	// With the conversion unticked there is no rate to read or fetch.
	var rate *widget.Button
	var actions *fyne.Container
	fetching := false
	refreshRateReadout := func() {
		switch {
		case !showDisp.Checked:
			rateReadout.Text = ""
		case fetching:
			rateReadout.Text = "Fetching the exchange rate…"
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
	pair := func() [2]string {
		return [2]string{backend.CurrencyCode(ui.Cfg.Currency), backend.OrDefault(ui.Cfg.DisplayCurrency, "USD")}
	}
	var fetchRate func()
	fetchRate = func() {
		if fetching {
			return // the fetch under way looks again if the currencies changed
		}
		fetching = true
		refreshRateReadout()
		_, finish := ui.BeginFetch("settings-rate", "Fetching exchange rate")
		asked := pair()
		var r float64
		var fetchErr error
		ui.Async(func() error {
			r, fetchErr = backend.FetchRate(asked[0], asked[1])
			return nil
		}, func() {
			defer finish()
			fetching = false
			switch {
			case pair() != asked: // changed meanwhile
				if !ui.Cfg.HideConversion {
					fetchRate()
				}
			case fetchErr != nil:
				ui.Errf(fetchErr)
			default:
				ui.Cfg.FxRate, ui.Cfg.FxUpdated = r, shell.Today()
				if err := ui.Store.SaveConfig(ui.Cfg); err == nil {
					ui.HasCfg = true
				}
			}
			refreshRateReadout()
		})
	}
	rate = widget.NewButton("Fetch exchange rate", fetchRate)
	// The three currency controls are one setting: a rate belongs to a pair.
	saveCurrency := func() {
		was := ui.Cfg
		_ = form.save(func(c *backend.Config) error {
			// The dropdown says MYR where the saved label may say RM. Leaving a label
			// alone unless another currency is picked keeps the Report reading as it did.
			c.Currency = cur.Selected
			if cur.Selected == backend.CurrencyCode(savedCurrency) {
				c.Currency = savedCurrency
			}
			c.DisplayCurrency = disp.Selected
			c.HideConversion = !showDisp.Checked
			// Kept after a switch, the rate would print the old pair's figure beside
			// the new code as if it were converted.
			if backend.CurrencyCode(c.Currency) != backend.CurrencyCode(was.Currency) ||
				c.DisplayCurrency != backend.CurrencyCode(was.DisplayCurrency) {
				c.FxRate, c.FxUpdated = 0, ""
			}
			return nil
		})
		refreshRateReadout()
		changed := ui.Cfg.Currency != was.Currency || ui.Cfg.DisplayCurrency != was.DisplayCurrency || ui.Cfg.HideConversion != was.HideConversion
		if changed && !ui.Cfg.HideConversion && ui.Cfg.FxRate == 0 {
			fetchRate()
		}
	}
	cur.OnChanged = func(string) { saveCurrency() }
	disp.OnChanged = func(string) { saveCurrency() }
	showDisp.OnChanged = func(on bool) {
		if on {
			disp.Enable()
		} else {
			disp.Disable()
		}
		saveCurrency()
	}

	// What a change reaches is brought up to date, and nothing else: Kanban's
	// boards are fetched again only for a change to them.
	form.saved = func(was backend.Config) {
		now := ui.Cfg
		hint.SetText(savesItself)
		toast.Show("Settings saved")
		if was.GithubAuthor != now.GithubAuthor {
			ui.DrawAccount() // which one is for work may have changed
		}
		if was.WorklogOwner != now.WorklogOwner {
			dispName.SetPlaceHolder(nameHint())
		}
		projects := !slices.Equal(backend.ProjectURLs(was), backend.ProjectURLs(now))
		if projects || was.WorklogOwner != now.WorklogOwner {
			ui.ProjItems = nil // reload against the saved project and owner
			ui.EnsureProjectCache()
			if refreshStorage != nil {
				refreshStorage() // each owner and set of projects has its own backup
			}
		}
		if sources := backend.KanbanSources(now); !slices.Equal(backend.KanbanSources(was), sources) {
			if now.KanbanBoards == nil {
				boards.show(sources) // it follows the project boards
			}
			if ui.Kanban != nil {
				shell.Hooks.KanbanUISourcesChanged(ui.Kanban)
			}
			projects = true
		}
		if projects || !slices.Equal(was.Repos, now.Repos) {
			redrawBubbles()
		}
	}

	ui.SettingsProgress = shell.NewLoadingIndicator()
	profileNote := widget.NewLabel("GitHub profile loads when Settings opens.")
	profileNote.Wrapping = fyne.TextWrapWord
	ui.ProfileBox = container.NewVBox(profileNote)
	ui.Account.Changed = func() { profileChanged(ui) }

	// Header row: Worklog / Settings on the left, action buttons on the right
	// stacked over the exchange rate readout. Border pins the buttons to the
	// top-right so they render at their own natural height rather than
	// stretching to match the tall logo block.
	actionRow := container.NewHBox(layout.NewSpacer(), hint, rate)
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
		sidebarField("GitHub account", ui.AccountField()),
		sidebarField("GitHub username (optional — auto from gh)", user.view),
		sidebarField("Worklog owner", owner.view),
		sidebarField("Display name (optional)", dispName.view),
	)

	// Color chips share the app's org mapping. Their three-dot controls open
	// the picker; clicking the chip never changes its color accidentally.
	bubbleBox := container.NewVBox()
	redrawBubbles = func() {
		bubbleBox.Objects = nil
		var chips []fyne.CanvasObject
		var menus []*shell.Tappable
		tmp := ui.Cfg
		tmp.Repos = listed(repos.Text, ",")
		tmp.ExtraProjectURLs = append([]string{}, tmp.ExtraProjectURLs...)
		tmp.ExtraProjectURLs = append(tmp.ExtraProjectURLs, backend.ConfiguredLines(projURL.Text)...)
		if sources, err := boards.read(); err == nil {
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
	h := newHovers()
	fieldsCol := container.NewVBox(
		shell.LabeledHint("Repos and orgs", "One per line, or comma-separated. A bare org name scans every repo it owns.", repos.view),
		shell.LabeledHint("Repo folders", "Your clones, one folder per line: a clone, or a folder of clones (clones nested up to four folders down count too). The app adds each Worklog's reference to its commits there and force-pushes the branch.", repoFolders.view),
		shell.LabeledHint("Project board URLs", "One per line. Status and Report read every board on the list, filtered to the worklog owner above.", projURL.view),
		shell.LabeledHint("Board view URLs", "Optional saved views for weekly links. Blank uses the project boards above.", boardViews.view),
		shell.LabeledHint("Email greeting", "Opens the weekly email Log List's Draft email writes. Blank uses \""+backend.DefaultEmailGreeting+"\".", greeting.view),
		shell.LabeledHint("Kanban boards and filters", "Project URLs are read directly; shared view changes do not affect these filters. Applies to Kanban and Sprint Calendar.", kanbanFields),
		container.NewGridWithColumns(2,
			shell.LabeledHint("Meeting repository", "Destination for meeting issues (owner/repo).", meetingDest.view),
			shell.LabeledHint("Bulk review repository", "Destination for daily bulk review issues (owner/repo).", reviewDest.view),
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
			shell.LabeledHint("Base salary", "Paid per 21 working days.", sal.view),
			shell.LabeledHint("Currency", "Currency the salary is paid in.", outlined(h.lit.Select(cur))),
			shell.LabeledHint("Display in", "Also show pay in this currency. Untick to hide the conversion.",
				container.NewBorder(nil, nil, h.lit.Tick(showDisp), nil, outlined(h.lit.Select(disp)))),
		),
	)
	salarySection.Add(container.NewVBox(pairRows([]fyne.CanvasObject{
		shell.LabeledHint("Weekend support from 30 Nov 2026", "Payment per set of seven issues in the salary currency. Defaults to 400.", newSupportPay.view),
		shell.LabeledHint("Weekday support from 30 Nov 2026", "Minutes per shift for previews and new drafts. Defaults to 270.", newSupportMins.view),
		shell.LabeledHint("Weekend support before 30 Nov 2026", "Payment per set completed before this date.", supportPay.view),
		shell.LabeledHint("Weekday support before 30 Nov 2026", "Minutes per shift for earlier previews and new drafts. Defaults to 180.", supportMins.view),
	})...))
	worklogFields := []fyne.CanvasObject{
		shell.LabeledHint("Look back", "Days back the commit sweep scans for unlogged work.", back.view),
		shell.LabeledHint("Push minutes to", "Which Worklog field a push fills with its minutes: Worklog Reported(mins), Worklog Approved(mins), or both.", h.lit.Select(pushMinutes)),
		shell.AILabeledHint("AI for titles", "The AI CLI that Suggest asks for a Worklog title, and Draft email (Log List and each project) for the email's summary, from the ones installed here. It runs on that CLI's own sign-in: Claude Code on a subscription uses your plan, not API credit.", h.lit.Select(titleCLI)),
		shell.LabeledHint("Clean up after (days)", "Forgets ignored commits, and the commit list on pushed entries, after this many days, or the look back if longer. The entries themselves stay. Blank keeps everything.", cleanup.view),
	}
	projectsSection := container.NewVBox(
		settingsTitle("Projects"),
		shell.LabeledHint("Finished report range (months)", "How many months the finished report shows at a time. Its month opens every week since the start.", reportRange.view),
	)
	kanbanSection := container.NewVBox(
		settingsTitle("Kanban"),
		shell.LabeledHint("Next sprints shown", "How many sprints after the current one the sprint list shows. The rest wait under Show More.", nextSprints.view),
	)
	worklogSection := container.NewVBox(append([]fyne.CanvasObject{settingsTitle("Worklog")},
		pairRows(worklogFields, projectsSection, kanbanSection)...)...)

	mainInner := container.NewVBox(
		sourcesSection,
		layout.NewSpacer(),
		salarySection,
		worklogSection,
		menusSection(ui, toast, h),
	)
	if window := windowSection(ui, toast, h); window != nil {
		mainInner.Add(window)
	}
	mainInner.Add(agentSection(ui, toast, h))
	// Chunky theme bumps input padding so entries and the dropdown read as
	// larger controls — filling more of the panel — without needing a per-widget
	// wrapper on each one.
	// The panel stays on screen; only the fields scroll inside it. Discord
	// posts have a page of their own, behind the bell beside the gear.
	mainBubble, _ := shell.ScrollPanel(container.NewThemeOverride(h.layer(mainInner),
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
