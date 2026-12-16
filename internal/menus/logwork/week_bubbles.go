package logwork

import (
	"image/color"
	"slices"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

type weekBubble struct {
	id      string
	card    fyne.CanvasObject
	panel   fyne.CanvasObject
	reveal  *shell.Reveal
	from    float32
	leaving bool
}

type weekBubbles struct {
	stack       fyne.Layout
	box, column *fyne.Container
	cards       []weekBubble
	numbers     *weekNumbers
}

func (b *weekBubbles) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	b.stack.Layout(objects, size)
}

func (b *weekBubbles) MinSize(objects []fyne.CanvasObject) fyne.Size {
	return b.stack.MinSize(objects)
}

func newWeekBubbles(cards []weekBubble, previous *weekBubbles, enter func(int) time.Duration) *weekBubbles {
	if previous != nil {
		cards = mergeWeekBubbles(cards, previous.cards)
	}
	b := &weekBubbles{stack: layout.NewCustomPaddedVBoxLayout(0), cards: cards}
	objects := make([]fyne.CanvasObject, 0, len(cards))
	for i := range b.cards {
		card := &b.cards[i]
		view := card.card
		switch {
		case card.leaving:
			cover := &weekBubbleCover{}
			cover.ExtendBaseWidget(cover)
			view = container.NewStack(view, cover)
		case enter != nil:
			view = shell.NewWipeFor(view, enter(i), cardArriveSpan)
		}
		// Fold the gap with the bubble so the row below can follow it all the
		// way to the next bubble or the heading.
		card.panel = container.New(layout.NewCustomPaddedLayout(theme.Padding(), 0, 0, 0), view)
		object := card.panel
		if previous != nil && (card.leaving || card.from < 1) {
			card.reveal = shell.NewReveal(card.panel)
			card.reveal.Fold = true
			card.reveal.SetShare(card.from)
			object = card.reveal
		}
		objects = append(objects, object)
	}
	b.box = container.New(b, objects...)
	return b
}

// Keep departing bubbles in their old slots while the remaining bubbles take
// their current order. A quick reversal starts at the share already visible.
func mergeWeekBubbles(next, old []weekBubble) []weekBubble {
	available := make(map[string]float32, len(next))
	for _, bubble := range next {
		available[bubble.id] = 0
	}
	before := make(map[string][]weekBubble)
	var leaving []weekBubble
	for _, bubble := range old {
		share := float32(1)
		if bubble.reveal != nil {
			share = bubble.reveal.Share()
		}
		if _, stillHere := available[bubble.id]; stillHere {
			available[bubble.id] = share
			before[bubble.id], leaving = leaving, nil
		} else if share > 0 {
			leaving = append(leaving, weekBubble{id: bubble.id, card: bubble.card, from: share, leaving: true})
		}
	}
	merged := make([]weekBubble, 0, len(next)+len(old))
	for _, bubble := range next {
		merged = append(merged, before[bubble.id]...)
		bubble.from = available[bubble.id]
		merged = append(merged, bubble)
	}
	return append(merged, leaving...)
}

func (h *weekHead) stopBubbleMotion() {
	if h.bubbleMotion != nil {
		h.bubbleMotion.Stop()
		h.bubbleMotion = nil
	}
}

func (h *weekHead) hasIncomingBubbles(ui *shell.UI, byDay map[string][]backend.Row) bool {
	for day, stack := range h.bubbles {
		for _, row := range byDay[day] {
			if draftShown(ui, row) && !slices.ContainsFunc(stack.cards, func(bubble weekBubble) bool { return bubble.id == row["id"] }) {
				return true
			}
		}
	}
	return false
}

// Start the bubble and meter together on save, even under the confirmation.
// Only defer them when the calendar is actually out of view.
func (h *weekHead) canShowIncoming(ui *shell.UI) bool {
	return ui.TabVisible(shell.LogWorkTabName) && (h.gridVisible == nil || h.gridVisible())
}

