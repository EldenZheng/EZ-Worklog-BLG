package tests

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

func TestWorklogProjectFilter(t *testing.T) {
	from, to, err := backend.MonthBounds("2026-07")
	if err != nil {
		t.Fatal(err)
	}
	if from != "2026-07-01" || to != "2026-07-31" {
		t.Fatalf("unexpected month bounds: %s..%s", from, to)
	}
	got := backend.WorklogProjectFilter("team-alex", "2026-07-27", "2026-08-02")
	want := `"worklog-owner-(blg-xxxx)":team-alex "worklog-(date)":>=2026-07-27 "worklog-(date)":<=2026-08-02`
	if got != want {
		t.Fatalf("filter mismatch:\n got %q\nwant %q", got, want)
	}
}

func TestReportBounds(t *testing.T) {
	from, to, err := backend.ReportBounds("2026-07")
	if err != nil {
		t.Fatal(err)
	}
	if from != "2026-06-21" || to != "2026-07-20" {
		t.Fatalf("unexpected report bounds: %s..%s", from, to)
	}
}

// The working-day counter runs off the calendar, not off the pay divisor. The
// Jun 21 – Jul 20 2026 window happens to land on 21 weekdays; Aug's does not,
// which is the case the tile exists for. Today is still workable, so it belongs
// to the days left, not the days gone.
func TestWorkingDaysProgress(t *testing.T) {
	from, to, err := backend.ReportBounds("2026-07")
	if err != nil {
		t.Fatal(err)
	}
	gone, total := backend.WorkingDaysProgress(from, to, "2026-07-01")
	if total != 21 {
		t.Fatalf("Jun 21 – Jul 20 2026 holds 21 weekdays, got %d", total)
	}
	// Jun 22–30 is 7 weekdays; Jul 1 itself is still open.
	if gone != 7 {
		t.Fatalf("expected 7 working days gone by Jul 1, got %d", gone)
	}

	// A closed period reads n/n; one not yet open reads 0/n.
	if gone, total := backend.WorkingDaysProgress(from, to, "2026-08-15"); gone != total || total != 21 {
		t.Fatalf("closed period should read n/n, got %d/%d", gone, total)
	}
	if gone, _ := backend.WorkingDaysProgress(from, to, "2026-01-01"); gone != 0 {
		t.Fatalf("nothing is gone before the period opens, got %d", gone)
	}

	// Jul 21 – Aug 20 2026 is a 23-weekday window: the counter must report the
	// calendar's number and let the tile explain the gap from the divisor.
	augFrom, augTo, err := backend.ReportBounds("2026-08")
	if err != nil {
		t.Fatal(err)
	}
	if _, total := backend.WorkingDaysProgress(augFrom, augTo, "2026-08-10"); total != 23 {
		t.Fatalf("Jul 21 – Aug 20 2026 holds 23 weekdays, got %d", total)
	}
	if _, total := backend.WorkingDaysProgress("bad", to, "2026-07-01"); total != 0 {
		t.Fatalf("unparseable bounds should count nothing, got %d", total)
	}
}

func TestMergeCommitsAreExcludedAndRemarksHaveFallback(t *testing.T) {
	merge := backend.Commit{Sha: "aaaaaaa", Message: "Merge pull request #42 from feature"}
	if !backend.IsMergeCommit(merge) {
		t.Fatal("expected GitHub merge commit to be excluded")
	}
	// A message-less commit has nothing to describe it but its sha, so the
	// fallback keeps it — that is content, not a tag.
	remarks := backend.BuildRemarks([]backend.Commit{{Sha: "bbbbbbb"}})
	if remarks != "- Commit bbbbbbb" {
		t.Fatalf("unexpected fallback remarks: %q", remarks)
	}
}

// Remarks are handed over complete even when they exceed remarkCap: the editor
// counts characters and requires the author to edit the remarks before saving.
func TestOversizedRemarkIsNotTruncated(t *testing.T) {
	long := strings.Repeat("meaningful work ", 100)
	remarks := backend.BuildRemarks([]backend.Commit{{Sha: "ccccccc", Message: long}})
	if strings.Contains(remarks, "more)") {
		t.Fatalf("remarks were truncated: %q", remarks)
	}
	if strings.Contains(remarks, "ccccccc") {
		t.Fatalf("remarks should carry no sha tag: %q", shell.Truncate(remarks, 80))
	}
	if !strings.Contains(remarks, strings.TrimSpace(long)) {
		t.Fatalf("commit text was altered: %q", remarks)
	}
}

