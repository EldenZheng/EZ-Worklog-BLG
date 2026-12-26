package shell

import (
	"slices"
	"testing"

	"fyne.io/fyne/v2"
)

type taskbarWindow struct {
	fyne.Window
	states []bool
}

func (w *taskbarWindow) WorklogTaskbar(busy bool) { w.states = append(w.states, busy) }

func TestTaskbarFollowsOverlappingJobs(t *testing.T) {
	win := &taskbarWindow{}
	ui := &UI{Win: win}
	ui.TrackActivity()
	a := &ui.activity
	quick := ui.BeginWork()
	old := a.pending
	quick()
	first := ui.BeginWork()
	a.reveal(old) // a late frame from the short job
	if a.pending == nil || !slices.Equal(win.states, []bool{false}) {
		t.Fatalf("quick task flashed the taskbar: %v", win.states)
	}
	a.pending.Stop()
	a.reveal(a.pending)
	second := ui.BeginWork()
	first()
	first() // an agent can close after its turn ended
	if !slices.Equal(win.states, []bool{false, true}) {
		t.Fatalf("one task is still working: %v", win.states)
	}
	second()
	if !slices.Equal(win.states, []bool{false, true, false}) || a.count != 0 {
		t.Fatalf("taskbar did not return to idle: %v", win.states)
	}
}

func TestTaskbarCountsAsyncButNotIdleChecks(t *testing.T) {
	inline := RunAsyncInline
	RunAsyncInline = true
	t.Cleanup(func() { RunAsyncInline = inline })
	ui := &UI{Win: &taskbarWindow{}}
	ui.TrackActivity()
	ui.Async(func() error {
		if ui.activity.count != 1 {
			t.Error("background job is missing")
		}
		return nil
	}, func() {
		if ui.activity.count != 1 {
			t.Error("cleared before applying the results")
		}
	})
	ui.Poll(func() error {
		if ui.activity.count != 0 || ui.activity.pending != nil {
			t.Error("idle checks should leave the taskbar at rest")
		}
		return nil
	}, nil)
}
