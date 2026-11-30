package shell

import (
	"fmt"
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/widgets"
)

type PlannerDateTarget struct {
	Date        string
	Object      fyne.CanvasObject
	Frame       *canvas.Rectangle
	Base        color.Color
	StrokeColor color.Color
	StrokeWidth float32
}

// The active date's thicker outline responds before its tint finishes fading.
const plannerOutlineResize = 240 * time.Millisecond

func (d *PlannerDateTarget) fade(fill, stroke color.Color, width float32) {
	fadeFrame(d.Frame, fill, stroke, width, false, plannerOutlineResize)
}

// The MEETING bubble is a local-only item that sits in the tray whatever sprint
// is selected, so time can be set aside for meetings on any date. It belongs to
// no board and no sprint, and nothing about it is sent to GitHub.
const PlannerMeetingKey = "local/meeting"

var plannerMeetingBoard = backend.SprintBoard{ID: "local", Title: "Meeting"}

func PlannerMeetingCandidate() backend.SprintCandidate {
	return backend.SprintCandidate{
		Key:  PlannerMeetingKey,
		Item: backend.SprintItem{ID: "meeting", Title: "MEETING", Effort: 60},
		// Any date is inside the meeting's "sprint".
		Sprint: backend.SprintIteration{ID: "meeting", Title: "Meeting", StartDate: "2000-01-01", Duration: 100 * 366},
	}
}

// PlannerBlockMark applies the gold highlight to a matching calendar block.
type PlannerBlockMark interface{ SetMarked(on bool) }

type PlannerDragCard struct {
	widget.BaseWidget
	K         *KanbanUI
	Candidate backend.SprintCandidate
	Index     int // -1: unscheduled; otherwise move this block only
	Content   fyne.CanvasObject
	lifted    bool
	Hover     *PlannerDateTarget
	Day       *PlannerDayHover
	BlockMark PlannerBlockMark
	// OnTap, when set, runs on a click in place of opening the issue.
	OnTap func()
	// Grip, when set, is the block's resize edge. A press there does not
	// shrink the card: the press hides the card's content, grip included, and
	// the drag would then go to the card and move the block instead.
	Grip  fyne.CanvasObject
	press *CardPress
	held  bool // the button is down on it
}

// A Sprint Calendar bubble presses as Log Work's tiles do (see CardPress).
func (c *PlannerDragCard) CreateRenderer() fyne.WidgetRenderer {
	if c.press == nil {
		c.press = NewCardPress(c, func() fyne.CanvasObject { return c.Content })
	}
	return c.press.Wrap(widget.NewSimpleRenderer(c.Content))
}

func (c *PlannerDragCard) MouseDown(e *desktop.MouseEvent) {
	if c.OnGrip(e) {
		return
	}
	c.held = true
	c.press.Down(e)
}

// OnGrip says whether the pointer went down on the block's resize edge.
func (c *PlannerDragCard) OnGrip(e *desktop.MouseEvent) bool {
	g := c.Grip
	if e == nil || g == nil || !g.Visible() {
		return false
	}
	p, s := g.Position(), g.Size()
	return e.Position.X >= p.X && e.Position.X < p.X+s.Width && e.Position.Y >= p.Y && e.Position.Y < p.Y+s.Height
}

func (c *PlannerDragCard) MouseUp(*desktop.MouseEvent) { c.PressReleased() }
func (c *PlannerDragCard) PressReleased()              { c.held = false; c.press.Up() }

// Cursor is the pointing hand, and the grabbing hand while it is held.
func (c *PlannerDragCard) Cursor() desktop.Cursor { return CardCursor(c.held || c.lifted) }

func (c *PlannerDragCard) Tapped(*fyne.PointEvent) {
	c.press.Play()
	if c.OnTap != nil {
		c.OnTap()
		return
	}
	Hooks.KanbanUIOpenCandidate(c.K, c.Candidate)
}

