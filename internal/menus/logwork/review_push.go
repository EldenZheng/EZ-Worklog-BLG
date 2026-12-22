package logwork

import (
	"errors"
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

var errReviewPushCancelled = errors.New("code review was not combined; the entry remains saved locally")

// All manual push entry points use this gate, including saved rows and retries.
// The confirmation is on the UI thread; GitHub reads and writes stay off it.
//
// done gets the pull requests the push made ready, so the push's own result
// can offer them rather than a second popup turning up after it. An entry with
// an earlier one on its issue still waiting asks first (confirmPushOrder);
// held back, done gets errPushOrderCancelled. Before either, a field the
// push needs that Settings lack is warned about (checkPushSettings); held
// back for that, done gets errSettingsNeeded.
func pushSavedEntry(ui *shell.UI, r backend.Row, popup *shell.PopupSequence, done func(backend.Row, backend.PushResult, []backend.PullRequestPlan, error)) {
	checkPushSettings(ui, r, func() {
		if backend.RowIsSupportSlate(r) {
			pushSavedEntryNow(ui, r, popup, done)
			return
		}
		confirmPushOrder(ui, r, func() { pushSavedEntryNow(ui, r, popup, done) }, func() {
			done(r, backend.PushResult{}, nil, errPushOrderCancelled)
		})
	}, func() { done(r, backend.PushResult{}, nil, errSettingsNeeded) })
}

// pushSavedEntryNow is pushSavedEntry once the push order is settled.
func pushSavedEntryNow(ui *shell.UI, r backend.Row, popup *shell.PopupSequence, done func(backend.Row, backend.PushResult, []backend.PullRequestPlan, error)) {
	bulk := backend.RowIsBulkCodeReview(r)
	// One progress box from the first request to the last. A Bulk Review
	// checks GitHub for code reviews already filed, and may stop to ask about
	// combining them, before it writes: all in this same popup.
	title := "Pushing to GitHub…"
	if bulk {
		title = "Pushing code reviews to GitHub…"
	}
	progress := popup.Progress(title)
	if bulk {
		progress(backend.FetchProgress{Total: 100, Stage: "Checking existing code reviews on GitHub"})
	}

	var res backend.PushResult
	var plan *backend.DailyReviewPush
	var pushErr error
	// The Worklog and its commits' references share this one progress bar.
	var plans []backend.PullRequestPlan
	finish := func() { done(r, res, plans, pushErr) }
	// A meeting or bulk review has its own Worklog issue; once that is pushed
	// it goes under a parent Task, in the last part of the same bar.
	const parentStart = 90
	fileUnderParent := func() {
		if pushErr != nil || !backend.HasWorklogParent(r) {
			return
		}
		progress(backend.FetchProgress{Done: parentStart, Total: 100, Stage: "Filing under its parent"})
		res = backend.AddWorklogParent(ui.Cfg, r, res)
	}
	ui.Async(func() error {
		r, pushErr = ui.Store.ResolveRemarkImages(ui.Cfg, r)
		if pushErr != nil {
			return nil
		}
		if backend.RowIsSupportSlate(r) {
			res, pushErr = backend.PushSupportDraft(ui.Cfg, r, progress)
			return nil
		}
		r, pushErr = resolveForPush(ui, r)
		if pushErr != nil {
			return nil
		}
		if bulk {
			plan, pushErr = backend.PrepareDailyReviewPush(r)
			return nil
		}
		// Merged commits are linked from the Worklog rather than rewritten.
		r = ui.Store.CheckRowMerged(r)
		body := backend.TrimRemarks(backend.OrDefault(r["remarks"], r["description"]))
		if r["type"] == backend.KindMeeting && (r["meeting_title"] != "" || r["meeting_recording"] != "") {
			res, pushErr = backend.PushMeetingEntry(ui.Cfg, r, scaledProgress(progress, parentStart))
			fileUnderParent()
			return nil
		}
		if r["type"] == backend.KindIndependent && backend.RowPushMode(r) == "issue" {
			res, pushErr = backend.PushIndependentEntry(ui.Cfg, r, scaledProgress(progress, parentStart))
			fileUnderParent()
			return nil
		}
		res, pushErr = backend.PushEntry(ui.Cfg, r["issue"], r["date"], r["owner"],
			r.Minutes(), body, backend.WorklogIssueBody(r, body), backend.RowPushMode(r), r["issue_url"],
			backend.SubTitleBaseFor(ui.Cfg, r), scaledProgress(progress, pushShare(r)))
		fileUnderParent()
		if pushErr == nil {
			plans = planPullRequests(ui, refsAfterPush(ui, r, &res, popup))
		}
		return nil
	}, func() {
		if pushErr != nil || plan == nil {
			if pushErr == nil {
				ui.RefreshLoggedShas()
			}
			finish()
			return
		}
		push := func() {
			const checkShare = 15
			composer := shell.NewProgressComposer(func(p backend.FetchProgress) {
				if p.Stage == "" {
					p.Stage = "Updating the code review on GitHub"
				}
				progress(p)
			})
			composer.Advance(checkShare)
			ui.Async(func() error {
				res, pushErr = backend.PushDailyReview(ui.Cfg, plan, composer.Phase(parentStart-checkShare))
				fileUnderParent()
				return nil
			}, finish)
		}
		if !plan.NeedsCombine {
			push()
			return
		}
		cancel := widget.NewButton("Cancel", func() {
			pushErr = errReviewPushCancelled
			finish()
		})
		combine := widget.NewButton("Combine & push", func() {
			popup.ResumeProgress()
			push()
		})
		prs := "PR"
		if plan.OtherCount != 1 {
			prs = "PRs"
		}
		message := widget.NewLabel(fmt.Sprintf("GitHub already lists %d other %s for %s that this entry does not (%d minutes).\nCombine them with this entry?\n\nCombined total: %d minutes\n\nThe description and worklog remarks will contain the combined PR list.\nPRs in both lists count once.", plan.OtherCount, prs, r["date"], plan.OtherMinutes, plan.Minutes))
		message.Wrapping = fyne.TextWrapWord
		content := container.NewVBox(shell.IssueHyperlink(r["issue"]), message)
		popup.Show("Combine code reviews?", content, shell.DialogButtons(cancel, shell.GitHubButton(combine)))
	})
}
