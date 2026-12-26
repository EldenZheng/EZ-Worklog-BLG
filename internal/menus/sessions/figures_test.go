package sessions

import (
	"errors"
	"runtime"
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// look is a timer the watch set.
type look struct {
	after time.Duration
	run   func()
	set   bool
}

func (l *look) Stop() bool {
	was := l.set
	l.set = false
	return was
}

// watched is a chat menu whose limits are watched by a clock the test moves.
type watched struct {
	p     *page
	looks []*look
	reads []string // the agents asked, "start " before one that may be started
	used  float64  // what they say of every limit
	err   error
}

func watchedPage(t *testing.T) *watched {
	t.Helper()
	p, _ := testPage(t)
	w := &watched{p: p, used: 40}
	old := afterTime
	t.Cleanup(func() { afterTime = old })
	afterTime = func(d time.Duration, f func()) interface{ Stop() bool } {
		l := &look{after: d, run: f, set: true}
		w.looks = append(w.looks, l)
		return l
	}
	backend.FetchAgentLimits = func(agent string, start bool) (backend.AgentPlan, error) {
		if start {
			agent = "start " + agent
		}
		w.reads = append(w.reads, agent)
		return backend.AgentPlan{Plan: "Pro", Limits: []backend.AgentLimit{{Name: "5 hours", Used: w.used, Resets: time.Now().Add(time.Hour)}}}, w.err
	}
	p.ui.Win.Resize(fyne.NewSize(1300, 700))
	p.opened()
	if !p.figures.view.Visible() {
		t.Fatal("the figures have no room")
	}
	return w
}

// took is what was read since the last call, in order.
func (w *watched) took() []string {
	reads := w.reads
	w.reads = nil
	slices.Sort(reads)
	return reads
}

// ago makes every agent's limits that old.
func (w *watched) ago(age time.Duration) {
	for _, s := range w.p.figures.plans {
		s.limitsAt = time.Now().Add(-age)
	}
}

// next is the one look set, nil for none.
func (w *watched) next(t *testing.T) *look {
	t.Helper()
	var one *look
	for _, l := range w.looks {
		if l.set {
			if one != nil {
				t.Fatal("two looks are set")
			}
			one = l
		}
	}
	return one
}

// tick lets the look that is set go off.
func (w *watched) tick(t *testing.T) {
	t.Helper()
	l := w.next(t)
	if l == nil {
		t.Fatal("no look is set")
	}
	l.set = false
	l.run()
}

// The limits are read again as the user comes back to the app and every half a
// minute from then on, until the app goes behind another.
func TestLimitsAreWatchedWhileLookedAt(t *testing.T) {
	w := watchedPage(t)
	both := []string{backend.AgentClaude, backend.AgentCodex}
	started := []string{"start " + backend.AgentClaude, "start " + backend.AgentCodex}
	slices.Sort(both)
	slices.Sort(started)
	if w.next(t) != nil {
		t.Error("a look is set before the app is in front")
	}
	InFront(w.p.ui, true)
	if l := w.next(t); l == nil || l.after != 30*time.Second {
		t.Fatalf("the next look is %+v", l)
	}
	if got := w.took(); len(got) != 0 {
		t.Errorf("read %q right after they were read", got)
	}
	// Coming back reads them at once, unless they are seconds old.
	InFront(w.p.ui, false)
	if w.next(t) != nil {
		t.Error("a look is set while the app is behind another")
	}
	w.ago(returnGap)
	InFront(w.p.ui, true)
	if got := w.took(); !slices.Equal(got, started) {
		t.Errorf("coming back read %q", got)
	}
	// From then on by the clock: a chat's own process at every look, and an
	// agent started for it at every other.
	for i, c := range []struct {
		age  time.Duration
		want []string
	}{{watchTime, both}, {2 * watchTime, started}, {watchTime, both}} {
		w.ago(c.age)
		w.tick(t)
		if got := w.took(); !slices.Equal(got, c.want) {
			t.Errorf("look %d read %q, want %q", i, got, c.want)
		}
	}
	// A look already going off as the app goes behind another reads nothing and
	// sets no other.
	late := w.next(t)
	InFront(w.p.ui, false)
	w.ago(time.Hour)
	late.run()
	if got := w.took(); len(got) != 0 || w.next(t) != nil {
		t.Errorf("read %q behind another app", got)
	}
	// Hidden limits are not read.
	InFront(w.p.ui, true)
	w.took()
	w.p.toggleFigures()
	w.ago(time.Hour)
	if got := w.took(); len(got) != 0 || w.next(t) != nil {
		t.Errorf("read %q or left a timer while hidden", got)
	}
}

// Another menu open, nothing is read and no look is set, until a chat menu is
// opened again.
func TestLimitsRestInOtherMenus(t *testing.T) {
	w := watchedPage(t)
	ui := w.p.ui
	ui.Tabs = shell.NewPillTabs(container.NewTabItem("Log Work", widget.NewLabel("")), container.NewTabItem(shell.SessionsTabName, widget.NewLabel("")))
	w.ago(time.Hour)
	InFront(ui, true)
	if got := w.took(); len(got) != 0 || w.next(t) != nil {
		t.Fatalf("read %q in another menu", got)
	}
	ui.Tabs.SelectName(shell.SessionsTabName)
	w.p.opened()
	if w.next(t) == nil {
		t.Fatal("no look is set in the chat menu")
	}
	ui.Tabs.SelectIndex(0)
	w.tick(t) // the one set there finds nobody looking, and is the last
	if got := w.took(); len(got) != 0 || w.next(t) != nil {
		t.Errorf("read %q after the menu was left", got)
	}
}

// Read again, only an agent's own lines are drawn, and only when they say
// something else: the buttons beside them stay where they are.
func TestWatchedLimitsRedrawOnlyThemselves(t *testing.T) {
	w := watchedPage(t)
	f := w.p.figures
	InFront(w.p.ui, true)
	column := slices.Clone(f.box.Objects)
	shown := func() fyne.CanvasObject { return f.limits[backend.AgentClaude].Objects[0] }
	look := func() fyne.CanvasObject {
		w.ago(watchTime)
		w.tick(t)
		return shown()
	}
	first := shown()
	second := look()
	if second == first || f.plans[backend.AgentClaude].Limits[0].Used != 40 {
		t.Error("new limits are not drawn")
	}
	if look() != second {
		t.Error("the same limits are drawn again")
	}
	w.err = backend.ErrNotRunning
	if look() != second || f.plans[backend.AgentClaude].err != nil {
		t.Error("an agent that is not running changed its limits")
	}
	w.err = errors.New("offline")
	if look() == second || f.plans[backend.AgentClaude].err == nil || len(f.plans[backend.AgentClaude].Limits) != 1 {
		t.Error("a failed read is not said beside the limits known")
	}
	if !slices.Equal(f.box.Objects, column) {
		t.Error("the whole column was drawn again")
	}
}

// Hours of looking keep one look, one set of lines and no goroutines.
func TestWatchingLimitsKeepsNothing(t *testing.T) {
	w := watchedPage(t)
	InFront(w.p.ui, true)
	parts := func() int {
		n := 0
		var count func(o fyne.CanvasObject)
		count = func(o fyne.CanvasObject) {
			n++
			switch x := o.(type) {
			case *fyne.Container:
				for _, k := range x.Objects {
					count(k)
				}
			case *container.ThemeOverride:
				count(x.Content)
			}
		}
		count(w.p.figures.box)
		return n
	}
	round := func() {
		w.used = 100 - w.used // told apart from the last, so drawn
		w.ago(watchTime)
		w.tick(t)
		if len(w.looks) > 2 {
			w.looks = w.looks[len(w.looks)-2:]
		}
		InFront(w.p.ui, false)
		InFront(w.p.ui, true)
	}
	round()
	round()
	had, running := parts(), runtime.NumGoroutine()
	for range 500 {
		round()
	}
	if got := parts(); got != had {
		t.Errorf("the column grew from %d parts to %d", had, got)
	}
	if got := runtime.NumGoroutine(); got > running {
		t.Errorf("goroutines grew from %d to %d", running, got)
	}
	if w.next(t) == nil || len(watches) != 1 {
		t.Errorf("%d watches", len(watches))
	}
}
