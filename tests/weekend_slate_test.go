package tests

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/logwork"
	"worklog/internal/menus/report"
	"worklog/internal/menus/sprintcalendar"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

func TestWeekendSupportSlateTitlesAndBody(t *testing.T) {
	cfg := backend.Config{WorklogOwner: "blg-elden"}
	if got := backend.WeekendSupportEpicTitle(cfg, "2026-11-09"); got != "Elden Worklog: Weekend Support (09 Nov - 15 Nov)" {
		t.Fatalf("epic title: %q", got)
	}
	cases := []struct {
		ds      string
		holiday bool
		want    string
	}{
		{"2026-11-09", true, "Elden : Weekend Support Time: 09th Nov, (8am - 11pm)"},
		{"2026-11-12", false, "Elden : Weekend Support Time: 12th Nov, (8am - 9am) and (5pm-11pm)"},
		{"2026-11-14", false, "Elden : Weekend Support Time: 14th Nov, (8am - 11pm)"},
		{"2026-12-01", false, "Elden : Weekend Support Time: 01st Dec, (8am - 9am) and (5pm-11pm)"},
		{"2026-12-22", false, "Elden : Weekend Support Time: 22nd Dec, (8am - 9am) and (5pm-11pm)"},
	}
	for _, c := range cases {
		if got := backend.WeekendSupportDayTitle(cfg, c.ds, c.holiday); got != c.want {
			t.Errorf("%s: %q, want %q", c.ds, got, c.want)
		}
	}
	want := "Weekend Support Time: Thursday, 12th Nov, 2026 (8am - 9am) and (5pm-11pm) MYT\n\nWhich customers reported issues before 9 a.m.?\n\nAnswer: \n\nWhich customers reported issues after 6 p.m.?\n\nAnswer: \n\nActive Customers I Communicated With: \nActive Customers (No Direct Communication): \n\nCategory::\n\nCreated issues "
	if got := backend.WeekendSupportDayBody("2026-11-12", false); got != want {
		t.Fatalf("body:\n%q\nwant\n%q", got, want)
	}
}

func TestWeekendSupportWeekReadFromEpicTitle(t *testing.T) {
	today := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	if got := backend.WeekendSupportWeekFromTitle("Adib, Elden : Weekend Support (09 Nov - 15 Nov)", today); got != "2026-11-09" {
		t.Fatalf("got %q", got)
	}
	// Early January read in late December belongs to next year.
	if got := backend.WeekendSupportWeekFromTitle("X : Weekend Support (04 Jan - 10 Jan)", time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)); got != "2027-01-04" {
		t.Fatalf("got %q", got)
	}
	if got := backend.WeekendSupportWeekFromTitle("no range here", today); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestSavedWeekendSupportBubbleFadesOnHover(t *testing.T) {
	t.Run("Saved locally list", func(t *testing.T) { checkSavedWeekendSupportBubbleHover(t, true) })
	t.Run("week calendar", func(t *testing.T) { checkSavedWeekendSupportBubbleHover(t, false) })
}

