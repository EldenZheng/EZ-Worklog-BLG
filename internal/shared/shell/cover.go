package shell

import (
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/widgets"
)

// Text cannot be drawn part way through, so what fades in or out does it under
// a cover: a sheet of the colour behind it that lifts, or comes down. Nothing
// underneath is drawn again on the way.

// Cover lies over something in the colour behind it. It takes no clicks and is
// hidden while it does nothing.
type Cover struct {
	Rect   *canvas.Rectangle
	behind color.Color
	anim   *fyne.Animation
}

// NewCover is a cover of the colour behind what it goes over, lifted.
func NewCover(behind color.Color) *Cover {
	c := &Cover{Rect: canvas.NewRectangle(color.Transparent), behind: behind}
	c.Rect.Hide()
	return c
}

// PanelColor is a panel's own colour.
func PanelColor() color.Color {
	return BlendColor(theme.Color(theme.ColorNameBackground), theme.Color(theme.ColorNameForeground), 0.08)
}

// Lift shows what is underneath, from nothing, over a time.
func (c *Cover) Lift(over time.Duration) { c.move(1, 0, over, nil) }

// Drop hides what is underneath over a time, then runs then and is gone.
func (c *Cover) Drop(over time.Duration, then func()) { c.move(0, 1, over, then) }

func (c *Cover) move(from, to float32, over time.Duration, then func()) {
	if c.anim != nil {
		c.anim.Stop()
		c.anim = nil
	}
	end := func() {
		c.anim = nil
		c.Rect.Hide()
		if then != nil {
			then()
		}
	}
	if !animationsOn() {
		end()
		return
	}
	paint := func(share float32) {
		c.Rect.FillColor = widgets.WithAlpha(c.behind, share)
		c.Rect.Refresh()
	}
	paint(from)
	c.Rect.Show()
	var anim *fyne.Animation
	anim = Steady(over, func(p float32) {
		if c.anim != anim {
			return
		}
		paint(from + (to-from)*p)
		if p >= 1 {
			end()
		}
	})
	c.anim = anim
	anim.Start()
}

// FadeIn is content fading in out of the colour behind it.
func FadeIn(content fyne.CanvasObject, behind color.Color, over time.Duration) fyne.CanvasObject {
	if !animationsOn() {
		return content
	}
	cover := NewCover(behind)
	box := container.NewStack(content, cover.Rect)
	cover.move(1, 0, over, func() {
		box.Objects[1] = nil
		box.Objects = box.Objects[:1]
	})
	return box
}
