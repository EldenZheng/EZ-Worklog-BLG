package tests

import (
	"math"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/kanban"
	"worklog/internal/menus/logwork"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// Log Work's kinds are tabs: the picked one bright with the gold line under it,
// which moves to whichever is picked next.
func TestUnderlineTabsPickAndMoveTheLine(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	var picked []string
	tabs := shell.NewUnderlineTabs([]string{"Commits", "Worklog", "Meeting"}, func(s string) { picked = append(picked, s) })
	w := a.NewWindow("t")
	w.SetContent(tabs)
	w.Resize(fyne.NewSize(600, 100))
	tabs.SetSelected("Commits")
	tabs.SetSelected("Commits")
	tabs.SetSelected("Nonsense")
	if len(picked) != 1 || tabs.Selected != "Commits" {
		t.Fatalf("only a real change should be reported: %v", picked)
	}

	objects := test.WidgetRenderer(tabs).Objects()
	line := objects[len(objects)-1].(*canvas.Rectangle)
	var items []fyne.CanvasObject
	for _, o := range objects[1 : len(objects)-1] {
		items = append(items, o)
	}
	under := func(item fyne.CanvasObject) bool {
		return line.Position().X >= item.Position().X && line.Position().X+line.Size().Width <= item.Position().X+item.Size().Width
	}
	if !under(items[0]) {
		t.Fatal("the line should sit under the picked tab")
	}
	test.Tap(items[2].(fyne.Tappable))
	if tabs.Selected != "Meeting" || picked[len(picked)-1] != "Meeting" || !under(items[2]) {
		t.Fatalf("tapping a tab should pick it and move the line: %q", tabs.Selected)
	}
}

func TestScaleFirstNumberKeepsTheFigureFormat(t *testing.T) {
	cases := []struct {
		text  string
		share float32
		want  string
	}{
		{"RM 1,234.50", 0.5, "RM 617.25"},
		{"RM 1,234.50", 1, "RM 1,234.50"},
		{"12.5h", 0, "0.0h"},
		{"14/21 days", 0.5, "7/21 days"},
		{"Not configured", 0.5, "Not configured"},
	}
	for _, c := range cases {
		if got := shell.ScaleFirstNumber(c.text, c.share); got != c.want {
			t.Errorf("%q at %v = %q, want %q", c.text, c.share, got, c.want)
		}
	}
}

func TestCountUpEndsOnTheFigure(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	figure := canvas.NewText("RM 2,400.00", nil)
	(&shell.UI{}).Arrival("report", "2026-08").CountUp([]*canvas.Text{figure})
	if figure.Text != "RM 2,400.00" {
		t.Fatalf("counting up should end on the figure, got %q", figure.Text)
	}
}

func TestArrivalPlaysOncePerThingShown(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	ui := &shell.UI{}
	first := ui.Arrival("week", "2026-08-10")
	if first == nil {
		t.Fatal("a week arrives the first time it is shown")
	}
	// A redraw before the arrival has played joins it rather than dropping it.
	again := ui.Arrival("week", "2026-08-10")
	if again == nil {
		t.Fatal("a redraw mid-arrival should keep arriving")
	}
	again.Cascade(shell.ArriveDelays(3), func(int, float32) {})
	if ui.Arrival("week", "2026-08-10") != nil {
		t.Fatal("once played, the same week does not arrive again")
	}
	if ui.Arrival("week", "2026-08-17") == nil {
		t.Fatal("another week arrives")
	}
	ui.ReplayArrival("week")
	if ui.Arrival("week", "2026-08-17") == nil {
		t.Fatal("a replayed arrival plays again")
	}
	if d := shell.ArriveDelays(31); d[30] > 700*1e6 {
		t.Fatalf("a long cascade should be squeezed, last starts at %v", d[30])
	}
}

// A reveal a redraw replaced before it was ever shown must not resize what it
// held: a meter is kept from draw to draw and shown by the newer view.
func TestUnshownRevealLeavesItsContentAlone(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	bar := canvas.NewRectangle(nil)
	bar.Resize(fyne.NewSize(300, 12))
	r := shell.NewReveal(bar)
	r.SetShare(0.3)
	r.SetShare(1)
	if bar.Size() != fyne.NewSize(300, 12) {
		t.Fatalf("an unshown reveal resized its content to %v", bar.Size())
	}
}

// A folding reveal asks only for its share of the content's height, so a
// drop-down holding it opens and closes with it.
func TestFoldingRevealAsksForItsShare(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	content := widget.NewLabel("month")
	r := shell.NewReveal(content)
	r.Fold = true
	full := content.MinSize().Height
	r.SetShare(0.5)
	if got := r.MinSize().Height; got != full/2 {
		t.Fatalf("half folded should ask for half the height: %v of %v", got, full)
	}
	r.SetShare(1)
	if r.MinSize().Height != full {
		t.Fatal("unfolded should ask for the full height")
	}
}

// Finishing the startup reveal and pending-card resize only changes geometry.
// Queuing either whole subtree for refresh makes Fyne discard all its cached
// text and shapes just as the last stretch of the arrival settles.
func TestStartupAnimationFinishPreservesContentCache(t *testing.T) {
	for _, kind := range []string{"reveal", "pending resize"} {
		t.Run(kind, func(t *testing.T) {
			base := test.NewApp()
			w := base.NewWindow("finish")
			paint := &wipePaintCanvas{Canvas: w.Canvas()}
			driver := &wipePaintDriver{Driver: base.Driver(), canvas: paint}
			fyne.SetCurrentApp(&motionTestApp{App: base, driver: driver})
			defer func() { fyne.SetCurrentApp(base); base.Quit() }()
			content := canvas.NewRectangle(nil)
			content.SetMinSize(fyne.NewSize(100, 200))
			var finish func()
			if kind == "reveal" {
				r := shell.NewReveal(content)
				paint.target = r
				w.SetContent(r)
				w.Resize(fyne.NewSize(300, 250))
				r.SetShare(.99)
				finish = func() {
					r.SetShare(1)
					if got := test.WidgetRenderer(r).Objects(); len(got) != 1 || got[0] != content {
						t.Fatal("finished reveal did not remove its clip")
					}
				}
			} else {
				m := shell.NewMorph(content)
				paint.target = m
				w.SetContent(m)
				w.Resize(fyne.NewSize(300, 250))
				content.SetMinSize(fyne.NewSize(100, 400))
				m.Change(0, nil)
				driver.animation.Tick(.99)
				finish = func() {
					driver.animation.Tick(1)
					if m.MinSize().Height != content.MinSize().Height {
						t.Fatal("finished resize did not settle at its new height")
					}
				}
			}
			paint.refreshes, paint.dirty = 0, 0
			finish()
			if paint.refreshes != 0 {
				t.Fatalf("final frame discarded the content cache %d times", paint.refreshes)
			}
			if paint.dirty == 0 {
				t.Fatal("final geometry was not repainted")
			}
		})
	}
}

// A week shown for the first time arrives day by day; redrawing the same week
// leaves its days be.
func TestWeekArrivesOnlyWhenItChanges(t *testing.T) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	withProject(ui, "2026-08")
	grid := func() []fyne.CanvasObject {
		return ui.WeekBox.Objects[len(ui.WeekBox.Objects)-1].(*fyne.Container).Objects
	}
	logwork.DrawWeekStrip(ui)
	if _, ok := grid()[0].(*shell.Reveal); !ok {
		t.Fatalf("a new week should arrive: %T", grid()[0])
	}
	if r := grid()[0].(*shell.Reveal); r.Share() != 1 {
		t.Fatal("the arrival should end fully shown")
	}
	logwork.DrawWeekStrip(ui)
	if _, ok := grid()[0].(*shell.DayColumn); !ok {
		t.Fatalf("redrawing the same week should not replay it: %T", grid()[0])
	}
}

