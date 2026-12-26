package shell

import (
	"image/color"
	"math"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/widgets"
)

// BarTime is how long every loading and progress bar takes to reach a new
// reading, to come and to go. An endless one swings from the middle of its
// track to an end, or back, in the same time.
const BarTime = widgets.MotionTime

// loadBlock is how much of the track an endless bar's gold takes up.
const loadBlock = 0.2

// LoadBar is the app's thin gold bar. Endless (Start), a block of gold swings
// from one end of its track to the other; given a reading (To), the gold fills
// the track from the left. The gold always moves on from where it stands and as
// fast as it goes, so a reading that changes on the way, or a count that starts
// while the bar is endless, never makes it jump or stutter.
type LoadBar struct {
	widget.BaseWidget
	// Moved, when set, hears the reading as shown each time it changes.
	Moved func(share float32)

	height      float32
	ink         color.Color // the gold, unless SetInk says otherwise
	track, gold *canvas.Rectangle
	strength    Glow // how far faded in, 0 to 1

	endless bool
	share   float32 // the reading it is at or on its way to

	at     barSpan       // where the gold stands
	lag    barSpan       // how far from where it belongs it set out
	speed  barSpan       // how fast that changed as it set out, per BarTime
	played time.Duration // since it set out
	drawn  bool          // it has a renderer
	anim   *fyne.Animation
}

// barSpan is where a bar's gold starts and ends, as shares of its track, or how
// fast the two move.
type barSpan struct{ from, to float32 }

func (s barSpan) plus(o barSpan) barSpan  { return barSpan{s.from + o.from, s.to + o.to} }
func (s barSpan) minus(o barSpan) barSpan { return barSpan{s.from - o.from, s.to - o.to} }

// NewLoadBar is an empty bar of height.
func NewLoadBar(height float32) *LoadBar {
	b := &LoadBar{height: height, ink: widgets.LogoGold, track: canvas.NewRectangle(color.Transparent), gold: canvas.NewRectangle(color.Transparent)}
	b.track.CornerRadius, b.gold.CornerRadius = height/2, height/2
	b.strength = Glow{level: 1, Duration: BarTime}
	b.tint(1)
	b.ExtendBaseWidget(b)
	return b
}

// Running says it is endless, for work that cannot say how far it is.
func (b *LoadBar) Running() bool { return b.endless }

// Share is the reading it shows or is on its way to.
func (b *LoadBar) Share() float32 { return b.share }

// Start makes it endless.
func (b *LoadBar) Start() {
	if !b.endless {
		b.head(true, b.share)
	}
}

// To fills it to share.
func (b *LoadBar) To(share float32) {
	share = min(max(share, 0), 1)
	if b.endless || share != b.share {
		b.head(false, share)
	}
}

// Set shows share at once, for a bar that was not on screen.
func (b *LoadBar) Set(share float32) {
	b.Stop()
	b.share = min(max(share, 0), 1)
	b.at = barSpan{0, b.share}
	b.place()
}

// Stop leaves the gold where it stands.
func (b *LoadBar) Stop() {
	b.halt()
	b.endless = false
}

// FadeIn brings a bar that was hidden up as it starts, endless.
func (b *LoadBar) FadeIn() {
	if !b.Visible() {
		b.Set(0)
		b.strength.level = 0
		b.tint(0)
		b.Show()
	}
	b.Start()
	b.strength.To(1, b.tint)
}

// FadeOut takes the bar away again, still moving as it goes.
func (b *LoadBar) FadeOut() {
	b.strength.To(0, func(level float32) {
		b.tint(level)
		if level <= 0 {
			b.Stop()
			b.Hide()
		}
	})
}

// SetInk draws the bar in ink, for one on a gold ground.
func (b *LoadBar) SetInk(ink color.Color) {
	if ink != b.ink {
		b.ink = ink
		b.tint(b.strength.level)
	}
}

// tint paints the bar at level of its strength.
func (b *LoadBar) tint(level float32) {
	b.track.FillColor = widgets.WithAlpha(b.ink, 0.5*level)
	b.gold.FillColor = widgets.WithAlpha(b.ink, level)
	b.track.Refresh()
	b.gold.Refresh()
}

// belongs is where the gold should stand played after it set out, and how fast
// that place moves: a swing from end to end, or still at the reading.
func (b *LoadBar) belongs(played time.Duration) (at, speed barSpan) {
	if !b.endless {
		return barSpan{0, b.share}, barSpan{}
	}
	turn := math.Pi / 2 * float64(played) / float64(BarTime)
	from := float32((1 - loadBlock) * (1 - math.Cos(turn)) / 2)
	pace := float32((1 - loadBlock) * math.Pi / 4 * math.Sin(turn))
	return barSpan{from, from + loadBlock}, barSpan{pace, pace}
}

