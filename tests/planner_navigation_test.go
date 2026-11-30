package tests

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/kanban"
	"worklog/internal/menus/sprintcalendar"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

func TestSprintWeekExpandsScaleButMonthKeepsNaturalHeight(t *testing.T) {
	ui, w, c := plannerFixture(t)
	k := ui.Kanban
	k.Plan.Tasks[c.Key] = backend.SprintTask{Blocks: []backend.PlanBlock{{Date: k.Week, Start: 540, Minutes: 120}}}
	w.Resize(fyne.NewSize(1500, 1250))
	kanban.Draw(k)
	w.Content().Refresh()
	var face *shell.PlannerDragCard
	walkCanvas(k.CalendarBody, func(o fyne.CanvasObject) {
		if card, ok := o.(*shell.PlannerDragCard); ok && card.Index == 0 {
			face = card
		}
	})
	l := face.Content.(*fyne.Container).Layout.(*sprintcalendar.PlannerDurationLayout)
	if l.Pixels() <= sprintcalendar.PlannerPixelsPerMinute {
		t.Fatal("week did not expand into spare height")
	}
	if math.Abs(float64(face.Size().Height-120*l.Pixels())) > 0.1 {
		t.Fatal("expanded bubble does not follow ruler")
	}
	// The week sits inside the top inset that keeps day frames off the clip.
	week := shell.PlannerScroll(k.CalendarClip).Content.(*fyne.Container).Objects[0].(*fyne.Container)
	ruler := week.Objects[0].(*sprintcalendar.DurationRuler)
	if ruler.Scale.Pixels() != l.Pixels() {
		t.Fatal("ruler and bubble scales differ")
	}
	end := sprintcalendar.PlannerDayHeaderHeight + 480*l.Pixels() + 8
	if math.Abs(float64(end-week.Size().Height)) > 1 {
		t.Fatal("week's minute grid does not fill the available height", end, week.Size().Height)
	}
	w.Resize(fyne.NewSize(1500, 900))
	w.Content().Refresh()
	if l.Pixels() < sprintcalendar.PlannerPixelsPerMinute {
		t.Fatal("week shrank below readable scale")
	}
	k.CalendarMode = "Month"
	kanban.Draw(k)
	walkCanvas(k.CalendarBody, func(o fyne.CanvasObject) {
		if r, ok := o.(*sprintcalendar.DurationRuler); ok && r.Scale.Pixels() != sprintcalendar.PlannerPixelsPerMinute {
			t.Fatal("month rows expanded their scale")
		}
	})
}

func TestSprintMonthScrollBoostAndOffsetsSurviveRedrawAndViewSwitch(t *testing.T) {
	ui, w, c := plannerFixture(t)
	k := ui.Kanban
	for i := 0; i < 20; i++ {
		k.Plan.Boards[0].Items = append(k.Plan.Boards[0].Items, backend.SprintItem{ID: fmt.Sprint(i), Title: "More planning", SprintID: c.Sprint.ID})
	}
	k.CalendarMode = "Month"
	kanban.Draw(k)
	w.Content().Refresh()
	scroll := shell.PlannerScroll(k.CalendarClip)
	at := fyne.CurrentApp().Driver().AbsolutePositionForObject(k.CalendarClip).Add(fyne.NewPos(100, 200))
	test.Scroll(w.Canvas(), at, 0, -20)
	if scroll.Offset.Y != 120 {
		t.Fatal("month wheel movement was not boosted", scroll.Offset.Y)
	}
	scroll.ScrollToOffset(fyne.NewPos(0, 1000))
	shell.PlannerScroll(k.CalendarIssueClip).ScrollToOffset(fyne.NewPos(0, 400))
	kanban.Draw(k)
	if shell.ScrollOffset(k.CalendarClip).Y != 1000 || shell.ScrollOffset(k.CalendarIssueClip).Y != 400 {
		t.Fatal("redraw reset calendar or issues sidebar")
	}
	k.CalendarMode = "Week"
	kanban.Draw(k)
	k.CalendarMode = "Month"
	kanban.Draw(k)
	if shell.ScrollOffset(k.CalendarClip).Y != 1000 {
		t.Fatal("switching views lost the month position")
	}
	if _, ok := k.CalendarClip.(*shell.PlannerFastScroll); !ok {
		t.Fatal("month did not use fast scroll")
	}
}

func TestSprintKanbanSidebarClickPreservesItsScroll(t *testing.T) {
	ui, w, c := plannerFixture(t)
	k := ui.Kanban
	b := &k.Plan.Boards[0]
	for i := 1; i < 18; i++ {
		s := backend.SprintIteration{ID: fmt.Sprint(i), Title: fmt.Sprintf("Sprint %d", i), StartDate: backend.AddDays(c.Sprint.StartDate, i*14), Duration: 14}
		b.Fields[0].Configuration.Iterations = append(b.Fields[0].Configuration.Iterations, s)
		b.Items = append(b.Items, backend.SprintItem{ID: fmt.Sprint(i), Title: "Issue", SprintID: s.ID})
	}
	w.SetContent(k.Root)
	// Every sprint listed, not only the first few, so the list is long enough
	// to scroll.
	k.SprintsShowAll = true
	kanban.Draw(k)
	w.Content().Refresh()
	shell.PlannerScroll(k.SideClip).ScrollToOffset(fyne.NewPos(0, 800))
	var row *shell.Tappable
	walkCanvas(shell.PlannerScroll(k.SideClip).Content, func(o fyne.CanvasObject) {
		if t, ok := o.(*shell.Tappable); ok {
			row = t
		}
	})
	if row == nil {
		t.Fatal("sprint rows missing")
	}
	test.Tap(row)
	if shell.ScrollOffset(k.SideClip).Y != 800 || k.Filter != "sprint" {
		t.Fatal("selecting a lower sprint reset sidebar", shell.ScrollOffset(k.SideClip), k.Filter)
	}
}

