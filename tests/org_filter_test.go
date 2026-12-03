package tests

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/logwork"
	"worklog/internal/menus/report"
	"worklog/internal/menus/status"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// A legend tap updates the report immediately while only that button fades.
// Repeated taps replace that picture; stale frames cannot erase the new
// fade, and leaving the tab clears it instead of painting over the next page.
func TestOrgFilterFadesOnlyButtonAndCancelsCleanly(t *testing.T) {
	ui := statusUI(t)
	base := fyne.CurrentApp()
	defer base.Quit()
	ui.HasCfg = true
	page := report.BuildReportTab(ui)
	key := shell.ReportCacheKey(ui.RepMonth)
	ui.ProjItems[key] = append([]backend.WorklogItem(nil), ui.ProjItems[shell.StatusCacheKey(ui.CalMonth)]...)
	ui.ProjLoaded[key] = true
	report.DrawReport(ui)
	ui.Tabs = shell.NewPillTabs(container.NewTabItem("Report", page),
		container.NewTabItem("Other", widget.NewLabel("another page")))
	ui.Win.Resize(fyne.NewSize(1400, 1000))
	shell.FitScreen(ui.Win, ui.Tabs)
	// FitScreen settles its initial width on a timer. The test driver runs
	// fyne.Do on that timer's goroutine, so let it finish before rendering
	// snapshots; the font painter requires these operations to be serial.
	time.Sleep(150 * time.Millisecond)
	// This test changes tabs, not window widths. Keep the established layout
	// without starting another deferred resize while the test driver swaps tabs.
	ui.Win.Content().(*fyne.Container).Layout = layout.NewStackLayout()
	driver := &fadeOnlyDriver{cascadeFrameDriver{Driver: base.Driver()}}
	fyne.SetCurrentApp(&motionTestApp{App: base, driver: driver})
	defer fyne.SetCurrentApp(base)
	layer := ui.Win.Content().(*fyne.Container).Objects[1].(*fyne.Container)

	button := tapKey(t, ui.RepBox, "exampleorg")
	if ui.OrgShown("exampleorg") || driver.animation == nil || len(fadePictures(layer)) != 1 {
		t.Fatal("the report filter should apply immediately and leave a fading picture")
	}
	if _, covered := layer.Objects[len(layer.Objects)-1].(*canvas.Image); covered {
		t.Fatal("the tap's ripple should play over the fading picture, not under it")
	}
	first := driver.animation
	old := fadePictures(layer)[0]
	if old.Size() != button.Size() {
		t.Fatalf("only the button should fade: picture %v, button %v", old.Size(), button.Size())
	}
	first.Tick(.5)
	if old.Translucency <= 0 || old.Translucency >= 1 {
		t.Fatal("the old view should blend with the new view during the fade")
	}
	tapKey(t, ui.RepBox, "exampleorg")
	second := driver.animation
	if !ui.OrgShown("exampleorg") || second == first || len(fadePictures(layer)) != 1 || fadePictures(layer)[0] == old {
		t.Fatal("a second tap should restore the org and replace the previous fade")
	}
	first.Tick(1)
	if len(fadePictures(layer)) != 1 {
		t.Fatal("a cancelled animation must not remove the next fade")
	}
	second.Tick(1)
	if len(fadePictures(layer)) != 0 {
		t.Fatal("a completed fade must leave no picture behind")
	}
	ui.ToggleOrg(shell.DraftsKey)
	if len(fadePictures(layer)) != 0 {
		t.Fatal("a programmatic filter change should not fade the page")
	}
	tapKey(t, ui.RepBox, "exampleorg")
	third := driver.animation
	ui.Tabs.SelectIndex(1)
	third.Tick(.25)
	if len(fadePictures(layer)) != 0 {
		t.Fatal("switching tabs must clear the previous page's fade")
	}
}

// fadeOnlyDriver keeps the fade's motion, not the ripple's started beside
// it. Both take as long; the ripple eases out, far along by half time, where
// the fade eases in and out and is half way.
type fadeOnlyDriver struct{ cascadeFrameDriver }

func (d *fadeOnlyDriver) StartAnimation(a *fyne.Animation) {
	// The tap's ripple (eased fast, or timed by frames over four spans) is
	// not the fade.
	if (a.Curve == nil || a.Curve(.5) < .8) && a.Duration != 4*shell.RippleTime {
		d.animation = a
	}
}

// fadePictures are the filter fades on the window's top layer, leaving out
// the ripple the tap plays beside them.
func fadePictures(layer *fyne.Container) []*canvas.Image {
	var out []*canvas.Image
	for _, o := range layer.Objects {
		if img, ok := o.(*canvas.Image); ok {
			out = append(out, img)
		}
	}
	return out
}