func TestSavedCalendarFiguresFollowTheArrivingMeterAndChangesInMinutes(t *testing.T) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	withProject(ui, "2026-08")
	key := shell.StatusCacheKey("2026-08")
	day := ui.WeekStart
	setLogged := func(minutes int) {
		ui.ProjItems[key] = []backend.WorklogItem{{Date: day, Minutes: minutes}}
		logwork.DrawWeekStrip(ui)
	}
	checkScore := func(minutes int) {
		t.Helper()
		got := labels(ui.WeekCols[day].Heading)
		if !contains(got, logwork.DayScoreLine(minutes)) {
			t.Fatalf("want the displayed score for %d min, got %v", minutes, got)
		}
	}
	driver := collectMotion(t)
	setLogged(240)
	meter := ui.Meters["strip/Mon"]
	arrival := driver.anims[len(driver.anims)-1]
	if got := arrival.Duration - shell.ArriveDelays(7)[6]; got != 600*time.Millisecond {
		t.Fatalf("each day's numbers should take 600ms, got %v", got)
	}
	arrival.Tick(.12)
	minutes := int(math.Round(float64(meter.Parts[0].Weight * backend.Target)))
	if minutes <= 0 || minutes >= 240 {
		t.Fatalf("expected a partial reading, got %d", minutes)
	}
	checkScore(minutes)
	arrival.Tick(1)
	checkScore(240)

	// No card or geometry changes. A second refresh should start at the
	// displayed reading, and the old animation must no longer change it.
	setLogged(360)
	growing := driver.anims[len(driver.anims)-1]
	checkScore(240)
	growing.Tick(.5)
	checkScore(300)
	setLogged(180)
	shrinking := driver.anims[len(driver.anims)-1]
	growing.Tick(1)
	checkScore(300)
	shrinking.Tick(.5)
	checkScore(240)
	shrinking.Tick(1)
	checkScore(180)
	// A late callback from the initial week must leave the new figures alone.
	arrival.Tick(.1)
	checkScore(180)
}