func TestSprintDayHoverClearAndFullBackgroundKeepOtherDays(t *testing.T) {
	ui, w, c := plannerFixture(t)
	k := ui.Kanban
	day := k.Week
	k.Plan.Tasks[c.Key] = backend.SprintTask{Notes: "keep", Blocks: []backend.PlanBlock{{Date: day, Start: 540, Minutes: 480}, {Date: backend.AddDays(day, 1), Start: 540, Minutes: 30}}}
	kanban.Draw(k)
	w.Content().Refresh()
	var target *shell.PlannerDateTarget
	for _, d := range k.Dates {
		if d.Date == day {
			target = d
		}
	}
	if target == nil || target.Base != shell.DayFill(0, 480) {
		t.Fatal("full day lacks green fill")
	}
	hover := target.Object.(*shell.PlannerDayHover)
	if hover.Clear.Visible() {
		t.Fatal("day Clear should start hidden")
	}
	origin := fyne.CurrentApp().Driver().AbsolutePositionForObject(hover)
	// A block below the header has its own Delete: the day's stays away.
	test.MoveMouse(w.Canvas(), origin.Add(fyne.NewPos(25, sprintcalendar.PlannerDayHeaderHeight+20)))
	if hover.Clear.Visible() {
		t.Fatal("hovering a block revealed the day's Delete")
	}
	// The header, down to its progress bar, brings it in.
	test.MoveMouse(w.Canvas(), origin.Add(fyne.NewPos(25, 60)))
	if !hover.Clear.Visible() {
		t.Fatal("hovering the day's header did not reveal Delete")
	}
	buttonPos := fyne.CurrentApp().Driver().AbsolutePositionForObject(hover.Clear).Add(fyne.NewPos(13, 13))
	test.MoveMouse(w.Canvas(), buttonPos)
	if !hover.Clear.Visible() {
		t.Fatal("Clear vanished while moving onto it")
	}
	if dir := os.Getenv("WORKLOG_PLANNER_SCREENSHOTS"); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		captureSprintPNG(t, w, filepath.Join(dir, "planner-full-day-hover.png"))
	}
	test.Tap(hover.Clear)
	if len(k.Plan.Tasks[c.Key].Blocks) != 2 {
		t.Fatal("day Clear bypassed confirmation")
	}
	var confirm *widget.Button
	walkPopup(w.Canvas().Overlays().Top(), func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == "Delete" {
			confirm = b
		}
	})
	if confirm == nil {
		t.Fatal("day Delete confirmation missing")
	}
	test.Tap(confirm)
	p, err := ui.Store.LoadSprintPlan()
	if err != nil || len(p.Tasks[c.Key].Blocks) != 1 || p.Tasks[c.Key].Blocks[0].Date != backend.AddDays(day, 1) || p.Tasks[c.Key].Notes != "keep" {
		t.Fatal("day clear affected other dates or metadata", err)
	}
}

// The sidebar lists the current sprint and the next six (or as many as
// Settings says); the rest wait, folded, behind Show More, which turns into
// Show Less once they are out.
func TestSprintSidebarFoldsSprintsPastTheNextFew(t *testing.T) {
	ui, w, c := plannerFixture(t)
	k := ui.Kanban
	b := &k.Plan.Boards[0]
	for i := 1; i < 18; i++ {
		s := backend.SprintIteration{ID: fmt.Sprint(i), Title: fmt.Sprintf("Sprint %d", i), StartDate: backend.AddDays(c.Sprint.StartDate, i*14), Duration: 14}
		b.Fields[0].Configuration.Iterations = append(b.Fields[0].Configuration.Iterations, s)
		b.Items = append(b.Items, backend.SprintItem{ID: fmt.Sprint(i), Title: "Issue", SprintID: s.ID})
	}
	w.SetContent(k.Root)
	var fold *shell.Fold
	var more *shell.HoverTag
	// folded counts the sprints behind Show More.
	folded := func() int {
		kanban.Draw(k)
		fold, more = nil, nil
		walkCanvas(shell.PlannerScroll(k.SideClip).Content, func(o fyne.CanvasObject) {
			if f, ok := o.(*shell.Fold); ok && fold == nil {
				fold = f
			}
			if b, ok := o.(*shell.HoverTag); ok && strings.HasPrefix(b.Text, "Show") {
				more = b
			}
		})
		if fold == nil || more == nil {
			t.Fatal("sprints past the next few should sit in a fold behind Show More")
		}
		n := 0
		everything(fold.Content, func(o fyne.CanvasObject) {
			if l, ok := o.(*widget.Label); ok && strings.HasPrefix(l.Text, "Sprint ") {
				n++
			}
		})
		return n
	}
	// 17 sprints after the current one: 6 listed, 11 folded.
	if n := folded(); n != 11 {
		t.Fatalf("the next 6 sprints should be listed and 11 folded, got %d folded", n)
	}
	ui.Cfg.KanbanNextSprints = 3
	if n := folded(); n != 14 {
		t.Fatalf("Settings' 3 next sprints should leave 14 folded, got %d", n)
	}
	if fold.Visible() || more.Text != "Show More…" {
		t.Fatalf("the extra sprints should start folded, got visible=%v %q", fold.Visible(), more.Text)
	}
	test.Tap(more)
	if !fold.Visible() || more.Text != "Show Less" || !k.SprintsShowAll {
		t.Fatalf("Show More should open the fold and become Show Less, got visible=%v %q", fold.Visible(), more.Text)
	}
}
