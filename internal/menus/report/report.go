package report

import (
	_ "embed"
	"encoding/csv"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// ============================ Report ============================

func BuildReportTab(ui *shell.UI) fyne.CanvasObject {
	prev := widget.NewButtonWithIcon("", theme.NavigateBackIcon(), func() {
		ui.RepMonth = shell.ShiftMonth(ui.RepMonth, -1)
		DrawReport(ui)
		ui.LoadReport(false)
	})
	next := widget.NewButtonWithIcon("", theme.NavigateNextIcon(), func() {
		ui.RepMonth = shell.ShiftMonth(ui.RepMonth, 1)
		DrawReport(ui)
		ui.LoadReport(false)
	})
	ui.RepTitle = widget.NewLabelWithStyle("", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	exportBtn := widget.NewButton("Export CSV", func() { exportCSV(ui) })
	refresh := widget.NewButtonWithIcon("Refresh from GitHub", theme.ViewRefreshIcon(), func() {
		ui.EnsureProjectCache()
		delete(ui.ProjLoaded, shell.ReportCacheKey(ui.RepMonth))
		ui.RefreshRate(true) // an explicit refresh re-reads the rate too
		DrawReport(ui)
		ui.LoadReport(true)
	})
	// The exchange rate on its own, for the conversions: GitHub is not asked.
	ui.RepRate = widget.NewButtonWithIcon("Refresh rate", refreshRateIcon, func() { ui.RefreshRate(true) })
	navigation := container.NewHBox(prev, ui.RepTitle, next)
	ui.RepCount = shell.NewWorklogCount(ui.ReportApproved, func(approved bool) {
		ui.ReportApproved = approved
		ui.ReplayArrival("report")
		DrawReport(ui)
	})
	actions := container.NewHBox(layout.NewSpacer(), widget.NewLabel("Worklog"), ui.RepCount, refresh, ui.RepRate, exportBtn)
	head := container.New(widgets.NewFlowGrid(max(float32(360), actions.MinSize().Width), 0, 40), navigation, actions)

	ui.RepBox = container.NewStack()
	ui.ReportProgress = shell.NewLoadingIndicator()
	ui.RepHead = container.NewVBox(head, ui.ReportProgress.View)
	ui.RepBox.Add(ui.RepHead)
	ui.RepBody = container.NewStack(ui.RepBox)
	return shell.PageInset(ui.RepBody)
}

func DrawReport(ui *shell.UI) {
	defer ui.SyncLoading()
	if ui.RepBox == nil {
		return
	}
	ui.RepTitle.SetText(shell.ReportPeriodName(ui.RepMonth))
	if ui.RepRate != nil {
		// Only while the report converts, and not while a rate is on its way.
		if ui.Cfg.HideConversion || strings.TrimSpace(ui.Cfg.DisplayCurrency) == "" {
			ui.RepRate.Hide()
		} else {
			ui.RepRate.Show()
		}
		if ui.RateLoading {
			ui.RepRate.Disable()
		} else {
			ui.RepRate.Enable()
		}
	}
	if !ui.HasCfg {
		ui.RepBox.Objects = []fyne.CanvasObject{container.NewVBox(ui.RepHead, widget.NewLabel("Open Settings first."))}
		ui.RepBox.Refresh()
		shell.Relayout(ui.RepBody)
		return
	}
	// Report reflects the GitHub project, filtered to the worklog owner.
	key := shell.ReportCacheKey(ui.RepMonth)
	fetched, cached := ui.ItemsFor(key)
	// The fetch reaches months before the period so the weekend support carry
	// can be seen; everything the report reports on is the period alone.
	fromDate, toDate, _ := backend.ReportBounds(ui.RepMonth)
	var all, runUp []backend.WorklogItem
	for _, it := range fetched {
		switch {
		case it.Date < fromDate:
			runUp = append(runUp, it)
		case it.Date <= toDate:
			all = append(all, it)
		}
	}
	// Everything below the key reads the filtered set — the money included. The
	// period is worth a different amount depending on whose work is in it, and
	// showing one employer's chart over both employers' pay would be a lie in
	// the only place on the tab that has to be right.
	reportedAll := all
	all = shell.CountedWorklogItems(all, ui.ReportApproved)
	items := ui.ShownItems(all)
	if !cached {
		ui.EnsureProjectCache()
		if ui.ProjErr[key] != nil && !ui.ProjLoading[key] {
			ui.RepBox.Objects = []fyne.CanvasObject{container.NewVBox(ui.RepHead, shell.ColorLabel(ui.ProjErr[key].Error(), theme.ColorNameError))}
			ui.RepBox.Refresh()
			shell.Relayout(ui.RepBody)
			return
		}
		ui.RepBox.Objects = []fyne.CanvasObject{container.NewVBox(ui.RepHead, widget.NewLabel("Loading worklogs from GitHub…"))}
		ui.RepBox.Refresh()
		shell.Relayout(ui.RepBody)
		return
	}
	metricFigures = nil
	totals := backend.TotalsFromItems(items, "")
	rep := backend.ReportFromTotals(ui.Cfg, totals)
	// Drafts are shown, never counted in the settled figures. Every figure
	// below this line — payable days, receivable, complete/logged — is what
	// the board holds, because that is what will actually be paid. Work still
	// sitting on this machine gets a projection of its own further down.
	savedRows, _ := ui.Store.ReadRows()
	drafts := ui.ShownDrafts(ui.ShownRows(savedRows))
	fetchFrom, _, _ := backend.ReportFetchBounds(ui.RepMonth)
	pendingSupport := backend.PendingWeekendSupportItems(ui.Cfg, drafts, fetched, fetchFrom, toDate)
	draftByDay := map[string]int{}
	for _, r := range drafts {
		if r["type"] != backend.KindWeekendSupport && r["pushed_at"] == "" && r["date"] >= fromDate && r["date"] <= toDate {
			draftByDay[r["date"]] += r.Minutes()
		}
	}
	projectedRunUp := append([]backend.WorklogItem(nil), ui.ShownItems(runUp)...)
	projectedSupportItems := append([]backend.WorklogItem(nil), items...)
	for _, it := range pendingSupport {
		if it.Date < fromDate {
			projectedRunUp = append(projectedRunUp, it)
		} else {
			projectedSupportItems = append(projectedSupportItems, it)
			draftByDay[it.Date] += it.Minutes
		}
	}
	draftTotal := 0
	for _, m := range draftByDay {
		draftTotal += m
	}
	// What the run-up could not make a set out of comes forward. A remainder,
	// so a period never gets paid for work an earlier report already paid for.
	support := backend.WeekendSupportForPeriod(ui.Cfg, ui.ShownItems(runUp), items)
	supportBonus := support.Bonus
	projectedSupport := backend.WeekendSupportForPeriod(ui.Cfg, projectedRunUp, projectedSupportItems)
	totalReceivable := rep.Receivable + supportBonus

	// Projected receivable is what the period would pay once everything pending
	// lands: every draft on this machine, the support shifts pencilled in, and
	// the Sprint Calendar's plans. The pay math is the same, run on totals merged
	// with them by day so pending time that finishes an under-target day lifts
	// payable days accordingly. These totals carry forward the earned support
	// bonus. The Support bonus card shows the estimate from saved support drafts.
	projectedTotals := map[string]int{}
	for d, m := range totals {
		projectedTotals[d] = m
	}
	plannedByDay := ui.PlannedByDay(fromDate, toDate, reportedAll)
	plannedTotal, pendingTotal := 0, 0
	supportByDay := ui.SupportPlaceholdersByDay(fromDate, toDate, reportedAll)
	for _, pending := range []map[string]int{draftByDay, supportByDay, plannedByDay} {
		for d, m := range pending {
			projectedTotals[d] += m
			pendingTotal += m
		}
	}
	for _, m := range plannedByDay {
		plannedTotal += m
	}
	projected := backend.ReportFromTotals(ui.Cfg, projectedTotals)
	projectedTotalReceivable := projected.Receivable + supportBonus

	money := func(v float64) string { return rep.Currency + " " + shell.CommaAmount(v) }
	converted := func(v float64) string {
		if rep.FxRate == 0 || rep.DisplayCurrency == "" {
			return "Not configured"
		}
		return rep.DisplayCurrency + " " + shell.CommaAmount(v*rep.FxRate)
	}
	// Unticking Display in in Settings takes every converted figure off the tab.
	showConversion := !ui.Cfg.HideConversion
	convertedTag := func(v float64) string {
		if !showConversion {
			return "" // a metric with no conversion draws no line for it
		}
		return "Converted: " + converted(v)
	}

	// Working days are read off the calendar, so the tile is right even for a
	// period nobody has logged a minute into yet.
	wdGone, wdTotal := backend.WorkingDaysProgress(fromDate, toDate, shell.Today())
	daysGone, daysTotal := backend.CalendarDaysProgress(fromDate, toDate, shell.Today())
	wdNote := fmt.Sprintf("%d/%d working days gone", wdGone, wdTotal)
	if wdTotal != backend.Divisor {
		// Pay still divides by 21 whatever the calendar says; say so rather
		// than let a 22-day period read like a miscount.
		wdNote += fmt.Sprintf(" (pay divides by %d)", backend.Divisor)
	}

	supportDetail := fmt.Sprintf("%d issues, %d set(s)", support.Issues, support.Sets)
	if support.CarriedIn > 0 {
		supportDetail = fmt.Sprintf("%d carried in + %s", support.CarriedIn, supportDetail)
	}
	if left := (support.CarriedIn + support.Issues) % backend.SupportSetSize; left > 0 {
		supportDetail += fmt.Sprintf(", %d carry to next", left)
	}
	supportCardAmount, supportCardDetail := supportBonus, supportDetail
	if len(pendingSupport) > 0 {
		supportCardAmount = projectedSupport.Bonus
		supportCardDetail = fmt.Sprintf("Projected: %d set%s including %d saved draft%s",
			projectedSupport.Sets, shell.Plural(projectedSupport.Sets), len(pendingSupport), shell.Plural(len(pendingSupport)))
	}
	if support.HasUnpricedSet || ui.Cfg.SupportSetPayOn(toDate) == 0 {
		supportCardDetail += " — set the support payment in Settings"
	}

	// The yellow "projected" tile sits beside the settled one so the two
	// figures read as a pair — this-is-yours-now next to this-is-yours-once-
	// pushed. Its note carries the delta so a glance says how much depends on
	// the drafts. Both notes keep to one line beside the conversion.
	draftSurface, draftHeader, draftBorder := draftPanelTones()
	// The days paid. The hours past 8 in them are Extra past 480's, below:
	// beside a long conversion this note has room for one line only.
	payDays := func(r backend.Report) string {
		return fmt.Sprintf("%.2f days × %s", r.PayableDays, money(r.DailyRate))
	}
	payableNote := payDays(rep)
	projectedNote := payDays(projected)
	if projected.Receivable > rep.Receivable {
		// The rate is the Payable card's, beside it.
		projectedNote = fmt.Sprintf("%.2f days, +%s pending", projected.PayableDays,
			money(projected.Receivable-rep.Receivable))
	}
	payableBeforeSupport := "(" + money(rep.Receivable) + " before support)"
	projectedBeforeSupport := "(" + money(projected.Receivable) + " before support)"
	stats := container.New(widgets.NewFlowGrid(220, 0, 126),
		reportMetricWithAside(money(totalReceivable), "Payable", payableNote, payableBeforeSupport, convertedTag(totalReceivable)),
		reportMetricTintedWithAside(money(projectedTotalReceivable), "Payable after pendings", projectedNote, projectedBeforeSupport, convertedTag(projectedTotalReceivable), draftSurface, draftHeader, draftBorder),
		reportMetricDarkBlue(money(supportCardAmount), "Support bonus", supportCardDetail, convertedTag(supportCardAmount),
			// Opens the weekly form for saving daily support drafts.
			shell.QuietButton(widget.NewButtonWithIcon("", theme.ContentAddIcon(), func() { ui.ShowWeekendSlatePopup() }))),
	)
	timeStats := container.New(widgets.NewFlowGrid(220, 0, 126),
		reportMetric(fmt.Sprintf("%.1fh", float64(rep.TotalMin)/60), "Time logged",
			fmt.Sprintf("÷ 8h = %.2f days, %d of %d logged days complete",
				float64(rep.TotalMin)/backend.Target, rep.DaysComplete, rep.DaysLogged)),
		reportMetric(backend.HoursMins(draftTotal), "Saved here, not pushed",
			fmt.Sprintf("÷ 8h = %.2f days, not in the settled figures", float64(draftTotal)/backend.Target)),
	)
	fullCycle, fullDays := RemainingCycleProjection(ui.Cfg, projectedTotals, fromDate, toDate, shell.Today(), false)
	weekdays, weekdayDays := RemainingCycleProjection(ui.Cfg, projectedTotals, fromDate, toDate, shell.Today(), true)
	fullPay, weekdayPay := fullCycle.Receivable, weekdays.Receivable
	// What is left of the period and what it pays if every day left is
	// worked: the two counts and the two projections read together.
	var periodRows []fyne.CanvasObject
	if rep.BaseSalary == 0 {
		periodRows = append(periodRows, reportText("Set your base salary in Settings to see what this period is worth."))
	}
	// Each projection as worklog pay alone, then with the support bonus, and
	// the conversion of each under it. The bonus is the Support bonus card's:
	// what is earned, plus the sets the saved support drafts would complete,
	// since the worklog pay beside it counts drafts too.
	payPair := func(v float64) [2][2]string {
		pair := [2][2]string{{money(v)}, {money(v + supportCardAmount)}}
		if showConversion {
			pair[0][1], pair[1][1] = converted(v), converted(v+supportCardAmount)
		}
		return pair
	}
	periodRows = append(periodRows,
		periodProjection("Full remaining cycle", fmt.Sprintf("%d day%s left", fullDays, shell.Plural(fullDays)),
			fmt.Sprintf("%d/%d calendar days gone", daysGone, daysTotal), daysGone, daysTotal, payPair(fullPay)),
		widget.NewSeparator(),
		periodProjection("Full weekdays only", fmt.Sprintf("%d weekday%s left", weekdayDays, shell.Plural(weekdayDays)),
			wdNote, wdGone, wdTotal, payPair(weekdayPay)))
	foot := "8h on every day left, today included, over what is logged, drafted and planned. "
	if fullCycle.ExtraDays > 0 {
		foot += fmt.Sprintf("Includes %.1f days for hours past 8 on your top %d days. ",
			fullCycle.ExtraDays, backend.ExtraDaysTop)
	}
	foot += "+ support adds the support bonus, saved support drafts included."
	if showConversion && rep.FxRate != 0 && rep.DisplayCurrency != "" {
		foot += fmt.Sprintf(" Rate 1 %s = %s %s, updated %s.", rep.Currency, shell.CommaAmount(rep.FxRate),
			rep.DisplayCurrency, backend.OrDefault(rep.FxUpdated, "never"))
	}
	periodRows = append(periodRows, reportCaption(foot))
	period := reportSection("Period at a glance", periodRows...)

	// The chart is per day, so it needs the split per day — the period totals
	// only say who the month belonged to, not which day was whose. Every day in
	// the period gets a slot, logged or not, so the axis is a real calendar.
	byDayOrg := map[string]map[string]int{}
	for _, it := range items {
		if byDayOrg[it.Date] == nil {
			byDayOrg[it.Date] = map[string]int{}
		}
		byDayOrg[it.Date][shell.ItemOrg(it)] += it.Minutes
	}
	var days []ChartDay
	if from, err := time.Parse("2006-01-02", fromDate); err == nil {
		to, _ := time.Parse("2006-01-02", toDate)
		for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
			ds := d.Format("2006-01-02")
			day := ChartDay{Date: ds, ByOrg: byDayOrg[ds], Draft: draftByDay[ds], Support: supportByDay[ds], Planned: plannedByDay[ds]}
			for _, m := range day.ByOrg {
				day.Total += m
			}
			days = append(days, day)
		}
	}
	chart, dayChart := chartWithReadout(ui, days, fromDate, toDate)

	// Where the period's hours actually went. The bar is each org's share of
	// the total, in that org's colour — the same key the calendar and the
	// pending tiles use, so one colour means one employer everywhere.
	//
	// Counted from the unfiltered period, and tapping a row filters the tab.
	// This is the report's colour key, so it has to keep showing the org that
	// was switched off, at the size it really is: shares recomputed against
	// whatever is left would read 100% for one org and call it the whole month.
	byOrg := shell.MinutesByOrg(all)
	allMin := 0
	for _, m := range byOrg {
		allMin += m
	}
	split := []fyne.CanvasObject{shell.Bold("By organisation — tap one to show only the others")}
	// A switched-off row keeps its place and goes grey, dot and bar together —
	// the same washed-out colour the key uses, so one look says what is
	// currently out of every figure above.
	addSplitRow := func(key, name string, fill color.Color, mins int, amount string) {
		nameColor := theme.ColorNameForeground
		if !ui.OrgShown(key) {
			fill = shell.Dimmed(fill)
			nameColor = theme.ColorNamePlaceHolder
			amount = "hidden"
		}
		row := container.New(widgets.NewRatioRow(0.04, 0.22, 0.54, 0.20),
			shell.OrgDotIn(fill),
			container.NewCenter(shell.ColorLabel(name, nameColor)),
			ui.ShareBar("report/"+key, fill, float32(mins)/float32(max(allMin, 1)), 12),
			widget.NewLabelWithStyle(amount, fyne.TextAlignTrailing,
				fyne.TextStyle{Monospace: true}))
		// Same hover and press animation as the legend chips elsewhere.
		split = append(split, shell.NewFilterTappable(row, func() { ui.ToggleOrg(key) }))
	}
	for _, org := range shell.OrgsByShare(ui.Cfg, byOrg) {
		mins := byOrg[org]
		pct := 0
		if allMin > 0 {
			pct = int(float64(mins) / float64(allMin) * 100)
		}
		addSplitRow(org, backend.OrDefault(org, "unknown org"), shell.OrgColor(ui.Cfg, org), mins,
			fmt.Sprintf("%s (%d%%)", backend.HoursMins(mins), pct))
	}
	if len(byOrg) == 0 {
		split = append(split, widget.NewLabel("Nothing logged in this period."))
	}
	// Always last. Their bars use the same scale as the org rows above.
	addSplitRow(shell.DraftsKey, shell.DraftLogsLabel, shell.DraftKeyFill(), draftTotal, backend.HoursMins(draftTotal))
	addSplitRow(shell.PlansKey, shell.PlannedIssuesLabel, shell.PlannerPlanColor, plannedTotal, backend.HoursMins(plannedTotal))

	var dayDetails []fyne.CanvasObject
	if len(rep.Incomplete) > 0 {
		rows := []fyne.CanvasObject{container.NewGridWithColumns(3, shell.Bold("Date"), shell.Bold("Logged (min)"), shell.Bold("Missing (min)"))}
		for _, x := range rep.Incomplete {
			rows = append(rows, container.NewGridWithColumns(3,
				widget.NewLabel(x.Date), widget.NewLabel(strconv.Itoa(x.Minutes)),
				widget.NewLabel(strconv.Itoa(backend.Target-x.Minutes))))
		}
		dayDetails = append(dayDetails, reportSection("Days under 480", rows...))
	}
	top := container.NewVBox(stats, chart, shell.FilterGroup(layout.NewVBoxLayout(), split...))
	lower := append([]fyne.CanvasObject{period, overTargetSection(rep, projected, money, convertedTag)}, dayDetails...)
	// The period's two pay columns need their width: a narrower cell would
	// run its figures into each other.
	bottom := container.NewVBox(timeStats, container.New(widgets.NewFlowGrid(max(float32(300), period.MinSize().Width), 0, 0), lower...))
	ui.RepBox.Objects = []fyne.CanvasObject{shell.ShortPage(container.NewVBox(ui.RepHead, top), container.NewVScroll(bottom), 260)}
	ui.RepBox.Refresh()
	shell.Relayout(ui.RepBody)
	// A period opened, or its tab opened, arrives: the chart's days come in left
	// to right and the tiles' figures count up to their values.
	// Held back while the period or the exchange rate is still being fetched:
	// the figures that arrive are the fresh ones.
	var arrive *shell.Arrival
	if !ui.Fetching(key) && !ui.RateLoading {
		arrive = ui.Arrival("report", ui.RepMonth)
	}
	dayChart.Arrive(arrive)
	arrive.CountUp(metricFigures)
	metricFigures = nil
}

// overTargetSection is the time the period's days hold past the payable 480,
// tinted with the beige of such a day: what it adds to the pay, then every day
// that ran over, the most first. The period's five highest days are numbered
// in gold, the only ones whose time past 480 counts (backend.ReportFromTotals).
func overTargetSection(rep, projected backend.Report, money, convertedTag func(float64) string) fyne.CanvasObject {
	over := append(rep.Over[:0:0], rep.Over...)
	sort.SliceStable(over, func(i, j int) bool {
		if over[i].Minutes != over[j].Minutes {
			return over[i].Minutes > over[j].Minutes
		}
		return over[i].Date < over[j].Date
	})
	// What the extra days are worth at the daily rate, and its conversion, with
	// the time behind them beside it.
	figure, note, conversion := fmt.Sprintf("+%.1f days", rep.ExtraDays), "Set your base salary in Settings to price them.", ""
	if rep.DailyRate > 0 {
		pay := rep.ExtraDays * rep.DailyRate
		figure, note, conversion = money(pay), fmt.Sprintf("%.1f days × %s", rep.ExtraDays, money(rep.DailyRate)), convertedTag(pay)
	}
	var facts [][2]string
	if len(over) > 0 {
		facts = append(facts,
			[2]string{"Time past 480", backend.HoursMins(rep.OvertimeMin)},
			[2]string{"Days past 480", strconv.Itoa(len(over))})
	} else {
		top, topDay := 0, ""
		for d, m := range rep.Totals {
			if m > top || (m == top && d < topDay) {
				top, topDay = m, d
			}
		}
		highest := "No day logged yet"
		if top > 0 {
			highest = fmt.Sprintf("%s, %s", backend.HoursMins(top), reportDay(topDay))
		}
		facts = append(facts, [2]string{"Days past 480", "None yet"}, [2]string{"Highest day", highest})
	}
	if more := projected.ExtraDays - rep.ExtraDays; more > 0 {
		facts = append(facts, [2]string{"Once pendings land", fmt.Sprintf("+%.1f days", more)})
	}
	rows := []fyne.CanvasObject{reportFigureWithFacts(figure, note, conversion, facts)}
	if len(over) > 0 {
		rows = append(rows, widget.NewSeparator(),
			container.NewGridWithColumns(4, shell.Bold("Date"), shell.Bold("Logged (min)"), shell.Bold("Extra (min)"), shell.Bold("Adds")))
		for _, x := range over {
			extra := strconv.Itoa(x.Minutes - backend.Target)
			if x.Minutes >= backend.DayMax {
				extra += " MAX"
			}
			// What the day adds: a gold chip when it pays, else plain text.
			date := x.Date
			var adds fyne.CanvasObject = widget.NewLabel("—")
			if x.Rank > 0 {
				date = fmt.Sprintf("%d. %s", x.Rank, x.Date)
				adds = shell.Bold("0")
				if x.ExtraDays > 0 {
					adds = container.NewHBox(container.NewCenter(shell.TextBadge(fmt.Sprintf("+%.1f day", x.ExtraDays))))
				}
			}
			var row fyne.CanvasObject = container.NewGridWithColumns(4,
				widget.NewLabel(date), widget.NewLabel(strconv.Itoa(x.Minutes)), widget.NewLabel(extra), adds)
			if x.Rank > 0 {
				row = container.NewThemeOverride(container.NewGridWithColumns(4,
					shell.Bold(date), shell.Bold(strconv.Itoa(x.Minutes)), shell.Bold(extra), adds),
					widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: widgets.LogoGold})
			}
			rows = append(rows, row)
		}
		rows = append(rows, reportCaption(fmt.Sprintf(
			"In gold: the period's %d highest days, the only ones whose time past 480 counts. "+
				"Every full %d min past 480 adds half a day, counted up to %d (15h): %d or more adds 0.5.",
			backend.ExtraDaysTop, backend.ExtraStep, backend.DayMax, backend.Target+backend.ExtraStep)))
	}
	return overTargetPanel("Extra past 480", container.NewVBox(rows...))
}

