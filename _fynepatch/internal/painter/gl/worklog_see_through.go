package gl

import "image/color"

// worklogSeeThrough draws for a window that can be seen through, as one with
// Windows' Mica behind it can (_fynepatch/internal/driver/glfw/worklog_mica_windows.go).
// Windows reads the window's alpha to know where the backdrop shows. Fyne
// blends a shape's alpha as if it were one more colour, which nothing read
// until now: a panel's soft edge, or a faint wash over the panel, left it part
// see-through.
type worklogSeeThrough struct {
	context
	backdrop bool // there is something behind the window to show
}

// WorklogSeeThrough has the painter draw for a window that can be seen through.
// With backdrop, the window's background is left clear for what Windows draws
// behind it. Without, it is painted as ever. It comes after Init.
func (p *painter) WorklogSeeThrough(backdrop bool) {
	p.ctx = &worklogSeeThrough{p.ctx, backdrop}
}

// WorklogBackdrop says the window's background is left clear, so a picture
// read back from the window has gaps in it, and its alpha is true.
func (p *painter) WorklogBackdrop() bool {
	c, ok := p.ctx.(*worklogSeeThrough)
	return ok && c.backdrop
}

// ClearColor sets what Clear, its only caller, fills the window with.
func (c *worklogSeeThrough) ClearColor(r, g, b, a float32) {
	if c.backdrop {
		r, g, b, a = 0, 0, 0, 0
	}
	c.context.ClearColor(r, g, b, a)
}

// BlendFunc blends alpha for what it is: a shape covers what is under it as
// far as the shape is solid. What is drawn with its colour already multiplied
// by its alpha, text and pictures, comes out right as it is.
func (c *worklogSeeThrough) BlendFunc(src, dest uint32) {
	if src == srcAlpha && dest == oneMinusSrcAlpha {
		worklogBlendApart(src, dest, one, dest)
		return
	}
	c.context.BlendFunc(src, dest)
}

// worklogUncover has the shape about to be drawn rub out what is under it when
// its fill stands for the window's own background. Painted, that fill would be
// a solid patch on the backdrop.
func (p *painter) worklogUncover(fill color.Color) {
	if _, ok := fill.(interface{ WorklogWindowBackground() }); ok && p.WorklogBackdrop() {
		p.ctx.BlendFunc(zero, oneMinusSrcAlpha)
	}
}
