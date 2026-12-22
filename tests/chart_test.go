package tests

import (
	"fmt"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/assemble"
	"worklog/internal/menus/report"
	"worklog/internal/menus/status"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

func testChartDays(dates ...string) []report.ChartDay {
	var days []report.ChartDay
	for i, d := range dates {
		mins := 240 + i*60
		days = append(days, report.ChartDay{
			Date:  d,
			ByOrg: map[string]int{"exampleorg": mins},
			Total: mins,
		})
	}
	return days
}

// A bar names the day under the pointer at any width: the chart is drawn from
// the size it is given, so the mapping is the same arithmetic the layout uses.
func TestDayChartMapsPointerToDay(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	dates := []string{"2026-08-01", "2026-08-02", "2026-08-03", "2026-08-04"}
	c := report.NewDayChart(backend.Config{Repos: []string{"exampleorg"}}, testChartDays(dates...), backend.Target)

	for _, w := range []float32{920, 460, 1840} {
		c.Resize(fyne.NewSize(w, 260))
		span := w - report.ChartSideMargin*2

		if got := c.Days[c.SlotAt(report.ChartSideMargin+span*0.01)].Date; got != dates[0] {
			t.Fatalf("at width %g the first bar read as %q", w, got)
		}
		if got := c.Days[c.SlotAt(report.ChartSideMargin+span*0.99)].Date; got != dates[3] {
			t.Fatalf("at width %g the last bar read as %q", w, got)
		}
		if got := c.Days[c.SlotAt(report.ChartSideMargin+span*0.6)].Date; got != dates[2] {
			t.Fatalf("at width %g the third bar read as %q", w, got)
		}
		if got := c.SlotAt(1); got != -1 {
			t.Fatalf("the left margin belongs to no day, got slot %d", got)
		}
		if got := c.SlotAt(w + 10); got != -1 {
			t.Fatalf("past the right edge belongs to no day, got slot %d", got)
		}
	}
}

// Hovering reports the day and leaving clears it; clicking opens it.
func TestDayChartHoverAndClick(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	c := report.NewDayChart(backend.Config{Repos: []string{"exampleorg"}},
		testChartDays("2026-08-01", "2026-08-02"), backend.Target)
	c.Resize(fyne.NewSize(920, 260))

	var hovered, clicked string
	c.OnHover = func(d string) { hovered = d }
	c.OnSelect = func(d string) { clicked = d }

	mid := fyne.NewPos(500, 90)
	c.MouseIn(&desktop.MouseEvent{PointEvent: fyne.PointEvent{Position: mid}})
	if hovered == "" {
		t.Fatal("hovering a bar should name its day")
	}
	c.MouseOut()
	if hovered != "" {
		t.Fatalf("leaving the chart should clear the readout, still %q", hovered)
	}
	c.Tapped(&fyne.PointEvent{Position: mid})
	if clicked == "" {
		t.Fatal("clicking a bar should open its day")
	}

	clicked = ""
	c.Tapped(&fyne.PointEvent{Position: fyne.NewPos(2, 90)})
	if clicked != "" {
		t.Fatalf("the margin is not a day, opened %q", clicked)
	}
}

// The bars are laid out from the widget's own size, so they scale with the
// window instead of being a fixed drawing pulled out of shape.
func TestDayChartBarsFollowTheWidgetSize(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	days := testChartDays("2026-08-01", "2026-08-02", "2026-08-03")
	days[2].ByOrg = map[string]int{"exampleorg": 480, "example-support": 240}
	days[2].Total = 720
	c := report.NewDayChart(backend.Config{Repos: []string{"exampleorg", "Example-Support"}}, days, backend.Target)
	r := c.CreateRenderer().(*report.DayChartRenderer)

	measure := func(w, h float32) (barW, tall float32) {
		c.Resize(fyne.NewSize(w, h))
		r.Layout(fyne.NewSize(w, h))
		return r.Slots[0].Segments[0].Size().Width, r.Slots[2].Segments[0].Size().Height
	}
	narrowW, narrowH := measure(600, 260)
	wideW, wideH := measure(1800, 400)

	if wideW <= narrowW {
		t.Fatalf("bars must widen with the chart: %g then %g", narrowW, wideW)
	}
	if wideH <= narrowH {
		t.Fatalf("bars must grow with the height: %g then %g", narrowH, wideH)
	}

	// The tallest day owns the scale, so its stack reaches the top of the plot.
	c.Resize(fyne.NewSize(900, 300))
	r.Layout(fyne.NewSize(900, 300))
	plotH := float32(300) - report.ChartAxisHeight - report.ChartTopMargin
	stack := float32(0)
	for i, seg := range r.Slots[2].Segments {
		h := seg.Size().Height
		if i > 0 {
			h -= report.ChartBarRadius // the overlap that hides the seam
		}
		stack += h
	}
	if stack < plotH-1 || stack > plotH+1 {
		t.Fatalf("the busiest day should fill the plot: %g of %g", stack, plotH)
	}

	// Two orgs, two segments, in configured order from the baseline up.
	if len(r.Slots[2].Segments) != 2 {
		t.Fatalf("a two-org day needs two segments, got %d", len(r.Slots[2].Segments))
	}
	if r.Slots[2].Segments[0].Position().Y <= r.Slots[2].Segments[1].Position().Y {
		t.Fatal("the first org must sit at the baseline")
	}
	// A day with nothing logged draws nothing.
	empty := report.NewDayChart(backend.Config{}, []report.ChartDay{{Date: "2026-08-01"}}, backend.Target)
	er := empty.CreateRenderer().(*report.DayChartRenderer)
	if len(er.Slots[0].Segments) != 0 {
		t.Fatal("an empty day should draw no bar")
	}
}

// AppTabs can only be reached by name or by position, so both are written down
// as constants — and both have to match the bar that is actually built.
//
// They drifted once already: renaming "Log work" to "Log Work" left the switch
// in main matching nothing, so opening that tab stopped refreshing the commit
// list, and adding Log List in the middle pushed Settings from 3 to 4 so a
// first run opened Report instead. Neither said anything at build time.
func TestTabNamesAndIndicesMatchTheBarThatIsBuilt(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w,
		CalMonth: "2026-08", RepMonth: "2026-08"}
	ui.Cfg = backend.Config{Repos: []string{"exampleorg"}} // no project URL: stays offline
	assemble.BuildAllTabs(ui)

	want := []string{
		shell.LogWorkTabName, shell.LogListTabName, shell.CommitListTabName, shell.MeetingTabName, shell.StatusTabName, shell.ReportTabName, shell.SettingsTabName, shell.SessionsTabName, shell.KanbanTabName, shell.PlannerTabName, shell.ProjectsTabName, shell.NotificationsTabName,
	}
	if len(ui.Tabs.Items) != len(want) {
		t.Fatalf("expected %d tabs, got %d", len(want), len(ui.Tabs.Items))
	}
	for i, name := range want {
		if got := ui.Tabs.Items[i].Text; got != name {
			t.Fatalf("tab %d is %q, want %q", i, got, name)
		}
	}
	if ui.Tabs.Items[shell.StatusTabIndex].Text != shell.StatusTabName {
		t.Fatalf("statusTabIndex points at %q", ui.Tabs.Items[shell.StatusTabIndex].Text)
	}
	if ui.Tabs.Items[shell.SettingsTabIndex].Text != shell.SettingsTabName {
		t.Fatalf("settingsTabIndex points at %q", ui.Tabs.Items[shell.SettingsTabIndex].Text)
	}
}

