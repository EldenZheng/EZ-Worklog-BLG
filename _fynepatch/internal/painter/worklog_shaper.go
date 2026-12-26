package painter

import (
	"sync"

	"github.com/go-text/typesetting/shaping"
)

// HarfbuzzShaper reuses its buffer. During shutdown Fyne can run a queued
// update off the UI thread while the last frame is still drawing.
type worklogShaper struct {
	mu     sync.Mutex
	shaper shaping.HarfbuzzShaper
}

func (s *worklogShaper) Shape(input shaping.Input) shaping.Output {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shaper.Shape(input)
}
