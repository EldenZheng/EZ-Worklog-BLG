package logwork

import (
	"image/color"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/shell"
)

type remarkTool struct {
	name   string
	icon   fyne.Resource
	prefix string // line-oriented Markdown command, empty for an inline style
}

type remarkToolButton struct {
	widget.Button
	tip *shell.TipCaption
}

// button is the tool as its toolbar holds it. Its own hover wash is left
// out: the toolbar's gold hover (track) slides from tool to tool instead.
func (tool remarkTool) button(action func(), track *shell.HoverTrack) fyne.CanvasObject {
	b := &remarkToolButton{}
	b.Icon, b.OnTapped = tool.icon, action
	b.ExtendBaseWidget(b)
	quiet := container.NewThemeOverride(shell.QuietButtonControl(b, &b.Button), noHoverWash{Theme: theme.Current()})
	b.tip = shell.NewTipCaption(quiet, tool.name, func() { b.Tapped(nil) })
	b.tip.Body = widget.NewLabel(tool.name)
	if track != nil {
		track.Member(b.tip)
	}
	return b.tip
}

func (b *remarkToolButton) AccessibilityLabel() string { return b.tip.Text }

// The button takes the pointer, so it passes it on to its caption, which
// lights the track and keeps it lit while its tooltip is up.
func (b *remarkToolButton) MouseIn(e *desktop.MouseEvent) {
	b.Button.MouseIn(e)
	b.tip.MouseIn(e)
}

func (b *remarkToolButton) MouseOut() {
	b.Button.MouseOut()
	b.tip.MouseOut()
}

// noHoverWash drops a button's own hover, for a row that shares one gold
// hover. A hovered quiet button fills with the button colour, which the app
// paints solid gold, under the hover wash: both go.
type noHoverWash struct{ fyne.Theme }

func (t noHoverWash) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	if name == theme.ColorNameHover || name == theme.ColorNameButton {
		return color.Transparent
	}
	return t.Theme.Color(name, variant)
}

// Each path is drawn in the same 16-point grid as the app's external link.
func remarkIcon(name, path string) fyne.Resource {
	return fyne.NewStaticResource(name+".svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16"><path fill="none" stroke="#cda236" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" d="`+path+`"/></svg>`))
}

var remarkTools = []remarkTool{
	{"Heading", remarkIcon("heading", "M3 3v10M13 3v10M3 8h10"), "### "},
	{"Bold", remarkIcon("bold", "M4.5 2.5h4a2.75 2.75 0 0 1 0 5.5h-4zm0 5.5h4.8a2.75 2.75 0 0 1 0 5.5H4.5z"), ""},
	{"Italic", remarkIcon("italic", "M7 2.5h5.5M3.5 13.5H9M10 2.5l-4.5 11"), ""},
	{"Strikethrough", remarkIcon("strikethrough", "M12 4.5c-1-3-8-3-8 .5 0 1.4 1.4 2.1 3.5 2.8M9 8.3c2 .6 3 1.4 3 2.7 0 3.5-7.2 3.2-8 .4M1.5 8h13"), ""},
	{"Quote", remarkIcon("quote", "M2.5 3v10M6 4h8M6 8h8M6 12h5"), "> "},
	{"Inline code", remarkIcon("code", "M5.5 4.5 2 8l3.5 3.5M10.5 4.5 14 8l-3.5 3.5"), ""},
	{"Link", remarkIcon("link", "M6 6 8.5 3.5a3 3 0 0 1 4.2 4.2l-2.3 2.4M10 10l-2.5 2.5a3 3 0 0 1-4.2-4.2L5.6 6M6 10l4-4"), ""},
	{"Bulleted list", remarkIcon("bulleted-list", "M2 4h.4M2 8h.4M2 12h.4M6 4h8M6 8h8M6 12h8"), "- "},
	{"Numbered list", remarkIcon("numbered-list", "M1.8 3.5 3 2.5v4M1.9 6.5h2.2M1.8 10c0-1.8 3.2-1.8 2.4.1l-2.4 3h2.7M7 4.5h7M7 11h7"), "1. "},
	{"Task list", remarkIcon("task-list", "M1.5 4 3 5.5 5.5 2.5M1.5 9.5h4v4h-4zM8 4.5h6M8 11.5h6"), "- [ ] "},
}

// Apply a block marker to each selected line. A block inserted in running
// prose gets its own line so its marker is recognized in Preview and on GitHub.
func formatRemarkLines(entry *widget.Entry, prefix string) {
	selected := entry.SelectedText()
	if selected != "" {
		entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyBackspace})
	}
	pos := entry.CursorTextOffset()
	existing := []rune(entry.Text)
	lines := strings.Split(strings.TrimSuffix(selected, "\n"), "\n")
	for i, line := range lines {
		marker := prefix
		if prefix == "- [ ] " || prefix == "- " || prefix == "1. " {
			if bullet, rest, ok := strings.Cut(line, " "); ok && (bullet == "-" || bullet == "*" || bullet == "+") {
				line = rest
			}
		}
		if prefix == "1. " {
			marker = strconv.Itoa(i+1) + ". "
		}
		lines[i] = marker + line
	}
	block := strings.Join(lines, "\n")
	if pos > 0 && existing[pos-1] != '\n' {
		block = "\n" + block
	}
	newline := strings.HasSuffix(selected, "\n") || (pos < len(existing) && existing[pos] != '\n')
	if newline {
		block += "\n"
	}
	entry.TypedShortcut(&fyne.ShortcutPaste{Clipboard: formatInsertion(block)})
	if newline && selected == "" {
		entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyLeft})
	}
}
