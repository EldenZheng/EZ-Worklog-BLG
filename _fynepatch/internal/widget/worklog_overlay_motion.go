package widget

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/internal/cache"
)

// WorklogClosingLayer draws a closing popup over this overlay's content.
// It holds only paint, leaving clicks and focus with the live overlay.
func (o *OverlayContainer) WorklogClosingLayer() *fyne.Container {
	r := cache.Renderer(o).(*overlayRenderer)
	objects := r.Objects()
	layer, ok := objects[len(objects)-1].(*fyne.Container)
	if !ok || layer == o.Content {
		layer = &fyne.Container{}
		r.SetObjects(append(objects, layer))
	}
	layer.Move(fyne.Position{}.Subtract(o.Position()))
	layer.Resize(o.canvas.Size())
	return layer
}
