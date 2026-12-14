package projects

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// A project's update email goes on its own thread to the CEO, beside the
// weekly email Log List drafts, in one of two kinds:
//
//   - for me: the user's own work on the project, as the ones sent so far
//     read: a short update, the Gantt chart pasted in, whether the project is
//     on track to meet its deadline and why not, and what comes next;
//   - for the project: the whole project, everyone's part, with the week's
//     figures and the links to its parent issues as well.
//
// The AI Settings names writes the update and the closing lines, from the
// project's issues, its schedule, and the user's worklogs and commits; the
// app puts the email together.

// emailListCap is how many issues one list in the prompt names.
const emailListCap = 40

// ganttPlaceholder marks where the Gantt chart's picture goes.
const ganttPlaceholder = "[paste the Gantt chart here]"

// projectEmail is what a project's email is written from: one week of it.
type projectEmail struct {
	// ForProject is the whole project's email; otherwise it is the user's
	// own update on it.
	ForProject bool
	Name       string
	Start      time.Time
	ThisWeek   bool
	Parents    []Parent
	Point      WeekPoint
	// Done and Opened are the issues finished and opened in the week.
	Done, Opened []Item
	// Review, Progress and Blocked are the open issues in each state now,
	// listed only for this week: GitHub keeps no history of them.
	Review, Progress, Blocked []Item
	// ReviewCount and ProgressCount are known (Known) for this week, and for
	// a past week a refresh saw.
	ReviewCount, ProgressCount int
	Known                      bool
	Schedule                   schedule
	// Work and Commits are the user's own, on the project's issues.
	Work    []backend.EmailWork
	Commits []backend.Commit
	Titles  map[string]string
	// Elsewhere is the user's time that week on everything else, by issue,
	// longest first: why a week gave the project less.
	Elsewhere []backend.EmailWork
}

// schedule is where the project stands against its dates, as the Gantt
// chart draws them: sprints that ended with issues still open, milestones
// due, and when the open issues run out at the current pace.
type schedule struct {
	// Overdue are open issues whose sprint has ended.
	Overdue []Item
	// Late are milestones past their due date with issues open; Due those
	// still to come.
	Late, Due []Milestone
	Open      int
	Velocity  float64
	Finish    time.Time
	// Dated is whether anything has a sprint or a due date to judge by.
	Dated bool
}

// Behind says whether the project is late: an ended sprint or a passed
// milestone with work open, or a finish forecast after the last due date.
func (s schedule) Behind() bool {
	if len(s.Overdue) > 0 || len(s.Late) > 0 {
		return true
	}
	if len(s.Due) > 0 && !s.Finish.IsZero() {
		return s.Finish.After(s.Due[len(s.Due)-1].Due)
	}
	return false
}

// scheduleOf reads the project's schedule as of now.
func scheduleOf(s Summary, now time.Time) schedule {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	out := schedule{Open: s.Open, Velocity: s.Velocity, Finish: s.Finish}
	out.Overdue = s.Where(func(it Item) bool {
		if it.SprintStart.IsZero() {
			return false
		}
		out.Dated = true
		ends := it.SprintStart.AddDate(0, 0, max(it.SprintDays, 1))
		return !it.Closed && !today.Before(ends)
	})
	for _, m := range s.Milestones {
		if m.Due.IsZero() {
			continue
		}
		out.Dated = true
		if m.Open == 0 {
			continue
		}
		if m.Due.Before(today) {
			out.Late = append(out.Late, m)
		} else {
			out.Due = append(out.Due, m)
		}
	}
	return out
}

