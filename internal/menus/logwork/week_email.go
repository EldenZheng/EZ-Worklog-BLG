package logwork

import (
	"context"
	"strings"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// DraftWeekEmail writes the shown week's email to the CEO: the greeting, the
// line naming the clients helped, a summary of the rest by the AI Settings
// names, the board links and the sign-off. It reads the week's worklogs on the
// board, the drafts saved for it here and its commits, and opens the email in
// a popup to edit and copy. Nothing is sent or saved.
func DraftWeekEmail(ui *shell.UI, days []string, byDay map[string][]backend.WorklogItem, state string) {
	if len(days) == 0 {
		return
	}
	from, to := days[0], days[len(days)-1]
	switch state {
	case "loading":
		ui.Errf(backend.GhErr("Still reading the week from GitHub — try again in a moment."))
		return
	case "off":
		ui.Errf(backend.GhErr("Set a project URL in Settings before drafting the week's email."))
		return
	case "error":
		ui.Errf(backend.GhErr("Could not read the GitHub project, so the email would leave the week's worklogs out."))
		return
	}

	var items []backend.WorklogItem
	inWeek := map[string]bool{}
	for _, d := range days {
		inWeek[d] = true
		items = append(items, byDay[d]...)
	}
	brief := backend.WeekEmailBrief{From: from, To: to, IssueTitles: map[string]string{}}
	for _, it := range items {
		brief.Work = append(brief.Work, backend.EmailWorkFromItem(it))
	}
	// Work saved and not pushed yet is still the week's work; the email is
	// about what was done, not what the board holds.
	if rows, err := ui.Store.ReadRows(); err == nil {
		for _, r := range rows {
			if r["pushed_at"] == "" && inWeek[r["date"]] {
				brief.Work = append(brief.Work, draftEmailWork(ui, r))
			}
		}
	}
	ui.EnsureWeekCommitCache()
	commits, cached := ui.WeekCommits[from]
	for ref, info := range ui.IssueInfo {
		brief.IssueTitles[ref] = info.Title
	}

	cfg, cli := ui.Cfg, ui.Cfg.TitleCLI
	var points []string
	var err error
	askAI(ui, "Asking "+titleCLILabel(cli)+" to write the week's email…", func(ctx context.Context, progress func(backend.FetchProgress)) {
		status := aiStatus(progress)
		if !cached && len(cfg.Repos) > 0 {
			status("Reading the week's commits from GitHub")
			// A week whose commits cannot be read is still written from
			// its worklogs.
			if got, _, ferr := ui.Store.FetchWeekCommits(cfg, from, to); ferr == nil {
				commits = got
			}
		}
		if ctx.Err() != nil {
			return
		}
		var missing []string
		for _, c := range commits {
			if _, known := brief.IssueTitles[c.Issue]; c.Issue != "" && !known {
				brief.IssueTitles[c.Issue] = ""
				missing = append(missing, c.Issue)
			}
		}
		if len(missing) > 0 {
			status("Reading the commits' issues")
			infos, _ := backend.FetchIssueInfos(missing)
			for ref, info := range infos {
				brief.IssueTitles[ref] = info.Title
			}
		}
		brief.Commits = commits
		if ctx.Err() != nil {
			return
		}
		status("Reading the clients' repositories")
		if brief.Clients, err = SupportClients(items); err != nil || ctx.Err() != nil {
			return
		}
		points, err = backend.SuggestWeekEmailSummary(ctx, cli, brief, status)
	}, func(cancelled bool) {
		if cancelled {
			return
		}
		if err != nil {
			ui.Errf(err)
			return
		}
		text := backend.WeekEmailText(ui.Cfg, ui.Cfg.WorklogOwner, from, to, brief.Clients, points)
		ui.ShowEmailDraft("Email for "+shell.WeekRangeLabel(from), text, func() { DraftWeekEmail(ui, days, byDay, state) })
	})
}

// draftEmailWork is a saved entry as the email reads it.
func draftEmailWork(ui *shell.UI, r backend.Row) backend.EmailWork {
	repo := strings.TrimSpace(r["parent_repo"])
	if ref, err := backend.IssueRefFromAny(r["issue"]); err == nil {
		if owner, name, _, err := backend.SplitIssue(ref); err == nil {
			repo = owner + "/" + name
		}
	}
	title := strings.TrimSpace(r["worklog_title"])
	if backend.RowIsBulkCodeReview(r) {
		title = backend.BulkReviewLabel(ui.Cfg, r)
	}
	return backend.EmailWork{
		Date: r["date"], Minutes: r.Minutes(), Repo: repo, Issue: RowTitle(ui, r), Title: title,
		Remarks: backend.OrDefault(strings.TrimSpace(r["remarks"]), r["issue_body"]),
		Review:  backend.RowIsSingleCodeReview(r) || backend.RowIsBulkCodeReview(r),
		Draft:   true,
	}
}

// AskAI is askAI for the menus outside Log Work (shell.Hooks.AskAI).
func AskAI(ui *shell.UI, label string, work func(context.Context, func(backend.FetchProgress)), done func(cancelled bool)) {
	askAI(ui, label, work, done)
}
