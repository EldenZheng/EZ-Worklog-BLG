package logwork

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/shell"
)

// The Markdown tools share the toolbar's travelling gold hover. A hovered
// quiet button fills with the button colour, which the app paints solid
// gold: under the pointer a tool must stay clear, or two hovers show.
func TestRemarkToolHasNoHoverOfItsOwn(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(shell.GoldTheme{Theme: theme.DefaultTheme()})
	track := shell.NewHoverTrack()
	tool := remarkTools[1].button(func() {}, track)
	w := test.NewWindow(track.Layer(tool))
	defer w.Close()
	w.Resize(fyne.NewSize(200, 80))
	var button *remarkToolButton
	var find func(fyne.CanvasObject)
	find = func(o fyne.CanvasObject) {
		switch v := o.(type) {
		case *remarkToolButton:
			button = v
		case *fyne.Container:
			for _, c := range v.Objects {
				find(c)
			}
		case fyne.Widget:
			for _, c := range test.WidgetRenderer(v).Objects() {
				find(c)
			}
		}
	}
	find(tool)
	if button == nil {
		t.Fatal("missing tool button")
	}
	button.MouseIn(&desktop.MouseEvent{})
	button.Refresh()
	for _, o := range test.WidgetRenderer(button).Objects() {
		if r, ok := o.(*canvas.Rectangle); ok && r.FillColor != nil {
			if _, _, _, alpha := r.FillColor.RGBA(); alpha != 0 {
				t.Fatalf("a hovered tool fills itself (%v); only the toolbar's gold hover should show", r.FillColor)
			}
		}
	}
}