// The Report tab opens on the period today is being worked into. A period runs
// the 21st to the 20th, so from the 21st the calendar month is the period that
// closed yesterday — every day worked since would be on a page you had to know
// to page forward to.
func TestReportOpensOnThePeriodTodayIsIn(t *testing.T) {
	at := func(s string) time.Time {
		when, err := time.Parse("2006-01-02", s)
		if err != nil {
			t.Fatalf("bad date %q: %v", s, err)
		}
		return when
	}
	cases := []struct{ day, want string }{
		{"2026-08-20", "2026-08"}, // the last day of the period ending in August
		{"2026-08-21", "2026-09"}, // the first day of the next one
		{"2026-08-01", "2026-08"},
		{"2026-12-21", "2027-01"}, // December rolls the year, not to month 13
		{"2026-01-31", "2026-02"}, // and never skips February the way +1 month does
	}
	for _, c := range cases {
		if got := shell.PeriodOf(at(c.day)); got != c.want {
			t.Fatalf("%s belongs to period %s, got %s", c.day, c.want, got)
		}
	}

	// The period really does contain the day it was chosen for.
	from, to, err := backend.ReportBounds(shell.PeriodOf(at("2026-08-21")))
	if err != nil {
		t.Fatalf("bounds: %v", err)
	}
	if from > "2026-08-21" || to < "2026-08-21" {
		t.Fatalf("21 Aug should sit inside %s – %s", from, to)
	}
}

// A fresh install assumes nothing about what anyone is paid. A default salary
// is the one wrong number that looks right — every other figure on the Report
// is real, so a made-up rate reads as this month's actual money.
func TestAFreshInstallAssumesNoSalary(t *testing.T) {
	s := backend.NewStore(tempDir(t))
	cfg, exists := s.LoadConfig()
	if exists {
		t.Fatal("an empty directory has no config to load")
	}
	if cfg.BaseSalary != 0 {
		t.Fatalf("no salary should be assumed, got %v", cfg.BaseSalary)
	}

	a := test.NewApp()
	defer a.Quit()
	// The stat tiles ask for bold monospace, which the test theme does not
	// define; laying them out under it panics inside the painter.
	test.ApplyTheme(t, theme.DefaultTheme())
	w := a.NewWindow("t")
	ui := &shell.UI{Store: s, Win: w, HasCfg: true,
		CalMonth: "2026-08", RepMonth: "2026-08", Cfg: cfg}
	w.SetContent(report.BuildReportTab(ui))
	key := shell.ReportCacheKey("2026-08")
	ui.EnsureProjectCache()
	ui.ProjItems[key] = []backend.WorklogItem{{Date: "2026-08-11", Minutes: 480,
		URL: "https://github.com/exampleorg/sample-intranet/issues/1"}}
	ui.ProjLoaded[key] = true
	report.DrawReport(ui)

	if !contains(labels(ui.RepBox), "Set your base salary") {
		t.Fatalf("the report should say the salary is unset: %v", labels(ui.RepBox))
	}
	if contains(labels(ui.RepBox), "over 21 working days") {
		t.Fatalf("no rate line until there is a rate: %v", labels(ui.RepBox))
	}
}

// The Report tab fetches months before the period it shows, so a support set
// still unfinished at the cut-off can be seen. The three issues logged after
// the boundary finish the four logged before it, and the set is paid once, in
// the period that completed it — without anything being saved anywhere.
func TestTheReportCarriesAnUnfinishedSupportSetAcrossTheCutOff(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	test.ApplyTheme(t, theme.DefaultTheme())
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w, HasCfg: true,
		CalMonth: "2026-08", RepMonth: "2026-09",
		Cfg: backend.Config{Repos: []string{"exampleorg"}, SupportSetPay: 125, BaseSalary: 2800, Currency: "RM"}}
	w.SetContent(report.BuildReportTab(ui))

	// Period "2026-09" runs 21 Aug to 20 Sep. Four support issues fall the far
	// side of that opening, three inside it.
	support := func(date string, from, to int) []backend.WorklogItem {
		var out []backend.WorklogItem
		for i := from; i < to; i++ {
			out = append(out, backend.WorklogItem{Date: date, Minutes: 60,
				Title: "Weekend support",
				URL:   fmt.Sprintf("https://github.com/exampleorg/support/issues/%d", i)})
		}
		return out
	}
	key := shell.ReportCacheKey("2026-09")
	ui.EnsureProjectCache()
	ui.ProjItems[key] = append(support("2026-08-16", 0, 4), support("2026-08-30", 4, 7)...)
	ui.ProjLoaded[key] = true
	report.DrawReport(ui)

	got := labels(ui.RepBox)
	if !contains(got, "4 carried in + 3 issues, 1 set(s)") {
		t.Fatalf("the four before the cut-off should finish the set: %v", got)
	}
	if !contains(got, "RM 125.00") {
		t.Fatalf("a completed set uses the configured rate: %v", got)
	}
	// The run-up is only there for the carry: it must not reach the period's own
	// figures. Three issues at an hour each is all this period logged.
	if !contains(got, "3.0h") {
		t.Fatalf("only the period's own hours count: %v", got)
	}
}

