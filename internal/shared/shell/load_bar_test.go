package shell

import (
	"math"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/widgets"
)

const barFrame = time.Second / 60

// heldMotion is an app whose animations play only as far as a test takes them.
func heldMotion(t *testing.T) *dropdownTestDriver {
	t.Helper()
	test.NewTempApp(t)
	return holdMotion(t)
}

// holdMotion holds the motions of the app a test already has.
func holdMotion(t *testing.T) *dropdownTestDriver {
	t.Helper()
	base := fyne.CurrentApp()
	d := &dropdownTestDriver{Driver: base.Driver()}
	fyne.SetCurrentApp(&dropdownTestApp{App: base, driver: d})
	t.Cleanup(func() { fyne.SetCurrentApp(base) })
	return d
}

// drawnBar is a bar as it stands on screen, 1000 wide so its shares read in
// thousandths.
func drawnBar(t *testing.T) *LoadBar {
	t.Helper()
	b := NewLoadBar(8)
	test.WidgetRenderer(b)
	b.Resize(fyne.NewSize(1000, 8))
	return b
}

// play draws frames for d, and returns how the gold's right end moved on each.
func play(b *LoadBar, d time.Duration) (moves []float32) {
	for ; d > 0 && b.anim != nil; d -= barFrame {
		was := b.at.to
		b.step(barFrame)
		moves = append(moves, b.at.to-was)
	}
	return moves
}

// smooth fails when the gold's speed changes between two frames by more than
// any part of an even ease would, which shows as a jerk.
func smooth(t *testing.T, when string, moves []float32) {
	t.Helper()
	for i := 1; i < len(moves); i++ {
		if jerk := math.Abs(float64(moves[i] - moves[i-1])); jerk > 0.006 {
			t.Errorf("%s: frame %d moves %.4f after %.4f", when, i, moves[i], moves[i-1])
		}
	}
}

func TestReadingEasesInBarTime(t *testing.T) {
	heldMotion(t)
	b := drawnBar(t)
	b.To(1)
	if b.at.to != 0 {
		t.Fatalf("the gold jumped to %v", b.at.to)
	}
	moves := play(b, BarTime/2)
	if math.Abs(float64(b.at.to-0.5)) > 0.05 {
		t.Errorf("half-way through, the gold is at %v", b.at.to)
	}
	if b.anim == nil {
		t.Fatal("it is there before its time")
	}
	moves = append(moves, play(b, BarTime/2+2*barFrame)...)
	if b.anim != nil || b.at != (barSpan{0, 1}) {
		t.Errorf("after BarTime the gold is at %v, moving %v", b.at, b.anim != nil)
	}
	smooth(t, "to a reading", moves)
	if b.gold.Size().Width != 1000 {
		t.Errorf("the gold is drawn %v wide", b.gold.Size().Width)
	}
}

// Work that reports every tenth of a second sends the bar on each time: started
// afresh it would never get going, or lurch.
func TestReadingsThatKeepChangingStaySmooth(t *testing.T) {
	heldMotion(t)
	b := drawnBar(t)
	var moves []float32
	for i := 1; i <= 20; i++ {
		b.To(float32(i) / 20)
		moves = append(moves, play(b, 100*time.Millisecond)...)
		if want := float32(i)/20 - 0.3; b.at.to < want {
			t.Fatalf("told %d%%, the gold is only at %v", i*5, b.at.to)
		}
	}
	moves = append(moves, play(b, 2*BarTime)...)
	smooth(t, "readings every 100 ms", moves)
	for i, m := range moves {
		if m < -0.0001 {
			t.Fatalf("frame %d goes back by %v", i, -m)
		}
	}
	if b.at.to != 1 {
		t.Errorf("it ends at %v", b.at.to)
	}
}

func TestEndlessBarSwingsWithoutAJerk(t *testing.T) {
	heldMotion(t)
	b := drawnBar(t)
	b.Start()
	moves := play(b, 2*BarTime)
	if b.at.to < 0.99 {
		t.Errorf("after two beats the gold is at %v, not at the far end", b.at)
	}
	moves = append(moves, play(b, 2*BarTime)...)
	if b.at.from > 0.01 {
		t.Errorf("after four beats the gold is at %v, not back", b.at)
	}
	moves = append(moves, play(b, BarTime)...)
	smooth(t, "endless", moves)

	// A count that starts takes the gold on from where it swings.
	was := b.at
	b.To(0.1)
	if b.at != was {
		t.Errorf("the count made the gold jump from %v to %v", was, b.at)
	}
	play(b, 2*BarTime)
	if b.at != (barSpan{0, 0.1}) || b.Running() {
		t.Errorf("the count is drawn at %v", b.at)
	}
}

