package sessions

import (
	"fmt"
	"image/color"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// caption is a small line in a chat: a step, a note, a time.
func caption(text string, wrap bool) *widget.Label {
	l := widget.NewLabel(text)
	l.SizeName = theme.SizeNameCaptionText
	if wrap {
		l.Wrapping = fyne.TextWrapWord
	} else {
		l.Truncation = fyne.TextTruncateEllipsis
	}
	return l
}

// muted greys a caption so it steps back from the text around it, and stays
// readable. A label's own low importance is the disabled ink, which is not.
func muted(l *widget.Label) *container.ThemeOverride {
	return container.NewThemeOverride(l, widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: theme.Color(theme.ColorNamePlaceHolder)})
}

// indent keeps the user's messages to the right, no wider than they need, so
// the two sides of the conversation are told apart without reading them.
type indent struct {
	left  float32  // the share of the width always left free
	least float32  // the width its pictures take
	lines []string // its text, measured when laid out: the font can change
}

func (l indent) MinSize(objects []fyne.CanvasObject) fyne.Size {
	return objects[0].MinSize()
}

// natural is the width the message takes without wrapping.
func (l indent) natural() float32 {
	width := l.least
	for _, line := range l.lines {
		width = max(width, readingWidthOf(line)+2*theme.InnerPadding())
	}
	return width + 2*theme.Padding() + 2
}

func (l indent) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	x := max(size.Width*l.left, size.Width-l.natural())
	objects[0].Move(fyne.NewPos(x, 0))
	objects[0].Resize(fyne.NewSize(size.Width-x, size.Height))
}

// picture is an image in a saved message, small; a click opens it in full.
func picture(p backend.ChatPicture) fyne.CanvasObject {
	small := canvas.NewImageFromImage(p.Small)
	small.FillMode = canvas.ImageFillContain
	size := p.Small.Bounds().Size()
	small.SetMinSize(fyne.NewSize(pictureHeight*float32(size.X)/float32(max(size.Y, 1)), pictureHeight))
	return shell.NewCardTappable(small, func() {
		path, err := p.File()
		if err != nil {
			fyne.LogError("Cannot open the image", err)
			return
		}
		shell.OpenLink((&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}).String())
	})
}

const pictureHeight = 96

func userBubble(m backend.ChatMessage, images []string) fyne.CanvasObject {
	bg := canvas.NewRectangle(color.NRGBA{R: widgets.LogoGold.R, G: widgets.LogoGold.G, B: widgets.LogoGold.B, A: 40})
	bg.CornerRadius = shell.CellCornerRadius
	body := container.NewVBox()
	natural := float32(0)
	if len(images) > 0 {
		row := container.NewHBox()
		for _, path := range images {
			row.Add(thumbnail(path, pictureHeight))
		}
		body.Add(row)
		natural = row.MinSize().Width
	} else if len(m.Pictures) > 0 {
		row := container.NewHBox()
		for _, p := range m.Pictures {
			row.Add(picture(p))
		}
		body.Add(row)
		natural = row.MinSize().Width
	}
	if lost := m.Images - len(m.Pictures); len(images) == 0 && lost > 0 {
		attached := caption(fmt.Sprintf("%d image%s no longer here", lost, shell.Plural(lost)), true)
		natural = max(natural, 200)
		body.Add(muted(attached))
	}
	var lines []string
	if m.Text != "" {
		text := widget.NewLabel(m.Text)
		text.Wrapping = fyne.TextWrapWord
		body.Add(text)
		lines = strings.Split(m.Text, "\n")
	}
	return container.New(indent{left: 0.18, least: natural, lines: lines}, container.NewStack(bg, container.NewPadded(body)))
}

// codeBlock is a block of code in an answer. It wraps where Fyne's own scrolls
// sideways: a drag along it then selects its text.
type codeBlock struct{ widget.CodeBlockSegment }