// A period that ends part-way through a set says how much is going forward, so
// the number is not a surprise when it turns up in the next report.
func TestTheReportNamesWhatCarriesToTheNextPeriod(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	test.ApplyTheme(t, theme.DefaultTheme())
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w, HasCfg: true,
		CalMonth: "2026-08", RepMonth: "2026-09",
		Cfg: backend.Config{Repos: []string{"exampleorg"}, SupportSetPay: 125, BaseSalary: 2800, Currency: "RM"}}
	w.SetContent(report.BuildReportTab(ui))

	var items []backend.WorklogItem
	for i := 0; i < 4; i++ {
		items = append(items, backend.WorklogItem{Date: "2026-08-30", Minutes: 60,
			Title: "Weekend support",
			URL:   fmt.Sprintf("https://github.com/exampleorg/support/issues/%d", i)})
	}
	key := shell.ReportCacheKey("2026-09")
	ui.EnsureProjectCache()
	ui.ProjItems[key] = items
	ui.ProjLoaded[key] = true
	report.DrawReport(ui)

	got := labels(ui.RepBox)
	if !contains(got, "4 issues, 0 set(s), 4 carry to next") {
		t.Fatalf("an unfinished set should say what it leaves behind: %v", got)
	}
}

// tapKey finds the colour-key entry for an org and clicks it. The match is on
// "<org> (" so that tapping exampleorg does not land on example-support, which
// starts with the same letters.
func tapKey(t *testing.T, root fyne.CanvasObject, org string) *shell.Tappable {
	t.Helper()
	var hit *shell.Tappable
	walk(root, func(o fyne.CanvasObject) {
		tp, ok := o.(*shell.Tappable)
		if !ok {
			return
		}
		for _, l := range labels(tp.Content) {
			if strings.HasPrefix(l, org+" (") || l == org {
				hit = tp
			}
		}
	})
	if hit == nil {
		t.Fatalf("no key entry for %q among %v", org, labels(root))
	}
	hit.Tapped(&fyne.PointEvent{})
	return hit
}

// The target line is what a bar is being measured against, so it cannot be
// drawn underneath one: the days that reach or pass it are exactly the days
// worth looking at, and those are the days that used to bury it.
func TestTheTargetLineIsDrawnOverTheBars(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	days := testChartDays("2026-08-01", "2026-08-02")
	days[0].ByOrg = map[string]int{"exampleorg": backend.Target + 120} // past the line
	days[0].Total = backend.Target + 120
	c := report.NewDayChart(backend.Config{Repos: []string{"exampleorg"}}, days, backend.Target)
	r := c.CreateRenderer().(*report.DayChartRenderer)
	c.Resize(fyne.NewSize(900, 300))
	r.Layout(fyne.NewSize(900, 300))

	paintedAt := func(want fyne.CanvasObject) int {
		for i, o := range r.Objects() {
			if o == want {
				return i
			}
		}
		return -1
	}
	line := paintedAt(r.Guide)
	if line < 0 {
		t.Fatal("the target line is not in the scene")
	}
	for i, s := range r.Slots {
		for j, seg := range s.Segments {
			if paintedAt(seg) > line {
				t.Fatalf("bar %d segment %d paints over the target line", i, j)
			}
		}
	}

	// One unbroken line across the plot. Dashes over a full bar are half a line,
	// which is the same problem in a smaller size.
	if got := r.Guide.Size().Width; got != 900 {
		t.Fatalf("the line should span the chart, got %g of 900", got)
	}
	if r.Guide.Size().Height < 1 {
		t.Fatalf("the line needs a thickness to read, got %g", r.Guide.Size().Height)
	}
}

// statusUI is a Status tab holding one day of each org's work.
func statusUI(t *testing.T) *shell.UI {
	t.Helper()
	w := test.NewApp().NewWindow("t")
	// The test theme defines no bold monospace face, and the day panel asks for
	// one; laying it out under that theme panics inside the painter.
	test.ApplyTheme(t, theme.DefaultTheme())
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w,
		CalMonth: "2026-08", RepMonth: "2026-08"}
	ui.Cfg = backend.Config{Repos: []string{"exampleorg", "Example-Support"}}
	w.SetContent(status.BuildStatusTab(ui))

	ui.EnsureProjectCache()
	key := shell.StatusCacheKey("2026-08")
	ui.ProjItems[key] = []backend.WorklogItem{
		{Date: "2026-08-11", Minutes: 120, Title: "platform work",
			URL: "https://github.com/exampleorg/sample-intranet/issues/1"},
		{Date: "2026-08-12", Minutes: 60, Title: "support work",
			URL: "https://github.com/Example-Support/sample-operations/issues/2"},
	}
	ui.ProjLoaded[key] = true
	status.DrawCalendar(ui)
	return ui
}

