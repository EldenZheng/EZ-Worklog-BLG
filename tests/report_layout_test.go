package tests

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/report"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

func TestReportProjectsSavedSupportDraftsWithoutCountingPartialPushTwice(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	test.ApplyTheme(t, theme.DefaultTheme())
	store := backend.NewStore(tempDir(t))
	cfg := backend.Config{WorklogOwner: "blg-elden", SupportSetPayFromNov30: 400, Currency: "RM"}
	rows, err := store.SaveWeekendSupportSlate(cfg, "org/tasks#1", "2026-11-30", nil)
	if err != nil || len(rows) != 7 {
		t.Fatalf("save support drafts: %v, %d drafts", err, len(rows))
	}
	const pushedURL = "https://github.com/org/tasks/issues/12"
	if err := store.UpdateRow(rows[0]["id"], backend.Row{"issue_url": pushedURL, "minutes": "60"}); err != nil {
		t.Fatal(err)
	}
	ui := &shell.UI{Cfg: cfg, Store: store, HasCfg: true, RepMonth: "2026-12", Win: a.NewWindow("Report")}
	ui.Win.SetContent(report.BuildReportTab(ui))
	ui.EnsureProjectCache()
	key := shell.ReportCacheKey(ui.RepMonth)
	ui.ProjLoaded[key] = true
	ui.ProjItems[key] = []backend.WorklogItem{{Date: rows[0]["date"], URL: pushedURL,
		Title: rows[0]["worklog_title"], Owner: cfg.WorklogOwner, Minutes: 60}}
	report.DrawReport(ui)
	var payableCard, bonusCard []string
	walk(ui.RepBox, func(o fyne.CanvasObject) {
		if c, ok := o.(*fyne.Container); ok && len(c.Objects) == 3 && contains(labels(c.Objects[1]), "Payable after pendings") && contains(labels(c.Objects[2]), "Support bonus") {
			payableCard, bonusCard = labels(c.Objects[1]), labels(c.Objects[2])
		}
	})
	if !contains(payableCard, "RM 0.00") || contains(payableCard, "RM 400.00") {
		t.Fatalf("payable after pendings should use the earned support amount: %v", payableCard)
	}
	if !contains(bonusCard, "RM 400.00") || !contains(bonusCard, "Projected: 1 set including 6 saved drafts") || strings.Contains(strings.Join(bonusCard, "\n"), " earned") {
		t.Fatalf("the blue card should show the projected amount and set count: %v", bonusCard)
	}
	if got := labels(ui.RepBox); !contains(got, "0m") {
		t.Fatalf("the pushed Monday Worklog should add no draft minutes: %v", got)
	}
	// The period's "+ support" counts the saved support drafts, as the card
	// does: no salary, so worklog pay is nil and the column is the bonus alone.
	plusSupport := 0
	walk(ui.RepBox, func(o fyne.CanvasObject) {
		if text, ok := o.(*canvas.Text); ok && text.Text == "RM 400.00" && text.Alignment == fyne.TextAlignTrailing &&
			text.TextSize == theme.Size(theme.SizeNameSubHeadingText) {
			plusSupport++
		}
	})
	if plusSupport != 2 {
		t.Fatalf("both projections' + support should include the saved support drafts, got %d", plusSupport)
	}
	// Earned support counts the pushed Monday Worklog once, from the board.
	earned := backend.WeekendSupportForPeriod(cfg, nil, ui.ProjItems[key])
	if earned.Issues != 1 || earned.Sets != 0 {
		t.Fatalf("the Monday Worklog should count once in earned support: %+v", earned)
	}
}

