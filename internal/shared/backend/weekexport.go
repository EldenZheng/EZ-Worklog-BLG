package backend

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The week export is the one thing on the Log work tab aimed at somebody else
// reading it: a week goes to the CEO as an email with the board links to click
// and a file to open. Both are built from the same fetched items the strip is
// already showing, so what is sent is what was on screen.

// WeekBoardLinks keeps the configured views and rewrites their filterQuery
// for the selected week. The Created filter is available for every week.
// Dates before the SOP cutover also get a link using the old board fields.
//
// A link that cannot be parsed is passed through as it stands. It is a link to
// paste in an email, and a broken one the reader can still see beats a silently
// missing board.
func WeekBoardLinks(cfg Config, owner, fromDate, toDate string) []string {
	var historical, worklogs []string
	owner = strings.TrimSpace(owner)
	who := OrDefault(strings.TrimSpace(cfg.GithubAuthor), "@me")
	worklogFilter := fmt.Sprintf(worklogBoardFilterPrefix+"%s created:%s..%s", who, fromDate, toDate)
	boardViewURLs := cfg.BoardViewURLs
	if len(boardViewURLs) == 0 {
		boardViewURLs = ProjectURLs(cfg)
	}
	for _, raw := range boardViewURLs {
		u, err := url.Parse(raw)
		if err != nil {
			historical = append(historical, raw)
			continue
		}
		q := u.Query()
		if fromDate < SOPStart {
			filter := WorklogProjectFilter(owner, fromDate, min(toDate, AddDays(SOPStart, -1)))
			q.Set("filterQuery", historicalBoardFilter(raw, filter))
			u.RawQuery = q.Encode()
			historical = append(historical, u.String())
		}
		q.Set("filterQuery", worklogFilter)
		u.RawQuery = q.Encode()
		worklogs = append(worklogs, u.String())
	}
	return append(historical, worklogs...)
}

const worklogBoardFilterPrefix = `type:"Worklog" assignee:`

func historicalBoardFilter(boardURL, filter string) string {
	if ref, err := ParseProjectRef(boardURL); err == nil {
		if fields, ok := knownWorklogFields.Load(worklogFieldsKey(ref)); ok {
			return worklogFilterForFields(filter, fields.([]field), true)
		}
	}
	// Older exports can be copied before a fetch has cached the board fields.
	// The migrated boards renamed Worklog Owner and kept Worklog (Date).
	return worklogFilterForFields(filter, []field{{Name: "ZZZ (DEPRECATED) Worklog Owner (blg-xxxx)"}}, true)
}

// viewIDRe pulls the saved view out of a board URL. Two links to the same
// project differ only by it, so a label without it names them both the same.
var viewIDRe = regexp.MustCompile(`/views/(\d+)`)

// BoardLinkLabel names a board link for a human: the org, the project number and
// the saved view. Read off the URL rather than fetched — the label is there to
// tell two links apart, and a round trip to GitHub to title a hyperlink that
// already says where it goes is not worth the wait.
func BoardLinkLabel(rawURL string) string {
	ref, err := ParseProjectRef(rawURL)
	if err != nil {
		return rawURL
	}
	label := fmt.Sprintf("%s · project %d", ref.Login, ref.Number)
	if m := viewIDRe.FindStringSubmatch(rawURL); m != nil {
		label += " · view " + m[1]
	}
	if link, err := url.Parse(rawURL); err == nil && strings.HasPrefix(link.Query().Get("filterQuery"), worklogBoardFilterPrefix) {
		label += " · Worklog issues"
	}
	return label
}

// issueTotal is one issue's week: every worklog filed under it, added up.
type issueTotal struct {
	Title      string
	URL        string
	Minutes    int
	Entries    int
	CodeReview bool // includes at least one single-review worklog
}

// WeekByIssue is the summary the mail is actually written from: what was worked
// on this week and how long each thing took.
//
// Grouped by the parent issue, because that is the piece of work with a name.
// The worklogs themselves are all called "Worklog: <date>", so a list of those
// says only that the week happened. A worklog with no parent stands as its own
// row rather than being dropped — a missing link is not a missing five hours.
//
// Longest first: the top of the list is what the week was about.
func WeekByIssue(items []WorklogItem) []issueTotal {
	byKey := map[string]*issueTotal{}
	var order []string
	for _, it := range items {
		title, link := it.ParentTitle, it.ParentURL
		if link == "" {
			title, link = it.Title, it.URL
		}
		key := link
		if key == "" {
			key = title
		}
		if key == "" {
			key = "(no issue)"
		}
		if _, seen := byKey[key]; !seen {
			byKey[key] = &issueTotal{Title: OrDefault(title, "(untitled)"), URL: link}
			order = append(order, key)
		}
		byKey[key].Minutes += it.Minutes
		byKey[key].Entries++
		if RowIsSingleCodeReview(Row{"description": it.Title, "remarks": it.Remarks}) {
			byKey[key].CodeReview = true
		}
	}

	out := make([]issueTotal, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Minutes != out[j].Minutes {
			return out[i].Minutes > out[j].Minutes
		}
		return out[i].Title < out[j].Title
	})
	return out
}

// WeekTSVHeader matches the board's own download, so the file opens looking like
// the one the reader may already have seen. The two boards export their columns
// in different orders; this is their union in one fixed order, since the point
// here is a single file rather than one per board.
var WeekTSVHeader = []string{
	"Parent issue", "Title", "URL", "Worklog (Date)", "Worklog (mins)",
	"Repository", "Assignees", "Status", "Worklog Owner (blg-xxxx)", "Worklog (Remarks)",
}

