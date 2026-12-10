package logwork

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"golang.design/x/clipboard"

	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// RemarkEntry continues Markdown lists when Enter is pressed in Write mode.
type RemarkEntry struct {
	widget.Entry
	ui *shell.UI
}

func (e *RemarkEntry) TypedShortcut(shortcut fyne.Shortcut) {
	paste, ok := shortcut.(*fyne.ShortcutPaste)
	if !ok || e.ui == nil || e.Disabled() || paste.Clipboard != fyne.CurrentApp().Clipboard() {
		e.Entry.TypedShortcut(shortcut)
		return
	}
	data, err := readClipboardImage()
	if err != nil {
		if errors.Is(err, clipboard.ErrNoData) || paste.Clipboard.Content() != "" {
			e.Entry.TypedShortcut(shortcut)
		} else {
			e.ui.Errf(err)
		}
		return
	}
	e.pasteImage(data)
}

var readClipboardImage = func() ([]byte, error) {
	if err := clipboard.Init(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return clipboard.Read(ctx, clipboard.FmtImage)
}

func (e *RemarkEntry) pasteImage(data []byte) {
	ref, err := e.ui.Store.SaveRemarkImage(data)
	if err != nil {
		e.ui.Errf(err)
		return
	}
	e.Entry.TypedShortcut(&fyne.ShortcutPaste{Clipboard: formatInsertion("![Screenshot](" + ref + ")")})
}

func newRemarkEntry(ui *shell.UI) *RemarkEntry {
	e := &RemarkEntry{ui: ui}
	e.MultiLine = true
	e.Wrapping = fyne.TextWrapWord
	e.ExtendBaseWidget(e)
	return e
}

var listStart = regexp.MustCompile(`^([ \t]*)([-*+]|[0-9]{1,9}[.)])([ \t]+)(?:\[([ xX])\]([ \t]+|$))?`)

// A fence can contain examples that look exactly like list items.
func inRemarkFence(before string) bool {
	fence := ""
	for line := range strings.SplitSeq(before, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || (line[0] != 96 && line[0] != '~') {
			continue
		}
		end := strings.TrimLeft(line, line[:1])
		run := line[:len(line)-len(end)]
		if len(run) < 3 {
			continue
		}
		if fence == "" {
			fence = run
		} else if strings.HasPrefix(run, fence) && end == "" {
			fence = ""
		}
	}
	return fence != ""
}

func (e *RemarkEntry) TypedKey(k *fyne.KeyEvent) {
	if (k.Name == fyne.KeyReturn || k.Name == fyne.KeyEnter) && !e.Disabled() && e.SelectedText() == "" {
		driver, ok := fyne.CurrentApp().Driver().(desktop.Driver)
		if (!ok || driver.CurrentKeyModifiers() == 0) && e.continueList() {
			return
		}
	}
	e.Entry.TypedKey(k)
}

func (e *RemarkEntry) continueList() bool {
	chars := []rune(e.Text)
	pos := e.CursorTextOffset()
	before := string(chars[:pos])
	start := strings.LastIndexByte(before, '\n') + 1
	left := before[start:]
	m := listStart.FindStringSubmatch(left)
	if m == nil || inRemarkFence(before[:start]) {
		return false
	}
	right, _, _ := strings.Cut(string(chars[pos:]), "\n")
	if strings.TrimSpace(left[len(m[0]):]+right) == "" && right == "" {
		// Select the empty marker so removing it is one undoable edit.
		shift := &fyne.KeyEvent{Name: desktop.KeyShiftLeft}
		e.KeyDown(shift)
		for range left {
			e.Entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyLeft})
		}
		e.KeyUp(shift)
		e.Entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyBackspace})
		return true
	}
	marker := m[2]
	if len(marker) > 1 {
		n, _ := strconv.Atoi(marker[:len(marker)-1])
		marker = strconv.Itoa(n+1) + marker[len(marker)-1:]
	}
	prefix := m[1] + marker + m[3]
	if m[4] != "" {
		prefix += "[ ] "
	}
	e.TypedShortcut(&fyne.ShortcutPaste{Clipboard: formatInsertion("\n" + prefix)})
	return true
}

// Measure the toolbar at its assigned width first. A split pane often needs
// two rows of icons, and the source or preview must start below the last row.
type remarkEditorLayout struct {
	entry *widget.Entry
}

func (l remarkEditorLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	bar, field := objects[0].MinSize(), l.entry.MinSize()
	return fyne.NewSize(max(bar.Width, field.Width), bar.Height+theme.Padding()+field.Height)
}

func (remarkEditorLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	header, field := objects[0], objects[1]
	header.Resize(fyne.NewSize(size.Width, 0))
	h := header.MinSize().Height
	header.Resize(fyne.NewSize(size.Width, h))
	top := h + theme.Padding()
	field.Move(fyne.NewPos(0, top))
	field.Resize(fyne.NewSize(size.Width, max(0, size.Height-top)))
}

