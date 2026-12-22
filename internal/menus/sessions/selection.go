package sessions

import (
	"sort"
	"strings"
	"unicode"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/widgets"
)

// piece is one run of text on screen: a wrapped line, or part of one.
type piece struct {
	text  *canvas.Text
	runes []rune
	at    fyne.Position // from the selection's own top left
	size  fyne.Size
	join  string // what stands between it and the piece before, in a copy
	// edge is where a box it scrolls in cuts it off, on the right.
	edge float32
}

// width is how wide the piece's first runes are, in the font it is drawn in.
func (p piece) width(runes int) float32 {
	size, _ := fyne.CurrentApp().Driver().RenderedTextSize(string(p.runes[:runes]), p.text.TextSize, p.text.TextStyle, p.text.FontSource)
	return size.Width
}

// place is a point in the text: before the rune at offset of a piece.
type place struct{ piece, offset int }

func (a place) before(b place) bool {
	return a.piece < b.piece || a.piece == b.piece && a.offset < b.offset
}

// selection lets the text in content be selected with the mouse and copied,
// across messages, Markdown and tables alike. Fyne's labels select only within
// themselves, and its Markdown not at all. Links and buttons inside keep their
// clicks.
type selection struct {
	widget.BaseWidget
	content fyne.CanvasObject
	marks   *fyne.Container
	// box is the message box: what is typed or pasted here goes there.
	box fyne.Focusable
	// dragged follows the pointer while text is being selected.
	dragged func(at fyne.Position)

	pieces   []piece // nil once content has changed
	from, to place
	dragging bool
	over     bool // the pointer is on text
	width    float32
}

func newSelection(content fyne.CanvasObject) *selection {
	s := &selection{content: content, marks: container.NewWithoutLayout()}
	s.ExtendBaseWidget(s)
	return s
}

func (s *selection) CreateRenderer() fyne.WidgetRenderer { return &selectionRenderer{s} }

type selectionRenderer struct{ s *selection }

func (r *selectionRenderer) Destroy()           {}
func (r *selectionRenderer) MinSize() fyne.Size { return r.s.content.MinSize() }
func (r *selectionRenderer) Refresh()           { r.s.content.Refresh() }
func (r *selectionRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.s.content, r.s.marks}
}
func (r *selectionRenderer) Layout(size fyne.Size) {
	r.s.content.Resize(size)
	r.s.marks.Resize(size)
	if r.s.width != size.Width { // the text wraps elsewhere now
		r.s.width = size.Width
		r.s.clear()
	}
	r.s.pieces = nil
}

// drawn is what the private build of Fyne tells of a widget's drawing; the
// stock one tells nothing, and nothing can then be selected.
type drawn interface {
	WorklogDrawn(fyne.Widget) []fyne.CanvasObject
	WorklogRowJoins() map[fyne.CanvasObject]string
}

var drawing, _ = any(widget.NewRichText()).(drawn)

// collect finds the text on screen, in reading order.
func (s *selection) collect() {
	s.pieces = nil
	if drawing == nil {
		return
	}
	joins := map[fyne.CanvasObject]string{}
	join, joined := "", false
	var walk func(o fyne.CanvasObject, at fyne.Position, edge float32)
	walk = func(o fyne.CanvasObject, at fyne.Position, edge float32) {
		if !o.Visible() {
			return
		}
		at = at.Add(o.Position())
		if j, ok := joins[o]; ok {
			if !joined || strings.Contains(j, "\n") {
				join, joined = j, true
			}
		}
		if _, clips := o.(fyne.Scrollable); clips {
			edge = min(edge, at.X+o.Size().Width)
		}
		switch x := o.(type) {
		case *canvas.Text:
			if x.Text == "" {
				return
			}
			p := piece{text: x, runes: []rune(x.Text), at: at, size: x.MinSize(), join: join, edge: edge}
			switch spare := x.Size().Width - p.size.Width; x.Alignment {
			case fyne.TextAlignTrailing:
				p.at.X += spare
			case fyne.TextAlignCenter:
				p.at.X += spare / 2
			}
			if !joined && len(s.pieces) > 0 {
				last := s.pieces[len(s.pieces)-1]
				p.join = "\n"
				if p.at.Y < last.at.Y+last.size.Height/2 {
					p.join = "\t" // beside it: the next cell of a table
				}
			}
			join, joined = "", false
			s.pieces = append(s.pieces, p)
		case *fyne.Container:
			for _, child := range x.Objects {
				walk(child, at, edge)
			}
		case *widget.Button:
		case fyne.Widget:
			if rich, ok := o.(drawn); ok {
				for child, j := range rich.WorklogRowJoins() {
					joins[child] = j
				}
			}
			for _, child := range drawing.WorklogDrawn(x) {
				walk(child, at, edge)
			}
		}
	}
	walk(s.content, fyne.Position{}, s.Size().Width)
}

