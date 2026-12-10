package widget

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/internal/cache"
)

// WorklogSetOutline edges the popup's card with c, width wide, and rounds
// the card and the edge to radius. The edge is drawn over the content, which
// may paint a background of its own (a dialog's), so it shows whole; the
// popup's layout keeps it the card's size (tools/patchfyne).
func (p *PopUp) WorklogSetOutline(c color.Color, width, radius float32) {
	r, ok := cache.Renderer(p).(*popUpRenderer)
	if !ok {
		return
	}
	if r.worklogEdge == nil {
		r.worklogEdge = canvas.NewRectangle(color.Transparent)
		r.SetObjects(r.worklogObjects())
	}
	r.worklogEdge.StrokeColor, r.worklogEdge.StrokeWidth = c, width
	r.worklogEdge.CornerRadius = radius
	r.worklogEdge.Move(r.background.Position())
	r.worklogEdge.Resize(r.background.Size())
	r.background.CornerRadius = radius
	r.background.StrokeWidth = 0
	r.background.Refresh()
	r.worklogEdge.Refresh()
}

// WorklogCard is the popup's card and the gold edge drawn over it, the edge
// nil before WorklogSetOutline. The app paints a picture of the popup with
// the edge hidden, as it draws its own round the picture while it moves, and
// gives a growing card the shadow this card casts.
func (p *PopUp) WorklogCard() (card, edge *canvas.Rectangle) {
	r, ok := cache.Renderer(p).(*popUpRenderer)
	if !ok {
		return nil, nil
	}
	return r.background, r.worklogEdge
}

// worklogObjects is what the popup draws when it is not opening: its card,
// its content, and the gold edge over them once it has one.
func (r *popUpRenderer) worklogObjects() []fyne.CanvasObject {
	objects := []fyne.CanvasObject{r.background, r.popUp.Content}
	if r.worklogEdge != nil {
		objects = append(objects, r.worklogEdge)
	}
	return objects
}
