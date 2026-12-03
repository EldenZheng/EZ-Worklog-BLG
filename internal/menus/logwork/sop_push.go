package logwork

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// PushDay is the latest date entries may be pushed for: today. Tests that are not
// about the rule stand in a day of their own.
var PushDay = shell.Today

// WatchDay refreshes the saved cards and open forms across midnight. The
// minute check also catches a sleeping laptop or a change to its clock.
func WatchDay(ui *shell.UI, previous string, closed <-chan struct{}) {
	for {
		now := time.Now().In(backend.MalaysiaTime)
		if today := backend.WorkDate(now); today != previous {
			was := previous
			previous = today
			fyne.Do(func() {
				if ui.WeekStart == backend.WeekStartOf(was) {
					ui.WeekStart = backend.WeekStartOf(today)
				}
				for _, refresh := range ui.LogDayListeners {
					refresh()
				}
				DrawRecent(ui)
			})
		}
		midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
		timer := time.NewTimer(min(time.Minute, midnight.Sub(now)))
		select {
		case <-closed:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

type worklogActions struct {
	row    *fyne.Container
	reflow func() // the surrounding header, when the row sits in a popup
}

// newWorklogActions folds away the push button and its gap for future dates.
// Sent entries remain retryable on any day.
func newWorklogActions(save, push *widget.Button, date *WorklogDatePicker, sent bool) *worklogActions {
	due := func(iso string) bool {
		return sent || PushDay == nil || backend.RowPushable(backend.Row{"date": iso}, PushDay())
	}
	open := due(date.ISO())
	pushView := shell.GitHubButton(push)
	if !open {
		push.Disable()
	}
	// Fold the gap together with the button so Save moves all the way right.
	slot := shell.NewHorizontalFold(container.New(layout.NewCustomPaddedLayout(0, 0, theme.Padding(), 0), pushView), open)
	actions := &worklogActions{row: container.New(layout.NewCustomPaddedHBoxLayout(0), layout.NewSpacer(), save, slot)}
	prev := date.OnChanged
	date.OnChanged = func(iso string) {
		if prev != nil {
			prev(iso)
		}
		show := due(iso)
		if show == slot.Open() {
			return
		}
		if show {
			push.Enable()
		} else {
			push.Disable()
		}
		slot.Slide(show, func(bool) {
			if actions.reflow != nil {
				actions.reflow()
			}
			shell.Reflow(false, actions.row)
		})
	}
	return actions
}

// rowSent reports whether r has been pushed, wholly or in part.
func rowSent(r backend.Row) bool { return r["pushed_at"] != "" || r["issue_url"] != "" }

// copyRefButton copies the reference a commit uses to name r's Worklog, as
// the SOP has commits do: push the Worklog, copy its ref, then commit. It is
// nil for an entry with no Worklog to name.
func copyRefButton(r backend.Row) *shell.HoverButton {
	ref := backend.WorklogRef(r["issue_url"])
	if ref == "" || !backend.SOPApplies(r["date"]) || backend.RowIsLegacy(r) {
		return nil
	}
	var b *shell.HoverButton
	b = shell.NewHoverButton("", theme.ContentCopyIcon(), func() {
		fyne.CurrentApp().Clipboard().SetContent(ref)
		b.SetIcon(theme.ConfirmIcon())
	})
	b.Importance = widget.LowImportance
	return b
}
