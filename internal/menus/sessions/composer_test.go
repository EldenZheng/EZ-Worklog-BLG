package sessions

import (
	"image/color"
	"math"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

type composerKeys struct {
	fyne.Driver
	mods fyne.KeyModifier
}

func (d *composerKeys) CurrentKeyModifiers() fyne.KeyModifier { return d.mods }
func (*composerKeys) CreateSplashWindow() fyne.Window         { return nil }
func (*composerKeys) HasSecondaryDisplay() bool               { return false }

func TestNewChatEnterStartsAndShiftEnterAddsALine(t *testing.T) {
	p, started := testPage(t)
	p.app = &backend.AppSource{Dir: t.TempDir()}
	a := fyne.CurrentApp()
	d := &composerKeys{Driver: a.Driver()}
	fyne.SetCurrentApp(&heldApp{App: a, driver: d})
	t.Cleanup(func() { fyne.SetCurrentApp(a) })
	p.showStart(shell.SessionIssue{}, "first line")
	f := p.starting
	e := f.message.entry
	e.CursorColumn = len(e.Text)
	d.mods = fyne.KeyModifierShift
	e.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if e.Text != "first line\n" || len(*started) != 0 {
		t.Fatalf("Shift+Enter left %q and started %d chats", e.Text, len(*started))
	}
	test.Type(e, "second line")
	d.mods = 0
	e.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEnter})
	if len(*started) != 1 || p.starting != nil || p.open == nil {
		t.Fatalf("Enter started %d chats and left the form open: %t", len(*started), p.starting != nil)
	}
}

// drawnBox is what the message box draws: its rows of text, or the
// placeholder's while it is empty, its cursor, and the letter on a block.
type drawnBox struct {
	rows   []*canvas.Text
	cursor *canvas.Rectangle
	letter *canvas.Text
}

func boxDrawn(e *messageEntry) drawnBox {
	var scroll fyne.Widget
	for _, o := range test.WidgetRenderer(e).Objects() {
		if w, ok := o.(fyne.Widget); ok && scroll == nil {
			scroll = w
		}
	}
	content := test.WidgetRenderer(scroll).Objects()[0].(fyne.Widget)
	var d drawnBox
	for _, o := range test.WidgetRenderer(content).Objects() {
		switch x := o.(type) {
		case *widget.RichText:
			if x.Visible() {
				d.rows = nil
				for _, row := range test.WidgetRenderer(x).Objects() {
					d.rows = append(d.rows, row.(*canvas.Text))
				}
			}
		case *canvas.Rectangle:
			d.cursor = x
		case *canvas.Text:
			if x.Visible() {
				d.letter = x
			}
		}
	}
	return d
}

func widthIn(row *canvas.Text, text string) float32 {
	size, _ := fyne.CurrentApp().Driver().RenderedTextSize(text, row.TextSize, row.TextStyle, row.FontSource)
	return size.Width
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 0.6 }

// terminalFont is the terminal's font the chats are set in on this computer.
func terminalFont(t *testing.T) string {
	t.Helper()
	f, ok := backend.TerminalFont()
	if !ok {
		t.Skip("no terminal font installed here")
	}
	return f.Name
}