func checkSavedWeekendSupportBubbleHover(t *testing.T, inList bool) {
	t.Helper()
	ui := weekUI(t)
	app := fyne.CurrentApp()
	t.Cleanup(app.Quit)
	app.Settings().SetTheme(shell.GoldTheme{Theme: theme.DefaultTheme()})
	row := backend.Row{"type": backend.KindWeekendSupport, "date": ui.WeekStart, "worklog_title": "Support shift"}
	if inList {
		row["date"] = backend.AddDays(ui.WeekStart, 7)
	}
	if _, err := ui.Store.AppendRows([]backend.Row{row}); err != nil {
		t.Fatal(err)
	}
	// Set up the settled view before testing its hover motion.
	fyne.SetCurrentApp(pressReducedMotionApp{App: app})
	logwork.DrawRecent(ui)
	fyne.SetCurrentApp(app)
	w := ui.Win
	w.Resize(fyne.NewSize(1200, 1600))
	root, title := ui.WeekBox, "Weekend Support"
	if inList {
		var savedHeader *shell.Tappable
		walk(w.Content(), func(o fyne.CanvasObject) {
			if tap, ok := o.(*shell.Tappable); ok && contains(labels(tap.Content), "Saved locally") {
				savedHeader = tap
			}
		})
		if savedHeader == nil {
			t.Fatal("missing Saved locally heading in Log Work")
		}
		test.Tap(savedHeader)
		root, title = ui.RecentBox, row["worklog_title"]
	}
	var card *shell.Tappable
	walk(root, func(o fyne.CanvasObject) {
		if tap, ok := o.(*shell.Tappable); ok && contains(labels(tap.Content), title) {
			card = tap
		}
	})
	if card == nil {
		t.Fatal("the support draft should be tappable")
	}
	var frame, band *canvas.Rectangle
	var del *shell.FadeIconButton
	walk(card.Content, func(o fyne.CanvasObject) {
		switch v := o.(type) {
		case *canvas.Rectangle:
			if sameColor(v.FillColor, shell.WeekendSupportSurface) {
				frame = v
			} else if v.CornerRadius == 6 {
				band = v
			}
		case *shell.FadeIconButton:
			del = v
		}
	})
	if frame == nil || band == nil || del == nil {
		t.Fatal("saved support bubble should have a blue frame, a title band and a Delete button")
	}
	titleInk := func() color.Color {
		t.Helper()
		var ink color.Color
		walkRendered(card, func(o fyne.CanvasObject) {
			if text, ok := o.(*canvas.Text); ok && text.Text == title {
				ink = text.Color
			}
		})
		if ink == nil {
			t.Fatal("title text was not rendered")
		}
		return ink
	}
	restFill, restEdge := frame.FillColor, frame.StrokeColor
	restBand, restInk := band.FillColor, titleInk()
	if luma(restBand) <= luma(restFill) || !sameColor(restInk, color.White) {
		t.Fatal("like a Done draft column, the resting title band should be lighter than the body, with white text")
	}
	hover := func(o fyne.CanvasObject) {
		pos := app.Driver().AbsolutePositionForObject(o).Add(fyne.NewPos(o.Size().Width/2, o.Size().Height/2))
		test.MoveMouse(w.Canvas(), pos)
	}
	driver := collectMotion(t)
	regular := shell.HoverBubble(color.White, widget.NewLabel("Ordinary card"))
	regular.MouseIn(nil)
	wantDuration := driver.anims[0].Duration
	driver.anims[0].Tick(1)
	driver.anims = nil
	hover(band)
	if len(driver.anims) == 0 || driver.anims[0].Duration != wantDuration {
		var durations []time.Duration
		for _, anim := range driver.anims {
			durations = append(durations, anim.Duration)
		}
		t.Fatalf("hovering the %v band at %v should start a %v fade, got %v (canvas %v)", band.Size(), app.Driver().AbsolutePositionForObject(band), wantDuration, durations, w.Canvas().Size())
	}
	if !sameColor(frame.FillColor, restFill) {
		t.Fatal("the bubble should start fading from its resting color")
	}
	for _, anim := range driver.anims {
		anim.Tick(.5)
	}
	midFill := frame.FillColor
	if sameColor(midFill, restFill) {
		t.Fatal("hover should lighten the bubble during the animation")
	}
	for _, anim := range driver.anims {
		anim.Tick(1)
	}
	litFill, litEdge := frame.FillColor, frame.StrokeColor
	if sameColor(litFill, midFill) || sameColor(litEdge, restEdge) || !del.Visible() {
		t.Fatal("hover should finish lighting the bubble and reveal Delete")
	}
	litBand := band.FillColor
	wantFill := shell.BlendColor(restFill, restEdge, 0.175)
	wantBand := shell.MixColor(litFill, shell.BlendColor(litFill, color.Black, 0.30), 0.5)
	if !sameColor(litFill, wantFill) || luma(litBand) >= luma(restBand) ||
		luma(litBand) >= luma(litFill) || !sameColor(litBand, wantBand) {
		t.Fatalf("hover should use half-strength body tint and a darker title band, got band %v and body %v", litBand, litFill)
	}
	if !sameColor(titleInk(), restInk) {
		t.Fatal("the darkened title band should keep its white text")
	}
	start := len(driver.anims)
	hover(del)
	for _, anim := range driver.anims[start:] {
		anim.Tick(1)
	}
	if !sameColor(frame.FillColor, litFill) || !sameColor(band.FillColor, litBand) || !del.Visible() {
		t.Fatal("the bubble should stay lit while the pointer is over Delete")
	}
	wash := test.WidgetRenderer(del).Objects()[0].(*canvas.Rectangle)
	if !sameColor(wash.FillColor, shell.QuietHoverColor()) {
		t.Fatal("Delete should use the same gold wash as an ordinary day card")
	}
	start = len(driver.anims)
	test.MoveMouse(w.Canvas(), fyne.Position{})
	for _, anim := range driver.anims[start:] {
		anim.Tick(.5)
	}
	if sameColor(frame.FillColor, restFill) || sameColor(frame.FillColor, litFill) {
		t.Fatal("leaving Delete should fade the bubble back through an intermediate color")
	}
	for _, anim := range driver.anims[start:] {
		anim.Tick(1)
	}
	if !sameColor(frame.FillColor, restFill) || !sameColor(frame.StrokeColor, restEdge) ||
		!sameColor(band.FillColor, restBand) || !sameColor(titleInk(), restInk) {
		t.Fatal("the bubble and title should return to their resting colors")
	}
}

