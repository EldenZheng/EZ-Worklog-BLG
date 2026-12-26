package shell

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/widgets"
)

// PickRows gives a list's picked row the look of the Kanban side list's: gold
// spreads over it from where it was clicked and its words darken as the gold
// reaches them, while the row let go of drains back the same way. A list is
// drawn again as it changes, so each row's motion is kept here by its key and
// the row drawn next carries it on.
type PickRows struct{ rows map[string]*pickedRow }

// PickTime is how long a row takes to turn gold or drain back.
const PickTime = widgets.MotionTime

type pickedRow struct {
	look   *tabLook
	picked bool
	drawn  bool
	centre *fyne.Position // where it was last clicked
}

// NewPickRows is a list with no rows yet.
func NewPickRows() *PickRows { return &PickRows{rows: map[string]*pickedRow{}} }

// Row is the row called key: content, which runs onTap when clicked. work, when
// set, marks it while work is under way. quiet are the grey captions in content;
// they and the mark darken with the rest of its words.
func (p *PickRows) Row(key string, picked bool, content fyne.CanvasObject, work *WorkBar, onTap func(), quiet ...*container.ThemeOverride) *Tappable {
	if work != nil {
		content = work.Along(content, theme.InnerPadding(), 2)
	}
	base := dropdownRowTheme{Theme: theme.Current(), fill: color.Transparent, ink: theme.Color(theme.ColorNameForeground)}
	r := p.rows[key]
	if r == nil {
		r = &pickedRow{look: newTabLook(content, base), picked: picked}
		r.look.radius, r.look.share, r.look.time = 10, boolShare(picked), PickTime
		p.rows[key] = r
	} else {
		r.look.hold(content, base)
	}
	r.drawn = true
	grey, inked := theme.Color(theme.ColorNamePlaceHolder), float32(-1)
	r.look.onShare = func(share float32) {
		if share == inked {
			return // laid out again, not on its way
		}
		inked = share
		if work != nil {
			work.Ink(MixColor(widgets.LogoGold, tabSelectedInk, share))
		}
		for _, q := range quiet {
			q.Theme = widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: MixColor(grey, tabSelectedInk, share)}
			q.Refresh()
		}
	}
	if r.picked == picked {
		r.look.paint()
	} else {
		r.picked = picked
		r.look.to(boolShare(picked), r.centre)
	}
	row := NewCardTappable(container.New(&dropdownChoiceLayout{look: r.look}, r.look.bg, r.look.fill, r.look.over), onTap)
	row.OnTapAt = func(at fyne.Position) {
		local := at.Subtract(fyne.CurrentApp().Driver().AbsolutePositionForObject(row))
		r.centre = &local
	}
	return row
}

// Drawn ends a drawing of the list: rows it left out are forgotten.
func (p *PickRows) Drawn() {
	for key, r := range p.rows {
		if !r.drawn {
			r.look.stop()
			delete(p.rows, key)
		}
		r.drawn = false
	}
}

// Share is how far the row called key is on its way to picked, 0 to 1.
func (p *PickRows) Share(key string) float32 {
	if r := p.rows[key]; r != nil {
		return r.look.share
	}
	return 0
}
