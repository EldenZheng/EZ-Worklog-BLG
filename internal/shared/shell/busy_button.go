package shell

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// BusyButton is a button whose work takes a moment, such as Send test. While it works, its label says so and
// the app's thin gold loading bar runs along its foot, so a press is plain to
// see on the card itself.
type BusyButton struct {
	*widget.Button
	View  fyne.CanvasObject
	bar   *widget.ProgressBarInfinite
	label string
}

// NewBusyButton is a plain button that can show it is working.
func NewBusyButton(label string) *BusyButton {
	return newBusyButton(label, func(b *widget.Button) fyne.CanvasObject { return b })
}

// NewBusyConfirmButton is NewBusyButton in the role of ConfirmButton.
func NewBusyConfirmButton(label string) *BusyButton { return newBusyButton(label, ConfirmButton) }

func newBusyButton(label string, role func(*widget.Button) fyne.CanvasObject) *BusyButton {
	b := &BusyButton{Button: widget.NewButton(label, nil), bar: widget.NewProgressBarInfinite(), label: label}
	b.bar.Stop()
	b.bar.Hide()
	inset := theme.InputRadiusSize()
	slim := container.NewThemeOverride(b.bar, slimBarTheme{Theme: RadioTheme{Theme: theme.Current()}})
	foot := container.NewBorder(nil, container.New(layout.NewCustomPaddedLayout(0, 2, inset, inset), slim), nil, nil)
	b.View = container.NewStack(role(b.Button), foot)
	return b
}

// Busy shows the button working, with text as its label, or puts it back.
func (b *BusyButton) Busy(on bool, text string) {
	if on {
		b.Disable()
		b.SetText(text)
		b.bar.Show()
		b.bar.Start()
		return
	}
	b.bar.Stop()
	b.bar.Hide()
	b.SetText(b.label)
	b.Enable()
}

// slimBarTheme draws the loading bar as thin as the app's loading strip.
type slimBarTheme struct{ fyne.Theme }

func (t slimBarTheme) Size(name fyne.ThemeSizeName) float32 {
	switch name {
	case theme.SizeNameInnerPadding, theme.SizeNamePadding:
		return 0
	case theme.SizeNameText:
		return 4
	case theme.SizeNameInputRadius:
		return 2
	}
	return t.Theme.Size(name)
}

// Label is what it says while it is not working.
func (b *BusyButton) Label() string { return b.label }
