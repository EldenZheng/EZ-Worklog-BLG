package shell

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
)

// WorkBar marks a line of a list as having work under way: the app's thin gold
// bar moves along the line's foot, in room the line already has, so nothing
// shifts as it comes and goes. Keep it while the list is drawn again, and the
// bar moves on from where it was.
type WorkBar struct {
	bar *LoadBar
	on  bool
}

// workBarHeight is how thick a WorkBar's bar is.
const workBarHeight = 3

// NewWorkBar is the mark of a line with no work under way.
func NewWorkBar() *WorkBar {
	w := &WorkBar{bar: NewLoadBar(workBarHeight)}
	w.bar.Hide()
	return w
}

// On says work is under way.
func (w *WorkBar) On() bool { return w.on }

// Set fades the bar in as work starts and out once it is done.
func (w *WorkBar) Set(on bool) {
	if on == w.on {
		return
	}
	w.on = on
	if on {
		w.bar.FadeIn()
	} else {
		w.bar.FadeOut()
	}
}

// Ink colours the bar, for a line filled with the bar's own gold.
func (w *WorkBar) Ink(ink color.Color) { w.bar.SetInk(ink) }

// Along lays the bar over line, in from its ends by inset and off its foot by
// lift.
func (w *WorkBar) Along(line fyne.CanvasObject, inset, lift float32) fyne.CanvasObject {
	return container.New(workFoot{inset, lift}, line, w.bar)
}

type workFoot struct{ inset, lift float32 }

func (l workFoot) MinSize(objects []fyne.CanvasObject) fyne.Size { return objects[0].MinSize() }

func (l workFoot) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	objects[0].Move(fyne.Position{})
	objects[0].Resize(size)
	objects[1].Move(fyne.NewPos(l.inset, size.Height-l.lift-workBarHeight))
	objects[1].Resize(fyne.NewSize(max(size.Width-2*l.inset, 0), workBarHeight))
}
