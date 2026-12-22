package backend

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // the kinds of image a chat holds
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// chatImageSide is the longest side an image is sent with. The agents shrink
// larger ones anyway, and refuse files past a few megabytes.
const chatImageSide = 2000

// chatImagesKept is how long a pasted image is kept: the agent reads it when
// the message is sent, and keeps its own copy.
const chatImagesKept = 7 * 24 * time.Hour

func chatImageDir() string { return filepath.Join(TempFolder(), "ez-worklog-chat") }

// SaveChatImage writes a pasted image to a temporary PNG, no larger than an
// agent takes, and returns its path. Ones from past weeks are deleted.
func SaveChatImage(data []byte) (string, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", errors.New("the clipboard image cannot be read")
	}
	if int64(config.Width)*int64(config.Height) > 64_000_000 {
		return "", errors.New("the image is too large to paste")
	}
	picture, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("the clipboard image cannot be read: %w", err)
	}
	picture = shrink(picture, chatImageSide)
	dir := chatImageDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	old, _ := os.ReadDir(dir)
	for _, f := range old {
		if info, err := f.Info(); err == nil && !f.IsDir() && strings.HasPrefix(f.Name(), "image-") && time.Since(info.ModTime()) > chatImagesKept {
			_ = os.Remove(filepath.Join(dir, f.Name()))
		}
	}
	f, err := os.CreateTemp(dir, "image-*.png")
	if err != nil {
		return "", err
	}
	err = png.Encode(f, picture)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// shrink scales a picture down until its longest side is side.
func shrink(picture image.Image, side int) image.Image {
	size := picture.Bounds().Size()
	longest := max(size.X, size.Y)
	if longest <= side {
		return picture
	}
	small := image.NewNRGBA(image.Rect(0, 0, max(1, size.X*side/longest), max(1, size.Y*side/longest)))
	draw.CatmullRom.Scale(small, small.Bounds(), picture, picture.Bounds(), draw.Src, nil)
	return small
}

// chatPictureSide is the longest side a saved message's image is shown with: a
// long chat holds dozens, and each would take megabytes in full.
const chatPictureSide = 360

// ChatPicture is an image in a saved message.
type ChatPicture struct {
	Small image.Image
	path  string // its own file, or
	data  []byte // its contents
}

// File is the image in full, as a file to open.
func (p ChatPicture) File() (string, error) {
	if p.path != "" {
		return p.path, nil
	}
	return SaveChatImage(p.data)
}

func (a attachment) picture() (ChatPicture, bool) {
	p := ChatPicture{path: a.path}
	raw, err := []byte(nil), error(nil)
	if a.path != "" {
		if info, statErr := os.Stat(a.path); statErr != nil || info.Size() > 40<<20 {
			return p, false
		}
		raw, err = os.ReadFile(a.path)
	} else {
		raw, err = base64.StdEncoding.DecodeString(a.data)
		p.data = raw
	}
	if err != nil {
		return p, false
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || int64(config.Width)*int64(config.Height) > 64_000_000 {
		return p, false
	}
	full, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return p, false
	}
	p.Small = shrink(full, chatPictureSide)
	return p, true
}
