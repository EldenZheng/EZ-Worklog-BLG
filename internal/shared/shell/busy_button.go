package shell

import (
	"image/color"
	"math"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// BusyButton is a button whose work takes a moment, such as Send test. While it works, its label says so and
// the app's thin gold loading bar fades in along its foot, so a press is plain to
// see on the card itself. Shorter words leave it as wide as it was, so what
// stands beside it does not move at the press.
type BusyButton struct {
	*widget.Button
	View  fyne.CanvasObject
	bar   *LoadBar
	width *canvas.Rectangle
	label string
}

// NewBusyButton is a plain button that can show it is working.
func NewBusyButton(label string) *BusyButton {
	return newBusyButton(label, func(b *widget.Button) fyne.CanvasObject { return b }, theme.Size(theme.SizeNameButtonRadius))
}

// NewBusyConfirmButton is NewBusyButton in the role of ConfirmButton.
func NewBusyConfirmButton(label string) *BusyButton {
	return newBusyButton(label, ConfirmButton, pillRadius)
}

func newBusyButton(label string, role func(*widget.Button) fyne.CanvasObject, radius float32) *BusyButton {
	b := &BusyButton{Button: widget.NewButton(label, nil), bar: NewLoadBar(busyBarHeight),
		width: canvas.NewRectangle(color.Transparent), label: label}
	b.bar.Hide()
	b.View = container.NewStack(role(b.Button), container.New(busyFoot{radius: radius}, b.bar), b.width)
	return b
}

const (
	// busyBarHeight is how thick the bar in a button is, and busyBarLift how far
	// it stands off the button's edge.
	busyBarHeight = 5
	busyBarLift   = 2
)

// busyFoot lays the bar along the foot of a button with corners of radius, in
// from its ends as far as the corners round off there, so it stays inside.
type busyFoot struct{ radius float32 }

func (l busyFoot) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.Size{} }

func (l busyFoot) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	r := min(l.radius, size.Height/2)
	up := max(r-busyBarLift, 0)
	inset := max(r-float32(math.Sqrt(float64(r*r-up*up))), theme.InputRadiusSize())
	for _, o := range objects {
		o.Move(fyne.NewPos(inset, size.Height-busyBarLift-busyBarHeight))
		o.Resize(fyne.NewSize(max(size.Width-2*inset, 0), busyBarHeight))
	}
}

// Busy shows the button working, with text as its label, or puts it back.
func (b *BusyButton) Busy(on bool, text string) {
	if on {
		b.width.SetMinSize(fyne.NewSize(b.View.MinSize().Width, 0))
		b.Disable()
		b.SetText(text)
		b.bar.FadeIn()
		return
	}
	b.bar.FadeOut()
	b.width.SetMinSize(fyne.Size{})
	b.SetText(b.label)
	b.Enable()
}

// Label is what it says while it is not working.
func (b *BusyButton) Label() string { return b.label }