func TestWeekendSupportCardPreviewAndPushSpacing(t *testing.T) {
	app := test.NewApp()
	t.Cleanup(app.Quit)
	w := app.NewWindow("Support preview")
	ui := &shell.UI{Win: w}
	refresh := func() {}
	day := backend.AddDays(shell.Today(), -7)
	row := backend.Row{"type": backend.KindWeekendSupport, "date": day, "issue": "o/r#1", "worklog_title": "Saved shift title"}
	row["issue_body"] = backend.WeekendSupportDayBody(day, false)
	if got := labels(logwork.DayRowCard(ui, row, refresh)); !contains(got, "Saved shift title") || contains(got, "Draft") {
		t.Fatalf("an unanswered draft should preview its saved title: %v", got)
	}
	row["issue_body"] = strings.Replace(row["issue_body"], "before 9 a.m.?\n\nAnswer: ", "before 9 a.m.?\n\nAnswer: Acme, Thundermatch", 1)
	row["issue_body"] = strings.Replace(row["issue_body"], "after 6 p.m.?\n\nAnswer: ", "after 6 p.m.?\n\nAnswer:\nthundermatch, PC Image, , Acme", 1)
	row["issue_body"] = strings.ReplaceAll(row["issue_body"], "\n", "\r\n")
	regular := backend.Row{"type": backend.KindCommit, "date": day, "issue": "o/r#1"}
	for _, build := range []func(*shell.UI, backend.Row, func()) fyne.CanvasObject{logwork.RowTile, logwork.DayRowCard} {
		supportCard := build(ui, row, refresh)
		if got := labels(supportCard); !contains(got, "Acme, Thundermatch, PC Image") {
			t.Fatalf("the card should preview each customer once on one line: %v", got)
		}
		gap := func(card fyne.CanvasObject) float32 {
			t.Helper()
			w.SetContent(card)
			w.Resize(fyne.NewSize(350, 220))
			var push *shell.HoverButton
			walk(card, func(o fyne.CanvasObject) {
				if b, ok := o.(*shell.HoverButton); ok && b.Text == "Push" {
					push = b
				}
			})
			if push == nil {
				t.Fatal("Push should be available for this entry")
			}
			left := app.Driver().AbsolutePositionForObject(push).X - app.Driver().AbsolutePositionForObject(card).X
			return card.Size().Width - left - push.Size().Width
		}
		if got, want := gap(supportCard), gap(build(ui, regular, refresh)); got != want {
			t.Fatalf("the space to the right of Push is %g, want %g to match the ordinary card", got, want)
		}
	}
}