func TestReportPutsMoneyAboveTheChartAndTimeBelowIt(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	test.ApplyTheme(t, theme.DefaultTheme())
	w := a.NewWindow("t")
	store := backend.NewStore(tempDir(t))
	if _, err := store.AppendRows([]backend.Row{{
		"date": "2026-08-12", "minutes": "240", "owner": "sample-owner",
		"issue_url": "https://github.com/exampleorg/work/issues/2",
	}}); err != nil {
		t.Fatal(err)
	}

	ui := &shell.UI{Store: store, Win: w, HasCfg: true, RepMonth: "2026-08",
		Cfg: backend.Config{Repos: []string{"exampleorg"}, WorklogOwner: "sample-owner",
			SupportSetPay: 125, BaseSalary: 2793, Currency: "RM", DisplayCurrency: "IDR", FxRate: 3.8}}
	w.SetContent(report.BuildReportTab(ui))
	key := shell.ReportCacheKey("2026-08")
	ui.EnsureProjectCache()
	ui.ProjItems[key] = []backend.WorklogItem{{
		Date: "2026-08-11", Minutes: 600, Owner: "sample-owner",
		URL: "https://github.com/exampleorg/work/issues/1",
	}}
	for i := 0; i < backend.SupportSetSize; i++ {
		ui.ProjItems[key] = append(ui.ProjItems[key], backend.WorklogItem{
			Date: "2026-08-16", Owner: "sample-owner", Title: "Weekend support",
			URL: fmt.Sprintf("https://github.com/exampleorg/support/issues/%d", i),
		})
	}
	ui.ProjLoaded[key] = true
	w.Resize(fyne.NewSize(1500, 1000))
	report.DrawReport(ui)

	var bottomScroll *container.Scroll
	var topArea *fyne.Container
	walk(ui.RepBox, func(o fyne.CanvasObject) {
		if s, ok := o.(*container.Scroll); ok && contains(labels(s.Content), "Time logged") {
			bottomScroll = s
		}
		if c, ok := o.(*fyne.Container); ok && len(c.Objects) == 3 && contains(labels(c.Objects[0]), "Payable") && contains(labels(c.Objects[2]), "By organisation") {
			topArea = c
		}
	})
	if topArea == nil || bottomScroll == nil {
		t.Fatal("report should keep money/chart/legend above the scrolling lower report")
	}
	if bottomScroll.Size().Height <= 0 {
		t.Fatal("fixed report header left no room for the lower scroll area")
	}
	before := a.Driver().AbsolutePositionForObject(topArea)
	bottomScroll.ScrollToBottom()
	if a.Driver().AbsolutePositionForObject(topArea) != before {
		t.Fatal("scrolling report details moved the top report")
	}
	if !contains(labels(bottomScroll.Content), "Full remaining cycle") || !contains(labels(bottomScroll.Content), "Full weekdays only") {
		t.Fatal("payment breakdown should contain both remaining-cycle projections")
	}
	top, ok := topArea.Objects[0].(*fyne.Container)
	if !ok || len(top.Objects) != 3 {
		t.Fatalf("top row should contain the three money cards, got %T", ui.RepBox.Objects[0])
	}
	wants := [][]string{
		{"Payable", "RM 258.00", "1.00 days × RM 133.00", "(RM 133.00 before support)", "Converted: IDR 980.40"},
		{"Payable after pendings", "RM 324.50", "1.50 days, +RM 66.50 pending", "(RM 199.50 before support)", "Converted: IDR 1,233.10"},
		{"Support bonus", "RM 125.00", "Converted: IDR 475.00"},
	}
	for i, want := range wants {
		if _, actionable := top.Objects[i].(*shell.Tappable); actionable {
			t.Fatal("read-only report figures must not advertise a card action through hover")
		}
		got := labels(top.Objects[i])
		for _, text := range want {
			if !contains(got, text) {
				t.Fatalf("top card %d should contain %q: %v", i, text, got)
			}
		}
	}
	darkBlue := false
	walk(top.Objects[2], func(o fyne.CanvasObject) {
		if rect, ok := o.(*canvas.Rectangle); ok && sameColor(rect.FillColor, report.ReportSupportSurface) {
			darkBlue = true
		}
	})
	if !darkBlue {
		t.Fatal("support bonus card should use the dark-blue report surface")
	}
	beforeSupport := []string{"(RM 133.00 before support)", "(RM 199.50 before support)"}
	for i, card := range top.Objects[:2] {
		blueAside := false
		walk(card, func(o fyne.CanvasObject) {
			if text, ok := o.(*canvas.Text); ok && text.Text == beforeSupport[i] && sameColor(text.Color, report.ReportSupportAccent()) {
				blueAside = text.Alignment == fyne.TextAlignTrailing && text.TextSize == theme.TextSize()
			}
		})
		if !blueAside {
			t.Fatal("each payable card should inline its pre-support value in blue, at body size")
		}
	}
	conversions := []struct {
		text  string
		color color.Color
	}{
		{"Converted: IDR 980.40", report.ReportConversionAccent()},
		{"Converted: IDR 1,233.10", report.ReportConversionAccent()},
		{"Converted: IDR 475.00", report.ReportSupportConversionAccent},
	}
	for i, want := range conversions {
		highlighted := false
		walk(top.Objects[i], func(o fyne.CanvasObject) {
			if text, ok := o.(*canvas.Text); ok && text.Text == want.text && sameColor(text.Color, want.color) {
				highlighted = text.TextStyle.Bold && text.TextSize == theme.Size(theme.SizeNameSubHeadingText)
			}
		})
		if !highlighted {
			t.Fatalf("card %d should emphasize its converted amount in green", i)
		}
	}
	inlineDetails := [][2]string{
		{"1.00 days × RM 133.00", "Converted: IDR 980.40"},
		{"1.50 days, +RM 66.50 pending", "Converted: IDR 1,233.10"},
		{"7 issues, 1 set(s)", "Converted: IDR 475.00"},
	}
	for i, detail := range inlineDetails {
		if !hasInlineReportDetail(top.Objects[i], detail[0], detail[1]) {
			t.Fatalf("card %d should keep %q inline with %q", i, detail[0], detail[1])
		}
	}
	// The pending note fits one line beside its conversion.
	oneLine, pendingNote := widget.NewLabel("x").MinSize().Height, false
	walk(top.Objects[1], func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok && strings.Contains(l.Text, "pending") {
			pendingNote = true
			if l.Size().Height > oneLine {
				t.Fatalf("the pending note should fit one line: %q is %v tall, a line is %v", l.Text, l.Size().Height, oneLine)
			}
		}
	})
	if !pendingNote {
		t.Fatal("the pending note was not found")
	}
	if got := labels(top.Objects[2]); !inOrder(got, "7 issues, 1 set(s)", "Converted: IDR 475.00") {
		t.Fatalf("support conversion should follow the set count: %v", got)
	}
	if got := labels(top); contains(got, "Time logged") || contains(got, "Saved here, not pushed") {
		t.Fatalf("time cards should no longer be above the chart: %v", got)
	}
	if got := labels(topArea.Objects[2]); !contains(got, "By organisation") {
		t.Fatalf("the organisation legend should immediately follow the chart: %v", got)
	}
	if got := labels(bottomScroll.Content); !contains(got, "Time logged") ||
		!contains(got, "÷ 8h = 1.25 days") || !contains(got, "Saved here, not pushed") ||
		!contains(got, "÷ 8h = 0.50 days") {
		t.Fatalf("time cards should sit below the legend with 8-hour day equivalents: %v", got)
	}
	if contains(labels(ui.RepBox), "Days over 480") {
		t.Fatal("days over 480 should not be rendered")
	}
	// The chart's column for the day past 480 is washed beige, with no
	// outline, like the done and short washes.
	washed := 0
	walk(ui.RepBox, func(o fyne.CanvasObject) {
		if chart, ok := o.(*report.DayChart); ok {
			for _, part := range test.WidgetRenderer(chart).Objects() {
				if r, ok := part.(*canvas.Rectangle); ok && sameColor(r.FillColor, shell.OverTargetWash()) {
					washed++
					if r.StrokeWidth != 0 {
						t.Fatal("the chart's day past 480 is a wash, not an outline")
					}
				}
			}
		}
	})
	if washed != 1 {
		t.Fatalf("the chart should wash the one day past 480 beige, got %d", washed)
	}
	// The time past 480 has a beige section of its own: how much in all, then
	// each day over, the most extra first.
	got := labels(bottomScroll.Content)
	if !contains(got, "Extra past 480") || !inOrder(got, "Extra past 480", "Time past 480", "2h", "Days past 480") ||
		!inOrder(got, "Extra past 480", "2026-08-11", "600", "120") {
		t.Fatalf("the report should list the days past 480 with their extra: %v", got)
	}
	// The period's projections: days left in bold, amount, conversion below.
	for _, want := range []string{"Full remaining cycle", "days left", "calendar days gone", "Full weekdays only", "weekdays left"} {
		if !contains(got, want) {
			t.Fatalf("the period section should show %q: %v", want, got)
		}
	}
	greenConversions := 0
	walk(bottomScroll.Content, func(o fyne.CanvasObject) {
		if text, ok := o.(*canvas.Text); ok && strings.HasPrefix(text.Text, "IDR ") &&
			sameColor(text.Color, report.ReportConversionAccent()) && text.TextStyle.Bold {
			greenConversions++
		}
	})
	// Two projections, each worklog alone and with the support bonus.
	if greenConversions != 4 {
		t.Fatalf("each projection should show both conversions in green, got %d", greenConversions)
	}
	if !contains(got, "+ support") || !contains(got, "Worklog") {
		t.Fatalf("the projections should label their two columns: %v", got)
	}
	// The exchange rate refreshes from the Report's own header.
	rate := false
	walk(ui.RepHead, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == "Refresh rate" && b.Visible() {
			rate = true
		}
	})
	if !rate {
		t.Fatal("the Report should offer Refresh rate while it converts")
	}
	// One section holds what is left of the period and what it pays; the
	// figures the money cards already show are not repeated below.
	if !contains(got, "Period at a glance") || contains(got, "Payment breakdown") ||
		contains(got, "How this is calculated") || contains(got, "Worklog receivable") {
		t.Fatalf("the lower report should be the one period section: %v", got)
	}
}

