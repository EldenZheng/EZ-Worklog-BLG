package glfw

import (
	"fyne.io/fyne/v2"

	"fyne.io/fyne/v2/internal/cache"
	"fyne.io/fyne/v2/internal/driver"
)

// The UI thread dispatches one input event at a time. Save the rectangle
// before invoking the handler, which may remove its own button or overlay.
// A notice delivered after the event must not inherit an old click.
type worklogOrigin struct {
	canvas *glCanvas
	obj    fyne.CanvasObject
	pos    fyne.Position
	size   fyne.Size
}

var worklogActiveOrigin worklogOrigin

func (c *glCanvas) worklogOriginDuring(obj fyne.CanvasObject, pos fyne.Position) func() {
	previous := worklogActiveOrigin
	worklogActiveOrigin = worklogOrigin{}
	if proxy, ok := obj.(interface {
		WorklogPopupOrigin() (fyne.Position, fyne.Size)
	}); ok {
		// A tooltip can catch the tap on behalf of the title underneath it.
		at, size := proxy.WorklogPopupOrigin()
		worklogActiveOrigin = worklogOrigin{c, obj, at, size}
		if owner, ok := obj.(interface {
			WorklogPopupOriginObject() fyne.CanvasObject
		}); ok {
			worklogActiveOrigin.obj = owner.WorklogPopupOriginObject()
		}
	} else if obj != nil {
		worklogActiveOrigin = worklogOrigin{c, obj, pos, obj.Size()}
	}
	return func() { worklogActiveOrigin = previous }
}

func (w *window) worklogFocusedKey(focused fyne.Focusable, event *fyne.KeyEvent) {
	switch event.Name {
	case fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace:
		if obj, ok := focused.(fyne.CanvasObject); ok {
			defer w.canvas.worklogOriginDuring(obj, w.driver.AbsolutePositionForObject(obj))()
		}
	}
	focused.TypedKey(event)
}

func (c *glCanvas) WorklogPopupOrigin() (fyne.Position, fyne.Size) {
	if worklogActiveOrigin.canvas == c {
		return worklogActiveOrigin.pos, worklogActiveOrigin.size
	}
	return fyne.Position{}, fyne.Size{}
}

// WorklogPopupOriginObject is the control behind WorklogPopupOrigin, nil
// outside an input event.
func (c *glCanvas) WorklogPopupOriginObject() fyne.CanvasObject {
	if worklogActiveOrigin.canvas == c {
		return worklogActiveOrigin.obj
	}
	return nil
}

// WorklogShowing is the part of obj that shows on c, and whether any does:
// obj in one of c's trees under shown parents, not scrolled out of sight. obj
// itself may be hidden, as a control that fades once tapped still marks its
// place. A control in a closed popup or a hidden page does not show.
func (c *glCanvas) WorklogShowing(obj fyne.CanvasObject) (fyne.Position, fyne.Size, bool) {
	if obj == nil {
		return fyne.Position{}, fyne.Size{}, false
	}
	var pos, clipPos fyne.Position
	var clipSize fyne.Size
	found := false
	find := func(o fyne.CanvasObject, at, clipAt fyne.Position, clip fyne.Size) bool {
		if o == obj {
			pos, clipPos, clipSize, found = at, clipAt, clip, true
			return true
		}
		var children []fyne.CanvasObject
		switch x := o.(type) {
		case *fyne.Container:
			children = x.Objects
		case fyne.Widget:
			if cache.IsRendered(x) {
				children = cache.Renderer(x).Objects()
			}
		}
		for _, child := range children {
			if child == obj && !child.Visible() {
				pos, clipPos, clipSize, found = at.Add(child.Position()), clipAt, clip, true
				return true
			}
		}
		return false
	}
	for _, tree := range c.ObjectTrees() {
		if driver.WalkVisibleObjectTree(tree, find, nil) {
			break
		}
	}
	if !found {
		return fyne.Position{}, fyne.Size{}, false
	}
	size := obj.Size()
	left, top := max(pos.X, clipPos.X), max(pos.Y, clipPos.Y)
	right := min(pos.X+size.Width, clipPos.X+clipSize.Width)
	bottom := min(pos.Y+size.Height, clipPos.Y+clipSize.Height)
	if right <= left || bottom <= top {
		return fyne.Position{}, fyne.Size{}, false
	}
	return fyne.NewPos(left, top), fyne.NewSize(right-left, bottom-top), true
}
