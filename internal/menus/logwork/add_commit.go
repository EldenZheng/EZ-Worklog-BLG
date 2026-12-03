package logwork

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// JoinableCommit is a pending commit an entry can take in, with the group it is
// listed under in Log Work.
type JoinableCommit struct {
	Group  backend.Group
	Commit backend.Commit
}

// JoinableCommits lists the unlogged commits that can join an entry: on the
// same issue and committed the same day, not ignored, and not among have. A
// small follow-up commit (a second fix on the same pull request) is logged with
// the first instead of as a Worklog of its own.
func JoinableCommits(p backend.PendingResult, issue, day string, have []backend.CommitRef) []JoinableCommit {
	issue, day = strings.TrimSpace(issue), strings.TrimSpace(day)
	if issue == "" || day == "" {
		return nil
	}
	in := map[string]bool{}
	for _, c := range have {
		in[commitID(c.Repo, c.Sha)] = true
	}
	var out []JoinableCommit
	for _, g := range p.Groups {
		if g.Ignored || g.Issue != issue || g.Date != day {
			continue
		}
		for _, c := range g.Commits {
			if !in[commitID(c.Repo, c.Sha)] {
				out = append(out, JoinableCommit{Group: g, Commit: c})
			}
		}
	}
	return out
}

func commitID(repo, sha string) string {
	return strings.ToLower(strings.TrimSpace(repo)) + "@" + backend.Short(strings.ToLower(strings.TrimSpace(sha)))
}

// JoinCommitsPatch is what saving r with added commits writes: the commits
// appended to its refs, its commit time moved back if one of them is older,
// and its reference state reopened so the new commits get the Worklog's
// reference too. An entry still waiting to sync its local branch keeps that
// state, which Add refs settles first.
func JoinCommitsPatch(r backend.Row, added []backend.Commit) backend.Row {
	if len(added) == 0 {
		return nil
	}
	refs := strings.TrimSpace(r["refs"])
	parts := []string{}
	if refs != "" {
		parts = append(parts, refs)
	}
	times := []backend.Commit{{Time: r["commit_time"]}}
	for _, c := range added {
		parts = append(parts, backend.FormatCommitRef(c.Repo, c.Sha))
		times = append(times, c)
	}
	patch := backend.Row{"refs": strings.Join(parts, ",")}
	if t := earliestCommitTime(times); t != "" {
		patch["commit_time"] = t
	}
	if r["ref_state"] != backend.RefLocalSync {
		patch["ref_state"], patch["ref_note"] = "", ""
	}
	return patch
}

// appendText adds a joined commit's text under what the remarks already hold,
// keeping anything typed there. With separate worklog remarks, both boxes get
// it; the counter says if the remarks then need trimming.
func (t *commitText) appendText(text string) {
	text = strings.Trim(text, "\n")
	if text == "" {
		return
	}
	add := func(cur string) string {
		cur = strings.TrimRight(cur, "\n")
		if strings.TrimSpace(cur) == "" {
			return text
		}
		return cur + "\n" + text
	}
	t.desc.SetText(add(t.desc.Text))
	if t.Split() {
		t.Remarks.SetText(add(t.Remarks.Text))
	}
}

// addCommitField is the "Add a commit from the same day" dropdown, or nil when
// no unlogged commit on the issue was made that day. have says which commits
// the form holds now; each pick is handed to picked and leaves the list.
func addCommitField(ui *shell.UI, issue, day string, have func() []backend.CommitRef, picked func(JoinableCommit)) fyne.CanvasObject {
	if !ui.PendingLoaded {
		return nil
	}
	cands := JoinableCommits(ui.Pending, issue, day, have())
	if len(cands) == 0 {
		return nil
	}
	byLabel := map[string]JoinableCommit{}
	var labels []string
	for _, j := range cands {
		subject := shell.Truncate(strings.TrimSpace(backend.CommitSubject(j.Commit)), 70)
		label := backend.Short(j.Commit.Sha) + "  " + subject
		if _, dup := byLabel[label]; dup {
			continue
		}
		byLabel[label] = j
		labels = append(labels, label)
	}
	var field fyne.CanvasObject
	var sel *shell.GoldSelect
	sel = shell.NewGoldSelect(labels, func(choice string) {
		j, ok := byLabel[choice]
		if !ok {
			return // the field clearing itself after a pick
		}
		delete(byLabel, choice)
		picked(j)
		var left []string
		for _, l := range sel.Options {
			if l != choice {
				left = append(left, l)
			}
		}
		sel.Options = left
		sel.ClearSelected()
		if len(left) == 0 {
			field.Hide()
		}
	})
	sel.StayOpen = false
	sel.Searchable = len(labels) > 8
	sel.PlaceHolder = "Pick a commit to log with this one"
	field = shell.Labeled("Add a commit from the same day", sel)
	return field
}

// sameDayWarning tells a commit's log form that other commits on its issue from
// the same day are not logged yet: they can be added to this entry, and logged
// apart, the entry for the earliest commit must be pushed first. nil when there
// are none.
func sameDayWarning(ui *shell.UI, g backend.Group) fyne.CanvasObject {
	if !ui.PendingLoaded {
		return nil
	}
	others := JoinableCommits(ui.Pending, g.Issue, g.Date, refsOf(g.Commits))
	if len(others) == 0 {
		return nil
	}
	var shas []string
	for _, j := range others {
		shas = append(shas, backend.Short(j.Commit.Sha))
	}
	noun := "Commit " + strings.Join(shas, ", ") + " is"
	if len(shas) > 1 {
		noun = "Commits " + strings.Join(shas, ", ") + " are"
	}
	label := widget.NewLabel(noun + " on this issue from the same day and not logged yet. " +
		"Add them below to log one entry. Logged separately, the entry for the earliest commit must be pushed first.")
	label.Wrapping = fyne.TextWrapWord
	// Wrapped, so a long list of commits never sets the popup's width.
	return container.NewThemeOverride(label,
		widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: theme.Color(theme.ColorNameWarning)})
}

// refsOf is commits as the refs a form holds.
func refsOf(commits []backend.Commit) []backend.CommitRef {
	out := make([]backend.CommitRef, 0, len(commits))
	for _, c := range commits {
		out = append(out, backend.CommitRef{Repo: c.Repo, Sha: c.Sha})
	}
	return out
}