// Clicking an org in the key takes it out of the month, leaving the other one
// to be read on its own. Two employers' work in one calendar can only ever be
// read on top of each other otherwise.
func TestTappingTheKeyTakesAnOrgOutOfTheCalendar(t *testing.T) {
	ui := statusUI(t)
	defer fyne.CurrentApp().Quit()

	if got := ui.CalSummary.Text; !strings.HasPrefix(got, "180 min") {
		t.Fatalf("the month starts with both orgs in it, got %q", got)
	}

	tapKey(t, ui.CalLegend, "exampleorg")
	if got := ui.CalSummary.Text; !strings.HasPrefix(got, "60 min") {
		t.Fatalf("hiding exampleorg should leave only the support hours, got %q", got)
	}

	// The org that was switched off still holds its place in the key, at what it
	// is worth — it is the only way back, and a key that only shows what is
	// already on screen tells you nothing you cannot see.
	if !contains(labels(ui.CalLegend), "exampleorg (2h)") {
		t.Fatalf("the hidden org must stay in the key: %v", labels(ui.CalLegend))
	}

	// The day panel is that cell spelled out, so it hides the same work.
	ui.SelDay = "2026-08-11"
	status.DrawDayPanel(ui)
	if contains(labels(ui.DaySwap), "platform work") {
		t.Fatalf("a hidden org's work should not open from the calendar: %v", labels(ui.DaySwap))
	}

	// Tapping again puts it back: this is a filter, not a delete.
	tapKey(t, ui.CalLegend, "exampleorg")
	if got := ui.CalSummary.Text; !strings.HasPrefix(got, "180 min") {
		t.Fatalf("tapping again should restore the month, got %q", got)
	}
}

// The pending list turns over constantly — one org today, two tomorrow — so
// its key is drawn even for a single org. A key that comes and goes is a key
// you cannot look for, and the colour on the tiles is then never named.
func TestThePendingKeyIsDrawnForASingleOrg(t *testing.T) {
	ui := pendingUI(t)
	defer fyne.CurrentApp().Quit()

	ui.PendingLoaded = true
	ui.Pending = backend.PendingResult{Count: 1, Range: []string{"2026-08-20", "2026-08-21"},
		Groups: []backend.Group{{Date: "2026-08-21", Issue: "exampleorg/sample-client-one#293",
			Commits: []backend.Commit{{Sha: "aaa1111", Repo: "exampleorg/sample-shared-utilities",
				Message: "gate the clone button", Full: "gate the clone button"}}}}}
	logwork.RenderPending(ui)

	if !contains(labels(ui.LogLegend), "exampleorg (1)") {
		t.Fatalf("the only org on the list still has to be named: %v", labels(ui.LogLegend))
	}

	// Switching that one org off empties the list, and the list has to say that
	// is why — "no unlogged commits" over a key counting one is a contradiction.
	tapKey(t, ui.LogLegend, "exampleorg")
	got := labels(ui.PendingBox)
	if !contains(got, "hidden by the filter") {
		t.Fatalf("an empty list should say the filter emptied it: %v", got)
	}
	if contains(got, "No unlogged commits") {
		t.Fatalf("hidden is not the same as none: %v", got)
	}
}

// The key governs the whole tab, not just the commits: the saved-but-unpushed
// list and the week strip under it are the same work at a later stage, and
// filtering the top of the tab while the bottom still shows the other employer
// is not a filter.
func TestTheKeyFiltersTheSavedListAndTheWeekToo(t *testing.T) {
	ui := pendingUI(t)
	defer fyne.CurrentApp().Quit()

	ui.Cfg = backend.Config{Repos: []string{"exampleorg", "Example-Support"}}
	if _, err := ui.Store.AppendRows([]backend.Row{
		{"date": shell.Today(), "minutes": "120", "type": "commit",
			"issue": "exampleorg/sample-intranet#42", "description": "platform work"},
		{"date": shell.Today(), "minutes": "60", "type": "commit",
			"issue": "Example-Support/sample-operations#51", "description": "support work"},
	}); err != nil {
		t.Fatalf("seed rows: %v", err)
	}
	logwork.DrawRecent(ui)

	if !contains(labels(ui.RecentBox), "2 waiting to push") {
		t.Fatalf("both entries start out waiting: %v", labels(ui.RecentBox))
	}
	// The key counts the saved entries as well, so it is there before a single
	// commit has been fetched.
	if !contains(labels(ui.LogLegend), "exampleorg (1)") {
		t.Fatalf("saved entries alone should raise the key: %v", labels(ui.LogLegend))
	}

	tapKey(t, ui.LogLegend, "exampleorg")
	if !contains(labels(ui.RecentBox), "1 waiting to push") {
		t.Fatalf("the hidden org's entry should be off the list: %v", labels(ui.RecentBox))
	}
	if contains(labels(ui.WeekBox), "platform work") {
		t.Fatalf("nor should it stand on the week strip: %v", labels(ui.WeekBox))
	}
	if !contains(labels(ui.LogLegend), "exampleorg (1)") {
		t.Fatalf("the hidden org keeps its count in the key: %v", labels(ui.LogLegend))
	}
}