// Clicking a bar switches to the Status tab with that day selected, loading a
// different month if the report was looking at one.
func TestOpenDayOnCalendarSwitchesTabs(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w,
		CalMonth: "2026-08", RepMonth: "2026-08"}
	ui.Cfg = backend.Config{Repos: []string{"exampleorg"}} // no project URL: stays offline
	assemble.BuildAllTabs(ui)

	ui.OpenDayOnStatus("2026-07-15")
	if ui.CalMonth != "2026-07" {
		t.Fatalf("the calendar should follow the bar's month, got %q", ui.CalMonth)
	}
	if ui.SelDay != "2026-07-15" {
		t.Fatalf("the day should be selected, got %q", ui.SelDay)
	}
	if ui.Tabs.SelectedIndex() != shell.StatusTabIndex {
		t.Fatalf("the Status tab should be showing, got index %d", ui.Tabs.SelectedIndex())
	}
	if !contains(labels(ui.DaySwap), "2026-07-15") {
		t.Fatalf("the side panel should be showing that day: %v", labels(ui.DaySwap))
	}
}

// Each item in the day panel names the parent issue it is filed under, right
// by its duration, and the name is the link — the panel says what the work was
// and opens it in one click, rather than offering a nameless "Parent issue".
func TestDayPanelNamesTheParentIssue(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	// The test theme defines no bold monospace face, and the panel's duration
	// asks for one: laying it out under that theme panics inside the painter.
	test.ApplyTheme(t, theme.DefaultTheme())
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w, CalMonth: "2026-08", RepMonth: "2026-08"}
	ui.Cfg = backend.Config{Repos: []string{"exampleorg"}}
	w.SetContent(status.BuildStatusTab(ui))

	ui.EnsureProjectCache()
	key := shell.StatusCacheKey("2026-08")
	ui.ProjItems[key] = []backend.WorklogItem{{
		Date: "2026-08-11", Minutes: 90, Title: "Worklog 2026-08-11",
		URL:         "https://github.com/exampleorg/sample-intranet/issues/900",
		ParentTitle: "DOC ITEM ENHANCEMENT",
		ParentURL:   "https://github.com/exampleorg/sample-intranet/issues/42",
	}}
	ui.ProjLoaded[key] = true
	ui.SelDay = "2026-08-11"
	status.DrawDayPanel(ui)

	got := labels(ui.DaySwap)
	if !contains(got, "DOC ITEM ENHANCEMENT") {
		t.Fatalf("the parent issue should be named on the card: %v", got)
	}
	if !contains(got, "90 min") {
		t.Fatalf("the duration should still be there: %v", got)
	}
	if contains(got, "Parent issue") {
		t.Fatalf("the nameless link should be gone once the name is the link: %v", got)
	}

	// The parent is the same clickable gold tag Kanban cards carry, and the
	// worklog's own title is the link to the worklog; no separate "Worklog"
	// link is left at the foot.
	var parent *shell.HoverTag
	var title *shell.HoverLink
	walk(ui.DaySwap, func(c fyne.CanvasObject) {
		if tag, ok := c.(*shell.HoverTag); ok && tag.Text == "DOC ITEM ENHANCEMENT" {
			parent = tag
		}
		if h, ok := c.(*shell.HoverLink); ok && h.Text == "Worklog 2026-08-11" {
			title = h
		}
	})
	if parent == nil || parent.OnTapped == nil {
		t.Fatalf("the parent should be a clickable tag: %v", got)
	}
	if title == nil || title.URL == nil || title.URL.String() != "https://github.com/exampleorg/sample-intranet/issues/900" {
		t.Fatalf("the title should link to the worklog: %v", got)
	}
	for _, text := range got {
		if text == "Worklog" {
			t.Fatalf("the separate Worklog link should be gone: %v", got)
		}
	}
}

