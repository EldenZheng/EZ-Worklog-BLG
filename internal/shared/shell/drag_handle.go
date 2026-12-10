package shell

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/widgets"
)

// gripIcon is two columns of three dots, drawn as Fyne draws its own icons
// (Material's), so it takes the theme's colours.
var gripIcon = fyne.NewStaticResource("grip.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path fill="#000000" d="M11 18c0 1.1-.9 2-2 2s-2-.9-2-2 .9-2 2-2 2 .9 2 2zm-2-8c-1.1 0-2 .9-2 2s.9 2 2 2 2-.9 2-2-.9-2-2-2zm0-6c-1.1 0-2 .9-2 2s.9 2 2 2 2-.9 2-2-.9-2-2-2zm6 4c1.1 0 2-.9 2-2s-.9-2-2-2-2 .9-2 2 .9 2 2 2zm0 2c-1.1 0-2 .9-2 2s.9 2 2 2 2-.9 2-2-.9-2-2-2zm0 6c-1.1 0-2 .9-2 2s.9 2 2 2 2-.9 2-2-.9-2-2-2z"/></svg>`))

// GripIcon is the dots of a DragHandle.
func GripIcon() fyne.Resource { return gripIcon }

// DragHandle is a grip that can be dragged: it hands a drag to OnDrag and its
// end to OnDragEnd. The grab hand over it says so; it has no hover, as a click
// on it does nothing.
type DragHandle struct {
	widget.BaseWidget
	content   fyne.CanvasObject
	OnDrag    func(*fyne.DragEvent)
	OnDragEnd func()
}

func NewDragHandle(content fyne.CanvasObject) *DragHandle {
	h := &DragHandle{content: content}
	h.ExtendBaseWidget(h)
	return h
}

func (h *DragHandle) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(h.content)
}

func (*DragHandle) Cursor() desktop.Cursor { return widgets.GrabCursor{} }

func (h *DragHandle) Dragged(e *fyne.DragEvent) {
	if h.OnDrag != nil {
		h.OnDrag(e)
	}
}

func (h *DragHandle) DragEnd() {
	if h.OnDragEnd != nil {
		h.OnDragEnd()
	}
}

// GrabCover is laid, unseen, over a page while something is dragged across
// it, so the pointer stays the grab hand over the fields it passes.
type GrabCover struct{ widget.BaseWidget }

func NewGrabCover(size fyne.Size) *GrabCover {
	c := &GrabCover{}
	c.ExtendBaseWidget(c)
	c.Resize(size)
	return c
}

func (c *GrabCover) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}

func (*GrabCover) Cursor() desktop.Cursor { return widgets.GrabCursor{} }
