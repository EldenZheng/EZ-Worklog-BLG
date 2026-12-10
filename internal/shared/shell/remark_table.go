package shell

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	gfm "github.com/yuin/goldmark/extension/ast"

	"worklog/internal/shared/widgets"
)

// remarkTable is a GitHub table in a remark. Fyne's RichText has no table,
// so the table is one block segment drawing its own grid. Columns are as wide
// as their text while the table fits; past that the narrow ones keep their
// width and the wide ones share the rest, their cells wrapping.
type remarkTable struct {
	rows [][][]widget.RichTextSegment // the first row is the header
}

func (t *remarkTable) Inline() bool { return false }

// Textual is the table as its rows of cells, for compact titles and copying.
func (t *remarkTable) Textual() string {
	lines := make([]string, len(t.rows))
	for i, row := range t.rows {
		cells := make([]string, len(row))
		for j, cell := range row {
			var text strings.Builder
			for _, s := range cell {
				text.WriteString(s.Textual())
			}
			cells[j] = strings.TrimSpace(text.String())
		}
		lines[i] = strings.Join(cells, " | ")
	}
	return strings.Join(lines, "\n")
}

func (t *remarkTable) Visual() fyne.CanvasObject { return newRemarkTableView(t.rows) }
func (t *remarkTable) Update(fyne.CanvasObject)  {}
func (t *remarkTable) Select(_, _ fyne.Position) {}
func (t *remarkTable) SelectedText() string      { return "" }
func (t *remarkTable) Unselect()                 {}

// cellAlignment is a column's alignment from its delimiter row (:--, :-:, --:).
func cellAlignment(a gfm.Alignment) fyne.TextAlign {
	switch a {
	case gfm.AlignRight:
		return fyne.TextAlignTrailing
	case gfm.AlignCenter:
		return fyne.TextAlignCenter
	}
	return fyne.TextAlignLeading
}

// alignCell sets every piece of a cell to its column's alignment: a RichText
// row takes its alignment from the piece that starts it.
func alignCell(cell []widget.RichTextSegment, align fyne.TextAlign) {
	for _, s := range cell {
		switch v := s.(type) {
		case *widget.TextSegment:
			v.Style.Alignment = align
		case *widget.HyperlinkSegment:
			v.Alignment = align
		}
	}
}

// RemarkTableView draws a remark's table: a gold-edged grid whose header row
// is washed gold, each cell a wrapping RichText.
type RemarkTableView struct {
	widget.BaseWidget
	Cells [][]*widget.RichText
	texts [][][]widget.RichTextSegment
}

func newRemarkTableView(rows [][][]widget.RichTextSegment) *RemarkTableView {
	v := &RemarkTableView{texts: rows}
	for _, row := range rows {
		cells := make([]*widget.RichText, len(row))
		for j, cell := range row {
			cells[j] = widget.NewRichText(cell...)
			cells[j].Wrapping = fyne.TextWrapWord
		}
		v.Cells = append(v.Cells, cells)
	}
	v.ExtendBaseWidget(v)
	return v
}

// natural is each column's width with no cell wrapping.
func (v *RemarkTableView) natural() []float32 {
	th := v.Theme()
	pad := th.Size(theme.SizeNameInnerPadding)
	var widths []float32
	for _, row := range v.texts {
		for j, cell := range row {
			for len(widths) <= j {
				widths = append(widths, 0)
			}
			// A pixel spare, so rounding never wraps a cell that fits.
			widths[j] = max(widths[j], lineWidth(cell, th)+2*pad+2)
		}
	}
	return widths
}

// lineWidth is the width of a cell's longest line.
func lineWidth(cell []widget.RichTextSegment, th fyne.Theme) float32 {
	var line, widest float32
	for _, s := range cell {
		text, style, size := "", fyne.TextStyle{}, th.Size(theme.SizeNameText)
		switch v := s.(type) {
		case *widget.TextSegment:
			text, style = v.Text, v.Style.TextStyle
			if v.Style.SizeName != "" {
				size = th.Size(v.Style.SizeName)
			}
		case *widget.HyperlinkSegment:
			text, style = v.Text, v.TextStyle
		}
		for i, part := range strings.Split(text, "\n") {
			if i > 0 {
				widest, line = max(widest, line), 0
			}
			line += fyne.MeasureText(part, size, style).Width
		}
		if !s.Inline() {
			widest, line = max(widest, line), 0
		}
	}
	return max(widest, line)
}

// columns fits the columns into width: each as wide as its text while they
// all fit; otherwise the narrow ones keep their width and the wide ones
// share the rest in proportion to their text, down to a floor.
func (v *RemarkTableView) columns(width float32) []float32 {
	widths := v.natural()
	var total float32
	for _, w := range widths {
		total += w
	}
	if width <= 0 || total <= width {
		return widths
	}
	open := make([]int, len(widths))
	for i := range open {
		open[i] = i
	}
	left := width
	for changed := true; changed && len(open) > 0; {
		changed = false
		share := left / float32(len(open))
		kept := open[:0]
		for _, i := range open {
			if widths[i] <= share {
				left -= widths[i]
				changed = true
			} else {
				kept = append(kept, i)
			}
		}
		open = kept
	}
	var wide float32
	for _, i := range open {
		wide += widths[i]
	}
	floor := 6 * v.Theme().Size(theme.SizeNameText)
	for _, i := range open {
		widths[i] = max(min(floor, widths[i]), left*widths[i]/wide)
	}
	return widths
}