// The calendar is the other way round: a month of one org is one colour, and a
// chip naming the only org on screen is furniture above the grid. The draft and
// plan colours still get named.
func TestNoOrgChipWhenThereIsOnlyOneOrg(t *testing.T) {
	ui := statusUI(t)
	defer fyne.CurrentApp().Quit()

	key := shell.StatusCacheKey("2026-08")
	ui.ProjItems[key] = []backend.WorklogItem{{Date: "2026-08-11", Minutes: 120,
		URL: "https://github.com/exampleorg/sample-intranet/issues/1"}}
	status.DrawCalendar(ui)

	got := labels(ui.CalLegend)
	if !reflect.DeepEqual(got, []string{"Filter", shell.DraftLogsLabel, shell.PlannedIssuesLabel}) {
		t.Fatalf("a single org needs no chip, only the two colour keys: %v", got)
	}
}

// Drafts Logs is a filter like the orgs: its chip takes the drafts off Status
// and off Log Work's week and list, says so, and stays in the key to undo it.
func TestTheDraftKeyHidesDrafts(t *testing.T) {
	ui := statusUI(t)
	defer fyne.CurrentApp().Quit()
	if _, err := ui.Store.AppendRows([]backend.Row{{"date": "2026-08-11", "minutes": "45", "type": "commit",
		"issue": "exampleorg/sample-intranet#42", "description": "draft work"}}); err != nil {
		t.Fatalf("seed rows: %v", err)
	}
	status.DrawCalendar(ui)
	if !strings.Contains(ui.CalSummary.Text, "45 min saved here") {
		t.Fatalf("the draft should start on show: %q", ui.CalSummary.Text)
	}
	tapKey(t, ui.CalLegend, shell.DraftLogsLabel)
	if strings.Contains(ui.CalSummary.Text, "saved here") {
		t.Fatalf("the draft should be hidden: %q", ui.CalSummary.Text)
	}
	if !contains(labels(ui.CalLegend), shell.DraftLogsLabel) {
		t.Fatalf("the key must stay to undo it: %v", labels(ui.CalLegend))
	}
	tapKey(t, ui.CalLegend, shell.DraftLogsLabel)
	if !strings.Contains(ui.CalSummary.Text, "45 min saved here") {
		t.Fatalf("tapping again should bring it back: %q", ui.CalSummary.Text)
	}

	log := weekUI(t)
	if _, err := log.Store.AppendRows([]backend.Row{{"date": "2026-08-11", "minutes": "45", "type": "commit",
		"issue": "exampleorg/sample-intranet#42", "description": "draft work"}}); err != nil {
		t.Fatalf("seed rows: %v", err)
	}
	logwork.DrawRecent(log)
	if n := len(dragTilesIn(log.WeekBox)); n != 1 {
		t.Fatalf("the draft should stand on its day, got %d", n)
	}
	log.ToggleOrg(shell.DraftsKey)
	if n := len(dragTilesIn(log.WeekBox)); n != 0 {
		t.Fatalf("the draft should be off its day, got %d", n)
	}
	got := labels(log.RecentBox)
	if !contains(got, "Drafts hidden by the filter") || contains(got, "Everything logged has been pushed to GitHub.") {
		t.Fatalf("the list should say the filter hid them: %v", got)
	}
}