func TestSavedSummaryCountsWhenOpenedAndUpdated(t *testing.T) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	add := func() {
		t.Helper()
		row := backend.Row{"date": ui.WeekStart, "minutes": "30", "remarks": "Draft work"}
		if _, err := ui.Store.AppendRows([]backend.Row{row, row}); err != nil {
			t.Fatal(err)
		}
		logwork.DrawRecent(ui)
	}
	add()
	var heading *shell.Tappable
	walk(ui.Win.Content(), func(o fyne.CanvasObject) {
		if tap, ok := o.(*shell.Tappable); ok && contains(labels(tap.Content), "Saved locally") {
			heading = tap
		}
	})
	if heading == nil {
		t.Fatal("missing Saved locally heading")
	}
	driver := collectMotion(t)
	test.Tap(heading)
	step := func(share float32, want string) {
		t.Helper()
		for _, motion := range driver.anims {
			if motion.Duration == shell.WeekCalendarMotionTime {
				motion.Tick(share)
			}
		}
		got := labels(ui.RecentBox)
		if want == "" {
			if !contains(got, "Drafts hidden by the filter") || contains(got, "waiting to push") {
				t.Fatalf("expected the hidden message after the countdown, got %v", got)
			}
		} else if !contains(got, want+" waiting to push") || !contains(got, want+" on the week below") {
			t.Fatalf("expected both counts to read %s, got %v", want, got)
		}
	}
	step(.5, "1")
	step(1, "2")
	add()
	step(.5, "3")
	step(1, "4")
	ui.ToggleOrg(shell.DraftsKey)
	step(.5, "2")
	step(.99, "0")
	step(1, "")
}