func TestBarStopsWhenNobodySeesIt(t *testing.T) {
	heldMotion(t)
	b := NewLoadBar(8)
	b.Start()
	if b.anim != nil {
		t.Error("a bar that is not drawn moves")
	}
	r := b.CreateRenderer()
	if b.anim == nil {
		t.Fatal("drawn, it does not set out")
	}
	r.Destroy()
	if b.anim != nil {
		t.Error("let go of, it still moves")
	}
	b.CreateRenderer()
	if b.anim == nil {
		t.Error("drawn again, it stands still")
	}
	b.To(0.5)
	b.CreateRenderer().Destroy()
	if b.at.to != 0.5 {
		t.Errorf("let go of on its way, it is left at %v", b.at.to)
	}
}

func TestBarInAButtonFadesAndStaysInsideIt(t *testing.T) {
	d := heldMotion(t)
	b := NewBusyConfirmButton("Close and rebuild")
	w := test.NewTempWindow(t, container.NewCenter(b.View))
	w.Resize(fyne.NewSize(400, 200))
	b.Busy(true, "Rebuilding…")
	fade := d.anims[len(d.anims)-1]
	if !b.bar.Visible() || b.bar.strength.Level() != 0 || fade.Duration != BarTime {
		t.Fatalf("it comes up at %v over %v", b.bar.strength.Level(), fade.Duration)
	}
	fade.Tick(1)
	if b.bar.strength.Level() != 1 {
		t.Error("it is not all the way in")
	}
	// The pill's end is a half circle: the bar's corners lie inside it.
	r := b.View.Size().Height / 2
	for _, up := range []float32{b.View.Size().Height - b.bar.Position().Y - b.bar.Size().Height, b.View.Size().Height - b.bar.Position().Y} {
		if edge := r - float32(math.Sqrt(float64(r*r-(r-up)*(r-up)))); b.bar.Position().X < edge-0.01 {
			t.Errorf("%v up, the bar starts at %v and the button at %v", up, b.bar.Position().X, edge)
		}
	}
	b.Busy(false, "")
	if !b.bar.Visible() {
		t.Error("it is gone at once")
	}
	d.anims[len(d.anims)-1].Tick(1)
	if b.bar.Visible() || b.bar.anim != nil {
		t.Error("it is still there, or still moves")
	}
}

// The strip on a page folds in and out, but is there at once when its page is
// opened again over work that ran on.
func TestLoadingStripFoldsInAndOut(t *testing.T) {
	heldMotion(t)
	p := NewLoadingIndicator()
	laid := 0
	p.Follow(func(bool) { laid++ })
	box := container.NewVBox(p.View, widget.NewLabel("page"))
	test.NewTempWindow(t, box).Resize(fyne.NewSize(600, 300))
	p.ShowProgress(false, backend.FetchProgress{})

	p.ShowProgress(true, backend.FetchProgress{Stage: "Loading"})
	if !p.View.Visible() || p.View.MinSize().Height != 0 || p.View.slide.Duration != BarTime {
		t.Fatalf("it comes in %v tall over %v", p.View.MinSize().Height, p.View.slide.Duration)
	}
	p.View.slide.Tick(0.5)
	if h := p.View.MinSize().Height; h <= 0 || h >= p.View.Content.MinSize().Height || laid == 0 {
		t.Errorf("half-way in it is %v tall, the page laid out %d times", h, laid)
	}
	p.View.slide.Tick(1)

	p.ShowProgress(false, backend.FetchProgress{})
	if !p.View.Visible() || !p.Bar.Running() {
		t.Error("it is gone at once, or stands still on its way out")
	}
	p.View.slide.Tick(1)
	if p.View.Visible() || p.Bar.Running() || p.Bar.anim != nil {
		t.Error("it is still there, or still moves")
	}

	p.ShowProgress(true, backend.FetchProgress{Stage: "Loading", Done: 1, Total: 4})
	p.Leave()
	if p.View.Visible() || p.Bar.anim != nil {
		t.Error("its page left, it still shows or moves")
	}
	p.ShowProgress(true, backend.FetchProgress{Stage: "Loading", Done: 2, Total: 4})
	if p.View.MinSize() != p.View.Content.MinSize() || p.Bar.at.to != 0.5 || p.percentText.Text != "50%" {
		t.Errorf("back at its page it is %v tall at %v, saying %q", p.View.MinSize().Height, p.Bar.at.to, p.percentText.Text)
	}
}