func TestWeekendSlateSavesSeparateDrafts(t *testing.T) {
	app := test.NewApp()
	t.Cleanup(app.Quit)
	oldGh, oldDay := backend.Gh, logwork.PushDay
	t.Cleanup(func() { backend.Gh, logwork.PushDay = oldGh, oldDay })
	logwork.PushDay = shell.Today
	week := backend.WeekStartOf(backend.AddDays(shell.Today(), 7))
	teamURL := "https://github.com/o/r/issues/1"
	teamTitle := "Team weekend support (" + backend.WeekendSupportRange(week) + ")"
	backend.Gh = func(args []string, _ ...string) (string, error) {
		if args[0] != "api" || !strings.Contains(strings.Join(args, " "), "num=1") {
			t.Fatalf("unexpected GitHub call while saving drafts: %v", args)
		}
		return fmt.Sprintf(`{"data":{"repository":{"issue":{"id":"TEAM","number":1,"title":%q}}}}`, teamTitle), nil
	}
	store := backend.NewStore(tempDir(t))
	cfg := backend.Config{WorklogOwner: "blg-elden", LookbackDays: 14}
	ui := &shell.UI{Cfg: cfg, SlateEpic: teamURL, Store: store, Win: app.NewWindow("Slate"),
		RecentBox: container.NewVBox(), WeekBox: container.NewVBox(), WeekStart: backend.WeekStartOf(shell.Today())}
	ui.Win.SetContent(container.NewVBox(ui.RecentBox, ui.WeekBox))
	form := ui.NewWeekendSlate()
	var monday *shell.Tappable
	walk(form.View, func(o fyne.CanvasObject) {
		if tile, ok := o.(*shell.Tappable); ok {
			walk(tile.Content, func(child fyne.CanvasObject) {
				if text, ok := child.(*canvas.Text); ok && text.Text == "Mon" {
					monday = tile
				}
			})
		}
	})
	if monday == nil {
		t.Fatal("the weekly form must show a tappable Monday tile")
	}
	test.Tap(monday)
	test.Tap(form.Save)
	if ui.WeekStart != week {
		t.Fatalf("Save should open the slate's week in the calendar: %q", ui.WeekStart)
	}
	rows, err := store.ReadRows()
	if err != nil || len(rows) != 7 {
		t.Fatalf("saved rows: %d, %v", len(rows), err)
	}
	for i, row := range rows {
		date := backend.AddDays(week, i)
		if row["id"] == "" || row["type"] != backend.KindWeekendSupport || row["date"] != date || row["issue"] != "o/r#1" || row["issue_url"] != "" || row["pushed_at"] != "" || row["minutes"] != "" {
			t.Fatalf("day %d is not a separate local draft: %+v", i, row)
		}
		if row["remarks"] != backend.WeekendSupportRemarks || row["issue_body"] != backend.WeekendSupportDayBody(date, i == 0) || row["worklog_title"] != backend.WeekendSupportDayTitle(cfg, date, i == 0) {
			t.Fatalf("day %d has the wrong template: %+v", i, row)
		}
	}
	blueCards := func(root fyne.CanvasObject) int {
		count := 0
		walk(root, func(o fyne.CanvasObject) {
			if r, ok := o.(*canvas.Rectangle); ok && sameColor(r.FillColor, report.ReportSupportSurface) {
				count++
			}
		})
		return count
	}
	for _, row := range rows {
		col := ui.WeekCols[row["date"]]
		if col == nil || blueCards(col) != 1 {
			t.Fatalf("%s should have one blue draft in its calendar column", row["date"])
		}
	}
	if blueCards(ui.RecentBox) != 0 || buttonNamed(ui.WeekBox, "Push") != nil {
		t.Fatal("drafts already on the calendar should not be repeated above it, and future drafts cannot be pushed")
	}
	var card *shell.Tappable
	var del *shell.FadeIconButton
	walk(ui.WeekCols[week], func(o fyne.CanvasObject) {
		switch c := o.(type) {
		case *shell.Tappable:
			if blueCards(c.Content) == 1 {
				card = c
			}
		case *shell.FadeIconButton:
			del = c
		case *widget.Button:
			if c.Icon != nil && c.Icon.Name() == theme.DocumentCreateIcon().Name() {
				t.Fatal("the support card should open on a body click without a separate Edit icon")
			}
		}
	})
	if card == nil || !card.Press || card.Ripple || card.Feedback != nil || del == nil || del.Visible() {
		t.Fatal("the support card should bounce on click and keep its Delete icon hidden at rest")
	}
	card.MouseIn(nil)
	if !del.Visible() {
		t.Fatal("hovering the card should reveal its Delete icon")
	}
	test.Tap(card)
	popup := overlayField(ui.Win.Canvas().Overlays().Top(), "Content").(*widget.PopUp)
	var description *widget.Entry
	walk(popup.Content, func(o fyne.CanvasObject) {
		if e, ok := o.(*widget.Entry); ok && strings.Contains(e.Text, "Which customers reported issues") {
			description = e
		}
	})
	if description == nil {
		t.Fatal("the saved draft editor must show the actual questions")
	}
	originalBody := description.Text
	description.SetText(originalBody + "\nCustomer example")
	tapButton(t, popup.Content, "Save")
	tapButton(t, ui.WeekBox, "This week")
	if blueCards(ui.RecentBox) != 7 || blueCards(ui.WeekBox) != 0 {
		t.Fatal("drafts from a different week should move to the list above the calendar")
	}
	var bouncing int
	walk(ui.RecentBox, func(o fyne.CanvasObject) {
		if c, ok := o.(*shell.Tappable); ok && c.Press && !c.Ripple && c.Feedback == nil && blueCards(c.Content) == 1 {
			bouncing++
		}
	})
	if bouncing != 7 {
		t.Fatalf("the off-week draft cards should also bounce without rippling: got %d", bouncing)
	}
	test.Tap(form.Save)
	if ui.WeekStart != week || blueCards(ui.WeekBox) != 7 {
		t.Fatal("re-saving should go back to the already-saved slate on the calendar")
	}
	again, err := store.ReadRows()
	if err != nil || len(again) != 7 {
		t.Fatalf("re-saving the week should leave seven drafts: %d, %v", len(again), err)
	}
	edited := 0
	for _, row := range again {
		if strings.HasSuffix(row["issue_body"], "Customer example") {
			edited++
		}
	}
	if edited != 1 {
		t.Fatalf("re-saving should preserve the edit on just one draft: %d", edited)
	}
	if saved, _ := store.LoadConfig(); saved.WeekendSlateEpic != teamURL || saved.LookbackDays != 14 {
		t.Fatal("saving drafts should remember the team's link alongside existing settings")
	}
	if err := store.UpdateRow(rows[0]["id"], backend.Row{"issue_url": "https://github.com/o/r/issues/4"}); err != nil {
		t.Fatal(err)
	}
	logwork.SetSavedFilter(ui, logwork.FilterHidePartial, true)
	logwork.DrawRecent(ui)
	if blueCards(ui.WeekBox) != 6 {
		t.Fatal("the calendar filter should hide only the partially pushed draft")
	}
	tapButton(t, ui.WeekBox, "This week")
	if blueCards(ui.RecentBox) != 6 {
		t.Fatal("the same filter should hide that draft from the list above the calendar")
	}
	logwork.SetSavedFilter(ui, logwork.FilterHidePartial, false)
	logwork.DrawRecent(ui)
	if blueCards(ui.RecentBox) != 7 {
		t.Fatal("turning off the filter should restore that draft")
	}
}

