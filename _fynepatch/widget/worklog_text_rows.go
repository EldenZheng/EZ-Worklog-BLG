package widget

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/internal/cache"
)

// WorklogDrawn is what w draws, in order. The app's own text selection reads
// it to find the words on screen (see internal/menus/sessions/selection.go):
// Fyne selects within one label only, and not in Markdown.
func (t *RichText) WorklogDrawn(w fyne.Widget) []fyne.CanvasObject {
	return cache.Renderer(w).Objects()
}

// WorklogRowJoins is what stands between each piece of text t draws and the
// one before it, for copying them as they were written: a new line, the space
// a line was wrapped at, or nothing for text carrying on along its row. The
// first piece has no entry.
func (t *RichText) WorklogRowJoins() map[fyne.CanvasObject]string {
	r, ok := cache.Renderer(t.super()).(*textRenderer)
	if !ok {
		return nil
	}
	drawn := r.Objects()
	if t.scr != nil && !isEmptyScroll(t.scr) {
		drawn = t.scr.Content.(*fyne.Container).Objects[1].(*fyne.Container).Objects
	}
	joins := map[fyne.CanvasObject]string{}
	i := 0
	for row, bound := range t.rowBounds {
		for n, seg := range bound.segments {
			if i == len(drawn) {
				return joins
			}
			obj := drawn[i]
			i++
			switch {
			case n > 0:
				joins[obj] = ""
			case row > 0:
				joins[obj] = worklogRowBreak(t.rowBounds[row-1], bound, seg)
			}
		}
	}
	return joins
}

// worklogRowBreak is what the text itself has between two rows: only the space
// it was wrapped at when both show the same piece of it.
func worklogRowBreak(last, next rowBoundary, seg RichTextSegment) string {
	if last.segments[len(last.segments)-1] != seg {
		return "\n"
	}
	runes := []rune(seg.Textual())
	if last.end > next.begin || next.begin > len(runes) {
		return "\n"
	}
	if gap := string(runes[last.end:next.begin]); !strings.Contains(gap, "\n") {
		return gap
	}
	return "\n"
}