func (c *PlannerDragCard) Dragged(e *fyne.DragEvent) {
	k := c.K
	if c.Index < 0 && backend.PlannerIssueFinished(c.Candidate.Item, k.Plan.Tasks[c.Candidate.Key]) || k.CalendarResizing {
		return
	}
	if !c.lifted {
		c.press.Cancel() // the ghost carries it now
		c.lifted = true
		k.CalendarDrag = c
		b, it, _ := k.BoardItem(c.Candidate)
		ghost := DragGhost(c.Candidate.Item.Title, backend.SprintEstimate(it, k.Plan.Tasks[c.Candidate.Key]), k.Accent(b, it))
		HoldBubble(c.Content)
		k.TraySlot, k.DaySlot = KanbanSlot{}, KanbanSlot{}
		k.TrayDropLine = newDropLine()
		k.CalendarGhost.Objects = []fyne.CanvasObject{ghost, k.TrayDropLine}
	}
	if len(k.CalendarGhost.Objects) > 0 {
		k.CalendarGhost.Objects[0].Move(e.AbsolutePosition.Subtract(fyne.CurrentApp().Driver().AbsolutePositionForObject(k.CalendarGhost)).Add(fyne.NewPos(12, 12)))
		k.CalendarGhost.Refresh()
	}
	if scroll := PlannerScroll(k.CalendarClip); scroll != nil && pointIn(k.CalendarClip, e.AbsolutePosition) {
		origin := fyne.CurrentApp().Driver().AbsolutePositionForObject(k.CalendarClip)
		y := e.AbsolutePosition.Y - origin.Y
		offset := scroll.Offset
		if y < 42 {
			offset.Y -= 24
		} else if y > scroll.Size().Height-42 {
			offset.Y += 24
		}
		scroll.ScrollToOffset(offset)
	}
	c.HighlightDates(&e.AbsolutePosition)
	c.showDaySlot(e.AbsolutePosition)
	if c.Index < 0 && c.Hover == nil {
		c.showTraySlot(e.AbsolutePosition)
	}
}

// blockRef is the card's block as the day lists name it.
func (c *PlannerDragCard) blockRef() string {
	return fmt.Sprint(c.Candidate.Key, "#", c.Index)
}

// showDaySlot works out the gap under the pointer among the blocks of the day
// it is over, and draws the gold line there. Dropped there, the block takes
// that place in the day and the day's blocks close up around it.
func (c *PlannerDragCard) showDaySlot(at fyne.Position) {
	k := c.K
	k.DaySlot = KanbanSlot{}
	line := k.TrayDropLine
	if line == nil || c.Hover == nil {
		if line != nil {
			line.Hide()
		}
		return
	}
	driver := fyne.CurrentApp().Driver()
	var cards []SlotCard
	var left, width float32
	for _, d := range k.DayCards[c.Hover.Date] {
		pos := driver.AbsolutePositionForObject(d)
		cards = append(cards, SlotCard{ItemID: d.blockRef(), Top: pos.Y, Bottom: pos.Y + d.Size().Height})
		left, width = pos.X, d.Size().Width
	}
	k.DaySlot = DropSlotFor(cards, "", c.blockRef(), at.Y, 0)
	if !k.DaySlot.Ok || k.DaySlot.Unchanged() {
		line.Hide()
		return
	}
	origin := driver.AbsolutePositionForObject(k.CalendarGhost)
	line.Move(fyne.NewPos(left-origin.X, k.DaySlot.LineY-origin.Y-1.5))
	line.Resize(fyne.NewSize(width, 3))
	line.Show()
	line.Refresh()
}

// arrangeDay places the card's block in date's blocks just after the block
// named afterRef ("" for the top).
func (c *PlannerDragCard) arrangeDay(date, afterRef string) (backend.SprintPlan, error) {
	k := c.K
	moved := backend.PlanBlockRef{Key: c.Candidate.Key, Index: c.Index}
	var order []backend.PlanBlockRef
	if afterRef == "" {
		order = append(order, moved)
	}
	for _, d := range k.DayCards[date] {
		if d.blockRef() == c.blockRef() {
			continue
		}
		order = append(order, backend.PlanBlockRef{Key: d.Candidate.Key, Index: d.Index})
		if d.blockRef() == afterRef {
			order = append(order, moved)
		}
	}
	minutes := 0
	if c.Index < 0 {
		block, ok := backend.PlannerSlot(k.Plan, c.Candidate, c.Index, date)
		if !ok {
			return k.Plan, fmt.Errorf("choose a highlighted date inside the issue's sprint with enough free time")
		}
		minutes = block.Minutes
	}
	return backend.ArrangePlannerDay(k.Plan, date, order, minutes)
}

