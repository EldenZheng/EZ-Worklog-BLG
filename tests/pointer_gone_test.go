package tests

import (
	"bytes"
	"image"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// leaveWindow takes the pointer off the window, as the patched Fyne tells it
// (_fynepatch/internal/driver/glfw/worklog_pointer.go).
func leaveWindow(c fyne.Canvas) {
	test.MoveMouse(c, fyne.NewPos(-100, -100))
	if tip, ok := c.Overlays().Top().(interface{ PointerGone() }); ok {
		tip.PointerGone()
	}
}

// painted is the part of the window that looks different in the two pictures.
func painted(before, after image.Image) image.Rectangle {
	a, b := before.(*image.NRGBA), after.(*image.NRGBA)
	if a.Rect != b.Rect {
		return a.Rect.Union(b.Rect)
	}
	var diff image.Rectangle
	for y := a.Rect.Min.Y; y < a.Rect.Max.Y; y++ {
		from, to := a.PixOffset(a.Rect.Min.X, y), a.PixOffset(a.Rect.Max.X, y)
		if bytes.Equal(a.Pix[from:to], b.Pix[from:to]) {
			continue
		}
		for x := a.Rect.Min.X; x < a.Rect.Max.X; x++ {
			if a.NRGBAAt(x, y) != b.NRGBAAt(x, y) {
				diff = diff.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return diff
}

// staysDark puts the pointer on each thing the window shows that has a hover,
// takes it off the window from there, and says so if anything stays lit or up.
// It returns how many it was put on.
func staysDark(t *testing.T, w fyne.Window, page string) int {
	t.Helper()
	c := w.Canvas()
	root, up := c.Overlays().Top(), len(c.Overlays().List())
	if root == nil {
		root = c.Content()
	}
	var spots []fyne.Position
	walkRendered(root, func(o fyne.CanvasObject) {
		if _, ok := o.(desktop.Hoverable); !ok || !o.Visible() {
			return
		}
		at, size := fyne.CurrentApp().Driver().AbsolutePositionForObject(o), o.Size()
		at = at.AddXY(size.Width/2, size.Height/2)
		if at.X >= 0 && at.Y >= 0 && at.X < c.Size().Width-1 && at.Y < c.Size().Height {
			spots = append(spots, at)
		}
	})
	before := c.Capture()
	for _, at := range spots {
		test.MoveMouse(c, at)
		test.MoveMouse(c, at.AddXY(1, 0)) // a tooltip that came up has the pointer now
		leaveWindow(c)
		if n := len(c.Overlays().List()); n != up {
			t.Fatalf("%s: a tooltip stays up, the pointer gone from %v", page, at)
		}
	}
	if lit := painted(before, c.Capture()); !lit.Empty() {
		t.Errorf("%s: something in %v stays lit with the pointer gone", page, lit)
	}
	return len(spots)
}

// Whatever the pointer was on, each page looks as it did before once it has left
// the window.
func TestNothingStaysLitAsThePointerLeavesTheWindow(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	for _, page := range []string{shell.LogWorkTabName, shell.LogListTabName, shell.CommitListTabName, shell.MeetingTabName,
		shell.StatusTabName, shell.ReportTabName, shell.KanbanTabName, shell.PlannerTabName, shell.ProjectsTabName,
		shell.NotificationsTabName, shell.SettingsTabName, shell.SessionsTabName} {
		ui.Tabs.SelectName(page)
		if page == shell.SessionsTabName {
			openChat(t, ui, "Fix the sales total")
		}
		if n := staysDark(t, ui.Win, page); n < 10 {
			t.Errorf("%s: only %d things have a hover", page, n)
		}
	}
}

// A tooltip or preview closes as the pointer leaves the window, and what raised
// it goes dark, whether or not the pointer had got as far as the tooltip.
func TestTooltipsCloseAsThePointerLeavesTheWindow(t *testing.T) {
	a := test.NewApp()
	t.Cleanup(a.Quit)
	a.Settings().SetTheme(shell.GoldTheme{Theme: theme.DefaultTheme()})
	w := a.NewWindow("t")
	inside := widget.NewHyperlink("abc1234 Take the discount once", nil)
	preview := shell.NewHoverLinkWithTip("Multiple Hash", func() fyne.CanvasObject { return inside }, func() {})
	title := shell.IssueSummaryCard(backend.Config{}, "org/repo#1", "The whole title of the issue", "120m")
	track := shell.NewHoverTrack()
	tool := shell.NewTipCaption(widget.NewLabel("Bold"), "Bold", nil)
	track.Member(tool)
	w.SetContent(container.NewVBox(preview, title, track.Layer(container.NewHBox(tool))))
	w.Resize(fyne.NewSize(600, 400))

	c := w.Canvas()
	dark := c.Capture()
	middle := func(o fyne.CanvasObject) fyne.Position {
		return a.Driver().AbsolutePositionForObject(o).AddXY(min(o.Size().Width/2, 40), min(o.Size().Height/2, 12))
	}
	for name, o := range map[string]fyne.CanvasObject{"a preview": preview, "an issue's title": title, "a tool": tool} {
		for moves := 1; moves <= 3; moves++ {
			for range min(moves, 2) {
				test.MoveMouse(c, middle(o))
			}
			if c.Overlays().Top() == nil {
				t.Fatalf("%s has no tooltip", name)
			}
			if moves == 3 && o == fyne.CanvasObject(preview) {
				test.MoveMouse(c, middle(inside)) // the preview gives a link in it the pointer
			}
			leaveWindow(c)
			if c.Overlays().Top() != nil {
				t.Errorf("%s: the tooltip is still up after %d moves", name, moves)
				shell.DismissSummaryTooltip()
			}
			if lit := painted(dark, c.Capture()); !lit.Empty() {
				t.Errorf("%s: still lit in %v after %d moves", name, lit, moves)
			}
		}
	}
}
