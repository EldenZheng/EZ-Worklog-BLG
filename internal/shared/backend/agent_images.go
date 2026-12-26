package backend

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // the kinds of image a chat holds
	_ "image/jpeg"
	"image/png"
	"io"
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
	if !chatImageFits(config) {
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

// ChatPictureAt refers to an image just pasted or sent in a live chat.
func ChatPictureAt(path string) ChatPicture { return ChatPicture{path: path} }

func chatImageFits(config image.Config) bool {
	return config.Height > 0 && config.Width > 0 && config.Width <= 64_000_000/config.Height
}

// Open decodes the image and returns the same bytes for the clipboard. A
// saved message can contain the image itself. It needs no temporary file.
// Recheck files on every open as they can change after the thumbnail is drawn.
func (p ChatPicture) Open() (image.Image, []byte, error) {
	raw := p.data
	if p.path != "" {
		f, err := os.Open(p.path)
		if err != nil {
			return nil, nil, err
		}
		defer f.Close()
		const limit = 40 << 20
		info, err := f.Stat()
		if err != nil {
			return nil, nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > limit {
			return nil, nil, errors.New("expected an image file of at most 40 MB")
		}
		raw = make([]byte, info.Size())
		if _, err = io.ReadFull(f, raw); err != nil {
			return nil, nil, err
		}
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	if !chatImageFits(config) {
		return nil, nil, errors.New("the image is too large to open")
	}
	full, _, err := image.Decode(bytes.NewReader(raw))
	return full, raw, err
}

// loadPictures is shared by history and messages sent from another device.
// Leave local paths from a remote input alone until reading saved history.
func (m *ChatMessage) loadPictures(history bool) {
	for _, a := range m.attached {
		if !history && a.path != "" {
			continue
		}
		if p, ok := a.picture(); ok {
			m.Pictures = append(m.Pictures, p)
		}
	}
	m.attached = nil
}

func (a attachment) picture() (ChatPicture, bool) {
	p := ChatPictureAt(a.path)
	if a.path == "" {
		data, err := base64.StdEncoding.DecodeString(a.data)
		if err != nil {
			return p, false
		}
		p.data = data
	}
	full, _, err := p.Open()
	if err != nil {
		return p, false
	}
	p.Small = shrink(full, chatPictureSide)
	return p, true
}

// Only accept actual data URLs. Displaying a conversation must never fetch
// an image from a URL supplied in the transcript.
func imageData(url string) string {
	kind, data, ok := strings.Cut(url, ";base64,")
	if ok && strings.HasPrefix(kind, "data:image/") {
		return data
	}
	return ""
}

func missingPictures(items []attachment) []*attachment {
	var missing []*attachment
	for i, a := range items {
		if a.path == "" {
			continue
		}
		if _, err := os.Stat(a.path); os.IsNotExist(err) {
			missing = append(missing, &items[i])
		}
	}
	return missing
}

// A Codex UserMessage names a local file. The user input immediately before
// it can also contain the picture between <image ... path="..."> and </image>.
// Match the path, never just the position, and never recreate a cleared file.
func recoverCodexImages(line []byte, missing []*attachment) {
	if !bytes.Contains(line, []byte(`"input_image"`)) {
		return
	}
	var record struct {
		Type    string
		Payload struct {
			Type, Role string
			Content    []struct {
				Type, Text string
				URL        string `json:"image_url"`
			}
		}
	}
	if json.Unmarshal(line, &record) != nil || record.Type != "response_item" ||
		record.Payload.Type != "message" || record.Payload.Role != "user" {
		return
	}
	parts := record.Payload.Content
	for i, part := range parts {
		if part.Type != "input_image" || i == 0 || parts[i-1].Type != "input_text" {
			continue
		}
		tag := parts[i-1].Text
		if !strings.HasPrefix(tag, "<image ") {
			continue
		}
		for _, a := range missing {
			if a.path != "" && strings.HasSuffix(tag, ` path="`+a.path+`">`) {
				if data := imageData(part.URL); data != "" {
					*a = attachment{data: data}
				}
			}
		}
	}
}