func TestWeekdaySlateSavesConfiguredDrafts(t *testing.T) {
	app := test.NewApp()
	t.Cleanup(app.Quit)
	original := backend.Gh
	t.Cleanup(func() { backend.Gh = original })
	const week, teamURL, weekendURL = "2026-11-30", "https://github.com/o/r/issues/1", "https://github.com/o/r/issues/2"
	backend.Gh = func(args []string, _ ...string) (string, error) {
		if args[0] != "api" || !strings.Contains(strings.Join(args, " "), "num=1") {
			t.Fatalf("unexpected GitHub call while saving weekday drafts: %v", args)
		}
		return `{"data":{"repository":{"issue":{"id":"TEAM","number":1,"title":"Team weekday support (30 Nov - 04 Dec)"}}}}`, nil
	}
	store := backend.NewStore(tempDir(t))
	cfg := backend.Config{WorklogOwner: "blg-elden", WeekdaySupportMins: 195, WeekdayMinsFromNov30: 285, WeekendSlateEpic: weekendURL}
	ui := &shell.UI{Cfg: cfg, WeekdaySlateEpic: teamURL, Store: store, Win: app.NewWindow("Weekday slate"),
		RecentBox: container.NewVBox(), WeekBox: container.NewVBox()}
	ui.Win.SetContent(container.NewVBox(ui.RecentBox, ui.WeekBox))
	form := ui.NewWeekdaySlate()
	if got := labels(form.View); !contains(got, "285 min") || contains(got, "Sat") || contains(got, "Sun") {
		t.Fatalf("expected configured weekday tiles: %v", got)
	}
	var wednesday *shell.Tappable
	walk(form.View, func(o fyne.CanvasObject) {
		if tile, ok := o.(*shell.Tappable); ok && contains(labels(tile.Content), "Wed") {
			wednesday = tile
		}
	})
	if wednesday == nil {
		t.Fatal("weekday tiles should let you mark public holidays")
	}
	test.Tap(wednesday)
	if got := labels(form.View); !contains(got, "4 of 5 weekdays selected.") {
		t.Fatalf("the slate should show four eligible weekdays: %v", got)
	}
	test.Tap(form.Save)
	withHoliday, err := store.ReadRows()
	if err != nil || len(withHoliday) != 4 {
		t.Fatalf("expected four drafts with the holiday selected: %d, %v", len(withHoliday), err)
	}
	for _, row := range withHoliday {
		if row["date"] == backend.AddDays(week, 2) {
			t.Fatal("a weekday marked as a holiday should not create a draft")
		}
	}
	test.Tap(wednesday)
	sprintcalendar.SetSupport(ui, true, week)
	test.Tap(form.Save)
	rows, err := store.ReadRows()
	if err != nil || len(rows) != 5 || ui.WeekStart != week {
		t.Fatalf("save: %d drafts, active week %s, error %v", len(rows), ui.WeekStart, err)
	}
	seenDates := make(map[string]bool)
	for _, row := range rows {
		date := row["date"]
		if seenDates[date] || date < week || date > backend.AddDays(week, 4) || row["type"] != backend.KindWeekdaySupport || row["issue"] != "o/r#1" || row.Minutes() != 285 || row["pushed_at"] != "" {
			t.Fatalf("weekday draft %s: %+v", date, row)
		}
		seenDates[date] = true
		item := backend.WorklogItem{Title: row["worklog_title"]}
		if !shell.OnSupportRota(cfg, []backend.WorklogItem{item}) {
			t.Fatalf("weekday Worklog title must match the existing rota: %q", item.Title)
		}
		col := ui.WeekCols[date]
		if col == nil || col.Waiting != 285 || !contains(labels(col), "Weekday Support") {
			t.Fatalf("calendar should count the draft once on %s: %+v", date, col)
		}
		var turquoise bool
		walk(col, func(o fyne.CanvasObject) {
			if rect, ok := o.(*canvas.Rectangle); ok && sameColor(rect.FillColor, shell.WeekdaySupportSurface) {
				turquoise = true
			}
		})
		if !turquoise {
			t.Fatalf("weekday draft %s should have a turquoise card", date)
		}
	}
	if support := ui.SupportPlaceholdersByDay(week, backend.AddDays(week, 4), nil); len(support) != 0 {
		t.Fatalf("saved weekday drafts must replace the display-only placeholders: %v", support)
	}
	edited := strings.Replace(rows[0]["issue_body"], "Answer: ", "Answer: Thundermatch, PC Image, thundermatch", 1)
	if err := store.UpdateRow(rows[0]["id"], backend.Row{"issue_body": edited, "minutes": "120"}); err != nil {
		t.Fatal(err)
	}
	test.Tap(form.Save)
	again, err := store.ReadRows()
	if err != nil || len(again) != 5 || again[0].Minutes() != 120 || again[0]["issue_body"] != edited {
		t.Fatalf("re-saving should retain the edits: %d drafts, error %v", len(again), err)
	}
	for _, card := range []fyne.CanvasObject{logwork.RowTile(ui, again[0], nil), ui.WeekCols[week]} {
		if got := labels(card); !contains(got, "Thundermatch, PC Image") {
			t.Fatalf("weekday card should show the deduplicated preview: %v", got)
		}
	}
	if saved, ok := store.LoadConfig(); !ok || saved.WeekdaySlateEpic != teamURL || saved.WeekendSlateEpic != weekendURL {
		t.Fatalf("remember weekday and weekend epics separately: %+v, loaded %t", saved, ok)
	}
	previous, err := store.SaveWeekdaySupportSlate(cfg, teamURL, "2026-11-23", nil)
	if err != nil || len(previous) != 5 || previous[4].Minutes() != 195 {
		t.Fatalf("drafts before 30 Nov should use the earlier configuration: %v, %v", previous, err)
	}
}

