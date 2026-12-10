package widget_test

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/internal/cache"
	"fyne.io/fyne/v2/internal/widget"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
)

type worklogShadeless struct{ fyne.Theme }

func (t worklogShadeless) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	if n == theme.ColorNameShadow {
		return color.Transparent
	}
	return t.Theme.Color(n, v)
}

// A scroll's top shade, hidden while the scroll sits at its top, keeps the
// override's theme when it shows again after its renderer expired.
func TestWorklogShadeKeepsTheScrollsTheme(t *testing.T) {
	test.NewTempApp(t)
	content := canvas.NewRectangle(color.Black)
	content.SetMinSize(fyne.NewSize(100, 1000))
	s := widget.NewVScroll(content)
	over := container.NewThemeOverride(s, worklogShadeless{theme.Current()})
	over.Resize(fyne.NewSize(100, 200))
	var top *widget.Shadow
	for _, o := range cache.Renderer(s).Objects() {
		if shade, ok := o.(*widget.Shadow); ok {
			top = shade
			break
		}
	}
	if top == nil || top.Visible() {
		t.Fatal("at its top the scroll should hide its top shade")
	}
	cache.DestroyRenderer(top) // as when it expires, unseen
	s.ScrollToOffset(fyne.NewPos(0, 50))
	if !top.Visible() {
		t.Fatal("scrolled, the top shade should show")
	}
	shade := cache.Renderer(top).Objects()[0].(*canvas.LinearGradient)
	if _, _, _, a := shade.StartColor.RGBA(); a != 0 {
		t.Fatalf("the shade should keep the override's transparent shadow, not %v", shade.StartColor)
	}
}