func (h *weekHead) showWaitingBubbles(ui *shell.UI) {
	if h.waitingForGrid && h.canShowIncoming(ui) {
		h.waitingForGrid = false
		fyne.Do(func() { DrawWeekStrip(ui) })
	}
}

func (h *weekHead) animateBubbles(grid *fyne.Container, fromHeight float32) {
	var moving []*weekBubbles
	var counting []*weekNumbers
	var changingHeadings bool
	for _, stack := range h.bubbles {
		if stack.numbers.changed() {
			counting = append(counting, stack.numbers)
			changingHeadings = changingHeadings || stack.numbers.queueFrom != stack.numbers.queueTo || stack.numbers.removePlan != nil
		}
		for _, bubble := range stack.cards {
			if bubble.reveal != nil {
				moving = append(moving, stack)
				break
			}
		}
	}
	week := grid.Layout.(*WeekGrid)
	heightDelta := fromHeight - week.naturalHeight(grid.Objects)
	resizing := changingHeadings || len(moving) > 0 || heightDelta != 0
	if !resizing && len(counting) == 0 {
		return
	}
	var motion *fyne.Animation
	motion = fyne.NewAnimation(shell.WeekCalendarMotionTime, func(progress float32) {
		if h.bubbleMotion != motion {
			return
		}
		final := progress >= 1
		for _, numbers := range counting {
			numbers.step(progress)
		}
		if final {
			h.bubbleMotion = nil
		}
		if !resizing {
			return
		}
		for _, stack := range moving {
			stack.step(progress)
		}
		if changingHeadings {
			week.alignHeadings(h.bubbles)
		}
		if final {
			week.height = 0
		} else {
			week.height = week.naturalHeight(grid.Objects) + heightDelta*(1-progress)
		}
		h.reflow(final)
		// A shorter stack can move even if another day sets the grid height.
		// In that case the parent will not resize the stack for us.
		for _, stack := range moving {
			stack.column.Layout.Layout(stack.column.Objects, stack.column.Size())
			stack.box.Layout.Layout(stack.box.Objects, stack.box.Size())
		}
		shell.Repaint(grid)
	})
	motion.Curve = shell.EaseInOutCubic
	h.bubbleMotion = motion
	motion.Tick(0)
	motion.Start()
}

func (b *weekBubbles) step(progress float32) {
	if progress < 1 {
		for _, bubble := range b.cards {
			if bubble.reveal == nil {
				continue
			}
			if bubble.leaving {
				bubble.reveal.SetShare(bubble.from * (1 - progress))
			} else {
				bubble.reveal.SetShare(bubble.from + (1-bubble.from)*progress)
			}
		}
		return
	}
	cards := b.cards[:0]
	objects := make([]fyne.CanvasObject, 0, len(b.cards))
	for _, bubble := range b.cards {
		if !bubble.leaving {
			bubble.reveal = nil
			cards = append(cards, bubble)
			objects = append(objects, bubble.panel)
		}
	}
	clear(b.cards[len(cards):])
	b.cards, b.box.Objects = cards, objects
}

// Keep departing cards visible during their fold while swallowing interactions
// that would otherwise reach the draft or its actions.
type weekBubbleCover struct{ widget.BaseWidget }

func (*weekBubbleCover) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}

func (*weekBubbleCover) Tapped(*fyne.PointEvent)          {}
func (*weekBubbleCover) TappedSecondary(*fyne.PointEvent) {}
func (*weekBubbleCover) Dragged(*fyne.DragEvent)          {}
func (*weekBubbleCover) DragEnd()                         {}
func (*weekBubbleCover) MouseIn(*desktop.MouseEvent)      {}
func (*weekBubbleCover) MouseMoved(*desktop.MouseEvent)   {}
func (*weekBubbleCover) MouseOut()                        {}
func (*weekBubbleCover) Cursor() desktop.Cursor           { return desktop.DefaultCursor }