func (s *selection) ready() bool {
	if s.pieces == nil {
		s.collect()
	}
	return len(s.pieces) > 0
}

// placeAt is the point in the text nearest to at.
func (s *selection) placeAt(at fyne.Position) place {
	gap := func(low, high, v float32) float32 { return max(low-v, v-high, 0) }
	best, down, across := 0, float32(0), float32(0)
	for i, p := range s.pieces {
		d := gap(p.at.Y, p.at.Y+p.size.Height, at.Y)
		a := gap(p.at.X, p.at.X+p.size.Width, at.X)
		if i == 0 || d < down || d == down && a < across {
			best, down, across = i, d, a
		}
	}
	last := len(s.pieces) - 1
	switch p := s.pieces[best]; {
	case down > 0 && best == 0 && at.Y < p.at.Y:
		return place{}
	case down > 0 && best == last && at.Y > p.at.Y:
		return place{last, len(p.runes)}
	default:
		x := at.X - p.at.X
		return place{best, sort.Search(len(p.runes), func(i int) bool { return (p.width(i)+p.width(i+1))/2 > x })}
	}
}

func (s *selection) ends() (place, place) {
	if s.to.before(s.from) {
		return s.to, s.from
	}
	return s.from, s.to
}

// text is what is selected, as it was written.
func (s *selection) text() string {
	if s.from == s.to || !s.ready() || max(s.from.piece, s.to.piece) >= len(s.pieces) {
		return ""
	}
	from, to := s.ends()
	var out strings.Builder
	for i := from.piece; i <= to.piece; i++ {
		p := s.pieces[i]
		low, high := 0, len(p.runes)
		if i == from.piece {
			low = min(from.offset, high)
		} else {
			out.WriteString(p.join)
		}
		if i == to.piece {
			high = min(to.offset, high)
		}
		out.WriteString(string(p.runes[low:max(low, high)]))
	}
	return out.String()
}

func (s *selection) clear() {
	s.from, s.to = place{}, place{}
	if len(s.marks.Objects) > 0 {
		s.marks.Objects = nil
		s.marks.Refresh()
	}
}

// changed follows a change to the content: text added after the selected part
// leaves it selected.
func (s *selection) changed() {
	s.pieces = nil
	if s.from != s.to {
		s.mark()
	}
}

// mark draws the wash over what is selected.
func (s *selection) mark() {
	s.marks.Objects = nil
	if s.from != s.to && s.ready() && max(s.from.piece, s.to.piece) < len(s.pieces) {
		from, to := s.ends()
		for i := from.piece; i <= to.piece; i++ {
			p := s.pieces[i]
			left, right := float32(0), p.size.Width
			if i == from.piece {
				left = p.width(min(from.offset, len(p.runes)))
			}
			if i == to.piece {
				right = p.width(min(to.offset, len(p.runes)))
			}
			right = min(right, p.edge-p.at.X)
			if right <= left {
				continue
			}
			wash := canvas.NewRectangle(widgets.WithAlpha(widgets.LogoGold, 0.38))
			wash.Move(p.at.AddXY(left, 0))
			wash.Resize(fyne.NewSize(right-left, p.size.Height))
			s.marks.Objects = append(s.marks.Objects, wash)
		}
	}
	s.marks.Refresh()
}

