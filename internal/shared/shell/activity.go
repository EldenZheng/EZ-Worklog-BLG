package shell

import (
	"time"

	"fyne.io/fyne/v2"
)

// Activity belongs to the window. A chat can keep working behind a different
// tab, and a second task can finish before the first one does.
type activity struct {
	show    func(bool)
	count   int
	pending *time.Timer
}

// TrackActivity connects the main window before it is shown. Only the
// Windows driver has a taskbar indicator.
func (ui *UI) TrackActivity() {
	if w, ok := ui.Win.(interface{ WorklogTaskbar(bool) }); ok {
		ui.activity.show = w.WorklogTaskbar
		ui.activity.show(false)
	}
}

// BeginWork marks a job outside Async, such as a whole agent turn. Both this
// call and the returned finish function run on the UI thread.
func (ui *UI) BeginWork() func() {
	if ui == nil || ui.activity.show == nil {
		return func() {}
	}
	a := &ui.activity
	a.count++
	if a.count == 1 {
		// Avoid flashing the taskbar for a quick local read.
		var pending *time.Timer
		pending = time.AfterFunc(300*time.Millisecond, func() {
			fyne.Do(func() { a.reveal(pending) })
		})
		a.pending = pending
	}
	done := false
	return func() {
		if done {
			return
		}
		done = true
		a.count--
		if a.count == 0 {
			if a.pending != nil {
				a.pending.Stop()
				a.pending = nil
			} else {
				a.show(false)
			}
		}
	}
}

func (a *activity) reveal(pending *time.Timer) {
	if pending != nil && a.pending == pending {
		a.pending = nil
		a.show(true)
	}
}