func TestFilteringSavedCalendarFoldsBubblesAndResizesTheDayFrames(t *testing.T) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	drafts := make([]backend.Row, 4)
	for i := range drafts {
		drafts[i] = backend.Row{"date": ui.WeekStart, "minutes": "30", "remarks": "Draft work"}
	}
	if _, err := ui.Store.AppendRows(drafts); err != nil {
		t.Fatal(err)
	}
	logwork.DrawRecent(ui)
	grid := func() *fyne.Container { return ui.WeekBox.Objects[2].(*fyne.Container) }
	column := func() *shell.DayColumn { return ui.WeekCols[ui.WeekStart] }
	foldShare := func() float32 {
		t.Helper()
		var folds []*shell.Reveal
		walk(column(), func(o fyne.CanvasObject) {
			if r, ok := o.(*shell.Reveal); ok && r.Fold {
				folds = append(folds, r)
			}
		})
		if len(folds) != len(drafts) {
			t.Fatalf("expected %d moving bubbles, got %d", len(drafts), len(folds))
		}
		return folds[0].Share()
	}
	start := grid().Size().Height
	startFrame := column().Frame.Size().Height
	driver := collectMotion(t)
	latest := func() *fyne.Animation {
		t.Helper()
		if _, ok := grid().Objects[0].(*shell.DayColumn); !ok {
			t.Fatalf("filter replayed the calendar entrance: %T", grid().Objects[0])
		}
		for i := len(driver.anims) - 1; i >= 0; i-- {
			if a := driver.anims[i]; a.Duration == 600*time.Millisecond {
				return a
			}
		}
		t.Fatal("filter did not start a 600 ms bubble animation")
		return nil
	}
	ui.ToggleOrg(shell.DraftsKey)
	closing := latest()
	if share, height := foldShare(), grid().Size().Height; share != 1 || height != start {
		t.Fatalf("hiding started at share %v and height %v, want 1 and %v", share, height, start)
	}
	closing.Tick(.5)
	if !contains(labels(column().Heading), logwork.DayScoreLine(60)) || !contains(labels(column().Heading), "+60 min") {
		t.Fatalf("the projected score should count down with the bubbles: %v", labels(column().Heading))
	}
	for _, card := range dragTilesIn(column()) {
		if !contains(labels(card), "15 min") {
			t.Fatalf("the minutes on a leaving bubble should count down: %v", labels(card))
		}
	}
	mid := grid().Size().Height
	midFrame := column().Frame.Size().Height
	if foldShare() != .5 || mid >= start || midFrame >= startFrame {
		t.Fatalf("halfway through hiding, bubbles and frames should contract: grid %v, frame %v", mid, midFrame)
	}

	ui.ToggleOrg(shell.DraftsKey)
	reversing := latest()
	closing.Tick(1)
	if !contains(labels(column().Heading), logwork.DayScoreLine(60)) {
		t.Fatal("reversing the fold should resume from the displayed minutes")
	}
	if share, height := foldShare(), grid().Size().Height; reversing == closing || share != .5 || height != mid {
		t.Fatalf("unhiding mid-fold started at share %v and height %v, want .5 and %v", share, height, mid)
	}
	reversing.Tick(1)
	if grid().Size().Height != start || len(dragTilesIn(column())) != len(drafts) {
		t.Fatal("reversing the fold should restore the calendar and its bubbles")
	}

	ui.ToggleOrg(shell.DraftsKey)
	hide := latest()
	hide.Tick(.99)
	if !contains(labels(column().Heading), "+1 min") {
		t.Fatalf("the last minute was dropped before the bar emptied: %v", labels(column().Heading))
	}
	hide.Tick(1)
	if got := labels(column().Heading); !contains(got, "nothing logged") || contains(got, "+0 min") {
		t.Fatalf("a finished countdown left a stale reading: %v", got)
	}
	end := grid().Size().Height
	if end >= mid || len(dragTilesIn(column())) != 0 {
		t.Fatal("the hidden bubbles should be removed and the calendar should settle at its lower height")
	}
	ui.ToggleOrg(shell.DraftsKey)
	opening := latest()
	if foldShare() != 0 || grid().Size().Height != end {
		t.Fatal("unhiding should start with the bubbles folded away")
	}
	opening.Tick(.5)
	if h := grid().Size().Height; foldShare() != .5 || h <= end || h >= start {
		t.Fatalf("bubbles and calendar should expand together, got height %v", h)
	}
	opening.Tick(1)
	if grid().Size().Height != start || column().Frame.Size().Height != startFrame {
		t.Fatal("the calendar and day frames should settle at their original height")
	}
}

func TestSavedCalendarSlidesOnlyTheExtraReadings(t *testing.T) {
	t.Run("inline", func(t *testing.T) { checkSavedCaptionSlide(t, 2800) })
	t.Run("wrapped", func(t *testing.T) { checkSavedCaptionSlide(t, 1100) })
}