// WeekTSV renders the week the way GitHub's own "Export view data" writes a
// board, oldest first, so the file reads like the ones GitHub downloads:
//
//   - values go in as they are, with no quoting: the remarks keep their line
//     breaks, so a remark of several points runs over several lines and its
//     list still reads as a list;
//   - dates read "Aug 24, 2026";
//   - a number the worklog does not have is left blank, not 0;
//   - lines end in "\n", and the last row has none after it.
//
// The one change from GitHub: a tab inside a value becomes a space, since in
// a file with no quoting it would start a new column.
func WeekTSV(items []WorklogItem) string {
	rows := append([]WorklogItem(nil), items...)
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Date != rows[j].Date {
			return rows[i].Date < rows[j].Date
		}
		return rows[i].Minutes > rows[j].Minutes
	})

	lines := []string{strings.Join(WeekTSVHeader, "\t")}
	for _, it := range rows {
		lines = append(lines, strings.Join([]string{
			tsvCell(it.ParentURL),
			tsvCell(it.Title),
			tsvCell(it.URL),
			boardDate(it.Date),
			boardNumber(it.Minutes),
			tsvCell(it.Repo()),
			tsvCell(strings.Join(it.Assignees, ", ")),
			tsvCell(it.Status),
			tsvCell(it.Owner),
			tsvCell(it.Remarks),
		}, "\t"))
	}
	return strings.Join(lines, "\n")
}

// tsvCell is a value as GitHub's export writes it: line breaks kept, as
// "\n", and a tab made a space.
func tsvCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\t", " ")
	return strings.TrimSpace(s)
}

// boardDate writes a 2006-01-02 date as GitHub's export does: "Jan 2, 2006".
// Anything else is written as it stands.
func boardDate(date string) string {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(date))
	if err != nil {
		return tsvCell(date)
	}
	return t.Format("Jan 2, 2006")
}

// boardNumber leaves a number the worklog has none of blank, as GitHub does.
func boardNumber(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// WeekMailText is what goes on the clipboard: the links to click and the
// summary to talk to, in the order they would be read.
//
// The TSV is not in here. It goes in the attached file, where a spreadsheet can
// open it; pasted into a mail body it is a wall of tab-separated remarks.
func WeekMailText(cfg Config, owner, fromDate, toDate string, items []WorklogItem, tsvPath string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Worklog %s to %s — %s\n\n", fromDate, toDate, strings.TrimSpace(owner))

	b.WriteString("Boards:\n")
	for _, link := range WeekBoardLinks(cfg, owner, fromDate, toDate) {
		b.WriteString("  " + link + "\n")
	}

	totals := WeekByIssue(items)
	total := WeekTotalMinutes(totals)
	fmt.Fprintf(&b, "\nBy issue (%d min · %s across %d issues):\n",
		total, HoursMins(total), len(totals))
	if len(totals) == 0 {
		b.WriteString("  Nothing on the board for this week.\n")
	}
	for _, t := range totals {
		// Minutes, not hours: that is the unit the board sums in and the unit
		// the figures are argued about in.
		fmt.Fprintf(&b, "  %-7s %s\n", strconv.Itoa(t.Minutes)+"m", t.Title)
		if t.URL != "" {
			fmt.Fprintf(&b, "          %s\n", t.URL)
		}
	}
	if tsvPath != "" {
		fmt.Fprintf(&b, "\nDetail attached: %s\n", tsvPath)
	}
	return b.String()
}

// WeekBoardMailText copies only the introduction and the selected week's board
// links. Exporting the TSV is a separate action and leaves the clipboard alone.
func WeekBoardMailText(cfg Config, owner, fromDate, toDate string) string {
	var b strings.Builder
	b.WriteString("I have attached the worklog combined for last week in this email\nhere is the github project link:")
	for _, link := range WeekBoardLinks(cfg, owner, fromDate, toDate) {
		b.WriteString("\n- " + link)
	}
	return b.String()
}

func WeekTotalMinutes(totals []issueTotal) int {
	total := 0
	for _, t := range totals {
		total += t.Minutes
	}
	return total
}

// DownloadsDir is where the export lands: the folder the mail client's attach
// dialog opens in, and where the board's own TSV downloads go, so the week's
// file sits beside the ones it is meant to look like.
//
// Falls back to fallback — the app's own folder — when there is no home or no
// Downloads under it. A file written somewhere findable beats a failed export.
func DownloadsDir(fallback string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return fallback
	}
	dl := filepath.Join(home, "Downloads")
	if info, err := os.Stat(dl); err != nil || !info.IsDir() {
		return fallback
	}
	return dl
}

// ExportWeek writes the week's TSV and builds the mail text that goes with it.
// It returns the path written, the number of entries in it, and that text.
func ExportWeek(cfg Config, dir, owner, fromDate, toDate string, items []WorklogItem) (string, int, string, error) {
	path := filepath.Join(dir, WeekExportName(fromDate, toDate))
	if err := os.WriteFile(path, []byte(WeekTSV(items)), 0o644); err != nil {
		return "", 0, "", err
	}
	return path, len(items), WeekMailText(cfg, owner, fromDate, toDate, items, path), nil
}
