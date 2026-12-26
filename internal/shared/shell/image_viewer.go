package shell

import (
	"fmt"
	"image"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
)

var writeClipboardImage = WriteClipboardImage

// ImageButton opens a thumbnail in the image viewer. Decode the larger
// image off the UI thread and only while it is needed.
func (ui *UI) ImageButton(small fyne.CanvasObject, p backend.ChatPicture) fyne.CanvasObject {
	loading := false
	return NewCardTappable(small, func() {
		if loading {
			return
		}
		loading = true
		overlays := ui.Win.Canvas().Overlays()
		parent := overlays.Top()
		var full image.Image
		var data []byte
		var err error
		ui.Async(func() error {
			full, data, err = p.Open()
			return nil
		}, func() {
			loading = false
			if overlays.Top() != parent {
				return
			}
			if err != nil {
				ui.Errf(fmt.Errorf("could not open the image: %w", err))
				return
			}
			showImage(ui, full, data)
		})
	})
}

// imageView keeps Copy and Escape local to the popup. The text selection
// and the message box behind it keep their own shortcuts.
type imageView struct {
	widget.BaseWidget
	scroll           *container.Scroll
	copyImage, close func()
}

func (v *imageView) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(NoScrollShadow(v.scroll))
}
func (*imageView) FocusGained()   {}
func (*imageView) FocusLost()     {}
func (*imageView) TypedRune(rune) {}
func (v *imageView) TypedKey(key *fyne.KeyEvent) {
	if key.Name == fyne.KeyEscape {
		v.close()
	}
}
func (v *imageView) TypedShortcut(shortcut fyne.Shortcut) {
	if _, ok := shortcut.(*fyne.ShortcutCopy); ok {
		v.copyImage()
	}
}

func showImage(ui *UI, full image.Image, data []byte) {
	pixels := full.Bounds().Size()
	img := canvas.NewImageFromImage(full)
	img.FillMode = canvas.ImageFillContain
	v := &imageView{scroll: container.NewScroll(img)}
	v.ExtendBaseWidget(v)
	var popup *widget.PopUp
	v.close = func() {
		ClosePopUp(popup)
		// The closing animation has its own picture.
		img.Image, data = nil, nil
	}
	closeButton := widget.NewButton("Close", v.close)
	zoom := widget.NewButton("Zoom in", nil)
	zoomed := false
	zoom.OnTapped = func() {
		zoomed = !zoomed
		if zoomed {
			w, h := float32(pixels.X), float32(pixels.Y)
			scale := max(1, 2*min(v.scroll.Size().Width/w, v.scroll.Size().Height/h))
			img.SetMinSize(fyne.NewSize(w*scale, h*scale))
			zoom.SetText("Fit")
		} else {
			img.SetMinSize(fyne.NewSize(1, 1))
			zoom.SetText("Zoom in")
		}
		v.scroll.Offset = fyne.Position{}
		v.scroll.Refresh()
		ui.Win.Canvas().Focus(v)
	}
	copyButton := widget.NewButton("Copy image", nil)
	v.copyImage = func() {
		if copyButton.Disabled() || data == nil {
			return
		}
		copyButton.Disable()
		copyButton.SetText("Copying…")
		raw := data // the viewer can close while the clipboard is busy
		var err error
		ui.Async(func() error {
			err = writeClipboardImage(raw)
			return nil
		}, func() {
			if data == nil {
				return
			}
			copyButton.Enable()
			if err != nil {
				copyButton.SetText("Copy image")
				ui.Errf(fmt.Errorf("could not copy the image: %w", err))
				return
			}
			copyButton.SetText("Copied")
			ui.Win.Canvas().Focus(v)
		})
	}
	copyButton.OnTapped = v.copyImage
	title := fmt.Sprintf("Image  ·  %d × %d", pixels.X, pixels.Y)
	popup = ui.showPreview(title, v, DialogButtons(closeButton, zoom, copyButton))
	ui.Win.Canvas().Focus(v)
}
