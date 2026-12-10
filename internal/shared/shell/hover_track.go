package shell

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/widgets"
)

// HoverTrack is the filters' travelling gold hover for controls that are not
// Tappables: a toolbar's buttons, a column of ticks. One pill slides from
// control to control as the pointer runs along them, and holds on the last
// one across the gaps between them, as the Kanban sidebar's does. Wrap the
// area that holds them with Layer, add each with Member, and call Over from
// its MouseIn and MouseOut.
type HoverTrack struct {
	widget.BaseWidget
	pill          *widgets.HoverPill
	content       fyne.CanvasObject
	members       []fyne.CanvasObject
	current, last fyne.CanvasObject
}

func NewHoverTrack() *HoverTrack {
	t := &HoverTrack{pill: widgets.NewHoverPill()}
	t.ExtendBaseWidget(t)
	return t
}

// Member adds o to the controls the pill runs between. A TipCaption member
// lights itself, and hands the pointer back when its tooltip had it.
func (t *HoverTrack) Member(o fyne.CanvasObject) {
	if c, ok := o.(*TipCaption); ok {
		c.track = t
	}
	t.members = append(t.members, o)
}

// Layer draws the pill behind content, which holds the members, and catches
// the pointer in the gaps between them.
func (t *HoverTrack) Layer(content fyne.CanvasObject) *fyne.Container {
	t.content = content
	return container.New(hoverTrackLayout{t}, t, content)
}

// Tick is check with the Kanban filter's drawn tick, its hover this track's.
func (t *HoverTrack) Tick(check *widget.Check) fyne.CanvasObject {
	choice := widgets.AnimatedTickChoice(check)
	view := container.NewThemeOverride(choice, RadioTheme{Theme: theme.Current()})
	if f, ok := choice.(*widgets.ChoiceFeedback); ok {
		f.OnHover = func(on bool) { t.Over(view, on) }
	}
	t.Member(view)
	return view
}

// Over lights o, sliding the pill over from the control lit before, or lets
// it go.
func (t *HoverTrack) Over(o fyne.CanvasObject, on bool) {
	if !on {
		if t.current == o {
			t.current = nil
			t.pill.MoveTo(fyne.Position{}, fyne.Size{}, false)
		}
		return
	}
	pos, ok := t.place(o)
	if !ok || t.current == o {
		return
	}
	t.current, t.last = o, o
	t.pill.MoveTo(pos, o.Size(), true)
}

// Clear lets the pill go, as when the members are taken away.
func (t *HoverTrack) Clear() {
	if t.current != nil {
		t.Over(t.current, false)
	}
	t.last = nil
}

// place is o's position in the layer, and whether it is shown in it.
func (t *HoverTrack) place(o fyne.CanvasObject) (fyne.Position, bool) {
	if t.content == nil {
		return fyne.Position{}, false
	}
	return positionWithin(t.content, o)
}

// positionWithin is target's position in the coordinates root sits in,
// found through containers and the wrappers the app puts round controls, and
// whether it is there and shown.
func positionWithin(root, target fyne.CanvasObject) (fyne.Position, bool) {
	if root == nil || !root.Visible() {
		return fyne.Position{}, false
	}
	if root == target {
		return root.Position(), true
	}
	var kids []fyne.CanvasObject
	switch o := root.(type) {
	case *fyne.Container:
		kids = o.Objects
	case *container.ThemeOverride:
		kids = []fyne.CanvasObject{o.Content}
	case *Reveal:
		kids = []fyne.CanvasObject{o.Content}
	case *Fold:
		kids = []fyne.CanvasObject{o.Content}
	}
	for _, kid := range kids {
		if pos, ok := positionWithin(kid, target); ok {
			return root.Position().Add(pos), true
		}
	}
	return fyne.Position{}, false
}

// The layer under the members hears the pointer only in the gaps between
// them. Inside the members' bounds the last one stays lit, so crossing a gap
// slides on to the next rather than fading out and in again.
func (t *HoverTrack) MouseIn(e *desktop.MouseEvent)    { t.MouseMoved(e) }
func (t *HoverTrack) MouseMoved(e *desktop.MouseEvent) { t.pointer(e.Position) }

// PointerAt lights the member under at, a position on the canvas, as the
// layer would. A member's tooltip calls it: while one is up, Fyne sends the
// pointer only to that overlay, and neither the layer nor the next member
// hears it.
func (t *HoverTrack) PointerAt(at fyne.Position) {
	d := fyne.CurrentApp().Driver()
	if d.CanvasForObject(t) == nil {
		return
	}
	t.pointer(at.Subtract(d.AbsolutePositionForObject(t)))
}

// pointer is the hover for the pointer at at, in the layer's coordinates.
func (t *HoverTrack) pointer(at fyne.Position) {
	var found bool
	var left, top, right, bottom float32
	for _, m := range t.members {
		pos, ok := t.place(m)
		if !ok {
			continue
		}
		end := pos.Add(m.Size())
		if at.X >= pos.X && at.X < end.X && at.Y >= pos.Y && at.Y < end.Y {
			t.Over(m, true)
			return
		}
		if !found {
			left, top, right, bottom = pos.X, pos.Y, end.X, end.Y
			found = true
			continue
		}
		left, top = min(left, pos.X), min(top, pos.Y)
		right, bottom = max(right, end.X), max(bottom, end.Y)
	}
	inside := found && at.X >= left && at.X < right && at.Y >= top && at.Y < bottom
	switch {
	case inside && t.last != nil:
		t.Over(t.last, true)
	case !inside && t.current != nil:
		t.Over(t.current, false)
	}
}
func (t *HoverTrack) MouseOut() {
	if t.current != nil {
		t.Over(t.current, false)
	}
}

func (t *HoverTrack) CreateRenderer() fyne.WidgetRenderer { return &hoverTrackRenderer{t: t} }

type hoverTrackRenderer struct{ t *HoverTrack }

func (r *hoverTrackRenderer) Layout(fyne.Size)             {}
func (r *hoverTrackRenderer) MinSize() fyne.Size           { return fyne.Size{} }
func (r *hoverTrackRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.t.pill.Rect} }
func (r *hoverTrackRenderer) Refresh()                     { r.t.pill.Rect.Refresh() }
func (r *hoverTrackRenderer) Destroy()                     { r.t.pill.Stop() }

// hoverTrackLayout fills the layer with the track and its content, keeping
// the pill on the lit control as the content is laid out again.
type hoverTrackLayout struct{ t *HoverTrack }

func (l hoverTrackLayout) MinSize([]fyne.CanvasObject) fyne.Size { return l.t.content.MinSize() }
func (l hoverTrackLayout) Layout(_ []fyne.CanvasObject, size fyne.Size) {
	l.t.Move(fyne.Position{})
	l.t.Resize(size)
	l.t.content.Move(fyne.Position{})
	l.t.content.Resize(size)
	if c := l.t.current; c != nil {
		if pos, ok := l.t.place(c); ok {
			l.t.pill.Fit(pos, c.Size())
		} else {
			l.t.Over(c, false)
		}
	}
}
