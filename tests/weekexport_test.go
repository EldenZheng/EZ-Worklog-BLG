package tests

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"worklog/internal/shared/backend"
)

var boardViewURLs = []string{
	"https://github.com/orgs/exampleorg/projects/9/views/19?visibleFields=Title&filterQuery=old",
	"https://github.com/orgs/Example-Support/projects/1/views/66?groupedBy=Status&sumFields=Minutes&hideItemsCount=false",
}

func sampleExportConfig() backend.Config { return backend.Config{BoardViewURLs: boardViewURLs} }

func sampleWeek() []backend.WorklogItem {
	return []backend.WorklogItem{
		{Date: "2026-08-25", Minutes: 300, Owner: "team-alex", Status: "Done",
			Title: "Worklog: 2026-08-25", URL: "https://github.com/Example-Support/sample-finance/issues/72",
			ParentTitle: "Chinese translation: Internal Sales Return Applet",
			ParentURL:   "https://github.com/Example-Support/sample-finance/issues/48",
			Assignees:   []string{"team-alex"},
			Remarks:     "-Reverted labels\n-Moved getLabel\tinto refreshLabels()"},
		{Date: "2026-08-24", Minutes: 240, Owner: "team-alex", Status: "Done",
			Title: "Worklog: 2026-08-24", URL: "https://github.com/Example-Support/sample-finance/issues/70",
			ParentTitle: "Chinese translation: Internal Sales Return Applet",
			ParentURL:   "https://github.com/Example-Support/sample-finance/issues/48",
			Assignees:   []string{"team-alex"}},
		{Date: "2026-08-26", Minutes: 480, Owner: "team-alex", Status: "Done",
			Title: "Worklog: 2026-08-26", URL: "https://github.com/exampleorg/sample-client-three/issues/551",
			ParentTitle: "Doc Item temp feature does not save",
			ParentURL:   "https://github.com/exampleorg/sample-client-three/issues/424"},
		// No parent: a worklog written straight onto an issue. It has to stand as
		// its own row rather than vanish out of the summary.
		{Date: "2026-08-27", Minutes: 60, Owner: "team-alex", Status: "Done",
			Title: "Fix the null cap", URL: "https://github.com/exampleorg/sample-intranet/issues/5760"},
	}
}

// The mail is written off this list, so it has to name the work rather than the
// worklogs: every worklog is called "Worklog: <date>", and a list of those says
// only that the week happened.
func TestWeekByIssueGroupsOnTheParentLongestFirst(t *testing.T) {
	got := backend.WeekByIssue(sampleWeek())
	if len(got) != 3 {
		t.Fatalf("three issues worked on, got %d: %+v", len(got), got)
	}

	// 300 + 240 on one issue beats the single 480.
	if got[0].Title != "Chinese translation: Internal Sales Return Applet" {
		t.Fatalf("the biggest issue should lead, got %q", got[0].Title)
	}
	if got[0].Minutes != 540 || got[0].Entries != 2 {
		t.Fatalf("two worklogs on one issue should add up: %d min over %d entries",
			got[0].Minutes, got[0].Entries)
	}
	if got[0].URL != "https://github.com/Example-Support/sample-finance/issues/48" {
		t.Fatalf("the row should link the parent issue, got %q", got[0].URL)
	}
	if got[1].Minutes != 480 {
		t.Fatalf("expected the 480 second, got %d", got[1].Minutes)
	}
	// The parentless one is still there, under its own title.
	if got[2].Title != "Fix the null cap" || got[2].Minutes != 60 {
		t.Fatalf("a worklog with no parent must keep its place: %+v", got[2])
	}
}

