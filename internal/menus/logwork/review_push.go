package logwork

import (
	"errors"
	"fmt"
	"strings"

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
// held back, done gets errPushOrderCancelled.
func pushSavedEntry(ui *shell.UI, r backend.Row, done func(backend.Row, backend.PushResult, []backend.PullRequestPlan, error)) {
	if backend.RowIsSupportSlate(r) {
		pushSavedEntryNow(ui, r, done)
		return
	}
	confirmPushOrder(ui, r, func() { pushSavedEntryNow(ui, r, done) }, func() {
		done(r, backend.PushResult{}, nil, errPushOrderCancelled)
	})
}

// pushSavedEntryNow is pushSavedEntry once the push order is settled.
func pushSavedEntryNow(ui *shell.UI, r backend.Row, done func(backend.Row, backend.PushResult, []backend.PullRequestPlan, error)) {
	progress, stop := ui.PushSpinner("Pushing to GitHub...")
	var res backend.PushResult
	var plan *backend.DailyReviewPush
	var pushErr error
	// The Worklog and its commits' references share this one progress bar.
	var plans []backend.PullRequestPlan
	ui.Async(func() error {
		if backend.RowIsSupportSlate(r) {
			res, pushErr = backend.PushSupportDraft(ui.Cfg, r, progress)
			return nil
		}
		r, pushErr = resolveForPush(ui, r)
		if pushErr != nil {
			return nil
		}
		if backend.RowIsBulkCodeReview(r) {
			plan, pushErr = backend.PrepareDailyReviewPush(r)
			return nil
		}
		// Merged commits are linked from the Worklog rather than rewritten.
		r = ui.Store.CheckRowMerged(r)
		body := strings.TrimSpace(backend.OrDefault(r["remarks"], r["description"]))
		if r["type"] == backend.KindMeeting && (r["meeting_title"] != "" || r["meeting_recording"] != "") {
			res, pushErr = backend.PushMeetingEntry(ui.Cfg, r, progress)
			return nil
		}
		res, pushErr = backend.PushEntry(ui.Cfg, r["issue"], r["date"], r["owner"],
			r.Minutes(), body, backend.WorklogIssueBody(r, body), backend.RowPushMode(r), r["issue_url"],
			backend.SubTitleBaseFor(ui.Cfg, r), scaledProgress(progress, pushShare(r)))
		if pushErr == nil {
			plans = planPullRequests(ui, refsAfterPush(ui, r, &res, progress))
		}
		return nil
	}, func() {
		stop()
		if pushErr != nil || plan == nil {
			if pushErr == nil {
				ui.RefreshLoggedShas()
			}
			done(r, res, plans, pushErr)
			return
		}
		push := func() {
			pushProgress, finish := ui.PushSpinner("Pushing code reviews to GitHub...")
			ui.Async(func() error {
				res, pushErr = backend.PushDailyReview(ui.Cfg, plan, pushProgress)
				return nil
			}, func() {
				finish()
				done(r, res, nil, pushErr)
			})
		}
		if !plan.NeedsCombine {
			push()
			return
		}
		var popup *widget.PopUp
		cancel := widget.NewButton("Cancel", func() {
			shell.ClosePopUp(popup)
			done(r, backend.PushResult{}, nil, errReviewPushCancelled)
		})
		combine := widget.NewButton("Combine & push", func() {
			shell.ClosePopUp(popup)
			push()
		})
		prs := "PR"
		if plan.OtherCount != 1 {
			prs = "PRs"
		}
		message := widget.NewLabel(fmt.Sprintf("GitHub already lists %d other %s for %s that this entry does not (%d minutes).\nCombine them with this entry?\n\nCombined total: %d minutes\n\nThe description and worklog remarks will contain the combined PR list.\nPRs in both lists count once.", plan.OtherCount, prs, r["date"], plan.OtherMinutes, plan.Minutes))
		message.Wrapping = fyne.TextWrapWord
		content := container.NewVBox(shell.IssueHyperlink(r["issue"]), message)
		popup = ui.ShowConfirmation("Combine code reviews?", content, shell.DialogButtons(cancel, shell.GitHubButton(combine)))
	})
}