// lines are the schedule as the prompt gives it.
func (s schedule) lines() []string {
	verdict := "no sprint or due dates to judge by"
	if s.Dated {
		verdict = "on track to meet the deadline"
		if s.Behind() {
			verdict = "a bit behind"
		}
	}
	out := []string{"Verdict: " + verdict}
	if len(s.Overdue) > 0 {
		var titles []string
		for i, it := range s.Overdue {
			if i == 10 {
				titles = append(titles, fmt.Sprintf("and %d more", len(s.Overdue)-i))
				break
			}
			titles = append(titles, oneLine(it.Title))
		}
		out = append(out, fmt.Sprintf("%d open issues are in sprints that have already ended: %s",
			len(s.Overdue), strings.Join(titles, "; ")))
	}
	for _, m := range s.Late {
		out = append(out, fmt.Sprintf("Milestone %q was due %s with %d issues still open", m.Name, m.Due.Format("2 Jan 2006"), m.Open))
	}
	for _, m := range s.Due {
		out = append(out, fmt.Sprintf("Milestone %q is due %s with %d issues open", m.Name, m.Due.Format("2 Jan 2006"), m.Open))
	}
	if s.Open > 0 && s.Velocity > 0 && !s.Finish.IsZero() {
		out = append(out, fmt.Sprintf("At the current pace of %.1f issues a week, the %d open issues finish around %s",
			s.Velocity, s.Open, s.Finish.Format("2 Jan 2006")))
	}
	return out
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// label names the week as the email says it.
func (e projectEmail) label() string {
	if e.ThisWeek {
		return "this week"
	}
	return "the week of " + weekLabel(e.Start, false)
}

// pickedWeek is the week the Week panel shows: the one picked, or the last.
func pickedWeek(weeks []WeekPoint, picked time.Time, ok bool) int {
	if ok {
		for i, w := range weeks {
			if w.Start.Equal(picked) {
				return i
			}
		}
	}
	return len(weeks) - 1
}

// newProjectEmail reads week i of the project's summary; now dates the
// schedule.
func newProjectEmail(project Project, snap Snapshot, s Summary, i int, now time.Time) projectEmail {
	start := s.Weeks[i].Start
	end := start.AddDate(0, 0, 7)
	within := func(t time.Time) bool { return !t.Before(start) && t.Before(end) }
	e := projectEmail{
		Name: project.Name, Start: start, ThisWeek: i == len(s.Weeks)-1, Point: s.Weeks[i],
		Done:     s.Where(func(it Item) bool { return it.Closed && within(it.ClosedAt) }),
		Opened:   s.Where(func(it Item) bool { return within(it.Created) }),
		Parents:  project.Counted(snap).Parents,
		Schedule: scheduleOf(s, now),
	}
	if e.ThisWeek {
		inClass := func(class int) []Item {
			return s.Where(func(it Item) bool { return !it.Closed && statusClass(it.Status) == class })
		}
		e.Review, e.Progress = inClass(ClassReview), inClass(ClassProgress)
		e.ReviewCount, e.ProgressCount, e.Known = len(e.Review), len(e.Progress), true
		e.Blocked = s.Where(func(it Item) bool {
			if it.Closed {
				return false
			}
			for _, b := range it.Blockers {
				if !b.Closed {
					return true
				}
			}
			return false
		})
	} else if counts, ok := project.History[start.Format("2006-01-02")]; ok {
		e.ReviewCount, e.ProgressCount, e.Known = counts.Review, counts.Progress, true
	}
	return e
}

// issueKey is an issue's ref, lower case, for matching worklogs and commits
// to the project's issues.
func issueKey(s string) string {
	ref, err := backend.IssueRefFromAny(s)
	if err != nil {
		return ""
	}
	return strings.ToLower(ref)
}

// repoOf is the owner/repo of an issue ref or link.
func repoOf(issue string) string {
	ref, err := backend.IssueRefFromAny(issue)
	if err != nil {
		return ""
	}
	repo, _, _ := strings.Cut(ref, "#")
	return repo
}

// projectIssues names every issue of the project, parents included, by key.
func projectIssues(e projectEmail) map[string]string {
	titles := map[string]string{}
	for _, parent := range e.Parents {
		if k := issueKey(parent.Ref); k != "" {
			titles[k] = parent.Title
		}
		for _, it := range parent.Items {
			if k := issueKey(fmt.Sprintf("%s#%d", it.Repo, it.Number)); k != "" {
				titles[k] = it.Title
			}
		}
	}
	return titles
}

// projectEmailVoice is how a project's update reads, from the ones sent.
const projectEmailVoice = `Write as me, in the first person, in the same plain, casual voice as this update from an earlier week:
- I combined the script I used to upgrade the supplier applet from angular 14 to angular 21
- tested the script out on the customer applet
- some of the stylings weren't migrated properly, like the services I created to make the UI respond to screen sizes
- during the weekend, deployed it on staging and checked whether it causes any issue for the other applets
- and now it is pending review and merge
- I will continue on the doc item next because it has a lot of dependencies and I want to test whether the imports work for angular 21

and closing lines like these:
Based on the Gantt chart we are on track to meet the deadline
there were a couple of support sessions and issues I was handling so I didn't allocate as much time to this
Based on the Gantt chart we are a bit behind, but that's because there was an additional applet that I upgraded to angular 21
next week I plan to test the org applet and start assigning the other applets to other programmers while I start on the shared util applets
`

// projectTeamVoice is how the whole project's update reads.
const projectTeamVoice = `Write as me, in the same plain, casual voice as these bullet points from earlier emails, in the first person where the work is mine:
- the organization and customer applets are on angular 21 now and deployed to prod
- Ali is reviewing the doc item upgrade, and I am testing the supplier applet on staging
- the shared util applets are next, and two of them are waiting on the doc item to be merged

and closing lines like these:
Based on the Gantt chart we are on track to meet the deadline
Based on the Gantt chart we are a bit behind, but that's because there was an additional applet that I upgraded to angular 21
next week we plan to finish the org applet and start assigning the other applets to other programmers
`

// projectTeamRules is what the whole project's update says and leaves out.
const projectTeamRules = `
Rules:
- First 3 to 7 bullet points, one line each, each starting with "- ". Most important first.
- They are about the whole project, not only my part: what got done, what is in review or in progress and who has it, anything blocked, and what comes next. Group related issues into one bullet point; never one per issue. Credit others by the name in their GitHub login (blg-ali is Ali).
- Then a line with only "` + backend.EmailRule + `", then 1 to 3 short closing lines, without bullets:
  - "Based on the Gantt chart we are ..." with the verdict from the schedule below. When behind, say why in the same sentence (issues past their sprint, extra scope, blocked work). Leave this line out when the verdict is that there are no dates to judge by.
  - What the team plans to do next.
- No figures, dates, issue numbers, links or commit hashes: the email gives the figures and links itself.
- No greeting, headings or sign-off.
`

// projectEmailRules is what a project's update says and leaves out.
const projectEmailRules = `
Rules:
- First 3 to 7 bullet points, one line each, each starting with "- ", in the order the work happened.
- They are about my own work on the project: what I did, what broke and how I fixed it, what I tested or deployed, and where it stands (pending review, merged, deployed to prod). Mention others only when I handed work to them or their work moved the project on. When I did nothing on it, write about the project's progress instead.
- Then a line with only "` + backend.EmailRule + `", then 1 to 3 short closing lines, without bullets:
  - "Based on the Gantt chart we are ..." with the verdict from the schedule below. When behind, say why in the same sentence if my work or the schedule shows it (extra scope, issues past their sprint, other work that took my time). Leave this line out when the verdict is that there are no dates to judge by.
  - If other work took much of my week, say so briefly.
  - What I plan to do next.
- No figures, dates, issue numbers, links or commit hashes.
- No greeting, headings or sign-off.
`

// prompt asks the AI for the project's update and closing lines.
func (e projectEmail) prompt() string {
	var s strings.Builder
	what := "my update email to my manager on my own work on the project"
	if e.ForProject {
		what = "an update email to my manager on how the whole project is going"
	}
	fmt.Fprintf(&s, "Write %s %q for %s (%s to %s), from the project's issues, its schedule and my own work below.\n\n",
		what, e.Name, e.label(), e.Start.Format("2006-01-02"), e.Start.AddDate(0, 0, 6).Format("2006-01-02"))
	if e.ForProject {
		s.WriteString(projectTeamVoice + projectTeamRules)
	} else {
		s.WriteString(projectEmailVoice + projectEmailRules)
	}

	s.WriteString("\nThe project follows these parent issues:\n")
	for _, parent := range e.Parents {
		fmt.Fprintf(&s, "- %s\n", backend.OrDefault(parent.Title, parent.Ref))
	}
	fmt.Fprintf(&s, "\nFigures: %s\n", e.progressLine())
	s.WriteString("\nSchedule from the Gantt chart, as of today:\n")
	for _, l := range e.Schedule.lines() {
		s.WriteString("- " + l + "\n")
	}
	e.writeItems(&s, "Finished "+e.label(), e.Done)
	e.writeItems(&s, "In review now", e.Review)
	e.writeItems(&s, "In progress now", e.Progress)
	e.writeItems(&s, "Blocked by another open issue", e.Blocked)
	e.writeItems(&s, "Opened "+e.label(), e.Opened)
	if len(e.Work) > 0 {
		s.WriteString("\nMy own worklogs on these issues:")
		backend.WriteEmailWork(&s, e.Work)
	}
	if len(e.Commits) > 0 {
		s.WriteString("\nMy own commits on these issues:")
		backend.WriteEmailCommits(&s, e.Commits, e.Titles)
	}
	if line := e.timeLine(); line != "" && !e.ForProject {
		s.WriteString("\n" + line + "\n")
	}
	return s.String()
}

// timeLine says how the user's week split between the project and the rest.
func (e projectEmail) timeLine() string {
	mine, other := 0, 0
	for _, w := range e.Work {
		mine += w.Minutes
	}
	for _, w := range e.Elsewhere {
		other += w.Minutes
	}
	if mine+other == 0 {
		return ""
	}
	line := fmt.Sprintf("My time that week: %d minutes on this project, %d minutes on other work", mine, other)
	var top []string
	for i, w := range e.Elsewhere {
		if i == 6 {
			break
		}
		top = append(top, fmt.Sprintf("%s (%dm)", oneLine(backend.OrDefault(w.Issue, w.Title)), w.Minutes))
	}
	if len(top) > 0 {
		line += ", mostly: " + strings.Join(top, "; ")
	}
	return line + "."
}

// writeItems lists issues under heading: title, repository, status and who
// holds them.
func (e projectEmail) writeItems(s *strings.Builder, heading string, items []Item) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(s, "\n%s (%d):\n", heading, len(items))
	for i, it := range items {
		if i == emailListCap {
			fmt.Fprintf(s, "- and %d more\n", len(items)-i)
			break
		}
		line := "- " + oneLine(it.Title) + " · " + it.Repo
		if it.Status != "" {
			line += " · " + it.Status
		}
		if len(it.Assignees) > 0 {
			line += " · " + strings.Join(it.Assignees, ", ")
		}
		s.WriteString(line + "\n")
	}
}