// Every bullet of a long multi-line body must survive.
func TestLongBodyKeepsEveryBullet(t *testing.T) {
	var body []string
	for i := 0; i < 12; i++ {
		body = append(body, fmt.Sprintf("- bullet %d %s", i, strings.Repeat("x", 100)))
	}
	full := "Refs exampleorg/repo/issues/1:\n" + strings.Join(body, "\n")
	remarks := backend.BuildRemarks([]backend.Commit{{Sha: "ddddddd", Repo: "exampleorg/repo", Full: full}})
	if len(remarks) <= backend.RemarkCap {
		t.Fatalf("test needs input past the cap, got %d chars", len(remarks))
	}
	for i := 0; i < 12; i++ {
		if !strings.Contains(remarks, fmt.Sprintf("bullet %d", i)) {
			t.Fatalf("bullet %d was dropped: %q", i, remarks)
		}
	}
}

// The same instant arrives as "Z" from repos/*/commits and as an offset from
// search/commits. Both must land on one day or a commit is bucketed twice.
func TestLocalDateAgreesAcrossAPIFormats(t *testing.T) {
	fromREST := backend.LocalDate("2026-08-06T14:58:12Z")
	fromSearch := backend.LocalDate("2026-08-06T22:58:12.000+08:00")
	if fromREST != fromSearch {
		t.Fatalf("same instant bucketed differently: REST=%s search=%s", fromREST, fromSearch)
	}
	if got := backend.LocalDate("not a timestamp"); got != "not a timestamp" {
		t.Fatalf("unparseable input should pass through, got %q", got)
	}
}

func TestCommitRemarksKeepMarkdownTables(t *testing.T) {
	const table = "| Area | Change | Mins |\n| --- | --- | ---: |\n" +
		"| Build | Test | 25 |\n| Build | Test | 25 |\n| **Total** | | **50** |"
	c := backend.Commit{Full: "Refs exampleorg/repo/issues/1:\n\n" + table + "\n\n- Verified build\nVerified build"}
	if got, want := backend.BuildRemarks([]backend.Commit{c}), table+"\n\n- Verified build"; got != want {
		t.Fatalf("remarks = %q, want %q", got, want)
	}
	const second = "Area | Mins\n--- | ---\nDeploy | 20"
	if got, want := backend.BuildRemarks([]backend.Commit{{Full: "Check A | B\n\n" + second}}), "- Check A | B\n\n"+second; got != want {
		t.Fatalf("remarks = %q, want %q", got, want)
	}
}

func TestRemarksUseBodyNotRefsHeader(t *testing.T) {
	c := backend.Commit{
		Sha:     "05c9cae",
		Message: "Refs exampleorg/sample-client-three/issues/483:",
		Full: "Refs exampleorg/sample-client-three/issues/483:\n" +
			"- Cap fix: limit: null -> explicit ROW_LIMIT = 9999.\n" +
			"- Server-side search: opt-in serverSideSearch.",
	}
	got := backend.BuildRemarks([]backend.Commit{c})
	if strings.Contains(got, "issues/483:") {
		t.Fatalf("boilerplate header leaked into remarks: %q", got)
	}
	for _, want := range []string{"ROW_LIMIT = 9999", "serverSideSearch"} {
		if !strings.Contains(got, want) {
			t.Fatalf("remarks lost %q: %q", want, got)
		}
	}
	// Remarks are the work, nothing else. The sha lives on the tile, on the
	// editor's commit link and in the row's refs column.
	if strings.Contains(got, "05c9cae") {
		t.Fatalf("sha leaked into remarks: %q", got)
	}
}

// A header-only message has no body to promote, so the subject must survive.
func TestRemarksFallBackToSubject(t *testing.T) {
	c := backend.Commit{Sha: "9f8a180", Message: "sync screen script", Full: "sync screen script"}
	if got := backend.BuildRemarks([]backend.Commit{c}); !strings.Contains(got, "sync screen script") {
		t.Fatalf("subject was dropped: %q", got)
	}
}

func TestMatchesConfig(t *testing.T) {
	entries := []string{"exampleorg", "someone/explicit-repo"}
	cases := map[string]bool{
		"exampleorg/sample-shared-utilities": true,
		"someone/explicit-repo":              true,
		"someone/other-repo":                 false,
		"unrelated/thing":                    false,
	}
	for repo, want := range cases {
		if got := backend.MatchesConfig(repo, entries); got != want {
			t.Fatalf("matchesConfig(%q) = %v, want %v", repo, got, want)
		}
	}
}

