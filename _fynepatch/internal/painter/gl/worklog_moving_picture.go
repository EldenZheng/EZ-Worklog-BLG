package gl

import (
	"image"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
)

// A picture that moves and scales, such as a popup growing as it opens, is
// drawn exactly where it is. Fyne rounds each side of an image to a whole
// pixel, so as a popup slowed into place its sides stepped a pixel at a time,
// each on its own frame, and its thin gold edge was seen to jerk.

func worklogMoves(o fyne.CanvasObject) bool {
	img, ok := o.(*canvas.Image)
	return ok && img.WorklogMoves() && img.FillMode == canvas.ImageFillStretch
}

// worklogRectCoords is rectCoords, without the rounding for a moving picture.
func (p *painter) worklogRectCoords(o fyne.CanvasObject, size fyne.Size, pos fyne.Position, frame fyne.Size,
	fill canvas.ImageFill, aspect float32, pad float32,
) ([]float32, [4]float32) {
	if !worklogMoves(o) {
		return p.rectCoords(size, pos, frame, fill, aspect, pad)
	}
	x1, x2 := -1+pos.X*2/frame.Width, -1+(pos.X+size.Width)*2/frame.Width
	y1, y2 := 1-pos.Y*2/frame.Height, 1-(pos.Y+size.Height)*2/frame.Height
	return []float32{
		x1, y2, 0, 0, 1,
		x1, y1, 0, 0, 0,
		x2, y2, 0, 1, 1,
		x2, y1, 0, 1, 0,
	}, [4]float32{0, 0, 1, 1}
}

// The fixed-function names for a texture that keeps smaller copies of itself,
// each half the size of the last, and is read from the two nearest the size
// drawn.
const (
	worklogGenerateMipmap     = 0x8191 // GL_GENERATE_MIPMAP
	worklogLinearMipmapLinear = 0x2703 // GL_LINEAR_MIPMAP_LINEAR
)

// worklogImageTexture is imgToTexture for img, painted as tex. A moving picture
// keeps smaller copies of itself: drawn at a fifth of its size from the full
// one alone, most of its pixels are skipped, and thin lines and text flicker in
// and out from frame to frame.
func (p *painter) worklogImageTexture(img *canvas.Image, tex image.Image) Texture {
	pixels, ok := tex.(*image.RGBA)
	if !ok || !worklogMipmaps || !worklogMoves(img) || len(pixels.Pix) == 0 || pixels.Stride != 4*pixels.Rect.Dx() {
		return p.imgToTexture(tex, img.ScaleMode)
	}
	texture := p.newTexture(img.ScaleMode)
	p.ctx.TexParameteri(texture2D, worklogGenerateMipmap, 1)
	p.ctx.TexParameteri(texture2D, textureMinFilter, worklogLinearMipmapLinear)
	p.ctx.TexImage2D(texture2D, 0, pixels.Rect.Dx(), pixels.Rect.Dy(), colorFormatRGBA, unsignedByte, pixels.Pix)
	p.logError()
	return texture
}
