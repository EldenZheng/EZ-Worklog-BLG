package tests

import (
	"image"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// A push's progress and a notice show in a PopupSequence, so that one can turn
// into the next, but each keeps the shape it had as a popup of its own
// (PushSpinner, ShowInformation), pixel for pixel.
func TestPopupSequenceKeepsEachMessagesOwnShape(t *testing.T) {
	capture := func(show func(ui *shell.UI) (close func())) image.Image {
		a, driver := pressTestApp(t)
		w := a.NewWindow("sequence")
		defer w.Close()
		shell.FitScreen(w, widget.NewLabel("behind"))
		w.Resize(fyne.NewSize(900, 560))
		ui := &shell.UI{Win: w, Store: backend.NewStore(tempDir(t))}
		close := show(ui)
		for i := 0; i < len(driver.anims); i++ {
			driver.anims[i].Tick(1)
		}
		shot := w.Canvas().Capture()
		close()
		return shot
	}
	stage := backend.FetchProgress{Done: 2, Total: 5, Stage: "Setting the Worklog's fields"}
	spinner := capture(func(ui *shell.UI) func() {
		progress, stop := ui.PushSpinner("Pushing to GitHub…")
		progress(stage)
		return stop
	})
	progress := capture(func(ui *shell.UI) func() {
		popup := ui.NewPopupSequence()
		popup.Progress("Pushing to GitHub…")(stage)
		return popup.Close
	})
	if n := differingPixels(spinner, progress); n != 0 {
		t.Fatalf("the sequence's progress differs from PushSpinner in %d pixels", n)
	}

	const message = "GitHub has the new commits. Your local branch moved meanwhile, so it was left as it is."
	stock := capture(func(ui *shell.UI) func() {
		shell.ShowInformation("References added on GitHub", message, ui.Win)
		return func() {}
	})
	notice := capture(func(ui *shell.UI) func() {
		popup := ui.NewPopupSequence()
		popup.ShowInformation("References added on GitHub", message, popup.Close)
		return popup.Close
	})
	if n := differingPixels(stock, notice); n != 0 {
		t.Fatalf("the sequence's notice differs from ShowInformation in %d pixels", n)
	}
}

func differingPixels(a, b image.Image) int {
	if a.Bounds() != b.Bounds() {
		return a.Bounds().Dx() * a.Bounds().Dy()
	}
	n := 0
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 {
				n++
			}
		}
	}
	return n
}
