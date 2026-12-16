package tests

import (
	"fmt"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/logwork"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// Tiles must use the whole row. A fixed cell width leaves a strip of dead space
// on the right at every window size that is not an exact multiple of it, which
// is the thing this layout exists to remove.
func TestFlowGridFillsTheWidth(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	g := widgets.NewFlowGrid(logwork.BubbleMinWidth, logwork.BubbleMaxWidth, logwork.BubbleHeight)
	// 1000px fits two 340px tiles with 320 to spare; both should absorb it.
	cols, cellW := g.Columns(1000, 6)
	if cols != 2 {
		t.Fatalf("1000px should hold 2 tiles of %g, got %d", float32(logwork.BubbleMinWidth), cols)
	}
	used := cellW*float32(cols) + g.Gap()*float32(cols-1)
	if used < 1000-1 {
		t.Fatalf("tiles used %g of 1000px — the rest is dead space", used)
	}
	if cellW < logwork.BubbleMinWidth {
		t.Fatalf("cell %g is under the %d minimum", cellW, logwork.BubbleMinWidth)
	}

	// Narrow window: one per row, still full width.
	if cols, cellW := g.Columns(500, 6); cols != 1 || cellW < 499 {
		t.Fatalf("a narrow window should hold one full-width tile, got %d × %g", cols, cellW)
	}

	// Wide window: more per row, and the count follows the width rather than a
	// hard-coded density.
	if cols, _ := g.Columns(1800, 9); cols != 5 {
		t.Fatalf("1800px should hold 5 tiles, got %d", cols)
	}
}

// A lone tile shares nothing, so it would otherwise stretch across a maximised
// window with a line of text lost in the middle of it.
func TestFlowGridCapsLonelyTiles(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	g := widgets.NewFlowGrid(logwork.BubbleMinWidth, logwork.BubbleMaxWidth, logwork.BubbleHeight)
	cols, cellW := g.Columns(1800, 1)
	if cols != 1 {
		t.Fatalf("one tile needs one column, got %d", cols)
	}
	if cellW != logwork.BubbleMaxWidth {
		t.Fatalf("a lone tile should stop at %d, got %g", logwork.BubbleMaxWidth, cellW)
	}
	// Two tiles on a wide window split it rather than sitting at the minimum.
	if cols, cellW := g.Columns(1200, 2); cols != 2 || cellW < logwork.BubbleMinWidth {
		t.Fatalf("two tiles should share the row, got %d × %g", cols, cellW)
	}
}

// MinSize reports the height of every row, or the scroll above it clips the
// tiles that wrapped.
func TestFlowGridReportsEveryRow(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	g := widgets.NewFlowGrid(logwork.BubbleMinWidth, logwork.BubbleMaxWidth, logwork.BubbleHeight)
	var objs []fyne.CanvasObject
	for i := 0; i < 5; i++ {
		objs = append(objs, canvas.NewRectangle(nil))
	}
	g.Layout(objs, fyne.NewSize(1000, 400)) // 2 per row, so 3 rows
	if g.Rows != 3 {
		t.Fatalf("5 tiles at 2 per row is 3 rows, got %d", g.Rows)
	}
	want := logwork.BubbleHeight*3 + g.Gap()*2
	if got := g.MinSize(objs).Height; got != want {
		t.Fatalf("grid asks for %g of height, needs %g", got, want)
	}

	// Tiles are placed inside the width they were given, side by side, no
	// overlap: the second sits one cell plus one gap along.
	_, cellW := g.Columns(1000, 5)
	if p := objs[1].Position(); p.X != cellW+g.Gap() || p.Y != 0 {
		t.Fatalf("second tile sits at %v, want x=%g y=0", p, cellW+g.Gap())
	}
	if p := objs[2].Position(); p.X != 0 || p.Y != logwork.BubbleHeight+g.Gap() {
		t.Fatalf("third tile should start row two, sits at %v", p)
	}
	if w := objs[0].Size().Width; w != cellW {
		t.Fatalf("tile was sized %g, cell is %g", w, cellW)
	}
}

// An invisible child takes no cell — otherwise a hidden tile leaves a hole and
// the count that decides the row breaks is wrong.
func TestFlowGridSkipsHiddenTiles(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	g := widgets.NewFlowGrid(logwork.BubbleMinWidth, logwork.BubbleMaxWidth, logwork.BubbleHeight)
	objs := []fyne.CanvasObject{
		canvas.NewRectangle(nil), canvas.NewRectangle(nil), canvas.NewRectangle(nil),
	}
	objs[1].Hide()
	g.Layout(objs, fyne.NewSize(1000, 400))
	if g.Rows != 1 {
		t.Fatalf("two visible tiles fit one row, got %d", g.Rows)
	}
	if p := objs[2].Position(); p.Y != 0 {
		t.Fatalf("the visible tiles should share a row, third sits at %v", p)
	}
}

// The bottom child reaches the bottom edge, and a long top child is capped
// there rather than pushing it off — the remarks stay on screen whatever the
// commit list above them does.
func TestTopFillGivesTheRestToTheBottom(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	fields := canvas.NewRectangle(nil)
	fields.SetMinSize(fyne.NewSize(300, 120))
	rest := canvas.NewRectangle(nil)
	rest.SetMinSize(fyne.NewSize(300, 100))
	objs := []fyne.CanvasObject{fields, rest}

	l := widgets.NewTopFill(0.45, fields)
	size := fyne.NewSize(800, 600)
	l.Layout(objs, size)

	if h := fields.Size().Height; h != 120 {
		t.Fatalf("short fields should take only what they ask for, got %g", h)
	}
	if got := rest.Position().Y + rest.Size().Height; got != size.Height {
		t.Fatalf("the bottom child ends at %g, should reach %g", got, size.Height)
	}

	fields.SetMinSize(fyne.NewSize(300, 900)) // a group with a long commit list
	l.Layout(objs, size)
	if got, want := fields.Size().Height, size.Height*0.45; got != want {
		t.Fatalf("tall fields took %g, should stop at %g and scroll", got, want)
	}
	if h := rest.Size().Height; h < rest.MinSize().Height {
		t.Fatalf("the bottom child was squeezed to %g, under its %g minimum", h, rest.MinSize().Height)
	}
}

// Columns take their share of the row, not an equal slice, and they keep it as
// the window grows — that is the whole point over a GridWithColumns.
func TestRatioRowSharesByWeight(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	r := widgets.NewRatioRow(0.2, 0.6, 0.2)
	objs := []fyne.CanvasObject{
		canvas.NewRectangle(nil), canvas.NewRectangle(nil), canvas.NewRectangle(nil),
	}
	for _, w := range []float32{600, 1400} {
		r.Layout(objs, fyne.NewSize(w, 40))
		avail := w - theme.Padding()*2
		wide, narrow := objs[1].Size().Width, objs[0].Size().Width
		if got, want := wide, avail*0.6; got < want-0.5 || got > want+0.5 {
			t.Fatalf("at %gpx the middle column got %g, want %g", w, got, want)
		}
		if wide < narrow*2 {
			t.Fatalf("at %gpx the weighting was lost: %g vs %g", w, wide, narrow)
		}
		if objs[0].Position().X != 0 {
			t.Fatalf("first column should start at the left edge, got %v", objs[0].Position())
		}
		if x := objs[2].Position().X; x <= objs[1].Position().X {
			t.Fatalf("columns overlap: %g then %g", objs[1].Position().X, x)
		}
	}
}

// A hidden column hands its share to the rest instead of leaving a hole.
func TestRatioRowSkipsHiddenColumns(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	r := widgets.NewRatioRow(0.5, 0.5)
	objs := []fyne.CanvasObject{canvas.NewRectangle(nil), canvas.NewRectangle(nil)}
	objs[1].Hide()
	r.Layout(objs, fyne.NewSize(600, 40))
	if got := objs[0].Size().Width; got != 600 {
		t.Fatalf("the only visible column should take the row, got %g", got)
	}
}

// The row is wide enough only when its tightest column fits: a column owning a
// tenth of the width needs ten times its own minimum before it stops clipping.
func TestRatioRowMinSizeScalesTheTightestColumn(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	r := widgets.NewRatioRow(0.9, 0.1)
	small := canvas.NewRectangle(nil)
	small.SetMinSize(fyne.NewSize(50, 20))
	big := canvas.NewRectangle(nil)
	big.SetMinSize(fyne.NewSize(90, 30))
	objs := []fyne.CanvasObject{big, small}

	min := r.MinSize(objs)
	if want := float32(500) + theme.Padding(); min.Width < want-0.5 || min.Width > want+0.5 {
		t.Fatalf("row min width %g, want %g so the 10%% column fits", min.Width, want)
	}
	if min.Height != 30 {
		t.Fatalf("row must be as tall as its tallest cell, got %g", min.Height)
	}
}

// fyne sizes a Select from its placeholder, so "(Select one)" left "Worklog
// sub-issue" running out under the arrow. The wrapper must be wide enough for
// the longest option, whatever is currently picked.
func TestWideSelectFitsItsLongestOption(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	opts := []string{"Worklog sub-issue", "The issue itself"}
	sel := widget.NewSelect(opts, nil)
	sel.SetSelected(opts[1]) // the short one — the box must still fit the long one
	wrapped := shell.WideSelect(sel)

	longest := float32(0)
	for _, o := range opts {
		if w := fyne.MeasureText(o, theme.TextSize(), fyne.TextStyle{}).Width; w > longest {
			longest = w
		}
	}
	got := wrapped.MinSize().Width
	if got < longest+theme.IconInlineSize() {
		t.Fatalf("dropdown asks for %g, needs %g for %q plus the arrow",
			got, longest+theme.IconInlineSize(), opts[0])
	}
	if got <= sel.MinSize().Width {
		t.Fatalf("wrapper %g is no wider than the placeholder-sized select %g",
			got, sel.MinSize().Width)
	}
}

// A legacy entry, or one whose commits merged before they could name the
// Worklog, says so in a tag beside its minutes.
func TestSavedTileTagsLegacyAndMergedEntries(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	base := backend.Row{"date": "2026-11-24", "type": backend.KindCommit, "issue": "o/r#5", "mode": "subissue",
		"refs": "o/r@abc1234", "minutes": "30", "pushed_at": "2026-11-24T10:00:00",
		"issue_url": "https://github.com/o/r/issues/6001"}
	legacy := backend.Row{"legacy": "1"}
	merged := backend.Row{"ref_state": backend.RefIncomplete,
		"ref_note": "Commit abc1234 is in pull request #7, already merged, so it cannot be changed."}
	// Earlier versions locked a whole branch by its name; such an entry is not
	// called merged on that alone.
	byName := backend.Row{"ref_state": backend.RefIncomplete,
		"ref_note": "feat's pull request is already merged, so its commits cannot be changed."}
	// A draft whose commits GitHub reports merged is tagged before its push.
	mergedDraft := backend.Row{"merged_refs": "o/r@abc1234", "pushed_at": "", "issue_url": ""}
	for _, c := range []struct {
		extra      backend.Row
		want, gone string
	}{{legacy, "Legacy", "Already merged"}, {merged, "Already merged", "Legacy"}, {mergedDraft, "Already merged", "Legacy"}, {byName, "", "Already merged"}, {backend.Row{}, "", "Legacy"}} {
		row := backend.Row{}
		for k, v := range base {
			row[k] = v
		}
		for k, v := range c.extra {
			row[k] = v
		}
		for _, card := range []fyne.CanvasObject{logwork.RowTile(ui, row, func() {}), logwork.DayRowCard(ui, row, func() {})} {
			got := labels(card)
			if c.want != "" && !contains(got, c.want) {
				t.Errorf("card for %v should carry %q: %v", c.extra, c.want, got)
			}
			if contains(got, c.gone) || (c.want == "Already merged" && contains(got, "Add refs")) {
				t.Errorf("card for %v has the wrong tag or a pointless Add refs: %v", c.extra, got)
			}
		}
	}
}

// Saved locally tiles all stand one height and nothing in them spills: a long
// title stays on one line, cut with an ellipsis.
func TestSavedTilesShareOneHeightWithoutOverflow(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	long := strings.Repeat("A very long issue title that keeps going ", 6)
	ui.IssueInfo = map[string]backend.IssueInfo{"o/r#5": {Title: long}}
	var commits []string
	for i := 0; i < 4; i++ {
		commits = append(commits, fmt.Sprintf("o/r@%07d", i+1000000))
	}
	busy := backend.Row{"date": "2026-11-24", "type": backend.KindCommit, "issue": "o/r#5", "mode": "subissue",
		"refs": strings.Join(commits, ","), "minutes": "30", "pushed_at": "2026-11-24T10:00:00", "legacy": "1",
		"issue_url": "https://github.com/o/r/issues/6001"}
	plain := backend.Row{"date": "2026-11-24", "type": backend.KindCommit, "issue": "o/r#6", "minutes": "15"}
	a, b := logwork.RowTile(ui, busy, func() {}), logwork.RowTile(ui, plain, func() {})
	ui.Win.SetContent(container.New(widgets.NewFlowGrid(logwork.BubbleMinWidth, logwork.BubbleMaxWidth, 176), a, b))
	ui.Win.Resize(fyne.NewSize(2*logwork.BubbleMinWidth+40, 600))
	if a.Size().Height != b.Size().Height {
		t.Fatalf("tiles should share one height: %v vs %v", a.Size(), b.Size())
	}
	if a.MinSize().Height > a.Size().Height {
		t.Fatalf("the busy tile needs %v but got %v: its content would spill", a.MinSize(), a.Size())
	}
	walk(a, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok && l.TextStyle.Bold && l.Truncation != fyne.TextTruncateEllipsis {
			t.Errorf("title should stay on one line: %q", l.Text)
		}
	})
}
