package sessions

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"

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
	x := min(max(size.Width*l.left, size.Width-l.natural()), max(size.Width-objects[0].MinSize().Width, 0))
	objects[0].Move(fyne.NewPos(x, 0))
	objects[0].Resize(fyne.NewSize(size.Width-x, size.Height))
}

// picture is an image in a saved message, small; a click opens it in full.
func picture(ui *shell.UI, p backend.ChatPicture) fyne.CanvasObject {
	small := canvas.NewImageFromImage(p.Small)
	small.FillMode = canvas.ImageFillContain
	size := p.Small.Bounds().Size()
	width := pictureHeight * float32(size.X) / float32(max(size.Y, 1))
	small.SetMinSize(fyne.NewSize(min(width, 2*pictureHeight), pictureHeight))
	return ui.ImageButton(small, p)
}

const pictureHeight = 96

func userBubble(ui *shell.UI, m backend.ChatMessage, images []string) fyne.CanvasObject {
	bg := canvas.NewRectangle(color.NRGBA{R: widgets.LogoGold.R, G: widgets.LogoGold.G, B: widgets.LogoGold.B, A: 40})
	bg.CornerRadius = shell.CellCornerRadius
	body := container.NewVBox()
	natural := float32(0)
	if len(images) > 0 {
		row := container.New(&chatWrapRow{})
		for _, path := range images {
			row.Add(thumbnail(ui, path, pictureHeight))
		}
		body.Add(row)
		natural = 1.5 * pictureHeight * float32(len(images))
	} else if len(m.Pictures) > 0 {
		row := container.New(&chatWrapRow{})
		for _, p := range m.Pictures {
			image := picture(ui, p)
			row.Add(image)
			natural += image.MinSize().Width
		}
		body.Add(row)
	}
	if lost := m.Images - len(m.Pictures); len(images) == 0 && lost > 0 {
		attached := caption(fmt.Sprintf("%d image%s no longer here", lost, shell.Plural(lost)), true)
		natural = max(natural, 200)
		body.Add(muted(attached))
	}
	if m.Earlier != "" {
		natural = max(natural, 200)
		body.Add(muted(caption("Sent with the earlier chat", true)))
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

// agentBubble stands what the agent wrote on black, so an answer is told from
// the panel, the steps and the notes around it. side is at its right, clear of
// the text at every width; foot, when set, below it.
func agentBubble(body, side, foot fyne.CanvasObject) fyne.CanvasObject {
	bg := canvas.NewRectangle(bubbleInk())
	bg.CornerRadius = shell.CellCornerRadius
	return container.NewStack(bg, container.NewPadded(container.NewBorder(nil, foot, nil, container.NewVBox(side), body)))
}

// bubbleInk is an agent's bubble: black, or white where the text is dark.
func bubbleInk() color.Color {
	if shell.DarkSurface(theme.Current(), fyne.CurrentApp().Settings().ThemeVariant()) {
		return color.Black
	}
	return color.White
}

// writingBubble is the answer still being written: the bubble it will stand in,
// with the copy button's room kept, so its lines break where they will.
func writingBubble(text *widget.Label) fyne.CanvasObject {
	room := canvas.NewRectangle(color.Transparent)
	room.SetMinSize(shell.NewFadeIconButton(theme.ContentCopyIcon(), nil).MinSize())
	return agentBubble(text, room, nil)
}

// answer is what the agent wrote, as Markdown, with a button to copy it, and
// below it the buttons that do something with it, if any.
func answer(text string, buttons ...fyne.CanvasObject) fyne.CanvasObject {
	copied := shell.NewFadeIconButton(theme.ContentCopyIcon(), func() { fyne.CurrentApp().Clipboard().SetContent(text) })
	body := shell.RemarkBody(text, nil)
	for i, s := range body.Segments {
		if code, ok := s.(*widget.CodeBlockSegment); ok {
			body.Segments[i] = &codeBlock{*code}
		}
	}
	if len(buttons) == 0 {
		return agentBubble(body, copied, nil)
	}
	// In line with the text, whose own inset a button does not have.
	inset := layout.NewCustomPaddedLayout(0, theme.InnerPadding()-theme.Padding(), theme.InnerPadding(), 0)
	return agentBubble(body, copied, container.New(inset, container.New(&chatWrapRow{}, buttons...)))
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
	ui  *shell.UI
	box *fyne.Container
	// run is the steps still being added to; a message ends it.
	run      *steps
	relayout func(final bool, chain ...fyne.CanvasObject)
	// log makes a worklog of an answer; link is the issue the user last named.
	// Nil where none is offered.
	log func(answer, link string)
	// keep offers to save the files and folders an answer names, nil when they
	// all are.
	keep   func(paths []string) fyne.CanvasObject
	link   string
	asked  bool     // the user's last message asked for a worklog
	recent []string // bounded text for /btw, without images or tool output
}

func newThread(relayout func(final bool, chain ...fyne.CanvasObject)) *thread {
	return &thread{box: container.NewVBox(), relayout: relayout}
}

func (t *thread) add(m backend.ChatMessage, images []string) {
	t.remember(m)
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
		t.box.Add(read(userBubble(t.ui, m, images)))
	case backend.RoleAgent:
		var buttons []fyne.CanvasObject
		// Only an answer to a message that asks for a worklog is one: another
		// that lists points is the agent talking about the work.
		if t.log != nil && t.asked && looksLikeWorklog(m.Text) {
			link := t.link
			buttons = append(buttons, widget.NewButton("Create worklog", func() { t.log(m.Text, link) }))
		}
		if t.keep != nil && len(m.Paths) > 0 {
			if b := t.keep(m.Paths); b != nil {
				buttons = append(buttons, b)
			}
		}
		t.box.Add(read(answer(m.Text, buttons...)))
	default:
		if strings.TrimSpace(m.Text) != "" {
			t.box.Add(read(noteLine(m.Text)))
		}
	}
}

// readingTheme sets the messages a size up from the app's text, in a
// terminal's font, with more room between their lines: a long answer at the
// app's own size and font, its lines close together, was hard going.
type readingTheme struct{ chatTheme }

func (t readingTheme) Size(name fyne.ThemeSizeName) float32 {
	switch name {
	case theme.SizeNameText, theme.SizeNameCaptionText:
		return t.Theme.Size(name) + 1
	case theme.SizeNameLineSpacing: // between paragraphs
		return t.Theme.Size(name) + 4
	}
	return t.Theme.Size(name)
}

// WorklogWrapSpacing is what the patched Fyne leaves between the lines one
// paragraph wraps onto; nothing, as Fyne does, in the rest of the app (see
// _fynepatch/widget/worklog_wrap_spacing.go).
func (readingTheme) WorklogWrapSpacing() float32 { return 4 }

// writingTheme sets the message box in the messages' font, with a terminal's
// block cursor.
type writingTheme struct{ chatTheme }

// WorklogBlockCursor is read by the patched Fyne (see
// _fynepatch/widget/worklog_block_cursor.go).
func (writingTheme) WorklogBlockCursor() bool { return true }

// chatTheme is the app's theme in the chats' font.
type chatTheme struct{ fyne.Theme }

func (t chatTheme) Font(style fyne.TextStyle) fyne.Resource {
	if f := chatFont().font(style); f != nil {
		return f
	}
	return t.Theme.Font(style)
}

// WorklogTextFont is the font the patched Fyne sets and measures the messages
// in; nil leaves the app's (see _fynepatch/widget/worklog_text_font.go). Fyne
// alone draws an override's font but measures in the app's, which broke lines
// in the wrong places.
func (chatTheme) WorklogTextFont(style fyne.TextStyle) fyne.Resource {
	return chatFont().font(style)
}

// readingSize is the messages' text size.
func readingSize() float32 {
	return readingTheme{chatTheme{theme.Current()}}.Size(theme.SizeNameText)
}

// readingWidthOf is how wide a line of plain text is in the messages.
func readingWidthOf(text string) float32 {
	size, _ := fyne.CurrentApp().Driver().RenderedTextSize(text, readingSize(), fyne.TextStyle{}, chatFont().font(fyne.TextStyle{}))
	return size.Width
}

// read sets one message in the reading theme. Each has its own: Fyne gives an
// override's theme to what it holds when it is refreshed, so one around the
// whole thread missed every message added after.
func read(message fyne.CanvasObject) *container.ThemeOverride {
	return container.NewThemeOverride(message, readingTheme{chatTheme{theme.Current()}})
}

// face is a font the messages are set in, read from its files.
type face struct {
	regular, bold, italic, boldItalic fyne.Resource
}

// heavy is a variable font drawn bold, from the file that holds its every
// weight (see _fynepatch/internal/painter/worklog_font_weight.go). Fyne tells
// fonts apart by name.
type heavy struct{ fyne.Resource }

func (h heavy) Name() string         { return "bold " + h.Resource.Name() }
func (heavy) WorklogWeight() float32 { return 700 }

// chatFont is the font the chats are set in, its files read once: a terminal's,
// or nil for the app's own where there is none.
var chatFont = sync.OnceValue(func() *face {
	font, ok := backend.TerminalFont()
	if !ok {
		return nil
	}
	return readFace(font)
})

// font is the file for text of that style, nil where the app's font is used:
// for code, symbols, and every style where there is no terminal's font.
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
	if font.Bold == font.Regular {
		f.bold = heavy{f.regular}
	} else {
		f.bold = load(font.Bold)
	}
	f.italic, f.boldItalic = load(font.Italic), load(font.BoldItalic)
	return f
}