func (c *codeBlock) Visual() fyne.CanvasObject {
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	bg.StrokeColor, bg.StrokeWidth = theme.Color(theme.ColorNameInputBorder), 1
	bg.CornerRadius = theme.Size(theme.SizeNameInputRadius)
	code := widget.NewLabelWithStyle(c.Text, fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
	code.Wrapping = fyne.TextWrapBreak
	return container.NewStack(bg, code)
}
func (*codeBlock) Update(fyne.CanvasObject) {}

// answer is what the agent wrote, as Markdown, with a button to copy it. log,
// when set, makes a worklog of it.
func answer(text string, log func()) fyne.CanvasObject {
	copied := shell.NewFadeIconButton(theme.ContentCopyIcon(), func() { fyne.CurrentApp().Clipboard().SetContent(text) })
	body := shell.RemarkBody(text, nil)
	for i, s := range body.Segments {
		if code, ok := s.(*widget.CodeBlockSegment); ok {
			body.Segments[i] = &codeBlock{*code}
		}
	}
	// The gutter keeps the copy button off the text, at every width.
	view := container.NewBorder(nil, nil, nil, container.NewVBox(copied), body)
	if log == nil {
		return view
	}
	return container.NewVBox(view, container.NewHBox(widget.NewButton("Create worklog", log)))
}

func noteLine(text string) fyne.CanvasObject {
	l := caption(text, true)
	l.TextStyle.Italic = true
	l.Alignment = fyne.TextAlignCenter
	return muted(l)
}

// steps is a run of things the agent did between two messages, folded to one
// line: a long task runs hundreds.
type steps struct {
	view    *fyne.Container
	head    *widget.Label
	lines   *fyne.Container
	count   int
	waiting []backend.ChatMessage // lines not drawn while the fold is shut
	over    *container.ThemeOverride
	open    bool
}

func stepText(m backend.ChatMessage) string {
	if m.Text == "" {
		return m.Tool
	}
	return m.Tool + "  " + m.Text
}

func newSteps(relayout func(final bool, chain ...fyne.CanvasObject)) *steps {
	s := &steps{head: caption("", false), lines: container.New(layout.NewCustomPaddedVBoxLayout(0))}
	head, area := shell.CollapseLine(muted(s.head), nil, s.lines, false, 0, func(open bool) {
		s.open = open
		if open {
			s.draw()
		}
	}, func(final bool) { relayout(final, s.view) })
	s.view = container.New(layout.NewCustomPaddedVBoxLayout(0), head, area)
	s.over = read(s.view)
	return s
}

func (s *steps) add(m backend.ChatMessage) {
	s.count++
	s.waiting = append(s.waiting, m)
	s.head.SetText(fmt.Sprintf("%d step%s · %s", s.count, shell.Plural(s.count), stepText(m)))
	if s.open {
		s.draw()
	}
}

func (s *steps) draw() {
	for _, m := range s.waiting {
		s.lines.Add(muted(caption(stepText(m), true)))
	}
	s.waiting = nil
	s.over.Refresh() // the new lines take the reading theme
}

// thread is a chat's messages, oldest first.
type thread struct {
	box *fyne.Container
	// run is the steps still being added to; a message ends it.
	run      *steps
	relayout func(final bool, chain ...fyne.CanvasObject)
	// log makes a worklog of an answer; link is the issue the user last named.
	// Nil where none is offered.
	log    func(answer, link string)
	link   string
	asked  bool // the user's last message asked for a worklog
	logged bool // the last answer was one
}

func newThread(relayout func(final bool, chain ...fyne.CanvasObject), log func(answer, link string)) *thread {
	return &thread{box: container.NewVBox(), relayout: relayout, log: log}
}

func (t *thread) add(m backend.ChatMessage, images []string) {
	if m.Role == backend.RoleTool {
		if t.run == nil {
			t.run = newSteps(t.relayout)
			t.box.Add(t.run.over)
		}
		t.run.add(m)
		return
	}
	t.run = nil
	switch m.Role {
	case backend.RoleUser:
		t.asked = strings.Contains(strings.ToLower(m.Text), "worklog")
		if link := backend.LastIssueURL(m.Text); link != "" {
			t.link = link
		}
		t.box.Add(read(userBubble(m, images)))
	case backend.RoleAgent:
		var log func()
		// A worklog, or a new version of the one before it.
		if t.log != nil && (t.asked || t.logged) && looksLikeWorklog(m.Text) {
			t.logged = true
			link := t.link
			log = func() { t.log(m.Text, link) }
		}
		t.box.Add(read(answer(m.Text, log)))
	default:
		if strings.TrimSpace(m.Text) != "" {
			t.box.Add(read(noteLine(m.Text)))
		}
	}
}

// readingTheme sets the messages a size up from the app's text, in a font
// picked for reading (Settings > EZ Chats, Segoe UI unless it names another),
// with more room between their lines: a long answer at the app's own size and
// font, its lines close together, was hard going.
type readingTheme struct{ fyne.Theme }

func (t readingTheme) Size(name fyne.ThemeSizeName) float32 {
	switch name {
	case theme.SizeNameText, theme.SizeNameCaptionText:
		return t.Theme.Size(name) + 1
	case theme.SizeNameLineSpacing: // between paragraphs
		return t.Theme.Size(name) + 4
	}
	return t.Theme.Size(name)
}

func (t readingTheme) Font(style fyne.TextStyle) fyne.Resource {
	if f := chatFont.Load().font(style); f != nil {
		return f
	}
	return t.Theme.Font(style)
}

// WorklogTextFont is the font the patched Fyne sets and measures the messages
// in; nil leaves the app's (see _fynepatch/widget/worklog_text_font.go). Fyne
// alone draws an override's font but measures in the app's, which broke lines
// in the wrong places.
func (readingTheme) WorklogTextFont(style fyne.TextStyle) fyne.Resource {
	return chatFont.Load().font(style)
}

// WorklogWrapSpacing is what the patched Fyne leaves between the lines one
// paragraph wraps onto; nothing, as Fyne does, in the rest of the app (see
// _fynepatch/widget/worklog_wrap_spacing.go).
func (readingTheme) WorklogWrapSpacing() float32 { return 4 }

// readingSize is the messages' text size.
func readingSize() float32 { return readingTheme{theme.Current()}.Size(theme.SizeNameText) }

// readingWidthOf is how wide a line of plain text is in the messages.
func readingWidthOf(text string) float32 {
	size, _ := fyne.CurrentApp().Driver().RenderedTextSize(text, readingSize(), fyne.TextStyle{}, chatFont.Load().font(fyne.TextStyle{}))
	return size.Width
}

// read sets one message in the reading theme. Each has its own: Fyne gives an
// override's theme to what it holds when it is refreshed, so one around the
// whole thread missed every message added after.
func read(message fyne.CanvasObject) *container.ThemeOverride {
	return container.NewThemeOverride(message, readingTheme{theme.Current()})
}

// face is a font the messages are set in, read from its files.
type face struct {
	regular, bold, italic, boldItalic fyne.Resource
}

// chatFont is the font the messages are set in, nil for the app's own. faces
// are those read so far, by name, so the files are read once.
var (
	chatFont atomic.Pointer[face]
	faces    = map[string]*face{}
)

// font is the file for text of that style, nil where the app's font is used:
// for code, symbols, and every style when no font is picked.
func (f *face) font(style fyne.TextStyle) fyne.Resource {
	if f == nil || style.Monospace || style.Symbol {
		return nil
	}
	switch {
	case style.Bold && style.Italic && f.boldItalic != nil:
		return f.boldItalic
	case style.Bold && f.bold != nil:
		return f.bold
	case style.Italic && !style.Bold && f.italic != nil:
		return f.italic
	}
	return f.regular
}

// useChatFont sets the messages in the font Settings names, and says whether
// that changed it.
func useChatFont(name string) bool {
	var picked *face
	if font, ok := backend.ChatFontNamed(name); ok {
		var known bool
		if picked, known = faces[font.Name]; !known {
			picked = readFace(font)
			faces[font.Name] = picked
		}
	}
	return chatFont.Swap(picked) != picked
}

// readFace reads a font's files; nil when its regular face cannot be read, and
// the app's font is used.
func readFace(font backend.ChatFont) *face {
	load := func(path string) fyne.Resource {
		if path == "" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			fyne.LogError("Cannot read the chat font", err)
			return nil
		}
		return fyne.NewStaticResource(filepath.Base(path), data)
	}
	f := &face{regular: load(font.Regular)}
	if f.regular == nil {
		return nil
	}
	f.bold, f.italic, f.boldItalic = load(font.Bold), load(font.Italic), load(font.BoldItalic)
	return f
}
