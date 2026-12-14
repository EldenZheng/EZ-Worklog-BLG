package projects

import (
	"strings"
	"testing"
	"time"

	"worklog/internal/shared/backend"
)

var emailNow = time.Date(2026, 12, 13, 12, 0, 0, 0, time.Local)

func emailSnapshot(now time.Time) (Project, Snapshot) {
	day := func(d int) time.Time { return now.AddDate(0, 0, d) }
	snap := Snapshot{Fetched: now, Parents: []Parent{{
		Ref: "bigledger/angular#1", Title: "Angular 21 upgrade", URL: "https://github.com/bigledger/angular/issues/1",
		Items: []Item{
			{Number: 2, Repo: "bigledger/org-applet", Title: "Upgrade organization applet", Closed: true, ClosedOnGitHub: true,
				Status: "Done", Created: day(-30), ClosedAt: day(-1), Assignees: []string{"blg-elden"}},
			{Number: 3, Repo: "bigledger/doc-item", Title: "Upgrade doc item applet", Status: "In Review",
				Created: day(-20), Assignees: []string{"blg-ali"}},
			{Number: 4, Repo: "bigledger/customer", Title: "Upgrade customer applet", Status: "In Progress",
				Created: day(-2), Blockers: []Dependency{{Number: 3, Title: "Upgrade doc item applet"}}},
		},
	}}}
	return Project{ID: "p", Name: "Angular upgrade", Issues: []string{"bigledger/angular#1"}}, snap
}

func TestProjectEmailReadsTheWeek(t *testing.T) {
	project, snap := emailSnapshot(emailNow)
	s := Summarize(snap, emailNow)
	e := newProjectEmail(project, snap, s, pickedWeek(s.Weeks, time.Time{}, false), emailNow)
	if !e.ThisWeek || len(e.Done) != 1 || len(e.Review) != 1 || len(e.Progress) != 1 || len(e.Blocked) != 1 || len(e.Opened) != 1 {
		t.Fatalf("week read as done %d review %d progress %d blocked %d opened %d (this week %v)",
			len(e.Done), len(e.Review), len(e.Progress), len(e.Blocked), len(e.Opened), e.ThisWeek)
	}
	e.Work = []backend.EmailWork{{Date: "2026-12-12", Minutes: 90, Repo: "bigledger/org-applet",
		Issue: "Upgrade organization applet", Remarks: "- tested on staging"}}
	e.Commits = []backend.Commit{{Date: "2026-12-12", Repo: "bigledger/org-applet", Message: "chore: angular 21", Issue: "bigledger/org-applet#2"}}
	e.Titles = map[string]string{"bigledger/org-applet#2": "Upgrade organization applet"}
	e.Elsewhere = byIssue([]backend.EmailWork{
		{Issue: "Weekly support", Minutes: 270}, {Issue: "PC Image invoice", Minutes: 60}, {Issue: "weekly support", Minutes: 270}})

	p := e.prompt()
	for _, want := range []string{`"Angular upgrade"`, "Angular 21 upgrade", "Finished this week (1):",
		"Upgrade organization applet · bigledger/org-applet · Done · blg-elden", "In review now (1):",
		"Blocked by another open issue (1):", "tested on staging", "chore: angular 21", "first person",
		"Verdict: no sprint or due dates to judge by", `a line with only "---"`, "Based on the Gantt chart",
		"My time that week: 90 minutes on this project, 600 minutes on other work, mostly: Weekly support (540m); PC Image invoice (60m)."} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt misses %q", want)
		}
	}

	got := e.text(backend.Config{}, []string{"I finished the organization applet upgrade", "and now it is pending review"},
		[]string{"Based on the Gantt chart we are on track to meet the deadline", "next week I plan to start on the doc item"})
	want := "Dear Mr. Vincent\n\nA short update for this week:\n" +
		"- I finished the organization applet upgrade\n- and now it is pending review\n\n" +
		"[paste the Gantt chart here]\n" +
		"Based on the Gantt chart we are on track to meet the deadline\nnext week I plan to start on the doc item\n"
	if got != want {
		t.Fatalf("email\n%s\nwant\n%s", got, want)
	}
}

