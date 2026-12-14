package logwork

import (
	"fmt"
	"slices"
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

// joinableChores finds chores in the draft's repositories from its commit day.
// The pending list hides chores by default. Explicitly ignored ones stay out.
func joinableChores(p backend.PendingResult, issue, day string, have []backend.CommitRef, ignored map[string]bool) []JoinableCommit {
	issue, _ = backend.IssueRefFromAny(issue)
	if issue == "" || day == "" || ignored == nil {
		return nil
	}
	repos, seen := map[string]bool{}, map[string]bool{}
	for _, ref := range have {
		repos[strings.ToLower(ref.Repo)] = true
		seen[commitID(ref.Repo, ref.Sha)] = true
	}
	var out []JoinableCommit
	for _, group := range p.Groups {
		if group.Date != day {
			continue
		}
		for _, commit := range group.Commits {
			key := commitID(commit.Repo, commit.Sha)
			if commit.Repo == "" || !repos[strings.ToLower(commit.Repo)] || seen[key] || ignored[commit.Sha] || !backend.IsChoreCommit(commit) {
				continue
			}
			// An upgrade step can mention another issue (for example when it
			// changes a submodule pointer). The numbered branch owns that step.
			target := backend.OrDefault(backend.ParseBranchIssue(commit.Branch, ""), group.Issue)
			if strings.EqualFold(target, issue) {
				seen[key] = true
				out = append(out, JoinableCommit{Group: group, Commit: commit})
			}
		}
	}
	return out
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

// commitPicker stays mounted while the issue, commit date and pending list
// change. Only its contents are refreshed, preserving the rest of the editor.
type commitPicker struct {
	reflow  func()
	box     *fyne.Container
	refresh func()
}

func newCommitPicker(ui *shell.UI, issue *widget.Entry, day func() string, have func() []backend.CommitRef,
	warn bool, picked func([]JoinableCommit, bool)) *commitPicker {
	box := container.NewVBox()
	picker := &commitPicker{box: box}
	var choices map[string]JoinableCommit
	var chores []JoinableCommit
	var bulk string
	sel := shell.NewGoldSelect(nil, nil)
	sel.StayOpen = false
	sel.PlaceHolder = "Pick a commit to log with this one"
	field := shell.Labeled("Add a commit from the same day", sel)
	sel.OnChanged = func(choice string) {
		if choice == "" {
			return
		}
		if choice == bulk {
			picked(chores, true)
		} else if j, ok := choices[choice]; ok {
			picked([]JoinableCommit{j}, false)
		}
		sel.ClearSelected()
		picker.refresh()
	}
	picker.refresh = func() {
		ref, _ := issueFieldRef(issue.Text)
		held := have()
		var others []JoinableCommit
		chores = nil
		if ui.PendingLoaded && ref != "" {
			others = JoinableCommits(ui.Pending, ref, day(), held)
			if ignored, err := ui.Store.IgnoredShas(); err == nil {
				chores = joinableChores(ui.Pending, ref, day(), held, ignored)
			}
		}
		choices = map[string]JoinableCommit{}
		var labels []string
		bulk = ""
		if len(chores) > 0 {
			bulk = fmt.Sprintf("Combine all chore commits (%d)", len(chores))
			labels = append(labels, bulk)
		}
		for _, j := range others {
			label := backend.Short(j.Commit.Sha) + "  " + shell.Truncate(strings.TrimSpace(backend.CommitSubject(j.Commit)), 70)
			if _, dup := choices[label]; !dup {
				choices[label] = j
				labels = append(labels, label)
			}
		}
		if slices.Equal(sel.Options, labels) && box.Visible() == (len(labels) > 0) {
			return
		}
		sel.CloseChoices()
		sel.Options = labels
		sel.Searchable = len(labels) > 8
		box.Objects = nil
		if len(labels) == 0 {
			box.Hide()
		} else {
			if warn && len(others) > 0 {
				box.Add(sameDayWarning(others))
			}
			box.Add(field)
			box.Show()
		}
		box.Refresh()
		if picker.reflow != nil {
			picker.reflow()
		}
	}
	changed := issue.OnChanged
	issue.OnChanged = func(value string) {
		if changed != nil {
			changed(value)
		}
		picker.refresh()
	}
	picker.refresh()
	return picker
}

func sameDayWarning(others []JoinableCommit) fyne.CanvasObject {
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