// heights measures each row at its column widths: wrapping cells need their
// width before they know their height.
func (v *RemarkTableView) heights(widths []float32) []float32 {
	heights := make([]float32, len(v.Cells))
	for i, row := range v.Cells {
		for j, cell := range row {
			if j >= len(widths) {
				continue
			}
			if cell.Size().Width != widths[j] {
				cell.Resize(fyne.NewSize(widths[j], cell.Size().Height))
			}
			heights[i] = max(heights[i], cell.MinSize().Height)
		}
	}
	return heights
}

func (v *RemarkTableView) MinSize() fyne.Size {
	v.ExtendBaseWidget(v)
	widths := v.columns(v.Size().Width)
	var size fyne.Size
	for _, w := range widths {
		size.Width += w
	}
	for _, h := range v.heights(widths) {
		size.Height += h
	}
	return size
}

func (v *RemarkTableView) CreateRenderer() fyne.WidgetRenderer {
	r := &remarkTableRenderer{v: v, head: canvas.NewRectangle(nil), frame: canvas.NewRectangle(nil)}
	r.head.TopLeftCornerRadius, r.head.TopRightCornerRadius = CellCornerRadius, CellCornerRadius
	r.frame.CornerRadius = CellCornerRadius
	r.frame.StrokeWidth = 1
	columns := 0
	for _, row := range v.Cells {
		columns = max(columns, len(row))
	}
	for range max(0, len(v.Cells)-1) {
		r.rowLines = append(r.rowLines, canvas.NewRectangle(nil))
	}
	for range max(0, columns-1) {
		r.columnLines = append(r.columnLines, canvas.NewRectangle(nil))
	}
	r.objects = append(r.objects, r.head)
	for _, line := range r.rowLines {
		r.objects = append(r.objects, line)
	}
	for _, line := range r.columnLines {
		r.objects = append(r.objects, line)
	}
	for _, row := range v.Cells {
		for _, cell := range row {
			r.objects = append(r.objects, cell)
		}
	}
	// The edge goes last, over the wash, so the header's corners stay crisp.
	r.objects = append(r.objects, r.frame)
	r.paint()
	return r
}

type remarkTableRenderer struct {
	v                     *RemarkTableView
	head, frame           *canvas.Rectangle
	rowLines, columnLines []*canvas.Rectangle
	objects               []fyne.CanvasObject
}

func (r *remarkTableRenderer) paint() {
	th := r.v.Theme()
	edge := th.Color(theme.ColorNameSeparator, fyne.CurrentApp().Settings().ThemeVariant())
	r.head.FillColor = widgets.WithAlpha(widgets.LogoGold, 0.12)
	r.frame.FillColor = nil
	r.frame.StrokeColor = edge
	for _, line := range append(append([]*canvas.Rectangle{}, r.rowLines...), r.columnLines...) {
		line.FillColor = edge
	}
}

func (r *remarkTableRenderer) Layout(size fyne.Size) {
	widths := r.v.columns(size.Width)
	heights := r.v.heights(widths)
	var tableWidth, tableHeight float32
	for _, w := range widths {
		tableWidth += w
	}
	for _, h := range heights {
		tableHeight += h
	}
	var y float32
	for i, row := range r.v.Cells {
		var x float32
		for j, cell := range row {
			if j >= len(widths) {
				cell.Hide()
				continue
			}
			cell.Move(fyne.NewPos(x, y))
			cell.Resize(fyne.NewSize(widths[j], heights[i]))
			x += widths[j]
		}
		y += heights[i]
		if i < len(r.rowLines) {
			r.rowLines[i].Move(fyne.NewPos(0, y))
			r.rowLines[i].Resize(fyne.NewSize(tableWidth, 1))
		}
	}
	var x float32
	for j, line := range r.columnLines {
		x += widths[j]
		line.Move(fyne.NewPos(x, 0))
		line.Resize(fyne.NewSize(1, tableHeight))
	}
	if len(heights) > 0 {
		r.head.Resize(fyne.NewSize(tableWidth, heights[0]))
	}
	r.frame.Resize(fyne.NewSize(tableWidth, tableHeight))
}

func (r *remarkTableRenderer) MinSize() fyne.Size           { return r.v.MinSize() }
func (r *remarkTableRenderer) Objects() []fyne.CanvasObject { return r.objects }
func (r *remarkTableRenderer) Destroy()                     {}
func (r *remarkTableRenderer) Refresh() {
	r.paint()
	r.Layout(r.v.Size())
	canvas.Refresh(r.v)
}