// reportDay is a date as the report's readouts say it: "Tue 11 Aug".
func reportDay(date string) string {
	if t, err := time.Parse("2006-01-02", date); err == nil {
		return t.Format("Mon 2 Jan")
	}
	return date
}

func exportCSV(ui *shell.UI) {
	// Export the project worklog items shown in this payroll period. The cache
	// behind it reaches months further back — that run-up is only there for the
	// weekend support carry, and exporting it would put three extra months into
	// a file named after one period.
	fromDate, toDate, _ := backend.ReportBounds(ui.RepMonth)
	fetched, _ := ui.ItemsFor(shell.ReportCacheKey(ui.RepMonth))
	fetched = shell.CountedWorklogItems(fetched, ui.ReportApproved)
	var items []backend.WorklogItem
	for _, it := range fetched {
		if it.Date >= fromDate && it.Date <= toDate {
			items = append(items, it)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Date < items[j].Date })
	out := filepath.Join(shell.ExportsDir(), fmt.Sprintf("worklog-%s-to-%s.csv", fromDate, toDate))
	f, err := os.Create(out)
	if err != nil {
		ui.Errf(err)
		return
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"date", "minutes", "owner", "title", "remarks", "url"})
	for _, it := range items {
		_ = w.Write([]string{it.Date, strconv.Itoa(it.Minutes), it.Owner, it.Title, it.Remarks, it.URL})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		ui.Errf(err)
		return
	}
	shell.ShowInformation("Exported", fmt.Sprintf("Saved %d items to:\n%s", len(items), out), ui.Win)
}