// The file is written as GitHub's own "Export view data" writes a board: no
// quoting, the remarks' line breaks kept, dates as "Aug 24, 2026", a missing
// number blank, and no line break after the last row. A tab would start a new
// column, so it becomes a space.
func TestWeekTSVIsWrittenAsGitHubExportsABoard(t *testing.T) {
	week := sampleWeek()
	week[3].Minutes = 0
	week[0].Assignees = []string{"team-alex", "team-sam"}
	out := backend.WeekTSV(week)
	if strings.HasSuffix(out, "\n") {
		t.Fatal("GitHub ends the last row without a line break")
	}
	lines := strings.Split(out, "\n")
	if lines[0] != strings.Join(backend.WeekTSVHeader, "\t") {
		t.Fatalf("header should match the board's download, got %q", lines[0])
	}
	// A header, four entries, and the second line of a two-point remark.
	if len(lines) != 6 {
		t.Fatalf("got %d lines:\n%s", len(lines), out)
	}
	// Oldest first, the way the board downloads it, dated as GitHub dates.
	want := "https://github.com/Example-Support/sample-finance/issues/48\tWorklog: 2026-08-24\t" +
		"https://github.com/Example-Support/sample-finance/issues/70\tAug 24, 2026\t240\t" +
		"Example-Support/sample-finance\tteam-alex\tDone\tteam-alex\t"
	if lines[1] != want {
		t.Fatalf("row\n%q\nwant\n%q", lines[1], want)
	}
	// The remark keeps its line break, and its tab becomes a space.
	if !strings.HasSuffix(lines[2], "\tAug 25, 2026\t300\tExample-Support/sample-finance\tteam-alex, team-sam\tDone\tteam-alex\t-Reverted labels") ||
		lines[3] != "-Moved getLabel into refreshLabels()" {
		t.Fatalf("the remark should run over two lines:\n%q\n%q", lines[2], lines[3])
	}
	for i, ln := range []string{lines[0], lines[1], lines[2], lines[4], lines[5]} {
		if n := strings.Count(ln, "\t"); n != len(backend.WeekTSVHeader)-1 {
			t.Fatalf("row %d has %d tabs, want %d: %q", i, n, len(backend.WeekTSVHeader)-1, ln)
		}
	}
	// No minutes is a blank, as on the board.
	if !strings.Contains(lines[5], "\tAug 27, 2026\t\t") {
		t.Fatalf("no minutes should be blank: %q", lines[5])
	}
}

// The saved views carry a view id and a column set that a project URL does not,
// so the link is kept whole and only the week and the owner are rewritten.
func TestWeekBoardLinksRewriteOnlyTheFilter(t *testing.T) {
	links := backend.WeekBoardLinks(sampleExportConfig(), "team-alex", "2026-08-24", "2026-08-30")
	if len(links) != 2*len(boardViewURLs) {
		t.Fatalf("expected historical and Created filters for each view, got %d links", len(links))
	}

	for i, link := range links {
		u, err := url.Parse(link)
		if err != nil {
			t.Fatalf("link %d does not parse: %v", i, err)
		}
		q := u.Query()
		want := `"zzz-(deprecated)-worklog-owner-(blg-xxxx)":team-alex "worklog-(date)":>=2026-08-24 "worklog-(date)":<=2026-08-30`
		if i >= len(boardViewURLs) {
			want = `type:"Worklog" assignee:@me created:2026-08-24..2026-08-30`
		}
		if got := q.Get("filterQuery"); got != want {
			t.Fatalf("link %d filter = %q, want %q", i, got, want)
		}

		// Everything else survives, or the link opens the wrong view with the
		// wrong columns — which is the whole reason these are kept verbatim.
		orig, _ := url.Parse(boardViewURLs[i%len(boardViewURLs)])
		for key, vals := range orig.Query() {
			if key == "filterQuery" {
				continue
			}
			if got := q[key]; strings.Join(got, ",") != strings.Join(vals, ",") {
				t.Fatalf("link %d dropped or changed %q: %v, want %v", i, key, got, vals)
			}
		}
		if u.Path != orig.Path {
			t.Fatalf("link %d changed view path: %q, want %q", i, u.Path, orig.Path)
		}
	}
}

// Two links to the same project differ only by the saved view, so the label has
// to carry it or the dialog names both the same.
func TestBoardLinkLabelNamesTheOrgProjectAndView(t *testing.T) {
	for _, c := range []struct{ url, want string }{
		{boardViewURLs[0], "exampleorg · project 9 · view 19"},
		{boardViewURLs[1], "Example-Support · project 1 · view 66"},
		{"https://github.com/orgs/exampleorg/projects/9", "exampleorg · project 9"},
		// Not a project URL at all: shown as it stands rather than mislabelled.
		{"https://example.com/nope", "https://example.com/nope"},
	} {
		if got := backend.BoardLinkLabel(c.url); got != c.want {
			t.Fatalf("boardLinkLabel(%.48s…) = %q, want %q", c.url, got, c.want)
		}
	}
}

