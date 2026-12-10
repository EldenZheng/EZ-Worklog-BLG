package glfw

import (
	"image"

	"fyne.io/fyne/v2"
)

// WorklogPaintAhead paints c as it now stands without showing it, and hands
// back what was painted: the next frame, read before anyone sees it. The app
// scales a popup up from that picture as it opens. Painting it here takes the
// graphics card a few milliseconds, and leaves the popup's text ready for the
// frames that follow. It is nil when there is nothing to paint on.
func (c *glCanvas) WorklogPaintAhead() image.Image {
	w, ok := c.context.(*window)
	if !ok || w.viewport == nil || !w.visible || c.Painter() == nil {
		return nil
	}
	painter, ok := c.Painter().(interface {
		WorklogCaptureDrawn(fyne.Canvas) image.Image
	})
	if !ok {
		return nil
	}
	var img image.Image
	w.RunWithContext(func() {
		// As repaintWindow does, short of swapping the buffers.
		if c.EnsureMinSize() {
			w.shouldExpand = true
		}
		c.FreeDirtyTextures()
		updateGLContext(w)
		c.paint(c.Size())
		img = painter.WorklogCaptureDrawn(c)
	})
	c.SetDirty()
	return img
}