func hasInlineReportDetail(o fyne.CanvasObject, left, right string) bool {
	if card, ok := o.(*shell.Tappable); ok {
		return hasInlineReportDetail(card.Content, left, right)
	}
	if themed, ok := o.(*container.ThemeOverride); ok {
		return hasInlineReportDetail(themed.Content, left, right)
	}
	c, ok := o.(*fyne.Container)
	if !ok {
		return false
	}
	if len(c.Objects) == 2 && contains(labels(c.Objects[0]), left) && contains(labels(c.Objects[1]), right) {
		return true
	}
	if len(c.Objects) == 2 && contains(labels(c.Objects[1]), left) && contains(labels(c.Objects[0]), right) {
		return true
	}
	for _, child := range c.Objects {
		if hasInlineReportDetail(child, left, right) {
			return true
		}
	}
	return false
}

// Time past 480 counts on the period's five highest days only, numbered and
// drawn in gold, each adding half a day per full 4 hours up to 15h.
func TestExtraPast480MarksTheTopFive(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	test.ApplyTheme(t, theme.DefaultTheme())
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w, HasCfg: true, RepMonth: "2026-08",
		Cfg: backend.Config{Repos: []string{"exampleorg"}, BaseSalary: 2793, Currency: "RM"}}
	w.SetContent(report.BuildReportTab(ui))
	key := shell.ReportCacheKey("2026-08")
	ui.EnsureProjectCache()
	// Six days over, each a different amount: 2026-08-03 has the least.
	for i, mins := range []int{490, 600, 900, 540, 700, 960} {
		ui.ProjItems[key] = append(ui.ProjItems[key], backend.WorklogItem{
			Date: fmt.Sprintf("2026-08-%02d", i+3), Minutes: mins,
			URL: fmt.Sprintf("https://github.com/exampleorg/work/issues/%d", i+1)})
	}
	ui.ProjLoaded[key] = true
	w.Resize(fyne.NewSize(1500, 1000))
	report.DrawReport(ui)

	got := labels(ui.RepBox)
	if !inOrder(got, "1. 2026-08-08", "2. 2026-08-05", "3. 2026-08-07", "4. 2026-08-04", "5. 2026-08-06", "2026-08-03") {
		t.Fatalf("the days past 480 should run most extra first, the top five numbered: %v", got)
	}
	if contains(got, "6. ") {
		t.Fatalf("only the top five are numbered: %v", got)
	}
	if !contains(got, "420 MAX") || !contains(got, "480 MAX") {
		t.Fatalf("days at 15h or more should say MAX: %v", got)
	}
	// 960 and 900 reach 12h: half a day each. 700 is a top day short of the
	// step; 490, outside the top five, adds nothing.
	adds := map[string]int{}
	for i, l := range got {
		if l == "+0.5 day" || l == "—" || (l == "0" && i > 0 && got[i-1] != "Logged (min)") {
			adds[l]++
		}
	}
	if !inOrder(got, "1. 2026-08-08", "+0.5 day", "3. 2026-08-07", "2026-08-03", "—") ||
		adds["+0.5 day"] != 2 || adds["0"] != 3 || adds["—"] != 1 {
		t.Fatalf("each day past 480 should say what it adds (%v): %v", adds, got)
	}
	// 6 days at 480 and 1 extra day, at RM 133.00 a day.
	footnote := ""
	walk(ui.RepBox, func(o fyne.CanvasObject) {
		if r, ok := o.(*widget.RichText); ok && strings.Contains(r.String(), "8h on every day left") {
			footnote = r.String()
		}
	})
	if !contains(got, "1.0 days × RM 133.00") || !contains(got, "7.00 days × RM 133.00") ||
		!strings.Contains(footnote, "Includes 1.0 days for hours past 8 on your top 5 days.") {
		t.Fatalf("the extra days should be paid at the daily rate (footnote %q): %v", footnote, got)
	}
	gold := 0
	walk(ui.RepBox, func(o fyne.CanvasObject) {
		if over, ok := o.(*container.ThemeOverride); ok {
			if l := labels(over.Content); len(l) > 0 && strings.Contains(l[0], ". 2026-08-") {
				gold++
			}
		}
	})
	if gold != 5 {
		t.Fatalf("the top five should be drawn in gold, got %d", gold)
	}
}