// What lands on the clipboard: the boards to click, then the week in the order
// it should be talked about. The TSV stays out of it — pasted into a mail body
// it is a wall of tabs.
func TestWeekMailTextLeadsWithBoardsThenTheSummary(t *testing.T) {
	text := backend.WeekMailText(sampleExportConfig(), "team-alex", "2026-08-24", "2026-08-30", sampleWeek(), "C:\\out.tsv")

	for _, want := range []string{
		"Worklog 2026-08-24 to 2026-08-30 — team-alex",
		"/orgs/exampleorg/projects/9/views/19",
		"/orgs/Example-Support/projects/1/views/66",
		"By issue (1080 min · 18h across 3 issues)",
		// Minutes per issue, the unit the board sums in.
		"540m",
		"480m",
		"60m",
		"Chinese translation: Internal Sales Return Applet",
		"C:\\out.tsv",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("mail text is missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, strings.Join(backend.WeekTSVHeader, "\t")) {
		t.Fatal("the TSV belongs in the attachment, not in the mail body")
	}
	if boards, summary := strings.Index(text, "Boards:"), strings.Index(text, "By issue"); boards > summary {
		t.Fatal("the boards should come before the summary")
	}
}

// The export lands in Downloads, beside the board's own TSV downloads and where
// the mail client's attach dialog opens. A missing Downloads must not fail the
// export — the file goes to the app's own folder instead.
func TestDownloadsDirFallsBackWhenThereIsNoDownloads(t *testing.T) {
	fallback := tempDir(t)

	home := tempDir(t)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("HOME", home)
	if got := backend.DownloadsDir(fallback); got != fallback {
		t.Fatalf("no Downloads under home should fall back, got %q", got)
	}

	dl := filepath.Join(home, "Downloads")
	if err := os.Mkdir(dl, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := backend.DownloadsDir(fallback); got != dl {
		t.Fatalf("expected %q, got %q", dl, got)
	}

	// A file of that name where the folder should be is not a folder.
	other := tempDir(t)
	t.Setenv("USERPROFILE", other)
	t.Setenv("HOME", other)
	if err := os.WriteFile(filepath.Join(other, "Downloads"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := backend.DownloadsDir(fallback); got != fallback {
		t.Fatalf("a file named Downloads is not somewhere to write, got %q", got)
	}
}

func TestCommitsUseMalaysiaCalendarDate(t *testing.T) {
	for _, c := range []struct{ ts, want, why string }{
		{"2026-08-30T15:59:59Z", "2026-08-30", "last second of Sunday"},
		{"2026-08-30T16:00:00Z", "2026-08-31", "start of Monday"},
		{"2026-08-30T23:30:00Z", "2026-08-31", "early Monday morning"},
	} {
		if got := backend.CommitWorkDate(c.ts); got != c.want {
			t.Fatalf("%s: commitWorkDate(%s) = %s, want %s", c.why, c.ts, got, c.want)
		}
	}

	// The two APIs spell the same instant differently; both must still land on
	// one day or a commit is offered twice.
	if a, b := backend.CommitWorkDate("2026-08-06T14:58:12Z"),
		backend.CommitWorkDate("2026-08-06T22:58:12.000+08:00"); a != b {
		t.Fatalf("same instant bucketed differently: %s and %s", a, b)
	}
	// Nothing parseable: still bucketed somewhere rather than lost.
	if got := backend.CommitWorkDate("not a timestamp"); got != "not a timestamp" {
		t.Fatalf("unparseable input should pass through, got %q", got)
	}
}

// An empty week must still produce a file and a readable mail: a week off is a
// thing to report, not an error.
func TestExportWeekWritesAFileEvenWithNothingOnTheBoard(t *testing.T) {
	dir := tempDir(t)
	path, n, text, err := backend.ExportWeek(sampleExportConfig(), dir, "team-alex", "2026-08-24", "2026-08-30", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("no items means no entries, got %d", n)
	}
	if filepath.Base(path) != "worklog-2026-08-24-to-2026-08-30.tsv" {
		t.Fatalf("the file should name its week, got %q", path)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimRight(string(body), "\n") != strings.Join(backend.WeekTSVHeader, "\t") {
		t.Fatalf("an empty week is a header and no rows, got %q", body)
	}
	if !strings.Contains(text, "Nothing on the board for this week.") {
		t.Fatalf("the mail should say the week is empty:\n%s", text)
	}
}