func TestWeekendSupportBonus(t *testing.T) {
	var items []backend.WorklogItem
	for i := 1; i <= 7; i++ {
		items = append(items, backend.WorklogItem{
			Title:       "Worklog: 2026-07-0" + string(rune('0'+i)),
			URL:         "https://github.com/exampleorg/worklog/issues/" + string(rune('0'+i)),
			ParentTitle: "Alex: Weekend Support Time",
			ParentURL:   "https://github.com/exampleorg/support/issues/" + string(rune('0'+i)),
		})
	}
	// A duplicate worklog for the same support issue must not be paid twice.
	items = append(items, items[0])
	payment := backend.WeekendSupportForPeriod(backend.Config{SupportSetPay: 125}, nil, items)
	if payment.Issues != 7 || payment.Sets != 1 || payment.Bonus != 125 {
		t.Fatalf("unexpected support bonus: %+v", payment)
	}
}

func TestWeekendSupportPaysEachSetAtItsCompletionRate(t *testing.T) {
	cfg := backend.DefaultConfig()
	cfg.SupportSetPay = 300
	issue := func(id int, date string) backend.WorklogItem {
		return backend.WorklogItem{Title: "Weekend support", URL: fmt.Sprint("issue/", id), Date: date}
	}
	runUp := []backend.WorklogItem{issue(1, "2026-11-19")}
	var items []backend.WorklogItem
	// Six later issues complete the carried set at 300. Another six have
	// accrued by Sunday, then Monday's issue completes the next set at 400.
	// The report can receive duplicate issues and dates in any order.
	items = append(items, issue(14, "2026-11-30"), issue(2, "2026-12-02"), issue(1, "2026-11-30"))
	for i := 2; i <= 13; i++ {
		items = append(items, issue(i, "2026-11-29"))
	}
	items = append(items, issue(15, "2026-12-01"))
	pay := backend.WeekendSupportForPeriod(cfg, runUp, items)
	if pay.CarriedIn != 1 || pay.Issues != 14 || pay.Sets != 2 || pay.Bonus != 700 {
		t.Fatalf("period spanning the rate change: %+v", pay)
	}
}

// A set of seven does not care where the payroll period ends. Four issues
// before the cut-off and three after leaves both reports short of seven, so
// counting each period alone pays the set in neither and the work vanishes at
// the boundary. The leftover crosses it instead.
func TestAnUnfinishedSupportSetCarriesIntoTheNextPeriod(t *testing.T) {
	// Four of seven pays nothing, and leaves four to carry.
	if sets, bonus := backend.WeekendSupportBonus(0, 4, 125); sets != 0 || bonus != 0 {
		t.Fatalf("four issues is not a set: sets=%d bonus=%.2f", sets, bonus)
	}
	// The next period's three finish it, on the four carried in.
	if sets, bonus := backend.WeekendSupportBonus(4, 3, 125); sets != 1 || bonus != 125 {
		t.Fatalf("the carried four should complete the set: sets=%d bonus=%.2f", sets, bonus)
	}
	// The carry is a remainder, so nothing an earlier report already paid for
	// can be paid again: eleven issues is one set and four carried, never two.
	if sets, _ := backend.WeekendSupportBonus(11%backend.SupportSetSize, 3, 125); sets != 1 {
		t.Fatalf("a remainder cannot re-pay a set: sets=%d", sets)
	}
	// Two full sets inside one period still read as two.
	if sets, bonus := backend.WeekendSupportBonus(0, 14, 125); sets != 2 || bonus != 250 {
		t.Fatalf("fourteen issues is two sets: sets=%d bonus=%.2f", sets, bonus)
	}
	// Carry plus this period's work can complete two at once.
	if sets, _ := backend.WeekendSupportBonus(6, 8, 125); sets != 2 {
		t.Fatalf("six carried plus eight is two sets: sets=%d", sets)
	}
	// An empty period earns nothing, however much was carried into it.
	if sets, _ := backend.WeekendSupportBonus(6, 0, 125); sets != 0 {
		t.Fatalf("a carry alone is not a set: sets=%d", sets)
	}
}

func TestCommaAmount(t *testing.T) {
	if got := shell.CommaAmount(1234567.8); got != "1,234,567.80" {
		t.Fatalf("unexpected formatted amount: %q", got)
	}
}

func TestParseProjectRefWithViewQuery(t *testing.T) {
	ref, err := backend.ParseProjectRef("https://github.com/orgs/exampleorg/projects/9/views/19?filterQuery=x")
	if err != nil {
		t.Fatal(err)
	}
	if ref.OwnerKind != "orgs" || ref.Login != "exampleorg" || ref.Number != 9 {
		t.Fatalf("unexpected project ref: %+v", ref)
	}
}

