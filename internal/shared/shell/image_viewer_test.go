package shell

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
)

func TestImageViewerCopiesTheDisplayedImage(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	oldWrite, inline := writeClipboardImage, RunAsyncInline
	defer func() { writeClipboardImage, RunAsyncInline = oldWrite, inline }()
	RunAsyncInline = true
	var copies int
	var original bytes.Buffer
	full := image.NewNRGBA(image.Rect(0, 0, 1400, 700))
	full.Set(1138, 21, color.White)
	if err := png.Encode(&original, full); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "test.png")
	if err := os.WriteFile(path, original.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	writeClipboardImage = func(raw []byte) error {
		copies++
		if !bytes.Equal(raw, original.Bytes()) {
			t.Error("did not copy the full image")
		}
		return nil
	}
	ui := &UI{Win: app.NewWindow("images")}
	small := canvas.NewImageFromImage(image.NewNRGBA(image.Rect(0, 0, 100, 50)))
	button := ui.ImageButton(small, backend.ChatPictureAt(path))
	ui.Win.SetContent(button)
	ui.Win.Resize(fyne.NewSize(680, 440))
	test.Tap(button.(fyne.Tappable))
	c := ui.Win.Canvas()
	v, ok := c.Focused().(*imageView)
	if !ok || c.Overlays().Top() == nil {
		t.Fatalf("image did not open with keyboard focus, got %T", c.Focused())
	}
	img := v.scroll.Content.(*canvas.Image)
	if img.Image.Bounds() != full.Bounds() || img.Size() != v.scroll.Size() {
		t.Fatalf("image %v in %v", img.Size(), v.scroll.Size())
	}
	// Copy exactly what was opened even if its temporary file went away.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	tap := func(label string) {
		t.Helper()
		var button *widget.Button
		var visit func(fyne.CanvasObject)
		visit = func(o fyne.CanvasObject) {
			switch obj := o.(type) {
			case *widget.Button:
				if obj.Text == label {
					button = obj
				}
			case *fyne.Container:
				for _, child := range obj.Objects {
					visit(child)
				}
			case fyne.Widget:
				for _, child := range test.WidgetRenderer(obj).Objects() {
					visit(child)
				}
			}
		}
		visit(c.Overlays().Top())
		if button == nil {
			t.Fatalf("missing %q", label)
		}
		test.Tap(button)
	}
	tap("Zoom in")
	if img.Size().Width < 1400 || v.scroll.Size().Width >= 680 {
		t.Fatalf("zoom did not stay in the viewport: %v in %v", img.Size(), v.scroll.Size())
	}
	tap("Fit")
	if img.Size() != v.scroll.Size() {
		t.Fatal("did not fit back into the window")
	}
	tap("Copy image")
	v.TypedShortcut(&fyne.ShortcutCopy{Clipboard: app.Clipboard()})
	if copies != 2 {
		t.Fatalf("button and shortcut gave %d copies", copies)
	}
	v.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	if c.Overlays().Top() != nil || img.Image != nil {
		t.Fatal("the popup or its full-size image was kept after closing")
	}
}
