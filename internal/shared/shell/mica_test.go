package shell

import (
	"image"
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
)

// micaCanvas is a window's canvas, with Mica behind the window or not.
type micaCanvas struct {
	fyne.Canvas
	shows bool
}

func (c micaCanvas) WorklogBackdrop() bool { return c.shows }

// cardShot is a picture of a window as the graphics card hands it over, its
// rows from the bottom up.
type cardShot struct{ *image.RGBA }

func (s cardShot) WorklogRows() (pix []uint8, width, height int) {
	size := s.Rect.Size()
	for y := size.Y - 1; y >= 0; y-- {
		pix = append(pix, s.Pix[y*s.Stride:y*s.Stride+size.X*4]...)
	}
	return pix, size.X, size.Y
}

// A picture of the window is solid, whatever its alpha was left at. With Mica
// behind the window, the picture's gaps stay gaps: solid, they were black.
func TestPicturesKeepTheirGapsOverMica(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	plain := a.NewWindow("t").Canvas()
	shot := image.NewRGBA(image.Rect(0, 0, 3, 2))
	panel, edge := color.RGBA{0x29, 0x29, 0x29, 0xff}, color.RGBA{0x14, 0x14, 0x14, 0x80}
	shot.SetRGBA(1, 0, edge)
	shot.SetRGBA(2, 0, panel)
	shot.SetRGBA(2, 1, panel)
	for name, picture := range map[string]image.Image{"from the graphics card": cardShot{shot}, "from elsewhere": shot} {
		for _, shows := range []bool{false, true} {
			got := copyPixels(micaCanvas{plain, shows}, picture, shot.Rect, 1)
			if got == nil {
				t.Fatalf("no picture %s", name)
			}
			for y := range 2 {
				for x := range 3 {
					want := shot.RGBAAt(x, y)
					if !shows {
						want.A = 0xff
					}
					if at := got.RGBAAt(x+1, y+1); at != want {
						t.Errorf("%s, Mica %v: pixel %d,%d is %v, want %v", name, shows, x, y, at, want)
					}
				}
			}
			if at := got.RGBAAt(0, 0); at != (color.RGBA{}) {
				t.Errorf("%s: the margin is painted %v", name, at)
			}
		}
	}
	if micaShows(plain) {
		t.Error("a plain window is said to show Mica")
	}
}

// What hides the cards passing behind a day's pinned heading is the window's
// own background, which clears down to Mica rather than being painted on it.
func TestPinnedDayHidesCardsWithTheWindowsBackground(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(GoldTheme{Theme: theme.DefaultTheme()})
	rect := func() *canvas.Rectangle { return canvas.NewRectangle(color.Transparent) }
	col := &DayColumn{Body: rect(), Heading: rect(), Frame: rect(), Edge: rect(), Cover: rect(), Clip: rect()}
	col.Body.Resize(fyne.NewSize(200, 600))
	col.Heading.Resize(fyne.NewSize(200, 40))
	col.Heading.Move(fyne.NewPos(0, 120))
	col.FollowHeading()
	bare := func(fill color.Color) bool {
		_, ok := fill.(interface{ WorklogWindowBackground() })
		r, g, b, alpha := fill.RGBA()
		wr, wg, wb, wa := theme.Color(theme.ColorNameBackground).RGBA()
		return ok && r == wr && g == wg && b == wb && alpha == wa
	}
	if !col.Cover.Visible() || !bare(col.Cover.FillColor) {
		t.Errorf("the strip above the heading is filled with %#v", col.Cover.FillColor)
	}
	if !col.Clip.Visible() || !bare(col.Clip.FillColor) {
		t.Errorf("the clip under the heading is filled with %#v", col.Clip.FillColor)
	}
	done := color.NRGBA{0x20, 0x40, 0x20, 0xff}
	col.Frame.FillColor = done
	col.PaintEdge()
	if col.Clip.FillColor != done {
		t.Errorf("a coloured day's clip should keep its colour, got %#v", col.Clip.FillColor)
	}
}