// The message box is set in the messages' font, and shows where it is as a
// terminal does: a gold block on the letter the next one goes before, that
// letter dark on it, and one letter wide after the last.
func TestMessageBoxHasATerminalsFontAndCursor(t *testing.T) {
	font := terminalFont(t)
	p, _ := testPage(t)
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
	e := p.open.composer.entry
	// check says the block is on letter col of row, on what it holds there.
	check := func(when string, row, col int, on string) {
		t.Helper()
		d := boxDrawn(e)
		line := d.rows[row]
		if line.FontSource == nil || line.FontSource != chatFont().regular {
			t.Fatalf("%s, the text is not set in %s", when, font)
		}
		letters := []rune(line.Text)
		if !d.cursor.Visible() || d.cursor.FillColor != color.Color(widgets.LogoGold) {
			t.Errorf("%s, the block is not solid gold: %v", when, d.cursor.FillColor)
		}
		if at := line.Position().AddXY(widthIn(line, string(letters[:col])), 0); !near(d.cursor.Position().X, at.X) || !near(d.cursor.Position().Y, at.Y) {
			t.Errorf("%s, the block is at %v, letter %d at %v", when, d.cursor.Position(), col, at)
		}
		if w, h := widthIn(line, "0"), line.MinSize().Height; !near(d.cursor.Size().Width, w) || !near(d.cursor.Size().Height, h) {
			t.Errorf("%s, the block is %v, a letter %.1f by %.1f", when, d.cursor.Size(), w, h)
		}
		switch {
		case on == "" && d.letter != nil:
			t.Errorf("%s, %q is drawn after the last letter", when, d.letter.Text)
		case on != "" && (d.letter == nil || d.letter.Text != on || d.letter.FontSource != line.FontSource ||
			d.letter.Color != theme.Color(theme.ColorNameForegroundOnPrimary) || !near(d.letter.Position().X, d.cursor.Position().X) || !near(d.letter.Position().Y, d.cursor.Position().Y)):
			t.Errorf("%s, the letter on the block is %+v, want a dark %q", when, d.letter, on)
		}
	}
	check("empty", 0, 0, "M") // of "Message Claude"
	test.Type(e, "make it blue")
	check("after typing", 0, 12, "")
	for range 4 {
		e.TypedKey(&fyne.KeyEvent{Name: fyne.KeyLeft})
	}
	check("moved back", 0, 8, "b")
	e.SetText("first line\n\nthe third")
	e.CursorRow, e.CursorColumn = 1, 0
	e.Refresh()
	check("on an empty line", 1, 0, "")

	// A click lands by the font on screen, not the app's narrower one.
	line := boxDrawn(e).rows[2]
	at := fyne.NewPos(line.Position().X+widthIn(line, "the thi")+1, line.Position().Y+theme.InputBorderSize()+4)
	e.MouseDown(&desktop.MouseEvent{PointEvent: fyne.PointEvent{Position: at}, Button: desktop.MouseButtonPrimary})
	check("clicked", 2, 7, "r")

	p.ui.Win.Canvas().Unfocus()
	if d := boxDrawn(e); d.cursor.Visible() || d.letter != nil {
		t.Error("the block stays when the box loses the keyboard")
	}
}

// A wider font takes more rows, and the box grows by those it takes.
func TestMessageBoxGrowsInItsFont(t *testing.T) {
	terminalFont(t)
	p, _ := testPage(t)
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
	e := p.open.composer.entry
	e.SetText(strings.Repeat("illicit little lilies ", 24))
	d := boxDrawn(e)
	if rows, room := len(d.rows), int(e.MinSize().Height/d.rows[0].MinSize().Height); rows < 3 || room < rows {
		t.Errorf("%d rows in a box with room for %d", rows, room)
	}
}

// Cascadia Mono has its bold in the one file, as a weight; without it, bold in
// an answer looked like the text around it.
func TestVariableFontIsDrawnBold(t *testing.T) {
	font, ok := backend.TerminalFont()
	if !ok || font.Bold != font.Regular {
		t.Skip("no variable terminal font installed here")
	}
	test.NewTempApp(t)
	f := readFace(font)
	ink := func(style fyne.TextStyle) int {
		text := canvas.NewText("Hammer", color.NRGBA{R: 0xff, A: 0xff})
		text.TextSize, text.TextStyle, text.FontSource = 40, style, f.font(style)
		pic, total := test.NewTempWindow(t, text).Canvas().Capture(), 0
		for y := range pic.Bounds().Dy() {
			for x := range pic.Bounds().Dx() {
				if r, g, _, _ := pic.At(x, y).RGBA(); r > 0x8000 && g < 0x8000 {
					total++
				}
			}
		}
		return total
	}
	plain, bold := ink(fyne.TextStyle{}), ink(fyne.TextStyle{Bold: true})
	if plain == 0 || float64(bold) < 1.2*float64(plain) {
		t.Errorf("bold covers %d dots, plain %d", bold, plain)
	}
}