func checkSavedCaptionSlide(t *testing.T, width float32) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	ui.Win.Resize(fyne.NewSize(width, 800))
	if _, err := ui.Store.AppendRows([]backend.Row{{"date": ui.WeekStart, "minutes": "120", "remarks": "Draft work"}}); err != nil {
		t.Fatal(err)
	}
	logwork.DrawRecent(ui)
	caption := func() *fyne.Container {
		head := ui.WeekCols[ui.WeekStart].HeadingContent.(*fyne.Container)
		return head.Objects[2].(*fyne.Container)
	}
	ink := inkOf(t, caption(), "nothing logged")
	full := caption().Size().Height
	driver := collectMotion(t)
	toggle := func() *fyne.Animation {
		ui.ToggleOrg(shell.DraftsKey)
		return driver.anims[len(driver.anims)-1]
	}
	check := func(share float32) {
		t.Helper()
		var fixed, sliding int
		walk(caption(), func(o fyne.CanvasObject) {
			text, ok := o.(*canvas.Text)
			if !ok || !text.Visible() {
				return
			}
			if !sameColor(text.Color, ink) {
				t.Fatalf("%q changed colour at share %g", text.Text, share)
			}
			if text.Text == "nothing logged" {
				fixed++
				if text.Position() != (fyne.Position{}) {
					t.Fatalf("the unchanged label moved to %v", text.Position())
				}
			} else if text.Position().Y == -(1-share)*text.Size().Height {
				sliding++
			}
		})
		if fixed != 1 || sliding != 2 {
			t.Fatalf("expected one steady label and two sliding readings at share %g, got %d and %d", share, fixed, sliding)
		}
	}
	closing := toggle()
	closing.Tick(.5)
	check(.5)
	mid := caption().Size().Height
	line := caption().Objects[0].Size().Height
	if width == 2800 && (mid != line || full != line) {
		t.Fatalf("inline readings should stay on one line, got %g and %g", mid, full)
	}
	if width == 1100 && (mid >= full || mid <= line) {
		t.Fatalf("wrapped caption should fold with its readings, got %g of %g", mid, full)
	}
	opening := toggle()
	check(.5)
	opening.Tick(.5)
	check(.75)
	opening.Tick(1)
	if caption().Size().Height != full || !sameColor(inkOf(t, caption(), "nothing logged"), ink) {
		t.Fatal("reversing the slide should restore the original caption")
	}
}

func TestPlannedMinutesStayUntilTheirCountdownEnds(t *testing.T) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	day := ui.WeekStart
	withProject(ui, "2026-08")
	ui.ProjItems[shell.StatusCacheKey("2026-08")] = []backend.WorklogItem{{Date: day, Minutes: 120}}
	plan := map[string]int{day: 90}
	stubPlanned(t, plan)
	logwork.DrawWeekStrip(ui)
	driver := collectMotion(t)
	delete(plan, day)
	logwork.DrawWeekStrip(ui)
	head := ui.WeekCols[day].Heading
	motion := driver.anims[len(driver.anims)-1]
	if motion.Duration != 600*time.Millisecond {
		t.Fatalf("planned minutes use %v", motion.Duration)
	}
	motion.Tick(.5)
	got := labels(head)
	if !contains(got, "45m planned") || !contains(got, "+45 min") ||
		!contains(got, logwork.DayScoreLine(120)) || !contains(got, logwork.DayScoreLine(165)) {
		t.Fatalf("missing halfway readings: %v", got)
	}
	_, _, _, opacity := inkOf(t, head, "45m planned").RGBA()
	if opacity == 0 || opacity == 65535 {
		t.Fatalf("the outgoing plan should be fading, got alpha %d", opacity)
	}
	motion.Tick(1)
	if got := labels(head); contains(got, "planned") || contains(got, "+0 min") || !contains(got, logwork.DayScoreLine(120)) {
		t.Fatalf("the plan should be gone and the logged score unchanged: %v", got)
	}
}

func TestSavedCalendarKeepsItsReadingDuringRefresh(t *testing.T) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	withProject(ui, "2026-08")
	key := shell.StatusCacheKey("2026-08")
	const day = "2026-08-12"
	ui.ProjItems[key] = []backend.WorklogItem{{Date: day, Minutes: 240}}
	logwork.DrawWeekStrip(ui)

	delete(ui.ProjLoaded, key)
	ui.ProjLoading[key] = true
	logwork.DrawWeekStrip(ui)
	if len(ui.WeekBox.Objects) != 3 || ui.WeekCols[day].Mins != 240 {
		t.Fatal("a refresh in flight should leave the calendar and its last totals visible")
	}
	ui.ProjItems[key] = []backend.WorklogItem{{Date: day, Minutes: 360}}
	ui.ProjLoading[key], ui.ProjLoaded[key] = false, true
	logwork.DrawWeekStrip(ui)
	grid := ui.WeekBox.Objects[2].(*fyne.Container)
	if _, ok := grid.Objects[0].(*shell.DayColumn); !ok || ui.WeekCols[day].Mins != 360 {
		t.Fatal("the updated totals should appear without a new entrance")
	}
}

