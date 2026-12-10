package tests

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/logwork"
	"worklog/internal/shared/backend"
)

// waitForButton polls the window's popups for a button with the given label.
func waitForButton(t *testing.T, w fyne.Window, label string) *widget.Button {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, o := range w.Canvas().Overlays().List() {
			if b := deepButton(o, label); b != nil {
				return b
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no %q button appeared", label)
	return nil
}

// deepButton finds a button by label anywhere under o, inside widgets such
// as dialogs too.
func deepButton(o fyne.CanvasObject, label string) *widget.Button {
	if b, ok := o.(*widget.Button); ok && b.Text == label {
		return b
	}
	var kids []fyne.CanvasObject
	switch x := o.(type) {
	case *fyne.Container:
		kids = x.Objects
	case fyne.Widget:
		kids = test.WidgetRenderer(x).Objects()
	}
	for _, k := range kids {
		if b := deepButton(k, label); b != nil {
			return b
		}
	}
	return nil
}

// A push that fails says so in a popup with a button to push the same entry
// again, so a retry does not mean hunting for the entry on the week.
func TestFailedPushPopupOffersPushAgain(t *testing.T) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	if _, err := ui.Store.AppendRows([]backend.Row{{
		"date": "2026-08-10", "minutes": "60", "issue": "exampleorg/app#1",
		"mode": "issue", "remarks": "Fix the export", "owner": "team-alex",
	}}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	old := backend.PushEntry
	backend.PushEntry = func(backend.Config, string, string, string, int, string, string, string, string, string, ...func(backend.FetchProgress)) (backend.PushResult, error) {
		if calls.Add(1) == 1 {
			return backend.PushResult{}, errors.New("GitHub is down")
		}
		return backend.PushResult{URL: "https://github.com/exampleorg/app/issues/2"}, nil
	}
	t.Cleanup(func() { backend.PushEntry = old })

	logwork.DrawRecent(ui)
	push := buttonNamed(ui.WeekBox, "Push")
	if push == nil {
		t.Fatalf("saved entry has no push button: %v", labels(ui.WeekBox))
	}
	test.Tap(push)
	again := waitForButton(t, ui.Win, "Push again")
	test.Tap(again)
	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if calls.Load() != 2 {
		t.Fatalf("Push again should push the entry a second time, got %d pushes", calls.Load())
	}
}

func TestSaveAndPushEditorsShowPushResult(t *testing.T) {
	const issue = "exampleorg/repo#5"
	const worklogURL = "https://github.com/exampleorg/repo/issues/6"
	const date = "2026-08-10"
	for _, editor := range []string{"pending commits", "saved entry"} {
		t.Run(editor, func(t *testing.T) {
			ui := editorUI(t)
			defer fyne.CurrentApp().Quit()
			ui.Cfg.WorklogOwner = "team-alex"
			ui.Win.Resize(fyne.NewSize(1100, 760))
			listeners := len(ui.LogDayListeners)
			if editor == "pending commits" {
				group := pendingCommit("aaaaaaa", issue, date+"T10:00:00+08:00")
				group.Remarks = "Fix the export"
				logwork.OpenGroupEditor(ui, group)
				walkRendered(ui.Win.Canvas().Overlays().Top(), func(o fyne.CanvasObject) {
					if field, ok := o.(*widget.Entry); ok && field.PlaceHolder == "480" {
						field.SetText("60")
					}
				})
			} else {
				rows, err := ui.Store.AppendRows([]backend.Row{{
					"date": date, "minutes": "60", "issue": issue,
					"remarks": "Fix the export", "owner": "team-alex",
				}})
				if err != nil {
					t.Fatal(err)
				}
				logwork.OpenPendingIssue(ui, rows, nil)
			}

			pushes := 0
			oldPush := backend.PushEntry
			t.Cleanup(func() { backend.PushEntry = oldPush })
			backend.PushEntry = func(_ backend.Config, _, _, _ string, minutes int, _, _, _, resume, _ string, _ ...func(backend.FetchProgress)) (backend.PushResult, error) {
				pushes++
				if minutes != 60 {
					t.Fatalf("push used %d minutes, want 60", minutes)
				}
				if pushes == 1 {
					return backend.PushResult{URL: worklogURL, Problems: []string{"Project unavailable"}}, nil
				}
				if resume != worklogURL {
					t.Fatalf("retry used URL %q, want %q", resume, worklogURL)
				}
				return backend.PushResult{URL: worklogURL}, nil
			}
			test.Tap(waitForButton(t, ui.Win, "Save & push"))
			result := ui.Win.Canvas().Overlays().Top()
			if result == nil || !hasLabel(result, "Push incomplete") || !hasLabel(result, "Project unavailable") {
				t.Fatal("Save & push did not open the incomplete push popup")
			}
			test.Tap(waitForButton(t, ui.Win, "Push again"))
			result = ui.Win.Canvas().Overlays().Top()
			if result == nil || !hasLabel(result, "Push complete") || !hasLabel(result, "Pushed:") {
				t.Fatal("retry did not open the completed push popup")
			}
			test.Tap(waitForButton(t, ui.Win, "OK"))
			if ui.Win.Canvas().Overlays().Top() != nil || len(ui.LogDayListeners) != listeners {
				t.Fatal("the editor should close after saving and pushing")
			}
			rows, err := ui.Store.ReadRows()
			if err != nil || pushes != 2 || len(rows) != 1 || rows[0]["issue_url"] != worklogURL || rows[0]["pushed_at"] == "" {
				t.Fatalf("expected two pushes of one saved entry, got %d pushes, %v, %v", pushes, rows, err)
			}
		})
	}
}
