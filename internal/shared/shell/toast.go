package shell

import (
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/widgets"
)

// Toast is a short green note at the top of a page that a save went through.
// Its Layer goes over the page in a Stack: a canvas overlay leaves the page
// interactive; it is not a modal dialog.
type Toast struct {
	Layer   *fyne.Container
	version int
}

func NewToast() *Toast {
	return &Toast{Layer: container.New(toastCornerLayout{})}
}

// toastFade is how long the toast takes to fade in and out: the same as a
// Delete icon fading with its card.
const toastFade = 320 * time.Millisecond

func (t *Toast) Show(text string) {
	t.version++
	version := t.version
	// Green, the colour of a change that went through, and at the top where the
	// eye already is after pressing Save. It fades in and out rather than
	// popping, its fill and its text together.
	alpha := float32(0)
	bg := canvas.NewRectangle(color.Transparent)
	bg.CornerRadius = 8
	ink := widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: color.White}
	side := theme.IconInlineSize()
	checkSpace := canvas.NewRectangle(color.Transparent)
	checkSpace.SetMinSize(fyne.NewSquareSize(side))
	short, long := canvas.NewLine(color.White), canvas.NewLine(color.White)
	check := container.NewWithoutLayout(checkSpace, short, long)
	var drawn float32
	paintCheck := func() {
		widgets.DrawCheckMark(short, long, fyne.Position{}, side, widgets.WithAlpha(color.White, alpha), drawn)
	}
	// Centred on the words beside it, not at the top of the row.
	body := container.NewHBox(container.NewCenter(check),
		widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
	over := container.NewThemeOverride(body, FadedTheme{Theme: ink, Alpha: &alpha})
	paint := func(a float32) {
		alpha = a
		bg.FillColor = widgets.WithAlpha(GitHubGreen, a)
		bg.Refresh()
		over.Theme = FadedTheme{Theme: ink, Alpha: &alpha}
		over.Refresh()
		paintCheck()
	}
	paint(0)
	t.Layer.Objects = []fyne.CanvasObject{container.NewStack(bg, container.NewPadded(over))}
	t.Layer.Refresh()
	t.fade(version, 0, 1, paint, nil)
	if fyne.CurrentApp().Settings().ShowAnimations() {
		anim := fyne.NewAnimation(widgets.TickTime, func(p float32) {
			if t.version == version {
				drawn = p
				paintCheck()
			}
		})
		anim.Curve = fyne.AnimationEaseInOut
		anim.Start()
	} else {
		drawn = 1
		paintCheck()
	}
	app := fyne.CurrentApp()
	time.AfterFunc(3*time.Second, func() {
		if fyne.CurrentApp() != app {
			return
		}
		fyne.Do(func() {
			if t.version != version {
				return
			}
			t.fade(version, 1, 0, paint, func() {
				t.Layer.Objects = nil
				t.Layer.Refresh()
			})
		})
	})
}

// fade runs the toast from one strength to another, then done. A newer toast
// takes over, so a stale fade stops drawing.
func (t *Toast) fade(version int, from, to float32, paint func(float32), done func()) {
	finish := func() {
		if t.version == version && done != nil {
			done()
		}
	}
	if !fyne.CurrentApp().Settings().ShowAnimations() {
		paint(to)
		finish()
		return
	}
	anim := fyne.NewAnimation(toastFade, func(p float32) {
		if t.version != version {
			return
		}
		paint(from + (to-from)*p)
		if p >= 1 {
			finish()
		}
	})
	anim.Curve = fyne.AnimationEaseInOut
	anim.Start()
}

// toastCornerLayout centres the toast near the top of the page.
type toastCornerLayout struct{}

func (toastCornerLayout) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.Size{} }

func (toastCornerLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objects {
		s := o.MinSize()
		o.Resize(s)
		o.Move(fyne.NewPos(fyne.Max(0, (size.Width-s.Width)/2), 12))
	}
}