// A day is opened to see where its hours went, so the panel leads with the
// worklog that took the most of them rather than with whatever the project
// happened to return first.
func TestDayPanelPutsTheBiggestWorklogOnTop(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	test.ApplyTheme(t, theme.DefaultTheme())
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w, CalMonth: "2026-08", RepMonth: "2026-08"}
	ui.Cfg = backend.Config{Repos: []string{"exampleorg"}}
	w.SetContent(status.BuildStatusTab(ui))

	ui.EnsureProjectCache()
	key := shell.StatusCacheKey("2026-08")
	ui.ProjItems[key] = []backend.WorklogItem{
		{Date: "2026-08-11", Minutes: 120, Title: "smallest",
			URL: "https://github.com/exampleorg/repo/issues/3"},
		{Date: "2026-08-11", Minutes: 240, Title: "biggest",
			URL: "https://github.com/exampleorg/repo/issues/1"},
		{Date: "2026-08-11", Minutes: 220, Title: "middling",
			URL: "https://github.com/exampleorg/repo/issues/2"},
	}
	ui.ProjLoaded[key] = true
	ui.SelDay = "2026-08-11"
	status.DrawDayPanel(ui)

	got := labels(ui.DaySwap)
	if !inOrder(got, "240 min", "220 min", "120 min") {
		t.Fatalf("the day should read 240, 220, 120 down the panel: %v", got)
	}
	// The day's own total is above all of them and is not one of the items.
	if !inOrder(got, "580/480 min", "240 min") {
		t.Fatalf("the day's total should still head the panel: %v", got)
	}
}

