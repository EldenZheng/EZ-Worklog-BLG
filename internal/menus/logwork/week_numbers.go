package logwork

import (
	"fmt"
	"image/color"
	"math"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"

	"worklog/internal/shared/shell"
)

// Keep the actual minutes on DayColumn. Only the displayed figures travel
// between readings, so a drop or a save always uses the real totals.
type dayMinutes struct {
	logged, total, planned int
}

type weekNumbers struct {
	from, shown, to    dayMinutes
	support            bool
	caption, plan      *fyne.Container
	cards              map[string]*cardMinutes
	removePlan         func()
	queueFrom, queueTo float32
}

type cardMinutes struct {
	from, shown, to int
	paint           func(string)
	leaving         bool
}

func (n *weekNumbers) addCard(id string, minutes int, paint func(string), previous *weekBubbles) {
	c := &cardMinutes{shown: minutes, to: minutes, paint: paint}
	if previous != nil {
		if old := previous.numbers.cards[id]; old != nil {
			c.from = old.shown
		}
	}
	if n.cards == nil {
		n.cards = make(map[string]*cardMinutes)
	}
	n.cards[id] = c
}

func (n *weekNumbers) changed() bool {
	if n.from != n.to || n.queueFrom != n.queueTo {
		return true
	}
	for _, c := range n.cards {
		if c.from != c.to {
			return true
		}
	}
	return false
}

func newWeekNumbers(to dayMinutes, support bool, plan *fyne.Container, previous *weekBubbles) *weekNumbers {
	n := &weekNumbers{to: to, shown: to, support: support, plan: plan}
	if to.total > to.logged {
		n.queueTo = 1
	}
	// The initial week has its own reveal. A later filter change starts
	// exactly where the previous slide was, including a quick reversal.
	n.queueFrom = n.queueTo
	if previous != nil {
		n.from = previous.numbers.shown
		n.queueFrom = previous.numbers.caption.Layout.(*boundedDayCaptions).share
	}
	full := n.lines(to, true)
	if n.queueFrom > 0 && n.queueTo == 0 {
		n.support = previous.numbers.support
		full = previous.numbers.caption.Layout.(*boundedDayCaptions).full
	}
	n.caption = dayCaptions(full, n.queueFrom, n.queueFrom != n.queueTo)
	return n
}

func dayCaptions(full dayLines, share float32, sliding bool) *fyne.Container {
	l := &boundedDayCaptions{full: full, frame: full, share: share, score: shell.WeekCaption(full.score)}
	if full.queued == "" {
		return container.New(l, l.score)
	}
	l.queued, l.projection = shell.WeekCaption(full.queued), shell.WeekCaption(full.projection)
	slot := func(text *canvas.Text) fyne.CanvasObject {
		if sliding {
			return shell.NewReveal(container.NewWithoutLayout(text))
		}
		return text
	}
	return container.New(l, l.score, slot(l.queued), slot(l.projection))
}

// Calculate percent, remaining time and overtime from the minutes on this
// frame. Only the final frame replaces a zero reading with "nothing logged".
func (n *weekNumbers) lines(m dayMinutes, final bool) dayLines {
	score := "nothing logged"
	if m.logged > 0 || n.to.logged > 0 || (!final && n.from.logged > 0) {
		score = DayScoreLine(m.logged)
	}
	if n.queueTo == 0 && (final || n.queueFrom == 0) {
		return dayLines{score: score}
	}
	queued := fmt.Sprintf("+%d min", m.total-m.logged)
	if n.support {
		queued += " (inc. support)"
	}
	return dayLines{score: score, queued: queued, projection: DayScoreLine(m.total)}
}

func interpolateCount(from, to int, share float32) int {
	return int(math.Round(float64(from) + float64(to-from)*float64(share)))
}

func fadeReading(o fyne.CanvasObject, ink color.Color, share float32) {
	t := o.(*canvas.Text)
	c := color.NRGBAModel.Convert(ink).(color.NRGBA)
	c.A = uint8(float32(c.A) * (1 - share))
	if t.Color != c {
		t.Color = c
		t.Refresh()
	}
}

func (n *weekNumbers) step(share float32) {
	final := share >= 1
	for id, c := range n.cards {
		if final && c.leaving {
			delete(n.cards, id)
			continue
		}
		if minutes := interpolateCount(c.from, c.to, share); minutes != c.shown {
			c.shown = minutes
			c.paint(fmt.Sprintf("%d min", minutes))
		}
	}
	now := dayMinutes{
		logged:  interpolateCount(n.from.logged, n.to.logged, share),
		total:   interpolateCount(n.from.total, n.to.total, share),
		planned: interpolateCount(n.from.planned, n.to.planned, share),
	}
	if n.removePlan != nil {
		if final {
			n.removePlan()
			n.removePlan, n.plan = nil, nil
		} else {
			fadeReading(n.plan.Objects[0], shell.PlannerPlanColor, share)
		}
	}
	sliding := n.queueFrom != n.queueTo
	if now == n.shown && !sliding && !(final && n.from.logged > 0 && n.to.logged == 0) {
		return
	}
	if n.plan != nil && now.planned != n.shown.planned {
		paintFitCaption(n.plan, fmt.Sprintf("%dm planned", now.planned))
	}
	n.shown = now
	l := n.caption.Layout.(*boundedDayCaptions)
	l.frame = n.lines(now, final)
	l.share = n.queueFrom + (n.queueTo-n.queueFrom)*share
	if sliding && final {
		l.full = l.frame
		n.caption.Objects = []fyne.CanvasObject{l.score}
		if n.queueTo > 0 {
			n.caption.Objects = append(n.caption.Objects, l.queued, l.projection)
		} else {
			l.queued, l.projection = nil, nil
		}
	}
	l.Layout(n.caption.Objects, n.caption.Size())
}
