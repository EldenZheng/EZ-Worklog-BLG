package logwork

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/shell"
)

// ---- Log Work on a small screen ----
//
// As with the layouts in widgets/adaptive.go, these only change anything once
// their content stops fitting, and remember what they decided from the last
// Layout.

// WeekGrid keeps all seven dates on one row. Wrapping card text and actions
// determines the height after each column has received its actual width.
type WeekGrid struct {
	columns []*shell.DayColumn
	height  float32
}

func (g *WeekGrid) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if len(objects) == 0 {
		return
	}
	w := max(float32(0), (size.Width-theme.Padding()*float32(len(objects)-1))/float32(len(objects)))
	for i, o := range objects {
		o.Move(fyne.NewPos(float32(i)*(w+theme.Padding()), 0))
		o.Resize(fyne.NewSize(w, size.Height))
	}
	if w <= 2*theme.Padding() {
		return
	}
	// Match the tallest natural height after wrapping at the column width:
	// the heading sits inside the column's padding and its own.
	for _, col := range g.columns {
		if c, ok := col.HeadingContent.(*fyne.Container); ok {
			if hl, ok := c.Layout.(*dayHeadingLayout); ok {
				hl.width = max(0, w-4*theme.Padding())
			}
		}
	}
	g.alignHeadings(nil)
}

// A changing caption can resize every heading, even if the grid's outer
// bounds stay put. During motion only reflow the affected geometry.
func (g *WeekGrid) alignHeadings(stacks map[string]*weekBubbles) {
	var height float32
	for _, col := range g.columns {
		height = max(height, col.HeadingContent.MinSize().Height)
	}
	for _, col := range g.columns {
		changed := col.HeadingFill.MinSize().Height != height
		if changed {
			col.HeadingFill.SetMinSize(fyne.NewSize(0, height))
		}
		if b := stacks[col.Date]; b != nil {
			if changed || b.numbers.queueFrom != b.numbers.queueTo {
				shell.Reflow(false, b.column, col.HeadingContent)
			}
		} else if changed {
			col.Body.Refresh()
		}
	}
}

func (g *WeekGrid) MinSize(objects []fyne.CanvasObject) fyne.Size {
	if g.height > 0 {
		return fyne.NewSize(0, g.height)
	}
	return fyne.NewSize(0, g.naturalHeight(objects))
}

func (g *WeekGrid) naturalHeight(objects []fyne.CanvasObject) float32 {
	h := float32(0)
	for _, o := range objects {
		h = max(h, o.MinSize().Height)
	}
	return h
}

// cardActionsLayout is a day card's bottom row: Push and any tags at the left,
// the icon buttons at the right. A tag that does not fit moves to its own line
// above, so tags never widen the column. Objects: push, tags, actions.
type cardActionsLayout struct{ stacked, narrow bool }

func (l *cardActionsLayout) fits(objects []fyne.CanvasObject, width float32) bool {
	total := float32(len(objects)-1) * theme.Padding()
	for _, o := range objects {
		total += o.MinSize().Width
	}
	return total <= width
}

func (l *cardActionsLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	last := len(objects) - 1
	push, tags, actions := objects[0], objects[1:last], objects[last]
	am := actions.MinSize()
	l.narrow = push.MinSize().Width+theme.Padding()+am.Width > size.Width
	l.stacked = len(tags) > 0 && !l.fits(objects, size.Width)
	pad := theme.Padding()
	if !l.stacked && !l.narrow {
		x := float32(0)
		for _, o := range objects[:last] {
			m := o.MinSize()
			o.Move(fyne.NewPos(x, 0))
			o.Resize(fyne.NewSize(m.Width, size.Height))
			x += m.Width + pad
		}
		actions.Move(fyne.NewPos(size.Width-am.Width, 0))
		actions.Resize(fyne.NewSize(am.Width, size.Height))
		return
	}
	y := float32(0)
	for _, tag := range tags {
		m := tag.MinSize()
		tag.Move(fyne.NewPos(0, y))
		tag.Resize(m)
		y += m.Height + pad
	}
	row := max(push.MinSize().Height, am.Height)
	push.Move(fyne.NewPos(0, y))
	push.Resize(fyne.NewSize(push.MinSize().Width, row))
	if l.narrow {
		y += row + pad
	}
	actions.Move(fyne.NewPos(size.Width-am.Width, y))
	actions.Resize(fyne.NewSize(am.Width, row))
}

func (l *cardActionsLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	last := len(objects) - 1
	push, tags, actions := objects[0].MinSize(), objects[1:last], objects[last].MinSize()
	size := fyne.NewSize(push.Width+theme.Padding()+actions.Width, max(push.Height, actions.Height))
	if l.narrow {
		size.Width = max(push.Width, actions.Width)
		size.Height = push.Height + theme.Padding() + actions.Height
	}
	for _, tag := range tags {
		m := tag.MinSize()
		size.Width = max(size.Width, m.Width)
		if l.stacked || l.narrow {
			size.Height += m.Height + theme.Padding()
		} else {
			size.Height = max(size.Height, m.Height)
		}
	}
	return size
}

