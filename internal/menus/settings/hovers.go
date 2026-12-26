package settings

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/shell"
)

// hovers is the gold hover of a part of Settings. One pill runs between all
// that lights there under the pointer: ticks, dropdowns, headings and the rows
// of lists. A second runs between the icons on those rows, which stay lit under
// it. Filled buttons, already gold, brighten by themselves.
type hovers struct{ lit, icons *shell.HoverTrack }

func newHovers() *hovers {
	h := &hovers{lit: shell.NewHoverTrack(), icons: shell.NewHoverTrack()}
	for _, t := range []*shell.HoverTrack{h.lit, h.icons} {
		t.InFront = true
		// As far as from one column to the next, or one line to the next.
		t.Reach = fyne.NewSize(theme.Padding()*7, theme.Padding()*2)
	}
	return h
}

// layer draws both over content, which holds what they run between.
func (h *hovers) layer(content fyne.CanvasObject) *fyne.Container {
	return h.icons.Layer(h.lit.Layer(content))
}
