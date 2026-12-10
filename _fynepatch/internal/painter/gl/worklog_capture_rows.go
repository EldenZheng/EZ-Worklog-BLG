package gl

import (
	"image"

	"fyne.io/fyne/v2"
)

// WorklogRows gives a capture's pixels as the graphics card read them: RGBA
// rows from the bottom of the window up, width by height. Read through At, each
// pixel was boxed on its own, too slow for a popup's worth of them.
func (c *captureImage) WorklogRows() (pix []uint8, width, height int) {
	return c.pix, c.width, c.height
}

// WorklogCaptureDrawn is Capture for what has been drawn and not shown yet.
// The window's context must be current, as it is while drawing.
func (p *painter) WorklogCaptureDrawn(c fyne.Canvas) image.Image {
	width, height := c.PixelCoordinateForPosition(fyne.NewPos(c.Size().Width, c.Size().Height))
	if width <= 0 || height <= 0 {
		return nil
	}
	pixels := make([]uint8, width*height*4)
	p.ctx.ReadBuffer(back)
	p.ctx.ReadPixels(0, 0, width, height, colorFormatRGBA, unsignedByte, pixels)
	p.logError()
	return &captureImage{pix: pixels, width: width, height: height}
}