func (s *selection) focus() {
	if c := fyne.CurrentApp().Driver().CanvasForObject(s); c != nil {
		c.Focus(s)
	}
}

// Dragged selects. The page may scroll under the pointer meanwhile, so the
// pointer is placed by where it is in the window.
func (s *selection) Dragged(e *fyne.DragEvent) {
	at := e.Position
	if !e.AbsolutePosition.IsZero() {
		at = e.AbsolutePosition.Subtract(fyne.CurrentApp().Driver().AbsolutePositionForObject(s))
	}
	if !s.ready() {
		return
	}
	if !s.dragging {
		s.dragging = true
		s.from = s.placeAt(at.Subtract(e.Dragged))
		s.focus()
	}
	s.to = s.placeAt(at)
	s.mark()
	if s.dragged != nil {
		s.dragged(e.AbsolutePosition)
	}
}

func (s *selection) DragEnd() { s.dragging = false }

func (s *selection) MouseDown(e *desktop.MouseEvent) {
	if e.Button == desktop.MouseButtonPrimary {
		s.clear()
	}
}
func (s *selection) MouseUp(*desktop.MouseEvent) {}

// DoubleTapped selects the word, link or path under the pointer.
func (s *selection) DoubleTapped(e *fyne.PointEvent) {
	if !s.ready() {
		return
	}
	at := s.placeAt(e.Position)
	runes := s.pieces[at.piece].runes
	low, high := at.offset, at.offset
	for low > 0 && !unicode.IsSpace(runes[low-1]) {
		low--
	}
	for high < len(runes) && !unicode.IsSpace(runes[high]) {
		high++
	}
	for low < high && strings.ContainsRune("([{\"'`", runes[low]) {
		low++
	}
	for high > low && strings.ContainsRune(".,;:!?)]}\"'`", runes[high-1]) {
		high--
	}
	s.from, s.to = place{at.piece, low}, place{at.piece, high}
	s.focus()
	s.mark()
}

// TappedSecondary copies what is selected, as in a terminal.
func (s *selection) TappedSecondary(*fyne.PointEvent) { s.copy() }

func (s *selection) copy() {
	if text := s.text(); text != "" {
		fyne.CurrentApp().Clipboard().SetContent(text)
	}
}

func (s *selection) FocusGained() {}
func (s *selection) FocusLost()   {}

func (s *selection) TypedKey(k *fyne.KeyEvent) {
	if k.Name == fyne.KeyEscape {
		s.clear()
	}
}

func (s *selection) TypedShortcut(shortcut fyne.Shortcut) {
	switch shortcut.(type) {
	case *fyne.ShortcutCopy:
		s.copy()
	case *fyne.ShortcutSelectAll:
		if s.ready() {
			last := len(s.pieces) - 1
			s.from, s.to = place{}, place{last, len(s.pieces[last].runes)}
			s.mark()
		}
	case *fyne.ShortcutPaste:
		if box, ok := s.toBox().(fyne.Shortcutable); ok {
			box.TypedShortcut(shortcut)
		}
	}
}

func (s *selection) TypedRune(r rune) {
	if box := s.toBox(); box != nil {
		box.TypedRune(r)
	}
}

// toBox moves the focus to the message box.
func (s *selection) toBox() fyne.Focusable {
	c := fyne.CurrentApp().Driver().CanvasForObject(s)
	if s.box == nil || c == nil {
		return nil
	}
	c.Focus(s.box)
	return s.box
}

func (s *selection) MouseIn(e *desktop.MouseEvent) { s.MouseMoved(e) }
func (s *selection) MouseOut()                     { s.over = false }

func (s *selection) MouseMoved(e *desktop.MouseEvent) {
	s.over = false
	if !s.ready() {
		return
	}
	for _, p := range s.pieces {
		if at := e.Position.Subtract(p.at); at.X >= 0 && at.Y >= 0 && at.X <= p.size.Width && at.Y <= p.size.Height {
			s.over = true
			return
		}
	}
}

func (s *selection) Cursor() desktop.Cursor {
	if s.over || s.dragging {
		return desktop.TextCursor
	}
	return desktop.DefaultCursor
}