// Support bubbles are not drafts: switching Draft logs off leaves them.
func TestTheDraftKeyKeepsSupportBubbles(t *testing.T) {
	ui := weekUI(t)
	t.Cleanup(fyne.CurrentApp().Quit)
	if _, err := ui.Store.AppendRows([]backend.Row{
		{"type": backend.KindWeekdaySupport, "date": ui.WeekStart, "worklog_title": "Weekday on the calendar"},
		{"type": backend.KindWeekendSupport, "date": backend.AddDays(ui.WeekStart, 6), "worklog_title": "Weekend on the calendar"},
		{"type": backend.KindWeekdaySupport, "date": backend.AddDays(ui.WeekStart, 7), "worklog_title": "Weekday in the list"},
		{"type": backend.KindWeekendSupport, "date": backend.AddDays(ui.WeekStart, 7), "worklog_title": "Weekend in the list"},
		{"type": backend.KindWeekdaySupport, "date": shell.Today(), "pushed_at": shell.Today(), "worklog_title": "Pushed weekday bubble"},
		{"type": backend.KindWeekendSupport, "date": shell.Today(), "pushed_at": shell.Today(), "worklog_title": "Pushed weekend bubble"},
		{"type": backend.KindCommit, "date": shell.Today(), "pushed_at": shell.Today(), "description": "Ordinary pushed entry"},
	}); err != nil {
		t.Fatal(err)
	}
	logwork.SetSavedFilter(ui, logwork.FilterShowPushed, true)
	check := func(shown bool) {
		t.Helper()
		for _, title := range []string{"Weekday Support", "Weekend Support"} {
			if got := labels(ui.WeekBox); contains(got, title) != shown {
				t.Fatalf("support on the calendar should have visibility %t: %v", shown, got)
			}
		}
		for _, title := range []string{"Weekday in the list", "Weekend in the list", "Pushed weekday bubble", "Pushed weekend bubble"} {
			if got := labels(ui.RecentBox); contains(got, title) != shown {
				t.Fatalf("%q should have visibility %t: %v", title, shown, got)
			}
		}
		if got := labels(ui.RecentBox); !contains(got, "Ordinary pushed entry") {
			t.Fatalf("the already-pushed option should still show ordinary entries: %v", got)
		}
	}
	check(true)
	tapKey(t, ui.LogLegend, shell.DraftLogsLabel)
	if ui.DraftsShown() {
		t.Fatal("the tap should switch Draft logs off")
	}
	check(true)
	tapKey(t, ui.LogLegend, shell.DraftLogsLabel)
	check(true)
}

// The today-only tick leaves today's drafts and the support bubbles, in the
// list and on the week.
func TestTodayDraftsOnly(t *testing.T) {
	ui := weekUI(t)
	t.Cleanup(fyne.CurrentApp().Quit)
	today := shell.Today()
	yesterday := backend.AddDays(today, -1)
	elsewhere := backend.AddDays(ui.WeekStart, 14)
	if _, err := ui.Store.AppendRows([]backend.Row{
		{"type": backend.KindCommit, "date": today, "minutes": "30", "issue": "exampleorg/sample-intranet#42", "description": "Today's draft"},
		{"type": backend.KindCommit, "date": yesterday, "minutes": "30", "issue": "exampleorg/sample-intranet#42", "description": "Yesterday's draft"},
		{"type": backend.KindCommit, "date": elsewhere, "minutes": "30", "issue": "exampleorg/sample-intranet#42", "description": "Draft in the list"},
		{"type": backend.KindWeekdaySupport, "date": elsewhere, "worklog_title": "Weekday in the list"},
	}); err != nil {
		t.Fatal(err)
	}
	ui.WeekStart = backend.WeekStartOf(today)
	logwork.DrawRecent(ui)
	all := append(labels(ui.RecentBox), labels(ui.WeekBox)...)
	for _, title := range []string{"Today's draft", "Yesterday's draft", "Draft in the list", "Weekday in the list"} {
		if !contains(all, title) {
			t.Fatalf("%q should show before the tick: %v", title, all)
		}
	}
	logwork.SetSavedFilter(ui, logwork.FilterTodayOnly, true)
	all = append(labels(ui.RecentBox), labels(ui.WeekBox)...)
	for title, want := range map[string]bool{
		"Today's draft": true, "Yesterday's draft": false, "Draft in the list": false, "Weekday in the list": true,
	} {
		if contains(all, title) != want {
			t.Fatalf("%q should have visibility %t with the tick: %v", title, want, all)
		}
	}
	logwork.SetSavedFilter(ui, logwork.FilterTodayOnly, false)
	all = append(labels(ui.RecentBox), labels(ui.WeekBox)...)
	if !contains(all, "Yesterday's draft") {
		t.Fatalf("clearing the tick should bring the other days back: %v", all)
	}
}

