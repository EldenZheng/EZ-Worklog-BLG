package backend

import (
	"context"
	"strings"
	"testing"
)

func TestWorklogItemIsCodeReviewReadsEveryReviewTitle(t *testing.T) {
	for title, want := range map[string]bool{
		"Code Review: 2026-12-08":                   true,
		"Elden - Code Review: PR #5 paging":         true,
		"Elden Code Review: 2026-12-08":             true,
		"Elden - Bulk (6) Code Reviews: 2026-12-08": true,
		"Code Review":         true,
		"Worklog: 2026-12-08": false,
		"Fixed the code review comments on paging": false,
	} {
		if got := WorklogItemIsCodeReview(WorklogItem{Title: title}); got != want {
			t.Errorf("%q = %v, want %v", title, got, want)
		}
	}
}

func TestEmailWorkClientReview(t *testing.T) {
	cases := []struct {
		w    EmailWork
		want bool
	}{
		{EmailWork{Repo: "BigLedger-Support/pc-image-operations", Review: true}, true},
		{EmailWork{Repo: "BigLedger-Support/pc-image-operations"}, false},
		{EmailWork{Repo: "bigledger/shared-utilities", Review: true}, false},
		{EmailWork{Repo: "bigledger/reviews", Review: true,
			Remarks: "https://github.com/BigLedger-Support/nse-finance/pull/3 (10m)\nhttps://github.com/bigledger-support/hanlim/pull/9 (5m)"}, true},
		{EmailWork{Repo: "bigledger/reviews", Review: true,
			Remarks: "https://github.com/BigLedger-Support/nse-finance/pull/3 (10m)\nhttps://github.com/bigledger/doc-item/pull/9 (5m)"}, false},
	}
	for _, c := range cases {
		if got := c.w.ClientReview(); got != c.want {
			t.Errorf("%+v = %v, want %v", c.w, got, c.want)
		}
	}
}

func TestWeekEmailPromptLeavesClientReviewsOut(t *testing.T) {
	brief := WeekEmailBrief{
		From: "2026-12-07", To: "2026-12-13",
		Clients: []string{"Hanlim", "NSE"},
		Work: []EmailWork{
			EmailWorkFromItem(WorklogItem{Date: "2026-12-08", Minutes: 240, Title: "Worklog: 2026-12-08",
				URL: "https://github.com/bigledger/org-applet/issues/12", ParentTitle: "Upgrade organization applet to Angular 21",
				Remarks: "- ran the upgrade script\n- testing on staging"}),
			EmailWorkFromItem(WorklogItem{Date: "2026-12-09", Minutes: 30, Title: "Elden - Code Review: PR #7 rounding",
				URL: "https://github.com/BigLedger-Support/pc-image-operations/issues/40", ParentTitle: "Invoice rounding"}),
			{Date: "2026-12-10", Minutes: 60, Repo: "bigledger/shared-utilities", Issue: "Translation keys",
				Title: "Fixed resource bundle", Remarks: "compile error", Draft: true},
		},
		Commits: []Commit{
			{Date: "2026-12-08", Repo: "bigledger/org-applet", Message: "chore: bump angular to 21\n\nlong body", Issue: "bigledger/org-applet#12"},
			{Date: "2026-12-08", Repo: "bigledger/org-applet", Message: "Merge branch 'main'"},
			{Date: "2026-12-09", Repo: "bigledger/org-applet", Message: "chore: bump angular to 21"},
		},
		IssueTitles: map[string]string{"bigledger/org-applet#12": "Upgrade organization applet to Angular 21"},
	}
	p := WeekEmailPrompt(brief)
	for _, want := range []string{"2026-12-07 to 2026-12-13", "Upgrade organization applet to Angular 21",
		"testing on staging", "not pushed yet", "Fixed resource bundle", "chore: bump angular to 21",
		"I did some adhoc issues for Hanlim and NSE.", "first person"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt misses %q", want)
		}
	}
	for _, unwanted := range []string{"Invoice rounding", "Merge branch", "long body", "Worklog: 2026-12-08"} {
		if strings.Contains(p, unwanted) {
			t.Errorf("prompt has %q", unwanted)
		}
	}
	if n := strings.Count(p, "chore: bump angular to 21"); n != 1 {
		t.Errorf("a commit seen on two days is listed %d times", n)
	}
}

func TestSuggestWeekEmailSummaryReturnsThePoints(t *testing.T) {
	old := runTitleCLI
	t.Cleanup(func() { runTitleCLI = old })
	runTitleCLI = func(context.Context, TitleCLI, string, func(string)) (string, error) {
		return "Here it is:\n- I upgraded the organization applet to angular 21\n- I fixed the resource bundle", nil
	}
	brief := WeekEmailBrief{From: "2026-12-07", To: "2026-12-13", Work: []EmailWork{{Date: "2026-12-08", Minutes: 60}}}
	got, err := SuggestWeekEmailSummary(context.Background(), "claude", brief, func(string) {})
	if err != nil || len(got) != 2 || got[1] != "I fixed the resource bundle" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := SuggestWeekEmailSummary(context.Background(), "claude", WeekEmailBrief{}, func(string) {}); err == nil {
		t.Fatal("an empty week should not be sent to the AI")
	}
}

func TestWeekEmailTextHasTheUsualShape(t *testing.T) {
	cfg := Config{GithubAuthor: "blg-elden", BoardViewURLs: []string{"https://github.com/orgs/bigledger/projects/9/views/19"}}
	got := WeekEmailText(cfg, "blg-elden", "2026-12-07", "2026-12-13",
		[]string{"Hanlim", "NSE", "PC Image"}, []string{"I upgraded the organization applet", " "})
	want := "Dear Mr. Vincent\n\nFor the short summary this week:\n" +
		"- I did some adhoc issues for Hanlim, NSE, and PC Image.\n" +
		"- I upgraded the organization applet\n\n" +
		"I have attached the worklog combined for last week in this email\nhere is the github project link:\n" +
		"- https://github.com/orgs/bigledger/projects/9/views/19?filterQuery=type%3A%22Worklog%22+assignee%3Ablg-elden+created%3A2026-12-07..2026-12-13" +
		"\n\nThank you\nWith Regards,\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	cfg.EmailGreeting = "Dear Ms. Tan"
	if got := WeekEmailText(cfg, "", "2026-12-07", "2026-12-13", nil, nil); !strings.HasPrefix(got, "Dear Ms. Tan\n\nFor the short summary this week:\n\n") {
		t.Fatalf("no clients and no points = %q", got)
	}
}

func TestEmailPartsSplitsPointsFromClosing(t *testing.T) {
	points, closing := EmailParts("Here:\n- I tested the script\n* and fixed the styling\n\n---\nBased on the Gantt chart we are on track\n- next week I plan to start the doc item\n")
	if len(points) != 2 || points[1] != "and fixed the styling" {
		t.Fatalf("points = %q", points)
	}
	if len(closing) != 2 || closing[0] != "Based on the Gantt chart we are on track" || closing[1] != "next week I plan to start the doc item" {
		t.Fatalf("closing = %q", closing)
	}
	if points, closing := EmailParts("- only points\n- here"); len(points) != 2 || closing != nil {
		t.Fatalf("no rule = %q, %q", points, closing)
	}
}
