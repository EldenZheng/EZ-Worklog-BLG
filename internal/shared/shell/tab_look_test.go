package shell

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

func partsOf(o fyne.CanvasObject) []fyne.CanvasObject {
	switch x := o.(type) {
	case *fyne.Container:
		return x.Objects
	case fyne.Widget:
		return test.WidgetRenderer(x).Objects()
	}
	return nil
}

func smallest(o fyne.CanvasObject, into map[fyne.CanvasObject]fyne.Size) {
	into[o] = o.MinSize()
	for _, part := range partsOf(o) {
		smallest(part, into)
	}
}

// settle does what the window does before it draws a frame, and the test
// driver does not: it lays out again whatever holds something that needs
// another size than it did before, from the inside out.
func settle(o fyne.CanvasObject, before map[fyne.CanvasObject]fyne.Size) {
	changed := false
	for _, part := range partsOf(o) {
		if part.Visible() {
			settle(part, before)
			changed = changed || part.MinSize() != before[part]
		}
	}
	if !changed {
		return
	}
	switch x := o.(type) {
	case *fyne.Container:
		x.Layout.Layout(x.Objects, x.Size())
	case fyne.Widget:
		test.WidgetRenderer(x).Layout(x.Size())
	}
}

// Close and rebuild changes its words as it works, which moves the tabs in the
// middle of the bar: their gold pills go with them, so their names stay in the
// middle of them.
func TestTabPillsFollowTheirTabs(t *testing.T) {
	test.NewTempApp(t).Settings().SetTheme(GoldTheme{Theme: theme.DefaultTheme()})
	tabs := NewPillTabs(
		container.NewTabItem(LogWorkTabName, widget.NewLabel("")),
		container.NewTabItem(SessionsTabName, widget.NewLabel("")),
		container.NewTabItem(EnhancementTabName, widget.NewLabel("")),
		container.NewTabItem(KanbanTabName, widget.NewLabel("")))
	b := NewBusyConfirmButton("Close and rebuild")
	tabs.SetBeside(b.View)
	w := test.NewTempWindow(t, tabs)
	w.Resize(fyne.NewSize(1600, 300))
	tabs.ShowBeside(true)
	if anim := tabs.beside.slide; anim != nil {
		anim.Tick(1)
	}

	at := fyne.CurrentApp().Driver().AbsolutePositionForObject
	where := func() float32 { return at(tabs.Views[1]).X }
	check := func(when string) {
		t.Helper()
		for i, l := range tabs.looks {
			if got, want := l.at.Add(at(tabs.back)), at(tabs.Views[i]); got != want || l.size != tabs.Views[i].Size() {
				t.Errorf("%s, the pill of %s is at %v, its tab at %v", when, tabs.Items[i].Text, got, want)
			}
		}
	}
	say := func(on bool, words string) {
		before := map[fyne.CanvasObject]fyne.Size{}
		smallest(tabs, before)
		b.Busy(on, words)
		settle(tabs, before)
	}
	check("at rest")
	rest := where()

	say(true, "Rebuilding…")
	check("rebuilding")
	if where() != rest {
		t.Errorf("the press moved the tab from %v to %v", rest, where())
	}
	say(true, "Rebuilds when chats finish")
	check("waiting for the chats")
	if where() == rest {
		t.Error("the longer words left the tabs where they were, which tests nothing")
	}
	say(false, "")
	check("put back")
	if where() != rest {
		t.Errorf("put back, the tab is at %v, not %v", where(), rest)
	}

	// Sliding away and out again, with its bar running, on every frame.
	holdMotion(t)
	for _, show := range []bool{false, true} {
		b.Busy(show, "Rebuilding…")
		tabs.ShowBeside(show)
		for _, share := range []float32{0.1, 0.4, 0.7, 1} {
			was := where()
			tabs.beside.slide.Tick(share)
			check("sliding")
			if where() == was {
				t.Errorf("sliding, the tab stands still at %v", was)
			}
		}
	}
}