// The logged score stays on its own text object, even when the queued
// minutes fit beside it. Only the two extra readings slide in and out.
type dayLines struct{ score, queued, projection string }

type boundedDayCaptions struct {
	full, frame               dayLines
	score, queued, projection *canvas.Text
	share                     float32
	width                     float32
}

func (l *boundedDayCaptions) measure(text string) float32 {
	return fyne.MeasureText(text, l.score.TextSize, l.score.TextStyle).Width
}

// Wrap using the full readings so the changing number of digits can't move
// a line back and forth during a count.
func (l *boundedDayCaptions) rows(w float32) int {
	if l.full.queued == "" {
		return 1
	}
	whole := l.measure(l.full.score) + l.measure(" · "+l.full.queued)
	if whole > w {
		return 3
	}
	if whole+theme.Padding()+l.measure(l.full.projection) > w {
		return 2
	}
	return 1
}

func (l *boundedDayCaptions) heightAt(_ []fyne.CanvasObject, w float32) float32 {
	line := l.score.MinSize().Height
	return line + float32(l.rows(w)-1)*(line+theme.Padding())*l.share
}

func (l *boundedDayCaptions) MinSize(objects []fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(0, l.heightAt(objects, l.width))
}

func (l *boundedDayCaptions) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	l.width = size.Width
	rows := l.rows(size.Width)
	line := l.score.MinSize().Height
	gap := theme.Padding()
	place := func(t *canvas.Text, object fyne.CanvasObject, text string, x, y, room float32) {
		if size.Width > 0 {
			text = shell.FitText(text, t.TextSize, t.TextStyle, max(0, room))
		}
		if t.Text != text {
			t.Text = text
			t.Refresh()
		}
		object.Move(fyne.NewPos(x, y))
		object.Resize(fyne.NewSize(max(0, room), line))
		if clip, ok := object.(*shell.Reveal); ok {
			// Move the original lettering behind the top of its slot. The
			// clip keeps it clear of both the score and the preceding row.
			t.Resize(object.Size())
			t.Move(fyne.NewPos(0, -(1-l.share)*line))
			clip.SetShare(l.share)
		}
	}
	right := size.Width
	if rows == 1 && l.full.queued != "" {
		right -= l.measure(l.full.projection) + gap
	}
	scoreWidth := right
	queued := l.frame.queued
	if rows != 3 && queued != "" {
		queued = " · " + queued
		scoreWidth = min(l.measure(l.frame.score), right-l.measure(queued))
	}
	place(l.score, objects[0], l.frame.score, 0, 0, scoreWidth)
	if l.full.queued == "" {
		return
	}
	x, y := max(0, scoreWidth), float32(0)
	if rows == 3 {
		x, y = 0, line+gap*l.share
	}
	place(l.queued, objects[1], queued, x, y, right-x)
	x = 0
	if rows == 1 {
		x = right + gap
	} else {
		y = line + gap*l.share + float32(rows-2)*(line+gap)*l.share
	}
	place(l.projection, objects[2], l.frame.projection, x, y, size.Width-x)
}

// fitCaption is a caption that cuts itself off with an ellipsis at the width it
// is given, rather than printing past the edge of its tile.
func fitCaption(text string, ink color.Color) *fyne.Container {
	t := canvas.NewText(text, ink)
	t.TextSize = theme.CaptionTextSize()
	return container.New(&fitTextLayout{full: text}, t)
}

type fitTextLayout struct {
	full         string
	frame        string // optional animated text, keeping the full value's width
	reserveWidth bool
}

func paintFitCaption(box *fyne.Container, text string) {
	l := box.Layout.(*fitTextLayout)
	l.frame = text
	l.Layout(box.Objects, box.Size())
}

func (l *fitTextLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	t := objects[0].(*canvas.Text)
	text := l.full
	if l.frame != "" {
		text = l.frame
	}
	if size.Width > 0 {
		text = shell.FitText(text, t.TextSize, t.TextStyle, size.Width)
	}
	if text != t.Text {
		t.Text = text
		t.Refresh()
	}
	t.Move(fyne.NewPos(0, 0))
	t.Resize(size)
}

// MinSize asks for no width: the tile decides how much there is.
func (l *fitTextLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	if l.reserveWidth {
		t := objects[0].(*canvas.Text)
		return fyne.MeasureText(l.full, t.TextSize, t.TextStyle)
	}
	return fyne.NewSize(0, objects[0].MinSize().Height)
}