func markdownField(entry *RemarkEntry, previewSource func(string) string) fyne.CanvasObject {
	focusEntry := func() {
		if c := fyne.CurrentApp().Driver().CanvasForObject(entry); c != nil {
			c.Focus(entry)
		}
	}
	tabs := shell.NewUnderlineTabs([]string{"Write", "Preview"}, nil)
	tabs.SetSelected("Write")
	track := shell.NewHoverTrack()
	controls := []fyne.CanvasObject{tabs}
	for _, tool := range remarkTools {
		// A bulk review already assigns one bullet to each line.
		if previewSource != nil && tool.prefix != "" && tool.name != "Task list" {
			continue
		}
		button := tool.button(func() {
			focusEntry()
			if tool.prefix != "" {
				formatRemarkLines(&entry.Entry, tool.prefix)
			} else {
				formatRemark(&entry.Entry, tool.name)
			}
		}, track)
		controls = append(controls, button)
	}
	header := container.New(&widgets.WrapRowLayout{}, controls...)
	// The gold hover is drawn behind the toolbar and slides from tool to tool.
	bar := track.Layer(header)
	editor := container.New(remarkEditorLayout{&entry.Entry}, bar, entry)
	var motion *widgets.Steady
	var preview *widget.RichText
	showSource := func(raw string) {
		if previewSource != nil {
			raw = previewSource(raw)
		}
		if entry.ui != nil {
			preview.Segments = shell.RemarkPreview(raw, entry.ui.Store)
		} else {
			preview.Segments = shell.RemarkSegments(raw)
		}
		preview.Refresh()
	}
	tabs.OnChanged = func(mode string) {
		if mode == "Write" {
			preview = nil
			header.Objects = controls
			editor.Objects[1] = entry
		} else {
			preview = widget.NewRichText()
			preview.Wrapping = fyne.TextWrapWord
			header.Objects = controls[:1]
			track.Clear()
			// Scroll outside the RichText. Its own Scroll keeps the row
			// pieces of its first layout, made before it had a width, so
			// lines past the first wrap vanish and blocks land below.
			editor.Objects[1] = shell.NoScrollShadow(container.NewVScroll(preview))
			showSource(entry.Text)
		}
		motion.Stop()
		if fyne.CurrentApp().Settings().ShowAnimations() {
			reveal := shell.NewReveal(editor.Objects[1])
			editor.Objects[1] = reveal
			reveal.SetShare(0)
			motion = widgets.NewSteady(shell.SlowFade, func(p float32) { reveal.SetShare(shell.EaseInOutCubic(p)) })
			motion.Start()
		}
		editor.Refresh()
		if mode == "Write" {
			focusEntry()
		} else if c := fyne.CurrentApp().Driver().CanvasForObject(editor); c != nil && c.Focused() == entry {
			c.Unfocus()
		}
	}
	changed := entry.OnChanged
	entry.OnChanged = func(raw string) {
		if changed != nil {
			changed(raw)
		}
		if preview != nil {
			if raw == "" {
				tabs.SetSelected("Write")
			} else {
				showSource(raw)
			}
		}
	}
	return editor
}

// Paste through the entry so wrapped selections, Unicode and the entry's
// undo history work as they do for typing. The OS clipboard stays untouched.
type formatInsertion string

func (i formatInsertion) Content() string { return string(i) }
func (formatInsertion) SetContent(string) {}

func formatRemark(entry *widget.Entry, style string) {
	selected := entry.SelectedText()
	// Spaces often come along with a word selected by mouse. Markdown
	// emphasis must touch the word on both sides.
	trimmed := strings.TrimSpace(selected)
	var leading, trailing string
	if trimmed != "" {
		left := strings.TrimLeftFunc(selected, unicode.IsSpace)
		leading = selected[:len(selected)-len(left)]
		trailing = left[len(trimmed):]
		selected = trimmed
	}
	var open, close string
	switch style {
	case "Bold":
		open, close = "**", "**"
	case "Italic":
		open, close = "*", "*"
	case "Strikethrough":
		open, close = "~~", "~~"
	case "Inline code":
		longest, run := 0, 0
		for _, r := range selected {
			if r == '`' {
				run++
				longest = max(run, longest)
			} else {
				run = 0
			}
		}
		open = strings.Repeat("`", longest+1)
		close = open
		if strings.HasPrefix(selected, "`") || strings.HasSuffix(selected, "`") {
			open += " "
			close = " " + close
		}
	case "Link":
		open, close = "[", "]()"
		selected = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`).Replace(selected)
	default:
		return
	}
	entry.TypedShortcut(&fyne.ShortcutPaste{Clipboard: formatInsertion(leading + open + selected + close + trailing)})
	// With no selection, type inside the new pair. A selected link label
	// is complete, so put the caret in its destination.
	back := 0
	if selected == "" {
		back = len(close)
	} else if style == "Link" {
		back = 1 + len([]rune(trailing))
	}
	for range back {
		entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyLeft})
	}
}
