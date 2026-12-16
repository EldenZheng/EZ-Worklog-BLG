package logwork

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/shell"
)

// The list starts folded. Count its figures when it opens, then from the
// last displayed counts as entries are saved or filtered.
type savedSummary struct {
	open, showAll, drafts bool
	label                 *widget.Label
	shown, target         savedCounts
	motion                *fyne.Animation
}

type savedCounts [6]int

func (s *savedSummary) row(showAll, drafts bool, counts savedCounts) fyne.CanvasObject {
	if !drafts {
		counts = savedCounts{}
	}
	if s.label != nil && s.showAll == showAll && s.drafts == drafts && s.target == counts {
		return s.label
	}
	s.showAll, s.drafts, s.target = showAll, drafts, counts
	s.label = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	s.animate(false)
	return s.label
}

func (s *savedSummary) toggle(open bool) {
	s.open = open
	if open && s.motion == nil {
		s.shown = savedCounts{}
	}
	if s.label != nil {
		s.animate(!open)
	}
}

func (s *savedSummary) animate(closing bool) {
	if s.motion != nil {
		s.motion.Stop()
		s.motion = nil
	}
	to := s.target
	if closing {
		to = savedCounts{}
	}
	if (!s.open && !closing) || s.shown == to || !fyne.CurrentApp().Settings().ShowAnimations() {
		s.paint(s.target, savedCounts{})
		return
	}
	from := s.shown
	s.paint(from, from)
	var motion *fyne.Animation
	motion = fyne.NewAnimation(shell.WeekCalendarMotionTime, func(share float32) {
		if s.motion != motion {
			return
		}
		if share >= 1 {
			s.motion = nil
			s.paint(s.target, savedCounts{})
			return
		}
		var counts savedCounts
		for i := range counts {
			counts[i] = interpolateCount(from[i], to[i], share)
		}
		if counts != s.shown {
			s.paint(counts, from)
		}
	})
	motion.Curve = shell.EaseInOutCubic
	s.motion = motion
	motion.Start()
}

// Keep outgoing counts in the line until the last frame, including the
// zero that a small count rounds to before the motion has finished.
func (s *savedSummary) paint(counts, from savedCounts) {
	s.shown = counts
	if !s.drafts && from == (savedCounts{}) {
		s.label.SetText("Drafts hidden by the filter")
		return
	}
	head := fmt.Sprintf("%d waiting to push", counts[0])
	if s.showAll {
		head = fmt.Sprintf("%s so far — %d still waiting to push", shell.MonthName(shell.ThisMonth()), counts[0])
	}
	for i, caption := range []string{
		"on the week below", "partially pushed hidden", "from other days hidden",
		"code review(s) hidden", "bulk review(s) hidden",
	} {
		if s.target[i+1] > 0 || from[i+1] > 0 {
			head += fmt.Sprintf("   ·   %d %s", counts[i+1], caption)
		}
	}
	s.label.SetText(head)
}