// The cards on a newly shown week wait for their own day to be in place, then
// wipe in themselves; a redraw of the same week shows them as they are.
func TestWeekCardsArriveAfterTheirDays(t *testing.T) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	withProject(ui, "2026-08")
	if _, err := ui.Store.AppendRows([]backend.Row{{"date": "2026-08-12", "minutes": "30", "issue": "exampleorg/r#5"}}); err != nil {
		t.Fatal(err)
	}
	wipes := func() int {
		n := 0
		walk(ui.WeekBox, func(o fyne.CanvasObject) {
			if _, ok := o.(*shell.Wipe); ok {
				n++
			}
		})
		return n
	}
	ui.ReplayArrival("week")
	logwork.DrawWeekStrip(ui)
	if wipes() != 1 || len(dragTilesIn(ui.WeekBox)) != 1 {
		t.Fatalf("the card should arrive on its own wipe once its day is in, %d wipes", wipes())
	}
	logwork.DrawWeekStrip(ui)
	if wipes() != 0 || len(dragTilesIn(ui.WeekBox)) != 1 {
		t.Fatal("a redraw of the same week should show its card as it is")
	}
}

// The date picker reads planned time like Log Work's week: in purple under the
// day, and counted in what the day still owes.
func TestDatePickerShowsPlannedTime(t *testing.T) {
	ui, _, _ := plannerFixture(t)
	ds := ui.Kanban.Week
	ui.Kanban.Plan.Tasks[shell.PlannerMeetingKey] = backend.SprintTask{Blocks: []backend.PlanBlock{{Date: ds, Start: 540, Minutes: 180}}}
	p := logwork.NewWorklogDatePicker(ui, ds)
	p.Refresh()
	got := labels(p.Grid)
	if !contains(got, "180m planned") || !contains(got, "+180m (300m left)") {
		t.Fatalf("the picker should show and count the plan: %v", got)
	}
}

func TestDatePickerArrivalFollowsWeekdayColumns(t *testing.T) {
	ui := statusUI(t)
	base := fyne.CurrentApp()
	driver := &cascadeFrameDriver{Driver: base.Driver()}
	fyne.SetCurrentApp(&motionTestApp{App: base, driver: driver})
	defer func() { fyne.SetCurrentApp(base); base.Quit() }()

	p := logwork.NewWorklogDatePicker(ui, "2026-08-01") // Saturday: five blank slots.
	ui.Win.SetContent(p)
	p.Open.OnTapped()
	p.Refresh() // Capture the day cascade after the popup's own unfolding.
	grid := p.Grid.Objects[0].(*fyne.Container)
	for _, blank := range grid.Objects[7:12] {
		if _, ok := blank.(*shell.Reveal); ok {
			t.Fatal("blank weekday slots must not consume day animation positions")
		}
	}
	if driver.animation == nil {
		t.Fatal("missing calendar arrival")
	}
	driver.animation.Tick(.2)
	share := func(day int) float32 {
		return grid.Objects[12+day-1].(*shell.Reveal).Share()
	}
	// The following week's Monday and Tuesday arrive before its Wednesday,
	// while the first Saturday has not started. A doubled offset breaks this.
	if !(share(3) > share(4) && share(4) > share(5) && share(1) == 0) {
		t.Fatalf("wrong column order: Mon=%v Tue=%v Wed=%v Sat=%v", share(3), share(4), share(5), share(1))
	}
	driver.animation.Tick(1)
	if p.ISO() != "2026-08-01" || share(31) != 1 {
		t.Fatal("calendar arrival must finish without changing the picked date")
	}
	p.Open.OnTapped()
}

// Switching kinds slides a picture of the old form out while the new one
// slides in, and leaves no picture behind.
func TestKindSwitchSlidesTheOldFormOut(t *testing.T) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	ui.Win.Resize(fyne.NewSize(1400, 900))
	var morph *shell.Morph
	tabs := manualKindPicker(t, ui.Win.Content())
	walk(ui.Win.Content(), func(o fyne.CanvasObject) {
		switch x := o.(type) {
		case *shell.Morph:
			// The form's own slide is the outermost; the pending list
			// inside it has a slide of its own.
			if morph == nil {
				morph = x
			}
		}
	})
	if morph == nil {
		t.Fatal("the Log Work form or its tabs are missing")
	}
	morph.Snapshot()
	if n := len(test.WidgetRenderer(morph).Objects()); n != 2 {
		t.Fatalf("a snapshot should be drawn beside the form, got %d objects", n)
	}
	tabs.SetSelected("Meeting")
	if n := len(test.WidgetRenderer(morph).Objects()); n != 1 {
		t.Fatalf("the old form's picture should be gone once the slide ends, got %d objects", n)
	}
}