// showTraySlot works out the gap under the pointer among the tray's cards and
// draws the gold line there. Dropped there, the issue takes that place in the
// tray; the order is kept locally.
func (c *PlannerDragCard) showTraySlot(at fyne.Position) {
	k := c.K
	k.TraySlot = KanbanSlot{}
	line := k.TrayDropLine
	if line == nil {
		return
	}
	if c.Candidate.Key == PlannerMeetingKey || k.CalendarIssueClip == nil || !pointIn(k.CalendarIssueClip, at) {
		line.Hide()
		return
	}
	driver := fyne.CurrentApp().Driver()
	var cards []SlotCard
	var left, width float32
	for _, d := range k.TrayCards {
		if !d.Visible() {
			continue
		}
		pos := driver.AbsolutePositionForObject(d)
		cards = append(cards, SlotCard{ItemID: d.Candidate.Key, Top: pos.Y, Bottom: pos.Y + d.Size().Height})
		left, width = pos.X, d.Size().Width
	}
	k.TraySlot = DropSlotFor(cards, "", c.Candidate.Key, at.Y, theme.Padding())
	if !k.TraySlot.Ok || k.TraySlot.Unchanged() {
		line.Hide()
		return
	}
	origin := driver.AbsolutePositionForObject(k.CalendarGhost)
	line.Move(fyne.NewPos(left-origin.X, k.TraySlot.LineY-origin.Y-1.5))
	line.Resize(fyne.NewSize(width, 3))
	line.Show()
	line.Refresh()
}

func (c *PlannerDragCard) HighlightDates(at *fyne.Position) {
	k := c.K
	c.Hover = nil
	if k.CalendarResizing || k.CalendarDrag != nil && k.CalendarDrag != c || c.Index >= 0 && !c.lifted {
		return
	}
	matches := c.markMatches(true)
	for _, target := range k.Dates {
		_, valid := backend.PlannerSlot(k.Plan, c.Candidate, c.Index, target.Date)
		fill, stroke, width := target.Base, target.StrokeColor, target.StrokeWidth
		if valid {
			complete := false
			if target.Base != nil {
				_, _, _, a := target.Base.RGBA()
				complete = a != 0
			}
			opacity := float32(0.13)
			stroke, width = widgets.LogoGold, 2
			if at != nil && pointIn(target.Object, *at) && pointIn(k.CalendarClip, *at) {
				c.Hover = target
				opacity, width = 0.25, 4
			}
			if complete {
				stroke = theme.Color(theme.ColorNameSuccess)
			} else {
				fill = widgets.WithAlpha(widgets.LogoGold, opacity)
			}
		}
		if matches[target.Date] {
			stroke, width = widgets.LogoGold, max(2, width)
		}
		// The outline fades in and out rather than snapping.
		target.fade(fill, stroke, width)
	}
}

func (c *PlannerDragCard) MouseIn(*desktop.MouseEvent) {
	// The card hears the pointer, not its bubble, so it lights the bubble.
	if b := BubbleIn(c.Content); b != nil {
		b.SetHover(true)
	}
	if c.Day != nil {
		c.Day.Enter(c)
	}
	if !c.lifted && c.Index < 0 && c.K.CalendarDrag == nil && !c.K.CalendarResizing {
		c.HighlightDates(nil)
	}
}

func (c *PlannerDragCard) MouseMoved(*desktop.MouseEvent) {}

func (c *PlannerDragCard) MouseOut() {
	if b := BubbleIn(c.Content); b != nil {
		b.SetHover(false)
	}
	if c.Day != nil {
		c.Day.Leave(c)
	}
	if !c.lifted && c.Index < 0 && c.K.CalendarDrag == nil && !c.K.CalendarResizing {
		c.ResetDates()
	}
}

func (c *PlannerDragCard) ResetDates() {
	c.markMatches(false)
	c.paintMatchOutlines(nil)
}

// PreviewMatches keeps matching blocks and days marked while a scheduled
// block or one of its controls is hovered. An active drag owns the preview.
func (c *PlannerDragCard) PreviewMatches(on bool) {
	if c.K.CalendarDrag != nil || c.K.CalendarResizing {
		return
	}
	c.paintMatchOutlines(c.markMatches(on))
}

func (c *PlannerDragCard) markMatches(on bool) map[string]bool {
	matches := map[string]bool{}
	for date, cards := range c.K.DayCards {
		for _, card := range cards {
			if card.BlockMark == nil || card.Candidate.Key != c.Candidate.Key {
				continue
			}
			matched := on && card != c
			card.BlockMark.SetMarked(matched)
			if matched {
				matches[date] = true
			}
		}
	}
	return matches
}

func (c *PlannerDragCard) paintMatchOutlines(matches map[string]bool) {
	for _, t := range c.K.Dates {
		stroke, width := t.StrokeColor, t.StrokeWidth
		if matches[t.Date] {
			stroke, width = widgets.LogoGold, 2
		}
		t.fade(t.Base, stroke, width)
	}
}