// Every meter eases to a new reading in the same time, its colour with it.
func TestMetersEaseInBarTime(t *testing.T) {
	heldMotion(t)
	ui := &UI{}
	gold, red := OrgPalette[0], OrgPalette[1]
	for _, slot := range []string{"week", "strip/Mon", "list/Mon", "planner/14", "settings/storage", "report/a", "chat/EZ Chats/memory"} {
		ui.ShareBar(slot, gold, 0.4, 6)
		m := ui.Meters[slot]
		if m.Animation == nil || m.Animation.Duration != BarTime || m.Parts[0].Weight != 0 {
			t.Fatalf("%s: it does not fill from empty over BarTime", slot)
		}
		m.Animation.Tick(1)
		ui.ShareBar(slot, red, 0.8, 6)
		m.Animation.Tick(0.5)
		if at := m.Parts[0].Weight; math.Abs(float64(at-0.6)) > 0.001 {
			t.Errorf("%s: half-way from 0.4 to 0.8 it is at %v", slot, at)
		}
		if got, want := m.Fill.Objects[0].(*canvas.Rectangle).FillColor, MixColor(gold, red, 0.5); got != want {
			t.Errorf("%s: half-way its colour is %v, not %v", slot, got, want)
		}
		m.Animation.Tick(1)
		if m.Parts[0].Fill != red || m.Parts[0].Weight != 0.8 {
			t.Errorf("%s: it ends at %v", slot, m.Parts[0])
		}
	}
}

func TestSharedTransitionsTake600MillisecondsInEveryMenu(t *testing.T) {
	d := heldMotion(t)
	tabs := NewPillTabs(
		container.NewTabItem(LogWorkTabName, widget.NewLabel("")),
		container.NewTabItem(SessionsTabName, widget.NewLabel("")),
		container.NewTabItem(EnhancementTabName, widget.NewLabel("")))
	w := test.NewTempWindow(t, tabs)
	w.Resize(fyne.NewSize(1200, 600))
	last := func() time.Duration { return d.anims[len(d.anims)-1].Duration }
	motions := map[string]func() time.Duration{
		"hover": func() time.Duration { new(Glow).To(1, func(float32) {}); return last() },
		"card": func() time.Duration {
			NewCardTappable(widget.NewLabel(""), nil).MouseIn(nil)
			return last()
		},
		"Delete": func() time.Duration { NewFader(widget.NewLabel("")).fadeNow(true); return last() },
		"icon": func() time.Duration {
			NewFadeIconButton(nil, nil).MouseIn(nil)
			return last()
		},
		"arrow": func() time.Duration { NewSpinTriangle(widgets.LogoGold, false).Turn(true); return last() },
		"form":  func() time.Duration { NewMorph(widget.NewLabel("")).Change(1, nil); return last() },
		"drop-down": func() time.Duration {
			r := NewReveal(widget.NewLabel(""))
			p := widget.NewPopUp(r, w.Canvas())
			defer p.Hide()
			UnfoldPopUp(p, r, fyne.NewSize(10, 10))
			return last()
		},
		"ripple": func() time.Duration {
			layer := container.NewWithoutLayout()
			rippleAt(layer, fyne.Position{}, fyne.NewSize(10, 10), fyne.Position{})
			return last()
		},
	}
	for _, menu := range []string{LogWorkTabName, SessionsTabName, EnhancementTabName, LogWorkTabName} {
		tabs.SelectName(menu)
		for name, start := range motions {
			if got := start(); got != 600*time.Millisecond {
				t.Errorf("%s: %s takes %v", menu, name, got)
			}
		}
	}
}
