package shell

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

// A column of ticks shares one hover: it lights the tick under the pointer,
// holds on the last one across the gap to the next, and lets go outside
// the column.
func TestHoverTrackHoldsAcrossGaps(t *testing.T) {
	a := test.NewApp()
	t.Cleanup(a.Quit)
	track := NewHoverTrack()
	first := track.Tick(widget.NewCheck("First", nil))
	second := track.Tick(widget.NewCheck("Second", nil))
	column := container.New(layout.NewCustomPaddedVBoxLayout(20), first, second)
	label := widget.NewLabel("Not a member, well to the right")
	w := test.NewWindow(container.NewHBox(track.Layer(column), label))
	t.Cleanup(w.Close)
	w.Resize(fyne.NewSize(600, 200))

	pos, ok := track.place(second)
	if !ok || pos.Y <= first.Size().Height {
		t.Fatalf("second tick placed at %v, %v; want below the first", pos, ok)
	}
	track.Over(first, true)
	track.Over(first, false)
	gap := fyne.NewPos(2, first.Size().Height+10)
	track.MouseMoved(&desktop.MouseEvent{PointEvent: fyne.PointEvent{Position: gap}})
	if track.current != first {
		t.Fatal("in the gap between ticks the last one should stay lit")
	}
	track.Over(first, false)
	track.Over(second, true)
	if track.current != second || track.last != second {
		t.Fatal("the pointer on the second tick should light it")
	}
	outside := fyne.NewPos(2, column.Size().Height+50)
	track.MouseMoved(&desktop.MouseEvent{PointEvent: fyne.PointEvent{Position: outside}})
	if track.current != nil {
		t.Fatal("outside the column the hover should let go")
	}
	column.Objects = []fyne.CanvasObject{first}
	column.Refresh()
	track.Over(second, true)
	if track.current != nil {
		t.Fatal("a tick taken off the page should not light")
	}
}

// A toolbar's tools show tooltips. A tooltip is an overlay, and Fyne sends
// every hover to the top overlay while one is up: the tool hears MouseOut as
// its tooltip rises, and the next tool never hears MouseIn. The hover stays
// on the tool and, as the pointer leaves it, slides to the tool it went to.
func TestHoverTrackSlidesPastTooltips(t *testing.T) {
	a := test.NewApp()
	t.Cleanup(a.Quit)
	track := NewHoverTrack()
	tool := func(name string) *TipCaption {
		c := NewTipCaption(widget.NewLabel(name), name, func() {})
		track.Member(c)
		return c
	}
	bold, italic := tool("Bold"), tool("Italic")
	row := container.New(layout.NewCustomPaddedHBoxLayout(12), bold, italic)
	w := test.NewWindow(container.NewVBox(track.Layer(row), widget.NewLabel("Below the toolbar")))
	t.Cleanup(w.Close)
	w.Resize(fyne.NewSize(400, 200))

	bold.MouseIn(&desktop.MouseEvent{})
	tip := bold.state.tip
	if track.current != bold || tip == nil {
		t.Fatal("the pointer on a tool should light it and raise its tooltip")
	}
	bold.MouseOut()
	if track.current != bold {
		t.Fatal("the tool's own tooltip taking the pointer should not put its hover out")
	}
	at := func(o fyne.CanvasObject, dx, dy float32) *desktop.MouseEvent {
		p := a.Driver().AbsolutePositionForObject(o).Add(fyne.NewPos(dx, dy))
		return &desktop.MouseEvent{PointEvent: fyne.PointEvent{AbsolutePosition: p}}
	}
	tip.MouseMoved(at(bold, 2, 2))
	if bold.state.tip == nil {
		t.Fatal("the tooltip should stay up while the pointer is on its tool")
	}
	tip.MouseMoved(at(italic, 2, 2))
	if bold.state.tip != nil || track.current != italic {
		t.Fatal("leaving for the next tool should take the tooltip down and slide the hover on")
	}
	italic.MouseIn(&desktop.MouseEvent{})
	tip = italic.state.tip
	italic.MouseOut()
	tip.MouseMoved(at(italic, -6, 2))
	if italic.state.tip != nil || track.current != italic {
		t.Fatal("in the gap between tools the last one should stay lit")
	}
	italic.MouseIn(&desktop.MouseEvent{})
	tip = italic.state.tip
	italic.MouseOut()
	tip.MouseMoved(at(italic, 2, italic.Size().Height+40))
	if track.current != nil {
		t.Fatal("leaving the toolbar should let the hover go")
	}
	tip.MouseOut()
	italic.MouseIn(&desktop.MouseEvent{})
	tip = italic.state.tip
	italic.MouseOut()
	tip.MouseOut()
	if italic.state.tip != nil || track.current != nil {
		t.Fatal("the pointer leaving the window should take down the tooltip and the hover")
	}
}
