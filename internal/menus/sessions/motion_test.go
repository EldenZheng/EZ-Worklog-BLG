package sessions

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// heldDriver keeps each motion pending, for a test to play frame by frame.
type heldDriver struct {
	fyne.Driver
	anims []*fyne.Animation
}

func (d *heldDriver) StartAnimation(a *fyne.Animation) { d.anims = append(d.anims, a) }
func (d *heldDriver) StopAnimation(*fyne.Animation)    {}

type heldApp struct {
	fyne.App
	driver fyne.Driver
}

func (a *heldApp) Driver() fyne.Driver { return a.driver }

func holdMotion(t *testing.T) *heldDriver {
	t.Helper()
	base := fyne.CurrentApp()
	d := &heldDriver{Driver: base.Driver()}
	fyne.SetCurrentApp(&heldApp{App: base, driver: d})
	t.Cleanup(func() { fyne.SetCurrentApp(base) })
	return d
}

// What the agent is doing folds in under the last message and out again, with
// the end of the conversation in view all the way.
func TestStatusStripFoldsUnderTheLastMessage(t *testing.T) {
	p, _ := testPage(t)
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
	c := p.open
	c.change(func() {
		for range 60 {
			c.thread.add(backend.ChatMessage{Role: backend.RoleAgent, Text: "A line of an answer."}, nil)
		}
	})
	c.settle()
	d := holdMotion(t)
	strip := c.body.Objects[len(c.body.Objects)-1]
	play := func(when string, from, to float32) {
		t.Helper()
		var fold *fyne.Animation
		for _, a := range d.anims { // the bar's own and the thread's glide wait for frames, up to four times as long
			if a.Duration == motionTime {
				fold = a
			}
		}
		if fold == nil {
			t.Fatalf("%s: the strip does not move over %v", when, motionTime)
		}
		d.anims = nil
		if h := strip.MinSize().Height; h != from {
			t.Errorf("%s: it starts %v tall, not %v", when, h, from)
		}
		last := from
		for _, share := range []float32{0.25, 0.5, 0.75, 1} {
			fold.Tick(share)
			h := strip.MinSize().Height
			if (h-last)*(to-from) <= 0 {
				t.Errorf("%s: at %v it is %v tall after %v", when, share, h, last)
			}
			last = h
			if c.gliding == nil && c.end()-c.scroll.Offset.Y > 1 {
				t.Errorf("%s: at %v the end is %v below the view", when, share, c.end()-c.scroll.Offset.Y)
			}
		}
	}
	c.setStatus("Thinking")
	full := strip.(*shell.Fold).Content.MinSize().Height
	c.stopGlide()
	play("in", 0, full)
	c.setStatus("")
	c.stopGlide()
	play("out", full, 0)
	if strip.Visible() {
		t.Error("the empty strip still takes room")
	}
}

// A limit read again moves its bar on from what it showed.
func TestLimitBarsMoveOn(t *testing.T) {
	w := watchedPage(t)
	InFront(w.p.ui, true)
	w.ago(watchTime)
	w.tick(t)
	slot := "chat/" + shell.SessionsTabName + "/" + backend.AgentClaude + "/5 hours"
	meter := w.p.ui.Meters[slot]
	if meter == nil || meter.Parts[0].Weight != 0.4 {
		t.Fatalf("no bar in %q at 40%%", slot)
	}
	holdMotion(t)
	w.used = 80
	w.ago(watchTime)
	w.tick(t)
	if w.p.ui.Meters[slot] != meter || meter.Animation == nil || meter.Animation.Duration != motionTime {
		t.Fatal("the bar does not move on")
	}
	if at := meter.Parts[0].Weight; at != 0.4 {
		t.Errorf("it jumped to %v", at)
	}
	meter.Animation.Tick(0.5)
	if at := meter.Parts[0].Weight; at < 0.59 || at > 0.61 {
		t.Errorf("half-way it is at %v", at)
	}
	meter.Animation.Tick(1)
	if fill := meter.Fill.Objects[0].(*canvas.Rectangle).FillColor; fill == nil || meter.Parts[0].Weight != 0.8 {
		t.Errorf("it ends at %v in %v", meter.Parts[0].Weight, fill)
	}
}

// Hiding the figures fades them as slowly as bringing them back does.
func TestFiguresFadeBothWaysAlike(t *testing.T) {
	p, _ := testPage(t)
	d := holdMotion(t)
	for _, when := range []string{"away", "back"} {
		d.anims = nil
		p.toggleFigures()
		if len(d.anims) == 0 {
			t.Fatalf("%s: nothing fades", when)
		}
		for _, a := range d.anims {
			if a.Duration != motionTime {
				t.Errorf("%s takes %v", when, a.Duration)
			}
			a.Tick(1)
		}
	}
	if motionTime != 600*time.Millisecond {
		t.Errorf("the chat menus move over %v", motionTime)
	}
}