func (c *PlannerDragCard) DragEnd() {
	if !c.lifted {
		return
	}
	c.lifted, c.held = false, false
	ReleaseBubble()
	k := c.K
	if k.CalendarDrag == c {
		k.CalendarDrag = nil
	}
	defer func() {
		if k.RedrawPending {
			Hooks.KanbanUIDraw(k)
		}
	}()
	k.CalendarGhost.Objects = nil
	k.CalendarGhost.Refresh()
	k.TrayDropLine = nil
	slot, daySlot := k.TraySlot, k.DaySlot
	k.TraySlot, k.DaySlot = KanbanSlot{}, KanbanSlot{}
	c.ResetDates()
	target := c.Hover
	c.Hover = nil
	if target == nil {
		// Dropped among the tray's cards: the issue takes that place there.
		if c.Index < 0 && slot.Ok && !slot.Unchanged() {
			var shown []string
			for _, o := range k.OpenCalendarItems() {
				shown = append(shown, o.Key)
			}
			p := k.Plan
			p.TrayOrder = backend.MoveTrayIssue(p.TrayOrder, shown, c.Candidate.Key, slot.AfterID)
			if k.Save(p) {
				redrawPlannerDrop(k)
			}
		}
		return
	}
	var p backend.SprintPlan
	var err error
	switch {
	case daySlot.Ok && daySlot.Unchanged():
		return // dropped back where it was
	case daySlot.Ok:
		// Among the day's other blocks: it takes that place in the order.
		p, err = c.arrangeDay(target.Date, daySlot.AfterID)
	default:
		p, err = backend.MovePlannerIssue(k.Plan, c.Candidate, c.Index, target.Date)
	}
	if err != nil {
		k.Ui.Errf(err)
		return
	}
	if k.Save(p) {
		k.SetMessage("Saved locally · GitHub estimates and dates were not changed.")
		redrawPlannerDrop(k)
	}
}

// A successful drop rebuilds the calendar. Carry the current outline and
// fill onto the new day frames so the 600 ms return fade can finish there.
func redrawPlannerDrop(k *KanbanUI) {
	previous := make(map[string]*canvas.Rectangle, len(k.Dates))
	for _, day := range k.Dates {
		previous[day.Date] = day.Frame
	}
	Hooks.KanbanUIDrawKeepingCalendarScroll(k)
	for _, day := range k.Dates {
		if old := previous[day.Date]; old != nil && old != day.Frame {
			SetFrame(day.Frame, old.FillColor, old.StrokeColor, old.StrokeWidth)
			day.fade(day.Base, day.StrokeColor, day.StrokeWidth)
		}
	}
}

// Share hover ownership across the date, its bubbles, links and Clear button.
type PlannerDayHover struct {
	widget.BaseWidget
	Body  fyne.CanvasObject
	Clear *PlannerDayClearButton
	// ClearView is Clear as the header draws it, in its button role, and
	// ClearFade fades it in and out.
	ClearView fyne.CanvasObject
	ClearFade *SmallDelete
	owner     fyne.CanvasObject
	// HoverHeight is how far down the day the pointer brings Delete in: the
	// header, to the foot of its progress bar. 0 is the whole day.
	HoverHeight float32
	CanClear    bool
	Header      *fyne.Container
	View        fyne.Canvas
}

func (h *PlannerDayHover) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(h.Body)
}

func (h *PlannerDayHover) Enter(owner fyne.CanvasObject) {
	// Only the day's own header and its Delete bring Delete in: the blocks
	// below, and their links and Deletes, have their own.
	if owner != fyne.CanvasObject(h) && owner != fyne.CanvasObject(h.Clear) {
		return
	}
	h.owner = owner
	if h.CanClear {
		h.showClear(true)
	}
}

func (h *PlannerDayHover) Leave(owner fyne.CanvasObject) {
	if h.owner == owner {
		h.owner = nil
		h.showClear(false)
	}
}

// DateHover keeps the day's Delete in while the pointer is on the date, which
// takes the hover from the day because a click there opens Status.
func (h *PlannerDayHover) DateHover(owner fyne.CanvasObject, on bool) {
	if !on {
		h.Leave(owner)
		return
	}
	h.owner = owner
	if h.CanClear {
		h.showClear(true)
	}
}

func (h *PlannerDayHover) showClear(show bool) {
	if h.ClearFade != nil {
		if h.ClearFade.Shown() != show {
			h.ClearFade.OnChange = h.refreshHeader
			h.ClearFade.FadeTo(show)
		}
		return
	}
	if h.Clear.Visible() == show {
		return
	}
	ShowIf(h.Clear, show)
	if h.ClearView != nil {
		ShowIf(h.ClearView, show)
	}
	h.refreshHeader()
}