// progressLine is the week's figures in a sentence, for the AI to read.
func (e projectEmail) progressLine() string {
	w := e.Point
	line := fmt.Sprintf("%d of %d issues done", w.Done, w.Scope)
	if w.Scope > 0 {
		line += fmt.Sprintf(" (%d%%)", w.Done*100/w.Scope)
	}
	when := "This week"
	if !e.ThisWeek {
		when = "In the week of " + weekLabel(e.Start, false)
	}
	line += fmt.Sprintf(". %s, %s finished and %d opened", when, plural(w.Closed, "issue was", "issues were"), w.Opened)
	if e.Known {
		line += fmt.Sprintf("; %d in review and %d in progress", e.ReviewCount, e.ProgressCount)
	}
	return line + "."
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// text is the whole email, as the ones sent read: the greeting, the short
// update, a place for the Gantt chart and the closing lines. The whole
// project's email also gives the week's figures, above the chart, and its
// parent issues' links, at the end.
func (e projectEmail) text(cfg backend.Config, points, closing []string) string {
	var b strings.Builder
	if e.ForProject {
		fmt.Fprintf(&b, "%s\n\nA short update on %s for %s:\n", backend.EmailGreeting(cfg), e.Name, e.label())
	} else {
		fmt.Fprintf(&b, "%s\n\nA short update for %s:\n", backend.EmailGreeting(cfg), e.label())
	}
	for _, p := range points {
		if p = strings.TrimSpace(p); p != "" {
			b.WriteString("- " + p + "\n")
		}
	}
	b.WriteString("\n")
	if e.ForProject {
		b.WriteString("Progress: " + e.progressLine() + "\n")
	}
	b.WriteString(ganttPlaceholder + "\n")
	for _, c := range closing {
		if c = strings.TrimSpace(c); c != "" {
			b.WriteString(c + "\n")
		}
	}
	if e.ForProject {
		var links []string
		for _, parent := range e.Parents {
			if parent.URL != "" {
				links = append(links, "- "+backend.OrDefault(parent.Title, parent.Ref)+": "+parent.URL)
			}
		}
		if len(links) > 0 {
			b.WriteString("\nHere are the github issue links:\n" + strings.Join(links, "\n") + "\n")
		}
	}
	return b.String()
}

// kind names the email in its popup's title.
func (e projectEmail) kind() string {
	if e.ForProject {
		return "project email"
	}
	return "email for me"
}

// draftEmail writes the project's update email for the week its Week panel
// shows, and opens it to edit and copy: the whole project's when forProject,
// else the user's own update on it.
func (p *page) draftEmail(id string, forProject bool) {
	project := p.saved.Find(id)
	if project == nil {
		return
	}
	snap, ok := p.snaps[id]
	if !ok {
		shell.ShowInformation("Nothing to write about yet", "Refresh from GitHub first.", p.ui.Win)
		return
	}
	now := Now()
	s := Summarize(project.Counted(snap), now)
	if len(s.Weeks) == 0 {
		shell.ShowInformation("Nothing to write about yet", "None of this project's issues is dated yet.", p.ui.Win)
		return
	}
	picked, have := p.weeks[id]
	e := newProjectEmail(*project, snap, s, pickedWeek(s.Weeks, picked, have), now)
	e.ForProject = forProject
	p.ui.NeedSettings("Drafting the project's email", "", []shell.Setting{shell.AISetting}, func() {
		p.writeEmail(e, func() { p.draftEmail(id, forProject) })
	}, nil)
}

// writeEmail adds the user's own work that week, on the project's issues and
// elsewhere, asks the AI for the update and opens the email. again drafts it
// anew.
func (p *page) writeEmail(e projectEmail, again func()) {
	ui := p.ui
	from := e.Start.Format("2006-01-02")
	days := shell.WeekDates(from)
	to := days[len(days)-1]
	issues := projectIssues(e)
	mine := func(links ...string) (string, bool) {
		for _, l := range links {
			if title, ok := issues[issueKey(l)]; ok {
				return title, true
			}
		}
		return "", false
	}

	// The worklogs on the board, if the week has been read; a week still on
	// its way is written from the issues and commits.
	var work []backend.EmailWork
	byDay, _ := shell.Hooks.WeekWorklogs(ui, days)
	for _, d := range days {
		for _, it := range byDay[d] {
			w := backend.EmailWorkFromItem(it)
			if _, ok := mine(it.ParentURL, it.URL); ok {
				e.Work = append(e.Work, w)
			} else {
				work = append(work, w)
			}
		}
	}
	inWeek := map[string]bool{}
	for _, d := range days {
		inWeek[d] = true
	}
	if rows, err := ui.Store.ReadRows(); err == nil {
		for _, r := range rows {
			if r["pushed_at"] != "" || !inWeek[r["date"]] {
				continue
			}
			title, ok := mine(r["issue"])
			w := backend.EmailWork{
				Date: r["date"], Minutes: r.Minutes(), Repo: repoOf(r["issue"]),
				Issue: backend.OrDefault(title, ui.IssueInfo[r["issue"]].Title), Title: r["worklog_title"],
				Remarks: backend.OrDefault(strings.TrimSpace(r["remarks"]), r["issue_body"]),
				Review:  backend.RowIsSingleCodeReview(r) || backend.RowIsBulkCodeReview(r), Draft: true,
			}
			if ok {
				e.Work = append(e.Work, w)
			} else {
				work = append(work, w)
			}
		}
	}
	e.Elsewhere = byIssue(work)
	e.Titles = map[string]string{}
	ui.EnsureWeekCommitCache()
	commits, cached := ui.WeekCommits[from]

	cfg, cli := ui.Cfg, ui.Cfg.TitleCLI
	var points, closing []string
	var err error
	shell.Hooks.AskAI(ui, "Asking "+backend.AILabel(cli)+" to write "+e.Name+"'s email…", func(ctx context.Context, progress func(backend.FetchProgress)) {
		status := func(line string) { progress(backend.FetchProgress{Stage: line}) }
		if !cached && len(cfg.Repos) > 0 {
			status("Reading the week's commits from GitHub")
			// Without them the email is written from the issues and worklogs.
			if got, _, ferr := ui.Store.FetchWeekCommits(cfg, from, to); ferr == nil {
				commits = got
			}
		}
		for _, c := range commits {
			if title, ok := mine(c.Issue); ok {
				e.Commits = append(e.Commits, c)
				e.Titles[c.Issue] = title
			}
		}
		if ctx.Err() != nil {
			return
		}
		points, closing, err = backend.SuggestEmailParts(ctx, cli, e.prompt(), status)
	}, func(cancelled bool) {
		if cancelled {
			return
		}
		if err != nil {
			ui.Errf(err)
			return
		}
		ui.ShowEmailDraft(e.Name+" "+e.kind()+" · "+weekLabel(e.Start, e.ThisWeek), e.text(ui.Cfg, points, closing), again)
	})
}

// byIssue adds work up by the issue it was for, longest first.
func byIssue(work []backend.EmailWork) []backend.EmailWork {
	total := map[string]*backend.EmailWork{}
	var order []string
	for _, w := range work {
		key := strings.ToLower(backend.OrDefault(w.Issue, w.Title))
		if total[key] == nil {
			total[key] = &backend.EmailWork{Issue: w.Issue, Title: w.Title}
			order = append(order, key)
		}
		total[key].Minutes += w.Minutes
	}
	out := make([]backend.EmailWork, 0, len(order))
	for _, k := range order {
		out = append(out, *total[k])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Minutes > out[j].Minutes })
	return out
}