// The Sprint Calendar's days arrive when a period is first shown, and not on
// a redraw of the same one.
func TestSprintCalendarDaysArriveOnce(t *testing.T) {
	ui, _, _ := plannerFixture(t)
	reveals := func() int {
		n := 0
		// The days only: the issue tray arrives on its own.
		walkCanvas(ui.Kanban.CalendarClip, func(o fyne.CanvasObject) {
			if _, ok := o.(*shell.Reveal); ok {
				n++
			}
		})
		return n
	}
	ui.ReplayArrival("planner")
	kanban.Draw(ui.Kanban)
	if reveals() != 7 {
		t.Fatalf("a week's seven days should arrive, got %d", reveals())
	}
	kanban.Draw(ui.Kanban)
	if reveals() != 0 {
		t.Fatal("redrawing the same week should not replay its arrival")
	}
	ui.Kanban.ProjectOff = map[string]bool{"p": true}
	kanban.Draw(ui.Kanban)
	if reveals() != 7 {
		t.Fatalf("a filter change should replay the calendar entrance, got %d reveals", reveals())
	}
}

// Kanban's loading strip counts its requests and shows the share done, as the
// other tabs' loads do.
func TestKanbanLoadShowsItsPercentage(t *testing.T) {
	ui, _, _ := plannerFixture(t)
	k := ui.Kanban
	k.Loading = true
	k.LoadProgress = backend.FetchProgress{Done: 1, Total: 4}
	k.SyncActivity()
	if got := labels(k.Activity.View); !contains(got, "25%") {
		t.Fatalf("the Kanban load should show its percentage: %v", got)
	}
	k.Loading = false
	k.SyncActivity()
}

// The calendar's small Delete fades in and out, and is gone once faded out.
func TestSmallDeleteFadesInAndOut(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	b := widget.NewButton("Delete", nil)
	d := shell.SmallDeleteButton(b, b)
	changes := 0
	d.OnChange = func() { changes++ }
	if d.View.Visible() || d.Shown() {
		t.Fatal("the Delete should start hidden")
	}
	d.FadeTo(true)
	if !d.View.Visible() || !b.Visible() {
		t.Fatal("fading in should show it")
	}
	d.FadeTo(false)
	if d.Shown() {
		t.Fatal("a Delete on its way out should not count as shown")
	}
	// It lingers a moment, then fades: wait for it to be gone.
	for deadline := time.Now().Add(2 * time.Second); d.View.Visible() && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if d.View.Visible() || b.Visible() || changes != 2 {
		t.Fatalf("fading out should hide it once done, and say so each time: %d changes", changes)
	}
}

// The pending tiles arrive one after another when the list is first shown, and
// not again when it is redrawn unchanged.
func TestPendingBubblesArriveOnce(t *testing.T) {
	ui := pendingUI(t)
	defer fyne.CurrentApp().Quit()
	ui.PendingLoaded = true
	ui.Pending = backend.PendingResult{Count: 2, Range: []string{"2026-08-10", "2026-08-12"}, Groups: []backend.Group{
		{Date: "2026-08-10", Issue: "exampleorg/app#1", Commits: []backend.Commit{{Sha: "a", Repo: "exampleorg/app", Message: "one"}}},
		{Date: "2026-08-11", Issue: "exampleorg/app#2", Commits: []backend.Commit{{Sha: "b", Repo: "exampleorg/app", Message: "two"}}},
	}}
	count := func() int {
		n := 0
		walk(ui.PendingBox, func(o fyne.CanvasObject) {
			if _, ok := o.(*shell.Reveal); ok {
				n++
			}
		})
		return n
	}
	logwork.RenderPending(ui)
	if count() != 2 {
		t.Fatalf("both tiles should arrive, got %d", count())
	}
	logwork.RenderPending(ui)
	if count() != 0 {
		t.Fatal("redrawing the same list should not replay its arrival")
	}
}

