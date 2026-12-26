package widget

// WorklogSetVerticalBarInset ends the native scrollbar that far from the top
// and the bottom, while the scrolling content still extends behind what floats
// over it there.
func (s *Scroll) WorklogSetVerticalBarInset(top, bottom float32) {
	top, bottom = max(0, top), max(0, bottom)
	if s.worklogScrollBarTop == top && s.worklogScrollBarBottom == bottom {
		return
	}
	s.worklogScrollBarTop, s.worklogScrollBarBottom = top, bottom
	// Moving a floating capsule only changes the bar's geometry.
	s.refreshWithoutOffsetUpdate()
}

// worklogBarSpan is where the bar of a scroll that high starts, and how long it
// is: never shorter than least.
func (s *Scroll) worklogBarSpan(height, least float32) (top, length float32) {
	room := max(0, height-least)
	top = min(s.worklogScrollBarTop, room)
	return top, height - top - min(s.worklogScrollBarBottom, room-top)
}
