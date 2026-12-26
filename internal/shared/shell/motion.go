package shell

import (
	"image/color"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/widgets"
)

// Feedback paints only a neutral outline; the card's semantic fill and accent
// never change. Every transition finishes, including when a card is removed.
type cardFeedback struct {
	outline         *canvas.Rectangle
	Level           float32
	hovered         bool
	Animation       *fyne.Animation
	filter, grouped bool
}

func NewCardTappable(content fyne.CanvasObject, onTap func()) *Tappable {
	outline := canvas.NewRectangle(color.Transparent)
	outline.CornerRadius = 10
	outline.StrokeWidth = 1.5
	outline.StrokeColor = color.Transparent
	t := NewTappable(container.NewStack(content, outline), onTap)
	t.Feedback = &cardFeedback{outline: outline}
	return t
}

// NewFilterTappable keeps the toggle's fade inside the button's own bounds.
func NewFilterTappable(content fyne.CanvasObject, onTap func()) *Tappable {
	t := NewCardTappable(content, onTap)
	t.FadeOnTap = true
	t.Feedback.filter = true
	return t
}

// NewBubbleTappable is a clickable StripeBubble: the shared card look, lit
// under the pointer, with links and buttons inside it keeping it lit.
func NewBubbleTappable(bubble *StripeBubble, onTap func()) *Tappable {
	t := NewTappable(bubble, onTap)
	t.Bubble = bubble
	return t
}

func (t *Tappable) MouseIn(*desktop.MouseEvent) {
	if t.filterHover != nil {
		t.filterHover.hover(t, true)
	}
	if t.OnHover != nil {
		t.OnHover(true)
	}
	if t.Bubble != nil && t.filterHover == nil {
		t.Bubble.SetHover(true)
	}
	if t.Feedback != nil {
		t.Feedback.hovered = true
		t.Feedback.fade(0.24)
	}
}

func (t *Tappable) MouseMoved(*desktop.MouseEvent) {}

func (t *Tappable) MouseOut() {
	if t.filterHover != nil {
		t.filterHover.hover(t, false)
	}
	if next := t.filterReplacement; next != nil {
		t.filterReplacement = nil
		next.MouseOut()
	}
	if t.OnHover != nil {
		t.OnHover(false)
	}
	if t.Bubble != nil && t.filterHover == nil {
		t.Bubble.SetHover(false)
	}
	if t.Feedback != nil {
		t.Feedback.hovered = false
		t.Feedback.fade(0)
	}
}

func (t *Tappable) Cursor() desktop.Cursor {
	if t.Grab {
		return CardCursor(t.held)
	}
	if t.Look != nil {
		return t.Look
	}
	return desktop.PointerCursor
}

func (t *Tappable) Hide() {
	if t.filterHover != nil {
		t.filterHover.hover(t, false)
	}
	if t.Feedback != nil {
		t.Feedback.stop()
		t.Feedback.hovered = false
		t.Feedback.paint(0)
	}
	t.BaseWidget.Hide()
}

func (f *cardFeedback) paint(level float32) {
	f.Level = level
	if f.grouped {
		return
	}
	if f.filter {
		f.outline.CornerRadius, f.outline.StrokeWidth = 8, 1
		f.outline.StrokeColor = widgets.WithAlpha(widgets.LogoGold, 0.45*level/0.24)
		f.outline.FillColor = widgets.WithAlpha(widgets.LogoGold, 0.16*level/0.24)
		f.outline.Refresh()
		return
	}
	f.outline.StrokeColor = widgets.WithAlpha(theme.Color(theme.ColorNameForeground), level)
	// A faint wash fades in with the outline, so the hover reads as the card
	// lighting up rather than only being edged.
	f.outline.FillColor = widgets.WithAlpha(theme.Color(theme.ColorNameForeground), level*0.22)
	f.outline.Refresh()
}

func (f *cardFeedback) stop() {
	if f.Animation != nil {
		f.Animation.Stop()
		f.Animation = nil
	}
}

