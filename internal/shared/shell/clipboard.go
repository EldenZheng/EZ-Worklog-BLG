package shell

import (
	"context"
	"time"

	"golang.design/x/clipboard"
)

// ReadClipboardImage is the image on the system's clipboard, as PNG, or
// clipboard.ErrNoData when it holds none. Fyne's own clipboard has only text.
func ReadClipboardImage() ([]byte, error) {
	if err := clipboard.Init(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return clipboard.Read(ctx, clipboard.FmtImage)
}

// WriteClipboardImage puts the picture itself on the system clipboard.
// The clipboard library converts other supported image formats to PNG.
func WriteClipboardImage(data []byte) error {
	if err := clipboard.Init(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := clipboard.Write(ctx, clipboard.FmtImage, data)
	return err
}