// The code-review tick hides single reviews and the bulk tick bulk reviews,
// each in the list and on the week, leaving the other drafts. A bulk draft
// saved as a code review with no issue counts as bulk.
func TestHideCodeAndBulkReviews(t *testing.T) {
	ui := weekUI(t)
	t.Cleanup(fyne.CurrentApp().Quit)
	elsewhere := backend.AddDays(ui.WeekStart, 14)
	if _, err := ui.Store.AppendRows([]backend.Row{
		{"type": backend.KindCodeReview, "date": ui.WeekStart, "minutes": "20", "issue": "exampleorg/sample-intranet#42", "display_title": "Review on the week"},
		{"type": backend.KindCodeReview, "date": elsewhere, "minutes": "20", "issue": "exampleorg/sample-intranet#43", "display_title": "Review in the list"},
		{"type": backend.KindBulkReview, "date": ui.WeekStart, "minutes": "20", "remarks": "https://github.com/o/r/pull/1 (20m)", "display_title": "Bulk on the week"},
		{"type": backend.KindBulkReview, "date": elsewhere, "minutes": "20", "remarks": "https://github.com/o/r/pull/2 (20m)", "display_title": "Bulk in the list"},
		{"type": backend.KindCodeReview, "date": elsewhere, "minutes": "10", "remarks": "https://github.com/o/r/pull/3 (10m)", "display_title": "Interim bulk draft"},
		{"type": backend.KindCommit, "date": ui.WeekStart, "minutes": "30", "issue": "exampleorg/sample-intranet#42", "display_title": "Ordinary draft"},
	}); err != nil {
		t.Fatal(err)
	}
	logwork.DrawRecent(ui)
	check := func(reviews, bulk bool) {
		t.Helper()
		all := append(labels(ui.RecentBox), labels(ui.WeekBox)...)
		for title, want := range map[string]bool{
			"Review on the week": reviews, "Review in the list": reviews,
			"Bulk on the week": bulk, "Bulk in the list": bulk, "Interim bulk draft": bulk,
			"Ordinary draft": true,
		} {
			if contains(all, title) != want {
				t.Fatalf("%q should have visibility %t: %v", title, want, all)
			}
		}
	}
	check(true, true)
	logwork.SetSavedFilter(ui, logwork.FilterHideReviews, true)
	check(false, true)
	logwork.SetSavedFilter(ui, logwork.FilterHideBulk, true)
	check(false, false)
	logwork.SetSavedFilter(ui, logwork.FilterHideReviews, false)
	check(true, false)
	logwork.SetSavedFilter(ui, logwork.FilterHideBulk, false)
	check(true, true)
}

// The ticks are not a saved preference, but they last while the app is open:
// building the tab again keeps them.
func TestSavedFiltersLastTheSession(t *testing.T) {
	ui := weekUI(t)
	t.Cleanup(fyne.CurrentApp().Quit)
	logwork.SetSavedFilter(ui, logwork.FilterHideReviews, true)
	logwork.SetSavedFilter(ui, logwork.FilterTodayOnly, true)
	ui.Win.SetContent(logwork.BuildLogTab(ui))
	if got := ui.SavedFilterChecks.Selected; !contains(got, logwork.FilterHideReviews) || !contains(got, logwork.FilterTodayOnly) || len(got) != 2 {
		t.Fatalf("the rebuilt row should keep its ticks: %v", got)
	}
	if !logwork.SavedFilterOn(ui, logwork.FilterHideReviews) || logwork.SavedFilterOn(ui, logwork.FilterShowPushed) {
		t.Fatalf("the ticks on should be those picked: %v", ui.SavedFilters)
	}
}

// Tapping a key replays the content's entrance as well as fading its button.
func TestTappingTheKeyReplaysTheArrival(t *testing.T) {
	ui := statusUI(t)
	defer fyne.CurrentApp().Quit()
	reveals := func() int {
		n := 0
		walkCanvas(ui.CalBox, func(o fyne.CanvasObject) {
			if _, ok := o.(*shell.Reveal); ok {
				n++
			}
		})
		return n
	}
	status.DrawCalendar(ui)
	if n := reveals(); n != 0 {
		t.Fatalf("a plain redraw should not replay the arrival, got %d", n)
	}
	tapKey(t, ui.CalLegend, "exampleorg")
	if reveals() == 0 {
		t.Fatal("tapping the key should replay the content's entrance")
	}
}

// Drafts and plans close the legend on Log Work, Status and Report, after every
// org, even a month when neither has any minutes.
func TestDraftAndPlanKeysCloseEveryOrgLegend(t *testing.T) {
	endsWithKeys := func(t *testing.T, got []string) {
		t.Helper()
		if len(got) < 2 || got[len(got)-2] != shell.DraftLogsLabel || got[len(got)-1] != shell.PlannedIssuesLabel {
			t.Fatalf("the legend should end with the draft and plan keys: %v", got)
		}
	}

	ui := statusUI(t)
	defer fyne.CurrentApp().Quit()
	endsWithKeys(t, labels(ui.CalLegend))

	ui.HasCfg = true
	ui.Win.SetContent(report.BuildReportTab(ui))
	key := shell.ReportCacheKey("2026-08")
	ui.ProjItems[key] = []backend.WorklogItem{{Date: "2026-08-11", Minutes: 120,
		URL: "https://github.com/exampleorg/sample-intranet/issues/1"}}
	ui.ProjLoaded[key] = true
	report.DrawReport(ui)
	got := labels(ui.RepBox)
	if !inOrder(got, "exampleorg", shell.DraftLogsLabel, shell.PlannedIssuesLabel) {
		t.Fatalf("the report's split should end with the two keys: %v", got)
	}

	log := pendingUI(t)
	logwork.DrawLogLegend(log)
	endsWithKeys(t, labels(log.LogLegend))
}