func (f *cardFeedback) fade(to float32) {
	f.stop()
	if f.grouped {
		f.paint(to)
		return
	}
	from := f.Level
	if from == to {
		return
	}
	f.Animation = fyne.NewAnimation(widgets.MotionTime, func(p float32) {
		f.paint(from + (to-from)*p)
		if p == 1 {
			f.Animation = nil
		}
	})
	f.Animation.Curve = easeOutQuart
	if f.filter {
		f.Animation.Curve = fyne.AnimationEaseOut
	}
	f.Animation.Start()
}

func (f *cardFeedback) press() {
	f.stop()
	f.paint(0.44)
	to := float32(0)
	if f.hovered {
		to = 0.24
	}
	f.fade(to)
}

type feedbackRenderer struct {
	fyne.WidgetRenderer
	feedback *cardFeedback
}

func (r *feedbackRenderer) Destroy() {
	r.feedback.stop()
	r.WidgetRenderer.Destroy()
}

type MeterPart struct {
	Key    string
	Fill   color.Color
	Weight float32
}

// WeekCalendarMotionTime keeps the Log Work calendar's meters and bubbles in step.
const WeekCalendarMotionTime = widgets.MotionTime

// A fixed slot retains only the displayed day/week, so browsing history does
// not accumulate widgets. First display is immediate; updates interpolate from
// the currently painted shares, including an update arriving mid-animation.
type meterMotion struct {
	identity  string
	bar       *fyne.Container
	Fill      *fyne.Container
	track     *canvas.Rectangle
	Parts     []MeterPart
	Target    []MeterPart
	Animation *fyne.Animation
}

func (ui *UI) ProgressBar(slot, identity string, byOrg, draft map[string]int, goal int, height float32) fyne.CanvasObject {
	return ui.progressBarWithConfig(ui.Cfg, slot, identity, byOrg, draft, goal, height)
}

func (ui *UI) progressBarWithConfig(cfg backend.Config, slot, identity string, byOrg, draft map[string]int, goal int, height float32) fyne.CanvasObject {
	return ui.ProgressBarParts(slot, identity, MeterParts(cfg, byOrg, draft, goal), height)
}

func (ui *UI) ProgressBarParts(slot, identity string, parts []MeterPart, height float32) fyne.CanvasObject {
	if ui.Meters == nil {
		ui.Meters = map[string]*meterMotion{}
	}
	m := ui.Meters[slot]
	if m == nil || m.identity != identity {
		if m != nil {
			m.finish()
		}
		track := canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
		track.CornerRadius = height / 2
		track.SetMinSize(fyne.NewSize(0, height))
		m = &meterMotion{identity: identity, track: track}
		m.Fill = container.New(m)
		m.bar = container.NewStack(track, m.Fill)
		m.setParts(parts)
		m.Target = append([]MeterPart(nil), parts...)
		ui.Meters[slot] = m
		return m.bar
	}
	m.track.FillColor = theme.Color(theme.ColorNameInputBackground)
	m.track.Refresh()
	m.update(parts, BarTime, EaseInOutCubic)
	// Data refreshes can redraw another tab in the background. Paint its final
	// reading directly rather than spending frames on a hidden view.
	if ui.Tabs != nil && ui.Tabs.Selected() != nil && ui.Tabs.Selected().Text != meterTab(slot) {
		m.finish()
	}
	return m.bar
}

// meterTab is the menu the meter in slot is on.
func meterTab(slot string) string {
	area, rest, _ := strings.Cut(slot, "/")
	switch area {
	case "strip":
		return LogWorkTabName
	case "planner":
		return PlannerTabName
	case "settings":
		return SettingsTabName
	case "detail":
		return StatusTabName
	case "report":
		return ReportTabName
	case "chat": // chat/<the menu>/…: there are two
		menu, _, _ := strings.Cut(rest, "/")
		return menu
	}
	return LogListTabName
}