func TestProjectScheduleSaysWhetherItIsBehind(t *testing.T) {
	today := time.Date(2026, 12, 13, 0, 0, 0, 0, time.Local)
	ended := Item{Title: "Upgrade doc item", SprintStart: today.AddDate(0, 0, -14), SprintDays: 14}
	running := Item{Title: "Upgrade customer", SprintStart: today.AddDate(0, 0, -3), SprintDays: 14}
	onTime := scheduleOf(Summary{Items: []Item{running}}, emailNow)
	if !onTime.Dated || onTime.Behind() || !strings.Contains(strings.Join(onTime.lines(), "\n"), "on track to meet the deadline") {
		t.Fatalf("a sprint still running is on track: %+v", onTime)
	}
	late := scheduleOf(Summary{Items: []Item{running, ended}}, emailNow)
	if !late.Behind() || len(late.Overdue) != 1 || !strings.Contains(strings.Join(late.lines(), "\n"), "a bit behind") {
		t.Fatalf("an ended sprint with the issue open is behind: %+v", late)
	}
	done := ended
	done.Closed = true
	if scheduleOf(Summary{Items: []Item{done}}, emailNow).Behind() {
		t.Fatal("a finished issue in an ended sprint is not late")
	}
	due := Milestone{Bucket: Bucket{Name: "Phase 2", Open: 4}, Due: today.AddDate(0, 0, 20)}
	slow := scheduleOf(Summary{Milestones: []Milestone{due}, Open: 4, Velocity: 0.5, Finish: today.AddDate(0, 0, 56)}, emailNow)
	if !slow.Behind() {
		t.Fatal("a forecast finish after the last milestone is behind")
	}
	passed := Milestone{Bucket: Bucket{Name: "Phase 1", Open: 2}, Due: today.AddDate(0, 0, -1)}
	if s := scheduleOf(Summary{Milestones: []Milestone{passed}}, emailNow); !s.Behind() || len(s.Late) != 1 {
		t.Fatalf("a passed milestone with issues open is behind: %+v", s)
	}
}

func TestProjectEmailForAPastWeekListsNoCurrentStates(t *testing.T) {
	project, snap := emailSnapshot(emailNow)
	s := Summarize(snap, emailNow)
	if len(s.Weeks) < 2 {
		t.Fatalf("weeks = %d", len(s.Weeks))
	}
	last := len(s.Weeks) - 2
	e := newProjectEmail(project, snap, s, pickedWeek(s.Weeks, s.Weeks[last].Start, true), emailNow)
	if e.ThisWeek || e.Known || len(e.Review)+len(e.Progress)+len(e.Blocked) != 0 {
		t.Fatalf("a past week with no refresh should not claim today's states: %+v", e)
	}
	if !strings.Contains(e.text(backend.Config{}, nil, nil), "A short update for the week of ") {
		t.Fatal("a past week's email should name the week")
	}
}

func TestProjectIssuesMatchWorkByRef(t *testing.T) {
	project, snap := emailSnapshot(emailNow)
	s := Summarize(snap, emailNow)
	issues := projectIssues(newProjectEmail(project, snap, s, len(s.Weeks)-1, emailNow))
	for _, link := range []string{"https://github.com/bigledger/org-applet/issues/2", "BigLedger/Doc-Item#3", "bigledger/angular#1"} {
		if _, ok := issues[issueKey(link)]; !ok {
			t.Errorf("%s is the project's issue", link)
		}
	}
	if _, ok := issues[issueKey("bigledger/other#2")]; ok {
		t.Error("another repo's issue is not the project's")
	}
	if got := repoOf("https://github.com/bigledger/org-applet/issues/2"); got != "bigledger/org-applet" {
		t.Errorf("repoOf = %q", got)
	}
}

// The whole project's email is about everyone's part, with the week's figures
// above the chart and the parent issues' links at the end; the user's own
// update has neither.
func TestProjectEmailForTheProjectAddsFiguresAndLinks(t *testing.T) {
	project, snap := emailSnapshot(emailNow)
	s := Summarize(snap, emailNow)
	e := newProjectEmail(project, snap, s, len(s.Weeks)-1, emailNow)
	e.Elsewhere = []backend.EmailWork{{Issue: "Weekly support", Minutes: 540}}
	e.Work = []backend.EmailWork{{Date: "2026-12-12", Minutes: 90, Issue: "Upgrade organization applet"}}
	mine := e.prompt()
	e.ForProject = true
	team := e.prompt()
	if !strings.Contains(team, "how the whole project is going") || !strings.Contains(team, "not only my part") ||
		strings.Contains(team, "My time that week") {
		t.Fatalf("the project's prompt should ask about the whole project:\n%s", team)
	}
	if !strings.Contains(mine, "my own work on the project") || !strings.Contains(mine, "My time that week") {
		t.Fatalf("my prompt should ask about my own work:\n%s", mine)
	}
	got := e.text(backend.Config{}, []string{"the organization applet is on angular 21"},
		[]string{"Based on the Gantt chart we are on track to meet the deadline"})
	want := "Dear Mr. Vincent\n\nA short update on Angular upgrade for this week:\n" +
		"- the organization applet is on angular 21\n\n" +
		"Progress: 1 of 3 issues done (33%). This week, 1 issue was finished and 1 opened; 1 in review and 1 in progress.\n" +
		"[paste the Gantt chart here]\n" +
		"Based on the Gantt chart we are on track to meet the deadline\n\n" +
		"Here are the github issue links:\n- Angular 21 upgrade: https://github.com/bigledger/angular/issues/1\n"
	if got != want {
		t.Fatalf("email\n%s\nwant\n%s", got, want)
	}
	if e.kind() != "project email" {
		t.Fatalf("kind = %q", e.kind())
	}
}
