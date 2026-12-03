package tests

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/menus/logwork"
	"worklog/internal/menus/report"
	"worklog/internal/menus/status"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// A day cell holds three lines now, so the floor has to leave room for them.
func TestDayCellIsTallEnoughForItsScore(t *testing.T) {
	if shell.DayCellMinHeight < 90 {
		t.Fatalf("a cell carrying a date and two score lines needs the height, got %d",
			shell.DayCellMinHeight)
	}
}

// sameColor compares two colours by value. The report is full of coloured
// rectangles — an org's bar is as far from the background as the short-day wash
// is — so "looks warm" cannot tell them apart. Only the exact wash counts.
func sameColor(a, b color.Color) bool {
	if a == nil || b == nil {
		return false
	}
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}

// A day worked and left short of the target keeps its column on the chart
// washed in the target line's own colour, so the short days can be picked out
// of a month without measuring any bar against the line.
func TestTheChartWashesColumnsThatFellShort(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	test.ApplyTheme(t, theme.DefaultTheme())

	days := []report.ChartDay{
		{Date: "2026-08-24", ByOrg: map[string]int{"exampleorg": 240}, Total: 240},
		{Date: "2026-08-25", ByOrg: map[string]int{"exampleorg": 480}, Total: 480},
		{Date: "2026-08-26"}, // nothing logged
		{Date: "2026-08-27", ByOrg: map[string]int{"exampleorg": 600}, Total: 600},
	}
	c := report.NewDayChart(backend.Config{Repos: []string{"exampleorg"}}, days, backend.Target)
	r := c.CreateRenderer().(*report.DayChartRenderer)
	c.Resize(fyne.NewSize(900, 300))
	r.Layout(fyne.NewSize(900, 300))

	want := []bool{true, false, false, false}
	for i, w := range want {
		washed := sameColor(r.Slots[i].Highlight.FillColor, shell.ShortFill())
		if washed != w {
			t.Fatalf("%s (%d min) washed=%v, want %v",
				days[i].Date, days[i].Total, washed, w)
		}
	}

	// The shared gold pill lights the hovered day while its semantic wash
	// remains underneath, so a short day still reads as short.
	c.MouseIn(&desktop.MouseEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(report.ChartSideMargin+10, 50)}})
	r.Layout(c.Size())
	if !sameColor(r.Slots[0].Highlight.FillColor, shell.ShortFill()) {
		t.Fatal("hover must preserve the short-day wash")
	}
	var pill *canvas.Rectangle
	for _, object := range r.Objects() {
		if rect, ok := object.(*canvas.Rectangle); ok && rect.StrokeWidth == 1 {
			if _, _, _, alpha := rect.StrokeColor.RGBA(); alpha > 0 {
				pill = rect
			}
		}
	}
	if pill == nil || pill.Size().Width <= 0 {
		t.Fatal("hover should show the shared gold pill")
	}
	c.MouseOut()
	if _, _, _, alpha := pill.FillColor.RGBA(); alpha != 0 {
		t.Fatal("leaving should fade the pill out")
	}
}

// The calendar says the same thing in the same colour, in the readout rather
// than behind it: the cell's fill already shows how full a day is, but only
// against itself.
func TestTheCalendarColoursAShortDaysReadout(t *testing.T) {
	ui := statusUI(t)
	defer fyne.CurrentApp().Quit()

	key := shell.StatusCacheKey("2026-08")
	ui.ProjItems[key] = []backend.WorklogItem{
		{Date: "2026-08-11", Minutes: 240, Title: "half a day",
			URL: "https://github.com/exampleorg/sample-intranet/issues/1"},
		{Date: "2026-08-12", Minutes: 480, Title: "a full day",
			URL: "https://github.com/exampleorg/sample-intranet/issues/2"},
	}
	status.DrawCalendar(ui)

	// Every worked day scores itself against the target now; the colour is what
	// says which kind of day it was. A day with nothing on it has no readout at
	// all — untouched is not the same as short.
	var shortText, fullText *canvas.Text
	walk(ui.CalBox, func(o fyne.CanvasObject) {
		txt, ok := o.(*canvas.Text)
		if !ok {
			return
		}
		switch txt.Text {
		case "240/480":
			shortText = txt
		case "480/480":
			fullText = txt
		}
	})
	if shortText == nil {
		t.Fatalf("the short day's readout should be its own coloured text: %v", labels(ui.CalBox))
	}
	if !sameColor(shortText.Color, theme.Color(theme.ColorNameWarning)) {
		t.Fatalf("a short day's readout should carry the warning colour, got %v", shortText.Color)
	}
	if fullText == nil {
		t.Fatalf("a finished day scores itself too: %v", labels(ui.CalBox))
	}
	if !sameColor(fullText.Color, theme.Color(theme.ColorNameSuccess)) {
		t.Fatalf("a finished day should read green, not warning: %v", fullText.Color)
	}
	// An untouched day is left unwritten, so a month not yet worked does not
	// read as a failed one. Matched exactly: "0/480" is a substring of the
	// "240/480" two cells along.
	walk(ui.CalBox, func(o fyne.CanvasObject) {
		if txt, ok := o.(*canvas.Text); ok && txt.Text == "0/480" {
			t.Fatalf("a day with nothing on it should carry no score: %v", labels(ui.CalBox))
		}
	})
}

