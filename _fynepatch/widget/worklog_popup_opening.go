package widget

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/internal/cache"
)

// Keep the real content and its normal layout in the popup. During opening,
// the app draws it through a moving clip, then restores its normal shadow.
func (p *PopUp) WorklogSetOpeningSurface(surface fyne.CanvasObject) {
	r := cache.Renderer(p).(*popUpRenderer)
	if surface == nil {
		r.SetObjects(r.worklogObjects())
	} else {
		r.SetObjects([]fyne.CanvasObject{surface})
	}
	if c, ok := p.Canvas.(interface{ SetDirty() }); ok {
		c.SetDirty()
	} else {
		canvas.Refresh(p)
	}
}
