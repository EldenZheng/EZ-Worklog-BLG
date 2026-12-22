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
