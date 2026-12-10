package shell

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

// A popup has one outline, its gold edge. The shared frame of confirmations,
// long notices and editors once drew a muted one of its own at the same
// place: while the popup grew, it showed inside the edge the motion draws,
// and the two merged with a jerk as the popup landed.
func TestFramedPopupHasOneOutline(t *testing.T) {
	a := test.NewApp()
	t.Cleanup(a.Quit)
	w := test.NewWindow(nil)
	t.Cleanup(w.Close)
	FitScreen(w, widget.NewLabel("page"))
	w.Resize(fyne.NewSize(900, 700))
	ui := &UI{Win: w}
	popup := ui.ShowConfirmation("Delete entry?", widget.NewLabel("This removes the entry."),
		DialogButtons(widget.NewButton("Cancel", nil), widget.NewButton("Delete", nil)))
	if _, edge := popupCard(popup); edge == nil || edge.StrokeWidth <= 0 {
		t.Fatal("the popup should carry its gold edge")
	}
	full := popup.Content.Size()
	var visit func(fyne.CanvasObject)
	visit = func(o fyne.CanvasObject) {
		switch v := o.(type) {
		case *canvas.Rectangle:
			if v.StrokeWidth > 0 && v.Size() == full {
				t.Errorf("the popup's content draws an outline of its own at the popup's edge: %v", v.StrokeColor)
			}
		case *fyne.Container:
			for _, c := range v.Objects {
				visit(c)
			}
		case *container.ThemeOverride:
			visit(v.Content)
		}
	}
	visit(popup.Content)
}
