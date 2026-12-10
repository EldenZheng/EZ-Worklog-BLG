package notifications

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// Each Discord rule is a card on the Notifications page, ticked on and off at
// its head. A card that is on is lit: its wash lightens and its edge turns
// gold, so the rules that will post stand apart from the ones that will not.

func onLevel(on bool) float32 {
	if on {
		return 1
	}
	return 0
}

// paintCard lights frame level of the way, 0 to 1: a dim wash when off, a
// lighter, gold-tinged one with a gold edge when on.
func paintCard(frame *canvas.Rectangle, level float32) {
	bg, fg := theme.Color(theme.ColorNameBackground), theme.Color(theme.ColorNameForeground)
	offFill := shell.BlendColor(bg, fg, 0.035)
	onFill := shell.BlendColor(shell.BlendColor(bg, fg, 0.1), widgets.LogoGold, 0.07)
	frame.FillColor = shell.MixColor(offFill, onFill, level)
	frame.StrokeColor = shell.MixColor(shell.BlendColor(bg, fg, 0.1), shell.BlendColor(bg, widgets.LogoGold, 0.55), level)
	frame.StrokeWidth = 1
	frame.Refresh()
}

// easedLevel eases a level between 0 and 1 over its time, or jumps when
// animations are off.
type easedLevel struct {
	now  float32
	time time.Duration
	anim *fyne.Animation
}

func newEasedLevel(length time.Duration, start float32) *easedLevel {
	return &easedLevel{now: start, time: length}
}

// to eases the level to target, calling paint with it on every frame.
func (l *easedLevel) to(target float32, paint func(float32)) {
	if l.anim != nil {
		l.anim.Stop()
		l.anim = nil
	}
	if !fyne.CurrentApp().Settings().ShowAnimations() {
		l.now = target
		paint(target)
		return
	}
	from := l.now
	var anim *fyne.Animation
	anim = fyne.NewAnimation(l.time, func(done float32) {
		if l.anim != anim {
			return
		}
		l.now = from + (target-from)*done
		paint(l.now)
	})
	anim.Curve = fyne.AnimationEaseInOut
	l.anim = anim
	anim.Start()
}