// Coming back to Commits in Log Work's tabs brings the pending bubbles in again.
func TestCommitsTabReplaysThePendingArrival(t *testing.T) {
	ui := pendingUI(t)
	defer fyne.CurrentApp().Quit()
	ui.PendingLoaded = true
	ui.Pending = backend.PendingResult{Count: 1, Range: []string{"2026-08-10", "2026-08-12"}, Groups: []backend.Group{
		{Date: "2026-08-10", Issue: "exampleorg/app#1", Commits: []backend.Commit{{Sha: "a", Repo: "exampleorg/app", Message: "one"}}},
	}}
	logwork.RenderPending(ui)
	tabs := manualKindPicker(t, ui.Win.Content())
	tabs.SetSelected("Worklog")
	tabs.SetSelected("Commits")
	arrived := false
	walk(ui.PendingBox, func(o fyne.CanvasObject) {
		if _, ok := o.(*shell.Reveal); ok {
			arrived = true
		}
	})
	if !arrived {
		t.Fatal("switching back to Commits should replay the bubbles' arrival")
	}
}

// A week drawn while its month is still being refreshed holds its arrival back,
// and plays it on the draw that comes when the fetch lands.
func TestArrivalWaitsForTheFetchToLand(t *testing.T) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	withProject(ui, "2026-08")
	ui.ReplayArrival("week")
	key := shell.StatusCacheKey("2026-08")
	first := func() fyne.CanvasObject {
		if len(ui.WeekBox.Objects) < 3 {
			return nil
		}
		return ui.WeekBox.Objects[len(ui.WeekBox.Objects)-1].(*fyne.Container).Objects[0]
	}
	ui.ProjLoading[key] = true
	logwork.DrawWeekStrip(ui)
	if _, ok := first().(*shell.Reveal); ok {
		t.Fatal("a week still being fetched should not arrive yet")
	}
	ui.ProjLoading[key] = false
	logwork.DrawWeekStrip(ui)
	if _, ok := first().(*shell.Reveal); !ok {
		t.Fatalf("the week should arrive once the fetch lands: %T", first())
	}
}

// Completed columns must not rebuild their meter on every remaining cascade frame.
func TestCompletedMeterShareRetainsSegments(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	ui := &shell.UI{}
	bar := ui.ProgressBarParts("strip/Mon", "day", []shell.MeterPart{{Key: "work", Weight: .5}}, 8).(*fyne.Container)
	fill := bar.Objects[1].(*fyne.Container)
	ui.MeterShare("strip/Mon", .5)
	ui.MeterShare("strip/Mon", 1)
	segment := fill.Objects[0]
	for i := 0; i < 30; i++ {
		ui.MeterShare("strip/Mon", 1)
	}
	if fill.Objects[0] != segment {
		t.Fatal("finished meter recreated its segment")
	}
	bar.Resize(fyne.NewSize(200, 8))
	if fill.Objects[0].Size().Width != 100 {
		t.Fatalf("final width = %v", fill.Objects[0].Size().Width)
	}
}

// Charts flush each animation frame from the last piece's callback, even
// while its delayed share is still zero.
type cascadeFrameDriver struct {
	fyne.Driver
	animation *fyne.Animation
}

func (d *cascadeFrameDriver) StartAnimation(a *fyne.Animation) { d.animation = a }
func (d *cascadeFrameDriver) StopAnimation(*fyne.Animation)    {}
func TestCascadeFlushesFramesBeforeLastBarStarts(t *testing.T) {
	base := test.NewApp()
	driver := &cascadeFrameDriver{Driver: base.Driver()}
	fyne.SetCurrentApp(&motionTestApp{App: base, driver: driver})
	defer func() { fyne.SetCurrentApp(base); base.Quit() }()
	var first, last float32
	flushes := 0
	(&shell.UI{}).Arrival("report", "period").Cascade([]time.Duration{0, 650 * time.Millisecond}, func(i int, share float32) {
		if i == 0 {
			first = share
		} else {
			last = share
			flushes++
		}
	})
	flushes = 0
	driver.animation.Tick(.1)
	before := first
	driver.animation.Tick(.2)
	if flushes != 2 || last != 0 || first <= before {
		t.Fatalf("frames=%d first=%v before=%v last=%v", flushes, first, before, last)
	}
	driver.animation.Tick(1)
	if first != 1 || last != 1 {
		t.Fatal("cascade did not finish")
	}
}
