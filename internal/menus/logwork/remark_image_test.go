package logwork

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"golang.design/x/clipboard"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

func TestPasteRemarkImageAndReopen(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	store := backend.NewStore(t.TempDir())
	ui := &shell.UI{Store: store, Win: app.NewWindow("remarks")}
	e := newRemarkEntry(ui)
	ui.Win.SetContent(e)
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	old := readClipboardImage
	defer func() { readClipboardImage = old }()
	readClipboardImage = func() ([]byte, error) { return data.Bytes(), nil }
	e.SetText("replace")
	e.TypedShortcut(&fyne.ShortcutSelectAll{})
	paste := &fyne.ShortcutPaste{Clipboard: app.Clipboard()}
	e.TypedShortcut(paste)
	if _, err := store.AppendRows([]backend.Row{{"remarks": e.Text}}); err != nil {
		t.Fatal(err)
	}
	reopened := backend.NewStore(store.Dir)
	rows, err := reopened.ReadRows()
	if err != nil || len(rows) != 1 {
		t.Fatalf("read saved draft: %v", err)
	}
	segments := shell.RemarkPreview(rows[0]["remarks"], reopened)
	if len(segments) == 0 {
		t.Fatal("empty preview")
	}
	img, ok := segments[0].Visual().(*canvas.Image)
	if !ok || img.FillMode != canvas.ImageFillContain || segments[0].Textual() != "Image Screenshot" {
		t.Fatalf("preview segment: %#v", segments[0])
	}
	content, err := os.ReadFile(img.File)
	if err != nil || !bytes.Equal(content, data.Bytes()) {
		t.Fatalf("reopened screenshot: %v", err)
	}
	inline := shell.RunAsyncInline
	shell.RunAsyncInline = true
	defer func() { shell.RunAsyncInline = inline }()
	ui.Win.Resize(fyne.NewSize(700, 480))
	segment := ui.PreviewRemarks(rows[0]["remarks"])[0]
	preview := segment.Visual()
	segment.Update(preview)
	ui.Win.SetContent(preview)
	test.Tap(preview.(fyne.Tappable))
	if c := ui.Win.Canvas(); c.Overlays().Top() == nil || c.Focused() == nil {
		t.Fatal("a pasted screenshot in Preview did not open")
	} else {
		c.Focused().TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	}
	ui.Win.SetContent(e)
	readClipboardImage = func() ([]byte, error) { return nil, clipboard.ErrNoData }
	app.Clipboard().SetContent("plain text")
	e.SetText("")
	e.TypedShortcut(paste)
	if e.Text != "plain text" {
		t.Fatalf("text paste: %q", e.Text)
	}
}