func TestPushWeekendSupportDraft(t *testing.T) { checkPushSupportDraft(t, false) }
func TestPushWeekdaySupportDraft(t *testing.T) { checkPushSupportDraft(t, true) }

func checkPushSupportDraft(t *testing.T, weekday bool) {
	t.Helper()
	original := backend.Gh
	t.Cleanup(func() { backend.Gh = original })

	project := `{"id":"P","number":9,"title":"Ops","fields":{"nodes":[
		{"id":"FS","name":"Status","dataType":"SINGLE_SELECT","options":[{"id":"OC","name":"Created"},{"id":"OD","name":"Done"}]},
		{"id":"FD","name":"Worklog (Date)","dataType":"DATE"},
		{"id":"FR","name":"Worklog (Remarks)","dataType":"TEXT"},
		{"id":"FM","name":"Worklog Reported(mins)","dataType":"NUMBER","isIssueField":true,"issueField":{"id":"IM","name":"Worklog Reported(mins)"}},
		{"id":"FO","name":"Worklog Owner (blg-xxxx)","dataType":"TEXT"}]}}`
	cfg := backend.Config{WorklogOwner: "blg-elden", ProjectURL: "https://github.com/orgs/o/projects/9"}
	const epicURL = "https://github.com/o/r/issues/200"
	const firstDayURL = "https://github.com/o/r/issues/201"
	today := backend.WorkDate(time.Now())
	week := backend.WeekStartOf(backend.AddDays(today, -14))
	day := backend.AddDays(week, 2)
	epicTitle := backend.WeekendSupportEpicTitle(cfg, week)
	store := backend.NewStore(tempDir(t))
	count := 7
	var drafts []backend.Row
	var err error
	if weekday {
		monday, _ := time.Parse(time.DateOnly, week)
		epicTitle = fmt.Sprintf("Elden Worklog: Weekday Support (%s - %s)", monday.Format("02 Jan"), monday.AddDate(0, 0, 4).Format("02 Jan"))
		count = 5
		drafts, err = store.SaveWeekdaySupportSlate(cfg, "o/r#11586", week, nil)
	} else {
		drafts, err = store.SaveWeekendSupportSlate(cfg, "o/r#11586", week, map[string]bool{day: true})
	}
	if err != nil || len(drafts) != count {
		t.Fatalf("save: %v, %d drafts", err, len(drafts))
	}
	row := drafts[2]
	row["issue_body"] += "\nCustomer example"
	if !weekday {
		row["minutes"] = "35"
	}
	var parentSubs, epicSubs string
	var calls, projectReads int
	var titles, bodies, edits, links, minutes []string
	backend.Gh = func(args []string, headers ...string) (string, error) {
		calls++
		joined := strings.Join(args, " ")
		switch {
		case args[0] == "api" && strings.Contains(joined, "num=11586"):
			return `{"data":{"repository":{"issue":{"id":"PARENT","number":11586,"title":"Team support","subIssues":{"nodes":[` + parentSubs + `]},"projectItems":{"nodes":[]}}}}}`, nil
		case args[0] == "api" && strings.Contains(joined, "num=200"):
			boardItems := ""
			if parentSubs != "" {
				boardItems = `{"id":"PI","project":` + project + `}`
			}
			return `{"data":{"repository":{"issue":{"id":"ID200","number":200,"title":"e","subIssues":{"nodes":[` + epicSubs + `]},"projectItems":{"nodes":[` + boardItems + `]}}}}}`, nil
		case strings.Contains(joined, "projectV2(number:$number)") && strings.Contains(joined, "number=9"):
			projectReads++
			return `{"data":{"owner":{"projectV2":` + project + `}}}`, nil
		case args[0] == "issue" && args[1] == "create":
			for i, a := range args {
				switch a {
				case "--title":
					titles = append(titles, args[i+1])
				case "--body":
					bodies = append(bodies, args[i+1])
				}
			}
			return fmt.Sprintf("https://github.com/o/r/issues/%d\n", 199+len(titles)), nil
		case args[0] == "issue" && args[1] == "view":
			return `{"id":"ID` + args[2][strings.LastIndex(args[2], "/")+1:] + `"}`, nil
		case strings.Contains(joined, "issueTypes"):
			return `{"data":{"organization":{"issueTypes":{"nodes":[{"id":"TW","name":"Worklog"}]}}}}`, nil
		case strings.Contains(joined, "addProjectV2ItemById"):
			return `{"data":{"addProjectV2ItemById":{"item":{"id":"ITEM"}}}}`, nil
		case strings.Contains(joined, "addSubIssue"):
			links = append(links, strings.Join(args[len(args)-4:], " "))
		case strings.Contains(joined, "setIssueFieldValue"):
			minutes = append(minutes, args[len(args)-1])
		case strings.Contains(joined, "fieldValueByName"):
			return `{"data":{"node":{"fieldValueByName":{"name":"Done"}}}}`, nil
		case args[0] == "api" && args[1] == "user":
			return "elden", nil
		case strings.Contains(joined, "filterBy:{createdBy:"):
			return `{"data":{"repository":{"issues":{"nodes":[]}}}}`, nil
		case args[0] == "project":
			edits = append(edits, args[len(args)-1])
		}
		return `{}`, nil
	}

	tomorrow := backend.AddDays(today, 1)
	for weekday && backend.IsWeekend(tomorrow) {
		tomorrow = backend.AddDays(tomorrow, 1)
	}
	probe := backend.Row{"type": row["type"], "date": tomorrow}
	if _, err := backend.PushSupportDraft(cfg, probe); err == nil || !strings.Contains(err.Error(), tomorrow) || calls != 0 {
		t.Fatalf("future date should fail before contacting GitHub: %v, calls %d", err, calls)
	}
	probe["date"] = "2026-02-30"
	if _, err := backend.PushSupportDraft(cfg, probe); err == nil || calls != 0 {
		t.Fatalf("invalid date should fail before contacting GitHub: %v, calls %d", err, calls)
	}

	res, err := backend.PushSupportDraft(cfg, row)
	if err != nil || !res.Complete() || res.URL != firstDayURL {
		t.Fatalf("first filing: %+v, err %v", res, err)
	}
	dayTitle := row["worklog_title"]
	if len(titles) != 2 || titles[0] != epicTitle || titles[1] != dayTitle {
		t.Fatalf("expected the weekly epic and just the selected day: %q", titles)
	}
	if !strings.HasPrefix(bodies[1], "Logged for "+day+"\n\n") || !strings.Contains(bodies[1], "Customer example") {
		t.Fatalf("late Worklog should keep the template below its logged-for date: %q", bodies[1])
	}
	if got := strings.Join(links, "|"); got != "-F p=PARENT -F c=ID200|-F p=ID200 -F c=ID201" {
		t.Fatalf("incorrect sub-issue links: %s", got)
	}
	if got := strings.Join(edits, "|"); got != "OC|"+day+"|blg-elden|"+row["remarks"]+"|OD" || strings.Join(minutes, "|") != "minutes="+row["minutes"] {
		t.Fatalf("incorrect board writes: %q, minutes %q", edits, minutes)
	}

	parentSubs = fmt.Sprintf(`{"id":"ID200","number":200,"title":%q,"url":%q}`, epicTitle, epicURL)
	epicSubs = fmt.Sprintf(`{"id":"ID201","number":201,"title":%q,"url":%q,"body":%q}`, dayTitle, firstDayURL, bodies[1])
	row["issue_url"] = firstDayURL
	res, err = backend.PushSupportDraft(cfg, row)
	if err != nil || !res.Complete() || res.URL != firstDayURL || len(titles) != 2 || len(links) != 2 {
		t.Fatalf("retry should reuse the first Worklog: %+v, err %v, titles %q", res, err, titles)
	}
	res, err = backend.PushSupportDraft(cfg, drafts[3])
	if err != nil || !res.Complete() || res.URL == firstDayURL || len(titles) != 3 || titles[2] != drafts[3]["worklog_title"] {
		t.Fatalf("filing another day should reuse the weekly epic: %+v, err %v, titles %q", res, err, titles)
	}
	if projectReads != 1 {
		t.Fatalf("first push should use the configured project, later pushes should reuse the weekly epic's project: %d reads", projectReads)
	}
}