// refreshHeader lays the header out again for Delete coming or going.
func (h *PlannerDayHover) refreshHeader() {
	if h.Header != nil {
		h.Header.Refresh()
		// Initially hidden widgets have not been associated with the native
		// canvas yet. Refresh their visible parent directly, without a click.
		if h.View != nil {
			h.View.Refresh(h.Header)
		}
	}
}

func (h *PlannerDayHover) MouseIn(e *desktop.MouseEvent) { h.MouseMoved(e) }

func (h *PlannerDayHover) MouseMoved(e *desktop.MouseEvent) {
	if h.HoverHeight > 0 && e != nil && e.Position.Y > h.HoverHeight {
		h.Leave(h)
		return
	}
	h.Enter(h)
}

func (h *PlannerDayHover) MouseOut() { h.Leave(h) }

type PlannerDayClearButton struct {
	widget.Button
	Day *PlannerDayHover
}

func (b *PlannerDayClearButton) MouseIn(e *desktop.MouseEvent) { b.Day.Enter(b); b.Button.MouseIn(e) }

func (b *PlannerDayClearButton) MouseMoved(e *desktop.MouseEvent) {
	b.Day.Enter(b)
	b.Button.MouseMoved(e)
}

func (b *PlannerDayClearButton) MouseOut() { b.Button.MouseOut(); b.Day.Leave(b) }

func PlannerScroll(o fyne.CanvasObject) *container.Scroll {
	switch scroll := o.(type) {
	case *container.Scroll:
		return scroll
	case *PlannerFastScroll:
		return &scroll.Scroll
	}
	return nil
}

func ScrollOffset(o fyne.CanvasObject) fyne.Position {
	if scroll := PlannerScroll(o); scroll != nil {
		return scroll.Offset
	}
	return fyne.Position{}
}

func RestoreScroll(o fyne.CanvasObject, offset fyne.Position) {
	if scroll := PlannerScroll(o); scroll != nil {
		scroll.ScrollToOffset(offset)
	}
}

// PlannerFastScroll boosts wheel/trackpad movement: Boost times the usual
// step (6 when left zero, the calendar's Month mode). Scrollbar dragging
// remains native, and the rest of the app keeps its normal speed.
type PlannerFastScroll struct {
	container.Scroll
	Boost float32
}

func (s *PlannerFastScroll) Scrolled(e *fyne.ScrollEvent) {
	boosted := *e
	boosted.Scrolled.DY *= s.WheelSpeed()
	s.Scroll.Scrolled(&boosted)
}

// WheelSpeed marks an explicitly boosted scroll for the native wheel handler,
// so the app-wide default speed does not multiply it a second time.
func (s *PlannerFastScroll) WheelSpeed() float32 {
	boost := s.Boost
	if boost == 0 {
		boost = 6
	}
	return boost
}

// FastPanelScroll is PanelScroll with the wheel moving boost times as far.
func FastPanelScroll(content fyne.CanvasObject, tight bool, boost float32) *PlannerFastScroll {
	s := &PlannerFastScroll{Scroll: container.Scroll{Direction: container.ScrollVerticalOnly,
		Content: PanelScroll(content, tight).Content}, Boost: boost}
	s.ExtendBaseWidget(s)
	return s
}

var PlannerPlanColor = color.NRGBA{R: 151, G: 112, B: 207, A: 255}

// PlannedBarParts is a day bar with the planned time in purple after the
// logged and drafted parts: the bar only, the captions are left alone.
func PlannedBarParts(cfg backend.Config, byOrg, draft map[string]int, planned int) []MeterPart {
	return PlannedBarPartsOf(cfg, byOrg, draft, planned, backend.Target)
}

// PlannedBarPartsOf is PlannedBarParts against any goal, such as a week's.
func PlannedBarPartsOf(cfg backend.Config, byOrg, draft map[string]int, planned, goal int) []MeterPart {
	if planned <= 0 {
		return MeterParts(cfg, byOrg, draft, goal)
	}
	denominator := goal
	total := planned
	for _, m := range byOrg {
		total += m
	}
	for _, m := range draft {
		total += m
	}
	if total > denominator {
		denominator = total
	}
	return append(MeterParts(cfg, byOrg, draft, denominator),
		MeterPart{Key: "@plan", Fill: PlannerPlanColor, Weight: float32(planned) / float32(denominator)})
}
