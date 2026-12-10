package shell

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

// trackingCanvas is a canvas that knows the control behind the click and
// where it shows, as the app's Fyne does (tools/patchfyne).
type trackingCanvas struct {
	fyne.Canvas
	control fyne.CanvasObject
	tapPos  fyne.Position
	size    fyne.Size
	// at is where the control shows now; showing is false once it is gone.
	at      fyne.Position
	showing bool
}

func (c *trackingCanvas) WorklogPopupOrigin() (fyne.Position, fyne.Size) { return c.tapPos, c.size }
func (c *trackingCanvas) WorklogPopupOriginObject() fyne.CanvasObject    { return c.control }
func (c *trackingCanvas) WorklogShowing(o fyne.CanvasObject) (fyne.Position, fyne.Size, bool) {
	return c.at, c.size, c.showing && o == c.control
}

// A popup shrinks back into the control that opened it, where that control
// shows when it closes. When the control is gone (a Save that closed its own
// form, a row the save rebuilt), it shrinks to its own centre instead of an
// empty spot; one opened by a control already gone grows from its centre.
func TestPopupsCloseIntoTheirControlOrTheirCentre(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	w.Resize(fyne.NewSize(900, 700))
	popup := widget.NewPopUp(widget.NewLabel("Saved"), w.Canvas())
	popup.Resize(fyne.NewSize(300, 200))
	popup.Move(fyne.NewPos(300, 250))
	end := popupBounds{popup.Position(), popup.Size()}
	save := widget.NewButton("Save", nil)
	c := &trackingCanvas{Canvas: w.Canvas(), control: save, tapPos: fyne.NewPos(40, 30), size: fyne.NewSize(80, 36),
		at: fyne.NewPos(40, 30), showing: true}

	origin, control, fromControl := openingOrigin(c, end)
	if !fromControl || control != save || origin != (popupBounds{c.tapPos, c.size}) {
		t.Fatalf("a popup should grow from the control clicked: %+v %v %v", origin, control, fromControl)
	}
	o := &popupOpening{popup: popup, origin: origin, control: control, fromControl: fromControl}
	c.at = fyne.NewPos(500, 600)
	o.rehome(c, end)
	if o.origin != (popupBounds{c.at, c.size}) || !o.fromControl {
		t.Fatalf("closing should head for the control where it shows now, got %+v", o.origin)
	}
	c.showing = false
	o.rehome(c, end)
	if o.fromControl || o.origin != centreDot(end) || startScale(o.origin, end, o.fromControl) != popupNoticeStart {
		t.Fatalf("with its control gone the popup should shrink about its centre, got %+v", o.origin)
	}
	if origin, control, fromControl := openingOrigin(c, end); fromControl || control != nil || origin != centreDot(end) {
		t.Fatal("a popup opened by a control already gone should grow from its centre")
	}
}