// The four states the month is read by, and the one rule that sorts them.
func TestDayStateSortsTheFourKindsOfDay(t *testing.T) {
	test.NewApp()
	defer fyne.CurrentApp().Quit()
	test.ApplyTheme(t, theme.DefaultTheme())

	for _, c := range []struct {
		name        string
		mins, draft int
		wantFill    color.Color
		wantText    fyne.ThemeColorName
	}{
		{"done on the board", 480, 0,
			shell.BlendColor(theme.Color(theme.ColorNameBackground),
				theme.Color(theme.ColorNameSuccess), backend.WeekDoneTint), theme.ColorNameSuccess},
		{"over the target", 600, 0,
			shell.BlendColor(theme.Color(theme.ColorNameBackground),
				theme.Color(theme.ColorNameSuccess), backend.WeekDoneTint), theme.ColorNameSuccess},
		// Finished, but only once the drafts count: the same green, lighter,
		// because the sending is still outstanding.
		{"done by drafts", 360, 180, shell.DraftDoneFill(), theme.ColorNameSuccess},
		{"short even with drafts", 360, 60, shell.ShortFill(), theme.ColorNameWarning},
		{"worked and short", 240, 0, shell.ShortFill(), theme.ColorNameWarning},
		{"drafts only, still short", 0, 60, shell.ShortFill(), theme.ColorNameWarning},
		// Untouched is not short.
		{"nothing at all", 0, 0, color.Transparent, theme.ColorNameForeground},
	} {
		got := shell.DayState(c.mins, c.draft)
		if !sameColor(got.Fill, c.wantFill) {
			t.Fatalf("%s: fill = %v, want %v", c.name, got.Fill, c.wantFill)
		}
		if got.TextColor != c.wantText {
			t.Fatalf("%s: text = %v, want %v", c.name, got.TextColor, c.wantText)
		}
	}
}

// isShortDay is the one rule both of them ask, so it is worth pinning down: a
// day with nothing on it is untouched, not short, and painting the two alike
// would make an empty period look like a failed one.
func TestOnlyAWorkedDayCanBeShort(t *testing.T) {
	cases := map[int]bool{0: false, 1: true, 479: true, backend.Target: false, backend.Target + 60: false}
	for mins, want := range cases {
		if got := shell.IsShortDay(mins); got != want {
			t.Fatalf("isShortDay(%d) = %v, want %v", mins, got, want)
		}
	}
}

// A day past the payable 480 keeps the done green and gets a beige outline:
// on Status's month and on Log Work's week, today included.
func TestDaysPastTheTargetGetABeigeOutline(t *testing.T) {
	ui := statusUI(t)
	defer fyne.CurrentApp().Quit()
	ui.HasCfg = true
	ui.CalMonth = "2026-11"
	ui.Cfg.ProjectURL = "https://github.com/orgs/exampleorg/projects/9"
	key := shell.StatusCacheKey(ui.CalMonth)
	ui.ProjItems[key] = []backend.WorklogItem{
		{Date: "2026-11-23", Minutes: 600, URL: "https://github.com/exampleorg/repo/issues/1"},
		{Date: "2026-11-24", Minutes: 480, URL: "https://github.com/exampleorg/repo/issues/2"},
	}
	ui.ProjLoaded[key] = true
	ui.Win.Resize(fyne.NewSize(1600, 1000))
	status.DrawCalendar(ui)
	beige := shell.OverTargetColor()
	outlined, greenOver := 0, false
	walk(ui.CalBox, func(o fyne.CanvasObject) {
		if r, ok := o.(*canvas.Rectangle); ok {
			if r.StrokeWidth == 2 && sameColor(r.StrokeColor, beige) {
				outlined++
			}
			if sameColor(r.FillColor, beige) {
				t.Fatal("past the target is an outline, not a fill")
			}
		}
	})
	if outlined != 1 {
		t.Fatalf("only the day past 480 should have the beige outline, got %d", outlined)
	}
	if !contains(labels(ui.CalBox), "(120m extra)") || contains(labels(ui.CalBox), "(0m extra)") {
		t.Fatalf("the Status cell past 480 should say how far: %v", labels(ui.CalBox))
	}
	if !sameColor(shell.DayState(600, 0).Fill, shell.DayState(480, 0).Fill) {
		greenOver = true
	}
	if greenOver {
		t.Fatal("a day past the target should keep the done green")
	}

	ui.WeekStart = "2026-11-23"
	ui.Win.SetContent(logwork.BuildLogTab(ui))
	logwork.DrawWeekStrip(ui)
	over, done := ui.WeekCols["2026-11-23"], ui.WeekCols["2026-11-24"]
	if over == nil || done == nil {
		t.Fatal("the week should have both days")
	}
	if !sameColor(over.Frame.StrokeColor, beige) || over.Frame.StrokeWidth != 2 {
		t.Fatalf("the Log Work day past 480 should be outlined beige: %v", over.Frame.StrokeColor)
	}
	if sameColor(done.Frame.StrokeColor, beige) {
		t.Fatal("a day at exactly 480 is not past the target")
	}
	if !sameColor(over.BaseFill, shell.DayFill(480, 0)) {
		t.Fatal("the Log Work day past 480 should keep the done green fill")
	}
}