// ShareBar is one share of a total, 0 to 1, as a bar in fill. It fills up from
// empty the first time slot is drawn, and moves on from what it showed after
// that. The colour is passed in so a hidden row can be drawn greyed instead of
// vanishing, which would take the row's size away with it.
func (ui *UI) ShareBar(slot string, fill color.Color, share, height float32) fyne.CanvasObject {
	part := MeterPart{Key: "share", Fill: fill}
	if ui.Meters[slot] == nil {
		ui.ProgressBarParts(slot, "", []MeterPart{part}, height)
	}
	part.Weight = min(max(share, 0), 1)
	return ui.ProgressBarParts(slot, "", []MeterPart{part}, height)
}

func sameMeterParts(a, b []MeterPart) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (m *meterMotion) setParts(parts []MeterPart) {
	m.Parts = append([]MeterPart(nil), parts...)
	objects := make([]fyne.CanvasObject, len(parts))
	for i, part := range parts {
		r := canvas.NewRectangle(part.Fill)
		r.CornerRadius = m.track.CornerRadius
		objects[i] = r
	}
	m.Fill.Objects = objects
	m.Fill.Refresh()
}

func (m *meterMotion) finish() {
	if m.Animation != nil {
		m.Animation.Stop()
		m.Animation = nil
		m.setParts(m.Target)
	}
}

func (ui *UI) FinishProgress() {
	for _, m := range ui.Meters {
		m.finish()
	}
}

func (m *meterMotion) update(next []MeterPart, duration time.Duration, curve fyne.AnimationCurve) {
	if sameMeterParts(m.Target, next) {
		return
	}
	if m.Animation != nil {
		m.Animation.Stop()
		m.Animation = nil
	}
	m.Target = append([]MeterPart(nil), next...)
	from := make(map[string]MeterPart, len(m.Parts))
	for _, part := range m.Parts {
		from[part.Key] = part
	}
	start := make([]MeterPart, 0, len(next)+len(m.Parts))
	start = append(start, next...)
	// Insert departing segments before their old neighbour, so the remaining
	// segments slide into the space instead of jumping as an org is hidden.
	nextKeys := make(map[string]bool, len(next))
	for _, part := range next {
		nextKeys[part.Key] = true
	}
	for i := len(m.Parts) - 1; i >= 0; i-- {
		part := m.Parts[i]
		if nextKeys[part.Key] {
			continue
		}
		at := len(start)
		if i+1 < len(m.Parts) {
			for j, candidate := range start {
				if candidate.Key == m.Parts[i+1].Key {
					at = j
					break
				}
			}
		}
		part.Weight = 0
		start = append(start, MeterPart{})
		copy(start[at+1:], start[at:])
		start[at] = part
	}
	end := append([]MeterPart(nil), start...)
	for i, part := range start {
		was, shown := from[part.Key]
		start[i].Weight = was.Weight
		if shown {
			start[i].Fill = was.Fill
		}
	}
	m.setParts(start)
	var anim *fyne.Animation
	anim = fyne.NewAnimation(duration, func(p float32) {
		if m.Animation != anim {
			return
		}
		for i := range m.Parts {
			m.Parts[i].Weight = start[i].Weight + (end[i].Weight-start[i].Weight)*p
			if start[i].Fill != end[i].Fill {
				m.Parts[i].Fill = MixColor(start[i].Fill, end[i].Fill, p)
				m.Fill.Objects[i].(*canvas.Rectangle).FillColor = m.Parts[i].Fill
			}
		}
		m.Fill.Refresh()
		if p == 1 {
			m.Animation = nil
			m.setParts(m.Target)
		}
	})
	anim.Curve = curve
	m.Animation = anim
	anim.Start()
}

func (m *meterMotion) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	x := float32(0)
	for i, o := range objects {
		width := size.Width * m.Parts[i].Weight
		o.Move(fyne.NewPos(x, 0))
		o.Resize(fyne.NewSize(width, size.Height))
		x += width
	}
}

func (m *meterMotion) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.Size{} }