// head sends the gold on from where it stands, at the speed it has: to a
// reading, or into the endless swing.
func (b *LoadBar) head(endless bool, share float32) {
	speed := barSpan{}
	if b.anim != nil {
		_, moves := b.belongs(b.played)
		_, eases := easeOff(b.lag, b.speed, b.played)
		speed = moves.plus(eases)
	}
	b.halt()
	b.endless, b.share, b.played = endless, share, 0
	at, moves := b.belongs(0)
	b.lag, b.speed = b.at.minus(at), speed.minus(moves)
	b.speed.from = towards(b.lag.from, b.speed.from)
	b.speed.to = towards(b.lag.to, b.speed.to)
	if !endless && (!b.drawn || !animationsOn()) {
		b.step(BarTime) // nobody sees it move
		return
	}
	b.run()
}

// towards keeps speed from carrying the gold past where it belongs, or further
// from it.
func towards(lag, speed float32) float32 {
	if lag > 0 {
		return min(max(speed, -3*lag), 0)
	}
	return max(min(speed, -3*lag), 0)
}

// easeOff is what is left of lag played after setting out, and how fast it goes:
// from the speed it had down to nothing at BarTime.
func easeOff(lag, speed barSpan, played time.Duration) (left, moves barSpan) {
	s := float32(played) / float32(BarTime)
	if s >= 1 {
		return barSpan{}, barSpan{}
	}
	at, went := 2*s*s*s-3*s*s+1, s*s*s-2*s*s+s
	atMoves, wentMoves := 6*s*s-6*s, 3*s*s-4*s+1
	left = barSpan{lag.from*at + speed.from*went, lag.to*at + speed.to*went}
	moves = barSpan{lag.from*atMoves + speed.from*wentMoves, lag.to*atMoves + speed.to*wentMoves}
	return left, moves
}

// run fills to a reading in BarTime or repeats a four-leg swing.
func (b *LoadBar) run() {
	if !b.drawn {
		return // it sets out once it is on screen
	}
	duration := BarTime
	if b.endless {
		duration *= 4
	}
	var previous time.Duration
	var anim *fyne.Animation
	anim = fyne.NewAnimation(duration, func(p float32) {
		if b.anim != anim {
			return
		}
		at := time.Duration(float64(duration) * float64(p))
		gap := at - previous
		if gap < 0 && b.endless {
			gap += duration
		}
		previous = at
		b.step(max(gap, 0))
	})
	anim.Curve = fyne.AnimationLinear
	if b.endless {
		anim.RepeatCount = fyne.AnimationRepeatForever
	}
	b.anim = anim
	anim.Start()
}

func (b *LoadBar) halt() {
	if b.anim != nil {
		b.anim.Stop()
		b.anim = nil
	}
}

// step moves the gold on by gap.
func (b *LoadBar) step(gap time.Duration) {
	b.played += gap
	at, _ := b.belongs(b.played)
	left, _ := easeOff(b.lag, b.speed, b.played)
	b.at = at.plus(left)
	if !b.endless && b.played >= BarTime {
		b.halt()
	}
	b.place()
}

// place draws the gold where it stands.
func (b *LoadBar) place() {
	size := b.Size()
	from, to := min(max(b.at.from, 0), 1), min(max(b.at.to, 0), 1)
	b.gold.Move(fyne.NewPos(size.Width*from, 0))
	b.gold.Resize(fyne.NewSize(size.Width*max(to-from, 0), size.Height))
	b.gold.Refresh()
	if b.Moved != nil && !b.endless {
		b.Moved(min(to, b.share)) // never more than there is, on its way down
	}
}

func (b *LoadBar) CreateRenderer() fyne.WidgetRenderer {
	b.drawn = true
	if b.endless && b.anim == nil {
		b.run()
	}
	return &loadBarRenderer{b}
}

type loadBarRenderer struct{ b *LoadBar }

func (r *loadBarRenderer) Layout(size fyne.Size) {
	r.b.track.Resize(size)
	r.b.place()
}

func (r *loadBarRenderer) MinSize() fyne.Size { return fyne.NewSize(2*r.b.height, r.b.height) }

func (r *loadBarRenderer) Refresh() {
	r.b.track.Refresh()
	r.b.gold.Refresh()
}

func (r *loadBarRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.b.track, r.b.gold}
}

// Destroy stops the gold: a bar let go of while it ran would move for ever.
func (r *loadBarRenderer) Destroy() {
	moving := r.b.anim != nil
	r.b.halt()
	r.b.drawn = false
	if moving && !r.b.endless {
		r.b.step(BarTime)
	}
}
