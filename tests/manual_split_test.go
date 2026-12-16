package tests

import (
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/logwork"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

const manualRemarksPlaceholder = "- one bullet per thing done; this becomes the worklog remarks"

func manualKindPicker(t *testing.T, tab fyne.CanvasObject) *shell.UnderlineTabs {
	t.Helper()
	var kinds *shell.UnderlineTabs
	walk(tab, func(o fyne.CanvasObject) {
		if g, ok := o.(*shell.UnderlineTabs); ok && len(g.Options) > 0 && g.Options[0] == "Commits" {
			kinds = g
		}
	})
	if kinds == nil {
		t.Fatal("missing Log Work kind selector")
	}
	return kinds
}

// Every manual kind with a remarks box offers the popup's split from the cap
// up, and a split entry saves its full text as the issue body.
func TestManualFormSplitsLongRemarks(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	ui.IssueInfo = map[string]backend.IssueInfo{"exampleorg/repo#7": {Title: "Known issue"}}
	tab := logwork.BuildLogTab(ui)
	kinds := manualKindPicker(t, tab)

	for _, tc := range []struct {
		pick, wantKind string
		fill           func()
	}{
		{"Worklog", backend.KindOther, func() {
			entryByPlaceholder(tab, logwork.IssuePlaceholder).SetText("exampleorg/repo#7")
		}},
		{"Meeting", backend.KindMeeting, func() {
			entryByPlaceholder(tab, "Meeting title (e.g. Sprint planning)").SetText("Standup")
		}},
		{"Code Review", backend.KindCodeReview, nil},
	} {
		t.Run(tc.pick, func(t *testing.T) {
			kinds.SetSelected(tc.pick)
			entry := entryByPlaceholder(tab, manualRemarksPlaceholder)
			check := draftSplitCheck(tab)
			if entry == nil || check == nil {
				t.Fatal("form has no remarks box or split tick")
			}
			entry.SetText(strings.Repeat("x", backend.RemarkCap-1))
			if check.Visible() {
				t.Fatal("split offered below the cap")
			}
			entry.SetText(strings.Repeat("x", backend.RemarkCap))
			if !check.Visible() {
				t.Fatal("split missing at exactly 1024")
			}
			if tc.fill == nil {
				return // saving needs GitHub for these; the offer is what is checked
			}
			tc.fill()
			entryByPlaceholder(tab, "minutes").SetText("30")

			long := strings.Repeat("- completed some work\n", 70)
			entry.SetText(long)
			before, err := ui.Store.ReadRows()
			if err != nil {
				t.Fatal(err)
			}
			// Past the cap is no reason to refuse: saved whole, one text.
			tapButton(t, tab, "Save draft")
			if rows, _ := ui.Store.ReadRows(); len(rows) != len(before)+1 ||
				rows[len(rows)-1]["remarks"] != strings.TrimSpace(long) {
				t.Fatal("over-cap remarks should save whole without the split")
			}
			// Saving cleared the form: fill it again for the split.
			tc.fill()
			entryByPlaceholder(tab, "minutes").SetText("30")
			entry.SetText(long)
			check.SetChecked(true)
			const summary = "- completed the work"
			splitRemarksEntry(t, tab).SetText(summary)
			tapButton(t, tab, "Save draft")
			rows, err := ui.Store.ReadRows()
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != len(before)+2 {
				t.Fatalf("rows = %d, want %d", len(rows), len(before)+2)
			}
			var saved backend.Row
			for _, row := range rows {
				if row["type"] == tc.wantKind {
					saved = row
				}
			}
			if saved["issue_body"] != strings.TrimSpace(long) || saved["remarks"] != summary {
				t.Fatalf("split texts not saved intact: body=%d, remarks=%d", len(saved["issue_body"]), len(saved["remarks"]))
			}
			if check.Checked || check.Visible() || entry.Text != "" {
				t.Fatal("form did not go back to one empty box after saving")
			}
		})
	}
}

func TestManualDraftAnimatesWhileTheSaveNoticeIsOpen(t *testing.T) {
	checkManualDraftMotion(t, true)
}

func TestManualDraftAnimatesWhenTheSavedCalendarComesIntoView(t *testing.T) {
	checkManualDraftMotion(t, false)
}

func checkManualDraftMotion(t *testing.T, visible bool) {
	t.Helper()
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	ui.IssueInfo = map[string]backend.IssueInfo{"exampleorg/repo#7": {Title: "Known issue"}}
	if visible {
		ui.Win.Resize(fyne.NewSize(2400, 1500))
	} else {
		ui.Win.Resize(fyne.NewSize(1100, 280))
	}
	tab := ui.Win.Content()
	manualKindPicker(t, tab).SetSelected("Worklog")
	entryByPlaceholder(tab, logwork.IssuePlaceholder).SetText("exampleorg/repo#7")
	entryByPlaceholder(tab, "minutes").SetText("30")
	entryByPlaceholder(tab, manualRemarksPlaceholder).SetText("- drafted from the top of Log Work")
	logwork.DrawRecent(ui)

	day := shell.Today()
	date, _ := time.Parse("2006-01-02", day)
	meter := ui.Meters["strip/"+date.Format("Mon")]
	driver := collectMotion(t)
	tapButton(t, tab, "Save draft")
	rows, err := ui.Store.ReadRows()
	if err != nil || len(rows) != 1 {
		t.Fatalf("the form did not save its draft: %v", err)
	}
	var ok *widget.Button
	walkPopup(ui.Win.Canvas().Overlays().Top(), func(o fyne.CanvasObject) {
		if b, isButton := o.(*widget.Button); isButton && b.Text == "OK" {
			ok = b
		}
	})
	if ok == nil {
		t.Fatal("missing draft saved confirmation")
	}
	if !visible {
		ok.OnTapped()
		if len(dragTilesIn(ui.WeekCols[day])) != 0 || meter.Animation != nil {
			t.Fatal("the draft and meter should wait until the calendar is visible")
		}
		var page *container.Scroll
		walk(tab, func(o fyne.CanvasObject) {
			if scroll, ok := o.(*container.Scroll); ok && page == nil {
				page = scroll
			}
		})
		if page == nil {
			t.Fatal("missing Log Work scroll")
		}
		page.ScrollToBottom()
	}
	barMotion := meter.Animation
	if barMotion == nil || barMotion.Duration != 600*time.Millisecond || meter.Parts[0].Weight != 0 {
		t.Fatal("the bar should begin a 600 ms fill from its previous reading")
	}
	var bubble *shell.Reveal
	walk(ui.WeekCols[day], func(o fyne.CanvasObject) {
		if r, ok := o.(*shell.Reveal); ok && r.Fold {
			bubble = r
		}
	})
	if bubble == nil || bubble.Share() != 0 {
		t.Fatal("the newly saved bubble should start folded")
	}
	advance := func(share float32) {
		for _, anim := range driver.anims {
			if anim.Duration == shell.WeekCalendarMotionTime {
				anim.Tick(share)
			}
		}
	}
	advance(.5)
	if bubble.Share() != .5 || meter.Parts[0].Weight <= 0 || meter.Parts[0].Weight >= 30.0/backend.Target {
		t.Fatal("both the bubble and its meter should be in motion at the midpoint")
	}
	col := ui.WeekCols[day]
	if !contains(labels(col.Heading), "+15 min") || !contains(labels(bubble), "15 min") || col.Waiting != 30 {
		t.Fatalf("the heading and bubble should count up without changing the saved minutes: %v", labels(col))
	}
	if visible && !contains(labels(col.Heading), logwork.DayScoreLine(15)) {
		t.Fatalf("percentage and time remaining should match the animated minutes: %v", labels(col.Heading))
	}
	advance(1)
	if visible {
		ok.OnTapped()
	}
	if len(dragTilesIn(ui.WeekCols[day])) != 1 || meter.Parts[0].Weight != 30.0/backend.Target ||
		!contains(labels(ui.WeekCols[day].Heading), "+30 min") || meter.Animation != nil {
		t.Fatal("the new draft and its minutes should settle in the calendar")
	}
}

// Under the cap a manual entry stays one text, and Bulk Review, which has no
// remarks box, never picks up what was left in it.
func TestManualFormWithoutSplitStoresNoBody(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	ui.IssueInfo = map[string]backend.IssueInfo{"exampleorg/repo#7": {Title: "Known issue"}}
	tab := logwork.BuildLogTab(ui)
	kinds := manualKindPicker(t, tab)

	kinds.SetSelected("Worklog")
	entryByPlaceholder(tab, logwork.IssuePlaceholder).SetText("exampleorg/repo#7")
	entryByPlaceholder(tab, "minutes").SetText("15")
	entryByPlaceholder(tab, manualRemarksPlaceholder).SetText("- short")
	tapButton(t, tab, "Save draft")
	rows, err := ui.Store.ReadRows()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["remarks"] != "- short" || rows[0]["issue_body"] != "" {
		t.Fatalf("rows = %v", rows)
	}

	entryByPlaceholder(tab, manualRemarksPlaceholder).SetText(strings.Repeat("- left over\n", 120))
	draftSplitCheck(tab).SetChecked(true)
	kinds.SetSelected("Bulk Review")
	entryByPlaceholder(tab, logwork.PullRequestPlaceholder).SetText("https://github.com/exampleorg/repo/pull/1")
	entryByPlaceholder(tab, "10").SetText("20")
	entryByPlaceholder(tab, "- what you checked on this PR, a point per line").SetText("- checked the paging")
	tapButton(t, tab, "Save draft")
	rows, err = ui.Store.ReadRows()
	if err != nil {
		t.Fatal(err)
	}
	var bulk backend.Row
	for _, row := range rows {
		if row["type"] == backend.KindBulkReview {
			bulk = row
		}
	}
	// The PR's own remarks go in the issue body; the board keeps the bare list.
	if bulk == nil || bulk["issue_body"] != "https://github.com/exampleorg/repo/pull/1 (20m)\n- checked the paging" ||
		bulk["remarks"] != "https://github.com/exampleorg/repo/pull/1 (20m)" {
		t.Fatalf("bulk row = %v", bulk)
	}
}

// A saved bulk review opens on the same sheet as the Bulk Review form, and
// saving it writes the PR list and the points back the same way.
func TestSavedBulkReviewEditsOnTheSheet(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	made, err := ui.Store.AppendRows([]backend.Row{{
		"date": shell.Today(), "minutes": "25", "type": backend.KindBulkReview, "mode": "issue",
		"remarks":    "https://github.com/o/r/pull/1 (10m)\nhttps://github.com/o/r/pull/2 (15m)",
		"issue_body": "https://github.com/o/r/pull/1 (10m)\n- Approved, no blocking issues\n\nhttps://github.com/o/r/pull/2 (15m)\n- Checked the paging",
	}})
	if err != nil {
		t.Fatal(err)
	}
	form := logwork.RowEditor(ui, made[0], func() {}, nil).All()
	var prs, notes []*widget.Entry
	walk(form, func(o fyne.CanvasObject) {
		if e, ok := o.(*widget.Entry); ok {
			switch e.PlaceHolder {
			case logwork.PullRequestPlaceholder:
				prs = append(prs, e)
			case "- what you checked on this PR, a point per line":
				notes = append(notes, e)
			}
		}
	})
	if len(prs) != 2 || prs[1].Text != "https://github.com/o/r/pull/2" || notes[1].Text != "- Checked the paging" {
		t.Fatalf("sheet rows = %d, notes %v", len(prs), notes)
	}
	if !contains(labels(form), "Total: 25 min") {
		t.Fatalf("total missing: %v", labels(form))
	}
	notes[1].SetText("**Checked** the paging\n- `Approved`, no blocking issues")
	tapButton(t, form, "Save")
	rows, _ := ui.Store.ReadRows()
	if rows[0]["remarks"] != "https://github.com/o/r/pull/1 (10m)\nhttps://github.com/o/r/pull/2 (15m)" ||
		!strings.HasSuffix(rows[0]["issue_body"], "(15m)\n- **Checked** the paging\n- `Approved`, no blocking issues") || rows[0]["minutes"] != "25" {
		t.Fatalf("saved = %q / %q / %q", rows[0]["remarks"], rows[0]["issue_body"], rows[0]["minutes"])
	}
}
