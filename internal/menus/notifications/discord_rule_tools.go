package notifications

import (
	"slices"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// A rule's card moves within its group by its grip, dragged to its new place,
// or a place at a time by the arrows below the grip. The three stand down the
// card's left side. The arrows share the filters' gold hover, which slides
// between them, and tap with a ripple; the grip has the grab hand instead.

// arrowTool is an arrow that moves a card one place, and its dimmed look for
// when the card cannot go that way, which takes no hover.
type arrowTool struct {
	live *shell.Tappable
	dim  fyne.CanvasObject
}

func newArrowTool(icon fyne.Resource, tap func()) arrowTool {
	live := shell.NewTappable(toolIcon(icon, theme.ColorNameForeground), tap)
	live.Ripple = true
	return arrowTool{live: live, dim: toolIcon(icon, theme.ColorNameDisabled)}
}

// toolIcon is icon in colour, with room around it for the hover.
func toolIcon(icon fyne.Resource, colour fyne.ThemeColorName) fyne.CanvasObject {
	image := canvas.NewImageFromResource(theme.NewColoredResource(icon, colour))
	image.FillMode = canvas.ImageFillContain
	image.SetMinSize(fyne.NewSquareSize(theme.IconInlineSize()))
	pad := theme.Padding()
	return container.New(layout.NewCustomPaddedLayout(pad, pad, pad, pad), container.NewCenter(image))
}

// newTools is the card's grip with its arrows below.
func (r *ruleRow) newTools() *fyne.Container {
	grip := shell.NewDragHandle(toolIcon(shell.GripIcon(), theme.ColorNameForeground))
	grip.OnDrag = r.dragged
	grip.OnDragEnd = r.dropped
	r.up = newArrowTool(theme.MoveUpIcon(), func() { r.group.move(r, -1) })
	r.down = newArrowTool(theme.MoveDownIcon(), func() { r.group.move(r, 1) })
	return shell.FilterGroup(layout.NewCustomPaddedVBoxLayout(0), grip, r.up.dim, r.down.dim)
}

// setArrows offers the arrows that can move the card, the others dimmed.
// The group's first object is its hover; the grip and the arrows follow.
func (r *ruleRow) setArrows(up, down bool) {
	pick := func(a arrowTool, on bool) fyne.CanvasObject {
		if on {
			return a.live
		}
		return a.dim
	}
	r.tools.Objects[2], r.tools.Objects[3] = pick(r.up, up), pick(r.down, down)
	r.tools.Refresh()
}

// cardDrag is a card being dragged by its grip: lifted once the drag starts,
// its ghost following the pointer, the gold line where it would land, and the
// order a drop there makes, nil when it changes nothing.
type cardDrag struct {
	lifted bool
	ghost  fyne.CanvasObject
	line   *canvas.Rectangle
	order  []*ruleRow
}

func (r *ruleRow) dragged(e *fyne.DragEvent) {
	g, layer, d := r.group, r.group.form.layer, &r.drag
	if !d.lifted {
		d.lifted = true
		if layer != nil {
			d.ghost = shell.DragGhost(r.name(), 0, widgets.LogoGold)
			d.line = canvas.NewRectangle(widgets.LogoGold)
			d.line.CornerRadius = 1.5
			d.line.Hide()
			layer.Objects = []fyne.CanvasObject{shell.NewGrabCover(layer.Size()), d.ghost, d.line}
		}
	}
	driver := fyne.CurrentApp().Driver()
	var tops, bottoms []float32
	for _, row := range g.rows {
		top := driver.AbsolutePositionForObject(row.view).Y
		tops, bottoms = append(tops, top), append(bottoms, top+row.view.Size().Height)
	}
	at := dropSlot(tops, bottoms, e.AbsolutePosition.Y)
	d.order = nil
	if order := reorder(g.rows, g.index(r), at); !slices.Equal(order, g.rows) {
		d.order = order
	}
	if layer == nil {
		return
	}
	origin := driver.AbsolutePositionForObject(layer)
	d.ghost.Move(e.AbsolutePosition.Subtract(origin).Add(fyne.NewPos(12, 12)))
	d.line.Hide()
	if d.order != nil {
		left := driver.AbsolutePositionForObject(r.view).X
		d.line.Move(fyne.NewPos(left-origin.X, slotLine(tops, bottoms, at)-origin.Y-1.5))
		d.line.Resize(fyne.NewSize(r.view.Size().Width, 3))
		d.line.Show()
	}
	layer.Refresh()
}

// dropped puts the card where the drag left it.
func (r *ruleRow) dropped() {
	if !r.drag.lifted {
		return
	}
	order := r.drag.order
	r.drag = cardDrag{}
	if layer := r.group.form.layer; layer != nil {
		layer.Objects = nil
		layer.Refresh()
	}
	if order != nil {
		r.group.rows = order
		r.group.restack()
	}
}

// dropSlot is where among cards spanning tops to bottoms a card dropped at y
// lands: before the first whose middle is below y, or after them all.
func dropSlot(tops, bottoms []float32, y float32) int {
	for i := range tops {
		if y < (tops[i]+bottoms[i])/2 {
			return i
		}
	}
	return len(tops)
}

// slotLine is the height of the line marking slot at: in the gap before card
// at, above the first, or below the last.
func slotLine(tops, bottoms []float32, at int) float32 {
	gap := theme.Padding()
	switch {
	case at == 0:
		return tops[0] - gap/2
	case at == len(tops):
		return bottoms[len(bottoms)-1] + gap/2
	}
	return (bottoms[at-1] + tops[at]) / 2
}

// reorder is items with the one at from moved to slot at, a place among them
// all counted before it is taken out.
func reorder[T any](items []T, from, at int) []T {
	out := slices.Clone(items)
	item := out[from]
	out = slices.Delete(out, from, from+1)
	if at > from {
		at--
	}
	return slices.Insert(out, at, item)
}
