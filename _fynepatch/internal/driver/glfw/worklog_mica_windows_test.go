//go:build !no_glfw && !mobile

package glfw

import (
	"image"
	"image/color"
	"syscall"
	"testing"
	"unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"

	"github.com/go-gl/glfw/v3.4/glfw"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// worklogBare is the window's own background as a fill, as the app gives it.
type worklogBare struct{ color.Color }

func (worklogBare) WorklogWindowBackground() {}

// worklogScene paints content in a window that stays hidden, with Mica behind
// it or not, and hands back what was painted and what the window then shows.
func worklogScene(t *testing.T, mica bool, content ...fyne.CanvasObject) (w *window, painted, shown image.Image) {
	size := fyne.NewSize(200, 200)
	runOnMain(func() {
		w = d.CreateWindow("Worklog Mica").(*window)
		if mica {
			w.WorklogMica()
		}
		w.SetPadded(false)
		w.SetContent(container.NewWithoutLayout(content...))
		w.create()
		w.view().SetSizeCallback(func(*glfw.Window, int, int) {})
		w.canvas.scale, w.canvas.texScale = 1, 1
		w.canvas.Resize(size)
		w.viewport.SetSize(200, 200)
		w.visible = true // as far as painting goes: it is never shown
		painted = w.canvas.WorklogPaintAhead()
		w.RunWithContext(func() { d.repaintWindow(w) })
		shown = w.canvas.Capture()
		w.visible = false
	})
	require.NotNil(t, painted)
	return w, painted, shown
}

func worklogAt(img image.Image, x, y int) color.RGBA { return img.At(x, y).(color.RGBA) }

func worklogRect(fill color.Color, x, y, w, h, corner float32) *canvas.Rectangle {
	r := canvas.NewRectangle(fill)
	r.CornerRadius = corner
	r.Move(fyne.NewPos(x, y))
	r.Resize(fyne.NewSize(w, h))
	return r
}

// The backdrop shows where the window paints nothing and nowhere else: not
// through a panel's soft edges, a faint wash over it, or text.
func TestWorklogMicaShowsOnlyInTheGaps(t *testing.T) {
	panel := color.NRGBA{0x29, 0x29, 0x29, 0xff}
	label := canvas.NewText("Worklog", color.White)
	label.Move(fyne.NewPos(30, 60))
	label.Resize(label.MinSize())
	loose := canvas.NewText("Worklog", color.White)
	loose.Move(fyne.NewPos(20, 150))
	loose.Resize(loose.MinSize())
	circle := canvas.NewCircle(color.NRGBA{0xd4, 0xaf, 0x37, 0x80})
	circle.Move(fyne.NewPos(100, 60))
	circle.Resize(fyne.NewSize(30, 30))
	w, painted, shown := worklogScene(t, true,
		worklogRect(panel, 10, 10, 160, 120, 12),
		worklogRect(color.NRGBA{0xff, 0xff, 0xff, 0x40}, 30, 30, 60, 20, 6), // a wash
		label, circle, loose,
		worklogRect(worklogBare{theme.Color(theme.ColorNameBackground)}, 140, 90, 60, 20, 0)) // hides the panel's corner
	defer runOnMain(w.Close)
	require.True(t, w.WorklogMicaReady(), "this Windows has no Mica")
	require.True(t, w.canvas.WorklogBackdrop())

	var kind int32
	runOnMain(func() {
		result, _, _ := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute").Call(
			uintptr(unsafe.Pointer(w.viewport.GetWin32Window())), dwmSystemBackdropType,
			uintptr(unsafe.Pointer(&kind)), unsafe.Sizeof(kind))
		assert.Zero(t, uint32(result))
	})
	assert.EqualValues(t, dwmMicaAlt, kind, "Windows was not given the backdrop")

	for name, img := range map[string]image.Image{"painted": painted, "shown": shown} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, color.RGBA{}, worklogAt(img, 3, 3), "a gap is painted")
			assert.Equal(t, color.RGBA{}, worklogAt(img, 185, 60), "a gap is painted")
			assert.Equal(t, color.RGBA{}, worklogAt(img, 150, 100), "the window's own background is painted over the panel")
			assert.Equal(t, color.RGBA{0x29, 0x29, 0x29, 0xff}, worklogAt(img, 150, 80), "the panel")
			// Everything inside the panel, clear of its corners, is solid.
			for y := 24; y < 88; y++ {
				for x := 12; x < 168; x++ {
					if got := worklogAt(img, x, y); got.A != 0xff {
						t.Fatalf("the panel is see-through at %d,%d: %v", x, y, got)
					}
				}
			}
			// Its corner fades from nothing to solid, and is never brighter
			// than its alpha allows.
			soft := 0
			for y := 10; y < 24; y++ {
				for x := 10; x < 24; x++ {
					got := worklogAt(img, x, y)
					if got.A > 0 && got.A < 0xff {
						soft++
						want := float64(got.A) * 0x29 / 0xff
						assert.InDelta(t, want, float64(got.R), 1.5, "the corner at %d,%d: %v", x, y, got)
					}
				}
			}
			assert.NotZero(t, soft, "the panel's corner is not soft")
			ink := 0
			for y := 150; y < 170; y++ {
				for x := 20; x < 80; x++ {
					if got := worklogAt(img, x, y); got.A > 0 {
						ink++
						assert.InDelta(t, float64(got.A), float64(got.R), 1.5, "text over a gap at %d,%d: %v", x, y, got)
					}
				}
			}
			assert.NotZero(t, ink, "text over a gap is missing")
		})
	}
}

// A popup's blur and dimming keep gaps open and panels solid.
func TestWorklogMicaBehindAPopup(t *testing.T) {
	blur := canvas.NewBlur(6)
	blur.Resize(fyne.NewSize(200, 200))
	w, painted, _ := worklogScene(t, true,
		worklogRect(color.NRGBA{0x29, 0x29, 0x29, 0xff}, 0, 0, 100, 200, 0), blur,
		worklogRect(color.NRGBA{A: 0x80}, 0, 0, 200, 200, 0))
	defer runOnMain(w.Close)
	assert.GreaterOrEqual(t, worklogAt(painted, 40, 100).A, uint8(0xf8), "the panel is see-through")
	assert.InDelta(t, 0x80, float64(worklogAt(painted, 170, 100).A), 2, "the gap is only dimmed")
}

// A window that does not ask for Mica is made and painted as Fyne does.
func TestWorklogWindowWithoutMica(t *testing.T) {
	bare := worklogBare{theme.Color(theme.ColorNameBackground)}
	w, painted, shown := worklogScene(t, false, worklogRect(color.White, 10, 10, 100, 100, 0),
		worklogRect(bare, 50, 50, 20, 20, 0))
	defer runOnMain(w.Close)
	assert.False(t, w.canvas.WorklogBackdrop())
	runOnMain(func() {
		assert.Equal(t, glfw.False, w.viewport.GetAttrib(glfw.TransparentFramebuffer))
	})
	want := color.RGBAModel.Convert(bare).(color.RGBA)
	for name, img := range map[string]image.Image{"painted": painted, "shown": shown} {
		for part, at := range map[string]image.Point{"the background": {150, 150}, "the background over a panel": {60, 60}} {
			got := worklogAt(img, at.X, at.Y)
			assert.InDelta(t, want.R, got.R, 1, "%s: %s", name, part) // Fyne clears a hair brighter
			assert.EqualValues(t, 0xff, got.A, "%s: %s", name, part)
		}
	}
}