// With no day picked the panel keeps its place and says what to do, so the
// calendar does not resize itself every time a day is opened or closed.
func TestDayPanelHoldsItsPlaceWithNoSelection(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w, CalMonth: "2026-08", RepMonth: "2026-08"}
	ui.Cfg = backend.Config{Repos: []string{"exampleorg"}}
	w.SetContent(status.BuildStatusTab(ui))

	if !ui.DaySide.Visible() {
		t.Fatal("the side panel must stay in the layout with nothing selected")
	}
	status.DrawDayPanel(ui)
	got := strings.Join(labels(ui.DaySwap), " ")
	if !strings.Contains(got, "Select any date") {
		t.Fatalf("expected the prompt to pick a date, got %q", got)
	}
	// Centred, not stacked at the top: the prompt is the panel's whole content.
	if findCenter(ui.DaySwap) == nil {
		t.Fatal("the prompt should be centred in the panel")
	}
}

// findCenter returns the first container laid out by fyne's centre layout.
func findCenter(o fyne.CanvasObject) *fyne.Container {
	c, ok := o.(*fyne.Container)
	if !ok {
		return nil
	}
	if fmt.Sprintf("%T", c.Layout) == fmt.Sprintf("%T", container.NewCenter().Layout) {
		return c
	}
	for _, child := range c.Objects {
		if g := findCenter(child); g != nil {
			return g
		}
	}
	return nil
}

// The readout under the chart names the day and its split, and goes back to the
// caption when the pointer leaves.
func TestChartReadoutNamesTheDay(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w,
		Cfg: backend.Config{Repos: []string{"exampleorg", "Example-Support"}}}

	days := []report.ChartDay{{
		Date:  "2026-08-03",
		ByOrg: map[string]int{"exampleorg": 300, "example-support": 180},
		Total: 480,
	}}
	body := report.ChartWithReadout(ui, days, "2026-08-01", "2026-08-31")

	var chart *report.DayChart
	walk(body, func(o fyne.CanvasObject) {
		if c, ok := o.(*report.DayChart); ok {
			chart = c
		}
	})
	if chart == nil {
		t.Fatal("no chart was built")
	}
	chart.OnHover("2026-08-03")
	got := strings.Join(labels(body), " ")
	for _, want := range []string{"Mon 3 Aug", "8h of 8h", "exampleorg 5h", "example-support 3h"} {
		if !strings.Contains(got, want) {
			t.Fatalf("readout missing %q: %q", want, got)
		}
	}
	chart.OnHover("")
	if !strings.Contains(strings.Join(labels(body), " "), "Minutes per day") {
		t.Fatal("leaving the chart should restore the caption")
	}
	// A day with nothing on it says so rather than showing a zero split.
	chart.OnHover("2026-08-04")
	if !strings.Contains(strings.Join(labels(body), " "), "nothing logged") {
		t.Fatal("an empty day should be named as empty")
	}
}

// Opening the Report tab re-reads the exchange rate at most once a day: the
// rate barely moves, the tab gets opened constantly, but a stamp from last
// month quietly misstates the pay.
func TestRefreshRateOnlyOncePerDay(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w, HasCfg: true,
		CalMonth: shell.ThisMonth(), RepMonth: shell.ThisMonth()}
	ui.Cfg = backend.Config{Currency: "RM", DisplayCurrency: "USD", FxRate: 4.2, FxUpdated: shell.Today()}

	ui.RefreshRate(false)
	if ui.RateLoading {
		t.Fatal("a rate fetched today should not be fetched again on open")
	}

	// Settings has no rate to convert to: nothing to fetch, nothing to do.
	ui.Cfg = backend.Config{Currency: "RM"}
	ui.RefreshRate(true)
	if ui.RateLoading {
		t.Fatal("with no display currency there is nothing to fetch")
	}

	// Unconfigured app: the tab must not reach for the network at all.
	ui.HasCfg = false
	ui.Cfg = backend.Config{Currency: "RM", DisplayCurrency: "USD", FxUpdated: "2026-01-01"}
	ui.RefreshRate(false)
	if ui.RateLoading {
		t.Fatal("an unconfigured app should not fetch a rate")
	}
}