// The filter is one decision about what you are looking at, so it holds across
// the tabs rather than being made again on each. The report's own numbers move
// with it — the period really is worth less when one employer is left out.
func TestTheFilterCarriesToTheReport(t *testing.T) {
	ui := statusUI(t)
	defer fyne.CurrentApp().Quit()

	ui.HasCfg = true
	ui.Win.SetContent(report.BuildReportTab(ui))
	key := shell.ReportCacheKey("2026-08")
	ui.ProjItems[key] = []backend.WorklogItem{
		{Date: "2026-08-11", Minutes: 120, Title: "platform work",
			URL: "https://github.com/exampleorg/sample-intranet/issues/1"},
		{Date: "2026-08-12", Minutes: 60, Title: "support work",
			URL: "https://github.com/Example-Support/sample-operations/issues/2"},
	}
	ui.ProjLoaded[key] = true
	report.DrawReport(ui)

	if !contains(labels(ui.RepBox), "3.0h") {
		t.Fatalf("the whole period is three hours: %v", labels(ui.RepBox))
	}

	ui.ToggleOrg("exampleorg")
	if !contains(labels(ui.RepBox), "1.0h") {
		t.Fatalf("with exampleorg hidden the period is one hour: %v", labels(ui.RepBox))
	}
	// The split is the report's key, so it keeps naming the hidden org — and at
	// its real share of the period, not recomputed to 100% of what is left.
	got := labels(ui.RepBox)
	if !contains(got, "exampleorg") {
		t.Fatalf("the hidden org must stay in the split: %v", got)
	}
	if !contains(got, "1h · 33%") {
		t.Fatalf("the visible org keeps its share of the whole period: %v", got)
	}
}

// The pending list carries the same key and the same filter, so a day spent on
// one employer can be logged without the other one's commits in the way.
func TestTappingTheKeyFiltersThePendingList(t *testing.T) {
	ui := pendingUI(t)
	defer fyne.CurrentApp().Quit()

	ui.Cfg = backend.Config{Repos: []string{"exampleorg", "Example-Support"}}
	ui.PendingLoaded = true
	ui.Pending = backend.PendingResult{Count: 2, Range: []string{"2026-08-10", "2026-08-12"},
		Groups: []backend.Group{
			{Date: "2026-08-11", Issue: "exampleorg/sample-intranet#42",
				Commits: []backend.Commit{{Sha: "aaa1111", Repo: "exampleorg/sample-intranet",
					Message: "cap the dropdown", Full: "cap the dropdown"}}},
			{Date: "2026-08-11", Issue: "Example-Support/sample-operations#51",
				Commits: []backend.Commit{{Sha: "bbb2222", Repo: "exampleorg/sample-shared-utilities",
					Message: "widen the picker", Full: "widen the picker"}}},
		}}
	logwork.RenderPending(ui)

	got := labels(ui.PendingBox)
	if !contains(got, "cap the dropdown") || !contains(got, "widen the picker") {
		t.Fatalf("both commits start out on the list: %v", got)
	}
	if !contains(labels(ui.LogLegend), "exampleorg (1)") {
		t.Fatalf("the key names both orgs: %v", labels(ui.LogLegend))
	}

	tapKey(t, ui.LogLegend, "exampleorg")
	got = labels(ui.PendingBox)
	if contains(got, "cap the dropdown") {
		t.Fatalf("the hidden org's commit should be off the list: %v", got)
	}
	if !contains(got, "widen the picker") {
		t.Fatalf("the other org's commit should still be there: %v", got)
	}
	// Still counted in the key at its full size, so it can be brought back.
	if !contains(labels(ui.LogLegend), "exampleorg (1)") {
		t.Fatalf("the hidden org keeps its count in the key: %v", labels(ui.LogLegend))
	}
}

// The day panel keeps one width whatever the day holds: a long parent title
// or org name used to push it wider, so the calendar shifted between days.
func TestStatusDayPanelKeepsItsWidth(t *testing.T) {
	ui := statusUI(t)
	defer fyne.CurrentApp().Quit()
	empty := ui.DaySide.MinSize().Width

	key := shell.StatusCacheKey("2026-08")
	ui.ProjItems[key] = append(ui.ProjItems[key], backend.WorklogItem{
		Date: "2026-08-11", Minutes: 45,
		Title:       strings.Repeat("a very long worklog title ", 8),
		ParentTitle: strings.Repeat("an even longer parent issue title ", 8),
		ParentURL:   "https://github.com/exampleorg/sample-intranet/issues/9",
		URL:         "https://github.com/exampleorg/sample-intranet/issues/10",
	})
	ui.SelDay = "2026-08-11"
	status.DrawCalendar(ui)
	status.DrawDayPanel(ui)
	if got := ui.DaySide.MinSize().Width; got != empty {
		t.Fatalf("day panel width changed from %g to %g", empty, got)
	}
}
