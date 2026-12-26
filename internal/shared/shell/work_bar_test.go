package shell

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/widgets"
)

// A line's mark fades in and out in room the line already has, and drawing the
// list again neither restarts it nor leaves it behind.
func TestWorkBarComesAndGoesWithoutMovingTheLine(t *testing.T) {
	d := heldMotion(t)
	work, rows := NewWorkBar(), NewPickRows()
	draw := func(picked bool) *Tappable {
		row := rows.Row("a", picked, widget.NewLabel("Fix the total"), work, func() {})
		rows.Drawn()
		row.Resize(fyne.NewSize(300, row.MinSize().Height))
		return row
	}
	bare := rows.Row("b", false, widget.NewLabel("Fix the total"), nil, func() {}).MinSize()
	row := draw(false)
	if work.bar.Visible() || row.MinSize() != bare {
		t.Fatalf("at rest: bar shown %v, the line is %v and not %v", work.bar.Visible(), row.MinSize(), bare)
	}
	work.Set(true)
	if !work.bar.Visible() || !work.bar.Running() || row.MinSize() != bare {
		t.Fatalf("at work: bar shown %v, moving %v, the line is %v", work.bar.Visible(), work.bar.Running(), row.MinSize())
	}
	fade := work.bar.strength.anim
	if fade == nil || work.bar.strength.level != 0 {
		t.Fatal("the bar does not fade in")
	}
	draw(false)
	work.Set(true)
	if work.bar.strength.anim != fade || !work.bar.Running() {
		t.Error("drawing the list again restarted the bar")
	}
	fade.Tick(1)
	if at := work.bar.Position(); at.Y < 0 || at.Y+work.bar.Size().Height > bare.Height || work.bar.Size().Width < 250 {
		t.Errorf("the bar is at %v, %v in a line %v tall", at, work.bar.Size(), bare.Height)
	}
	if !sameInk(work.bar.gold.FillColor, widgets.LogoGold) {
		t.Errorf("the bar is %v", work.bar.gold.FillColor)
	}

	d.anims = nil
	draw(true) // its line turns gold
	for _, a := range d.anims {
		a.Tick(1)
	}
	if !sameInk(work.bar.gold.FillColor, tabSelectedInk) {
		t.Errorf("on a gold line the bar is %v", work.bar.gold.FillColor)
	}

	work.Set(false)
	if !work.bar.Visible() {
		t.Error("the bar snapped away")
	}
	work.bar.strength.anim.Tick(1)
	if work.bar.Visible() || work.bar.Running() {
		t.Error("the bar stayed once the work was done")
	}
}

// On a divider the bar runs along the line itself.
func TestWorkBarOnADivider(t *testing.T) {
	test.NewTempApp(t)
	work, line := NewWorkBar(), widget.NewSeparator()
	on := work.Along(line, 0, -1).(*fyne.Container)
	box := container.NewVBox(on)
	box.Resize(fyne.NewSize(200, 20))
	if on.MinSize() != line.MinSize() || work.bar.Size().Width != on.Size().Width {
		t.Errorf("the bar is %v on a line of %v", work.bar.Size(), on.Size())
	}
	if middle := work.bar.Position().Y + work.bar.Size().Height/2; middle != on.Size().Height/2 {
		t.Errorf("the bar's middle is at %v on a line %v thick", middle, on.Size().Height)
	}
}

func sameInk(a, b color.Color) bool {
	r, g, bl, al := a.RGBA()
	r2, g2, b2, a2 := b.RGBA()
	return r == r2 && g == g2 && bl == b2 && al == a2
}