func TestWorklogFromNode(t *testing.T) {
	minutes := 315.0
	item, ok := backend.WorklogFromNode(
		&backend.ProjectItemContent{Title: "Worklog: 2026-07-27", URL: "https://github.com/exampleorg/example/issues/1"},
		[]backend.PvFieldValue{
			{Text: "team-alex", Field: struct {
				Name string `json:"name"`
			}{Name: "Worklog Owner (blg-xxxx)"}},
			{Date: "2026-07-27", Field: struct {
				Name string `json:"name"`
			}{Name: "Worklog (Date)"}},
			{Number: &minutes, Field: struct {
				Name string `json:"name"`
			}{Name: "Worklog (Minutes)"}},
			{Text: "Implemented the report", Field: struct {
				Name string `json:"name"`
			}{Name: "Worklog (Remarks)"}},
		},
	)
	if !ok {
		t.Fatal("expected a worklog item")
	}
	if item.Owner != "team-alex" || item.Date != "2026-07-27" || item.Minutes != 315 {
		t.Fatalf("unexpected worklog item: %+v", item)
	}
	if !strings.Contains(item.Remarks, "report") {
		t.Fatalf("remarks were not read: %q", item.Remarks)
	}
}

// Two orgs mean two boards. Every configured URL is read, the main one first,
// and a repeat is dropped so a duplicated line cannot double a day's minutes.
func TestProjectURLsMergesBoards(t *testing.T) {
	cfg := backend.Config{
		ProjectURL: "https://github.com/orgs/exampleorg/projects/9",
		ExtraProjectURLs: []string{
			" https://github.com/orgs/Example-Support/projects/1 ",
			"https://github.com/orgs/exampleorg/projects/9", // duplicate
			"",
		},
	}
	got := backend.ProjectURLs(cfg)
	want := []string{
		"https://github.com/orgs/exampleorg/projects/9",
		"https://github.com/orgs/Example-Support/projects/1",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
	// Both boards must parse: they are read with the same query and the same
	// server-side filter, which only works because their field names match.
	for _, u := range got {
		if _, err := backend.ParseProjectRef(u); err != nil {
			t.Fatalf("%s does not parse: %v", u, err)
		}
	}
	if len(backend.ProjectURLs(backend.Config{})) != 0 {
		t.Fatal("no configured board should read as none, not as an empty URL")
	}
}

func TestProjectForIssueUsesMatchingConfiguredOwner(t *testing.T) {
	cfg := backend.Config{
		ProjectURL:       "https://github.com/orgs/exampleorg/projects/9",
		ExtraProjectURLs: []string{"https://github.com/orgs/Example-Support/projects/1"},
	}
	for _, tc := range []struct {
		owner string
		want  int
	}{
		{"exampleorg", 9},
		{"EXAMPLE-SUPPORT", 1},
	} {
		got, err := backend.ProjectForIssue(cfg, tc.owner)
		if err != nil || got.Number != tc.want {
			t.Fatalf("projectForIssue(%q) = (%+v, %v), want project %d", tc.owner, got, err, tc.want)
		}
	}
	if _, err := backend.ProjectForIssue(cfg, "someone-else"); err == nil {
		t.Fatal("an issue from another owner must not be added to a configured board")
	}
}

func TestProjectStatusMustBeDoneBeforePushCompletes(t *testing.T) {
	if _, err := backend.SetStatusDone("project", "item", nil); err == nil {
		t.Fatal("a board without Status must not silently complete the push")
	}
	for _, tc := range []struct {
		response string
		complete bool
	}{
		{`{"data":{"node":{"fieldValueByName":{"name":"Done"}}}}`, true},
		{`{"data":{"node":{"fieldValueByName":{"name":"Created"}}}}`, false},
		{`{"data":{"node":{"fieldValueByName":null}}}`, false},
		{`{`, false},
	} {
		if err := backend.VerifyProjectStatusDone(tc.response); (err == nil) != tc.complete {
			t.Fatalf("verifyProjectStatusDone(%q) error = %v, complete = %t",
				tc.response, err, tc.complete)
		}
	}
}

// An undefined type remains distinguishable from a failed lookup, so the
// incomplete push can explain which configuration or access needs attention.
func TestMissingIssueTypeRemainsRecognisable(t *testing.T) {
	err := fmt.Errorf("%w: %s has no %q issue type", backend.ErrNoIssueType, "Example-Support", "Worklog")
	if !errors.Is(err, backend.ErrNoIssueType) {
		t.Fatal("a missing type must stay recognisable through wrapping")
	}
	if errors.Is(backend.GhErr("network is down"), backend.ErrNoIssueType) {
		t.Fatal("a transport failure must not read as a missing type")
	}
}
