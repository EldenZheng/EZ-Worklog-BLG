package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// GhError is a user-facing failure from a gh invocation.
type GhError struct {
	msg     string
	partial string // GraphQL can return data alongside field errors.
}

func (e *GhError) Error() string { return e.msg }

func GhErr(f string, a ...any) *GhError { return &GhError{msg: fmt.Sprintf(f, a...)} }

// GhTimeout bounds one gh invocation. A stalled connection then fails the
// call instead of hanging whatever waits on it, such as the Kanban save
// queue. Generous, because a paginated board fetch is one invocation.
var GhTimeout = 3 * time.Minute

// Gh runs the gh CLI and returns stdout, or a GhError. Every call the app
// makes to GitHub goes through here. A variable so the tests can stay offline.
var Gh = RunGh

// RunGh is the real gh runner behind Gh.
func RunGh(args []string, extraHeaders ...string) (string, error) {
	full := append([]string{}, args...)
	for _, h := range extraHeaders {
		full = append(full, "-H", h)
	}
	ctx, cancel := context.WithTimeout(context.Background(), GhTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", full...)
	hideConsole(cmd) // stop a console window flashing per call on Windows
	var out, errb strings.Builder
	cmd.Stdout = &out
	if len(args) == 2 && args[0] == "api" && IsHostedRemarkImage(args[1]) {
		cmd.Stdout = remarkImageOutput{&out}
	}
	cmd.Stderr = &errb
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", GhErr("GitHub did not answer within %s; try again.", GhTimeout)
	}
	if err != nil {
		var ee *exec.Error
		if errors.As(err, &ee) {
			return "", GhErr("gh CLI not found — install it and run `gh auth login`.")
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		lines := strings.Split(msg, "\n")
		last := "gh command failed"
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			last = strings.TrimSpace(lines[len(lines)-1])
		}
		failure := GhErr("%s", last)
		if len(args) >= 2 && args[0] == "api" && args[1] == "graphql" {
			failure.partial = out.String()
		}
		return "", failure
	}
	return out.String(), nil
}

// IsNotFound reports whether a gh failure was GitHub answering 404.
//
// gh prints "gh: Not Found (HTTP 404)" and exits non-zero, so the status has to
// be read back out of the message; there is no typed error to match on.
func IsNotFound(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "Not Found")
}

var (
	// Both spellings of a cross-repo ref: the URL path form and the shorthand.
	// Only the path form was matched before, so "Refs owner/repo#48" fell to the
	// bare-number fallback below, which threw the owner/repo away and refiled the
	// commit under whatever #48 happened to be in the scraped repo.
	refRe  = regexp.MustCompile(`(?i)refs?\s+([\w.-]+)/([\w.-]+)(?:/issues/|#)(\d+)`)
	hashRe = regexp.MustCompile(`#(\d+)`)
	// A bare number a keyword declares ("Refs #12", "Fixes #12") is the
	// commit's own issue, not a passing mention.
	keywordHashRe = regexp.MustCompile(`(?i)\b(?:refs?|close[sd]?|fix(?:e[sd])?|resolve[sd]?)\s+#(\d+)`)
	issRe         = regexp.MustCompile(`^([\w.-]+)/([\w.-]+)#(\d+)$`)
)

func ParseIssue(message, fallbackRepo string) string {
	ref, _ := ParseCommitIssue(message, fallbackRepo)
	return ref
}

// ParseCommitIssue is ParseIssue that also says whether the issue is only a
// guess: a bare #N mentioned in passing, such as "blg-grid #41" in a list of
// the day's work, which may not even be in this repository. A guess yields to
// the issue the commit's branch is for (ResolveCommitBranchIssues).
func ParseCommitIssue(message, fallbackRepo string) (ref string, guessed bool) {
	if m := refRe.FindStringSubmatch(message); m != nil {
		return fmt.Sprintf("%s/%s#%s", m[1], m[2], m[3]), false
	}
	if refs := IssueRefsInText(message); len(refs) > 0 {
		return refs[0], false
	}
	if fallbackRepo == "" {
		return "", false
	}
	if m := keywordHashRe.FindStringSubmatch(message); m != nil {
		return fmt.Sprintf("%s#%s", fallbackRepo, m[1]), false
	}
	if m := hashRe.FindStringSubmatch(message); m != nil {
		return fmt.Sprintf("%s#%s", fallbackRepo, m[1]), true
	}
	return "", false
}

// Commit is one scraped commit. Message is the first line (for display);
// Full is the complete multi-line commit message (used for remarks).
type Commit struct {
	Sha  string `json:"sha"`
	Repo string `json:"repo"`
	Date string `json:"date"`
	// Time is the author timestamp as read, RFC 3339: Date is only its day,
	// and commits on one day still go to GitHub in order.
	Time    string `json:"time,omitempty"`
	Message string `json:"message"`
	Full    string `json:"full"`
	Issue   string `json:"issue"`
	// IssueGuessed marks an Issue read from a bare #N the message only
	// mentions. The branch's issue replaces it when the branch names one.
	IssueGuessed bool   `json:"issue_guessed,omitempty"`
	Branch       string `json:"branch,omitempty"`
	// Worklog is the Worklog sub-issue the commit references, as the worklog
	// SOP has commits do. Such a commit is logged already; Issue is then the
	// Worklog's parent. See ResolveWorklogRefs.
	Worklog string `json:"worklog,omitempty"`
	// Local is a commit read from a clone and not on GitHub yet.
	Local bool `json:"local,omitempty"`
}

// Group is unlogged commits bucketed by (date, issue).
type Group struct {
	Date    string   `json:"date"`
	Issue   string   `json:"issue"`
	Commits []Commit `json:"commits"`
	Remarks string   `json:"remarks"`
	// Ignored commits are carried rather than dropped, so the list can offer
	// them back. Dropping them here would mean a refetch to undo one click.
	Ignored bool `json:"ignored"`
}

// PendingResult mirrors the /api/pending payload.
type PendingResult struct {
	Groups []Group  `json:"groups"`
	Errors []string `json:"errors"`
	Count  int      `json:"count"`
	Range  []string `json:"range"`
	// Local holds every commit only on this machine, logged ones too, by
	// CommitRef.Key, so saved entries of them can say they wait for a push.
	Local map[string]bool `json:"local,omitempty"`
	// Times is every fetched commit's author timestamp, logged ones too, by
	// CommitTimeKey, so saved entries can be put in commit order.
	Times map[string]string `json:"times,omitempty"`
}

// commitJQ shapes each commit into a compact JSON object; we decode it in Go
// rather than juggling delimiters.
const commitJQ = `[.[] | {sha: .sha[0:7], date: .commit.author.date, message: .commit.message}]`

// CommitWorkDate uses the same Malaysia calendar day as the worklog date picker.
func CommitWorkDate(ts string) string {
	return LocalDate(ts)
}

// LocalDate renders a GitHub timestamp as YYYY-MM-DD in Malaysia.
// The two APIs disagree on format — search/commits returns an offset
// ("2026-08-05T17:49:37.000+08:00") while repos/*/commits normalises to Z
// ("2026-08-06T14:58:12Z") — so slicing the first ten characters buckets the
// same commit on different days depending on which path found it.
func LocalDate(ts string) string {
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return WorkDate(t)
	}
	// Only fall back to slicing when the head really is a date, so an
	// unexpected value is left intact rather than silently mangled.
	if len(ts) >= 10 {
		if _, err := time.Parse("2006-01-02", ts[:10]); err == nil {
			return ts[:10]
		}
	}
	return ts
}

// repoCommits lists an author's commits on one ref. An empty ref means the
// repository's default branch; pass a branch name to reach work that has not
// been merged yet.
func repoCommits(repo, ref, author, since, until string) ([]Commit, string) {
	args := []string{
		"api", "repos/" + repo + "/commits", "-X", "GET", "--paginate",
		"-f", "author=" + author, "-f", "since=" + since, "-f", "until=" + until,
		"-f", "per_page=100",
	}
	if ref != "" {
		args = append(args, "-f", "sha="+ref)
	}
	// --paginate concatenates one JSON array per page, so decode a stream of
	// arrays rather than assuming a single one.
	args = append(args, "--jq", commitJQ)
	out, err := Gh(args)
	if err != nil {
		// A branch that is gone is not a failure worth putting in front of
		// anyone. repoBranchesSince names every branch the author pushed to,
		// but that log is filtered to the author's own actions — when somebody
		// else merges the pull request and deletes the branch, the deletion is
		// recorded under their name and the branch still looks live here.
		// Listing its commits then 404s. By that point the work is on the
		// default branch, where the commit search has already found it.
		//
		// Only for a named branch: a 404 with no ref means the repository
		// itself cannot be read, which is worth saying.
		if ref != "" && IsNotFound(err) {
			return nil, ""
		}
		return nil, fmt.Sprintf("%s: %s", repo, err.Error())
	}
	type rawCommit struct {
		Sha     string `json:"sha"`
		Date    string `json:"date"`
		Message string `json:"message"`
	}
	var raw []rawCommit
	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(out)))
	for {
		var page []rawCommit
		if err := dec.Decode(&page); err != nil {
			if err == io.EOF {
				break
			}
			return nil, fmt.Sprintf("%s: bad commit data: %v", repo, err)
		}
		raw = append(raw, page...)
	}
	var got []Commit
	for _, c := range raw {
		first := c.Message
		if i := strings.IndexByte(c.Message, 10); i >= 0 {
			first = c.Message[:i]
		}
		issue, guessed := ParseCommitIssue(c.Message, repo)
		got = append(got, Commit{
			Sha: c.Sha, Repo: repo, Date: CommitWorkDate(c.Date), Time: c.Date,
			Message: first, Full: c.Message, Issue: issue, IssueGuessed: guessed, Branch: ref,
		})
	}
	return got, ""
}

// IssueInfo is the readable identity behind an "owner/repo#123" ref, so a
// pending group can be shown as its issue rather than as a bare number.
type IssueInfo struct {
	Org    string
	Repo   string
	Number int
	Title  string
	URL    string
}

// Label renders the org/repo#number line. Always available, even when the
// title lookup failed.
func (i IssueInfo) Label() string {
	if i.Org == "" || i.Repo == "" {
		return ""
	}
	return fmt.Sprintf("%s / %s #%d", i.Org, i.Repo, i.Number)
}

// FetchIssueInfo resolves one ref to its title. The org, repo, number and a
// usable URL come from the ref itself, so a failed lookup still returns
// something worth displaying alongside the error.
// A variable so tests can stand in for gh.
var FetchIssueInfo = fetchIssueInfo

func fetchIssueInfo(ref string) (IssueInfo, error) {
	owner, repo, num, err := SplitIssue(ref)
	if err != nil {
		return IssueInfo{}, err
	}
	info := IssueInfo{
		Org: owner, Repo: repo, Number: num,
		URL: fmt.Sprintf("https://github.com/%s/%s/issues/%d", owner, repo, num),
	}
	out, err := Gh([]string{
		"api", fmt.Sprintf("repos/%s/%s/issues/%d", owner, repo, num),
		"--jq", `{title: .title, url: .html_url}`,
	})
	if err != nil {
		return info, err
	}
	var got struct {
		Title string `json:"title"`
		URL   string `json:"url"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(out)), &got) != nil {
		return info, GhErr("could not read issue %s", ref)
	}
	info.Title = got.Title
	if got.URL != "" {
		info.URL = got.URL
	}
	return info, nil
}

// FetchIssueInfos resolves many refs concurrently, de-duplicated. Errors are
// returned per ref so one unreadable issue does not blank the rest.
func FetchIssueInfos(refs []string, progress ...func(FetchProgress)) (map[string]IssueInfo, map[string]error) {
	counter := fetchCounter{stage: "Loading issue titles", changed: progress}
	infos := map[string]IssueInfo{}
	errs := map[string]error{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	seen := map[string]bool{}
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		wg.Add(1)
		go func(ref string) {
			defer wg.Done()
			defer counter.finish()
			sem <- struct{}{}
			defer func() { <-sem }()
			info, err := FetchIssueInfo(ref)
			mu.Lock()
			infos[ref] = info
			if err != nil {
				errs[ref] = err
			}
			mu.Unlock()
		}(ref)
	}
	counter.start(len(seen))
	wg.Wait()
	return infos, errs
}

// ---- reading worklogs back from a GitHub Project ----

// WorklogItem is one row in the project, read from its Worklog fields.
//
// Status and Assignees are carried for the week export, which is meant to read
// like the board's own TSV download; nothing else on the tabs uses them.
type WorklogItem struct {
	ID   string `json:",omitempty"`
	Body string `json:",omitempty"`
	Date string
	// Created is the Malaysia day an SOP Worklog was created, when it differs
	// from Date only because it was pushed late (see Backdated).
	Created         string `json:",omitempty"`
	Minutes         int
	ApprovedMinutes int `json:",omitempty"`
	Owner           string
	Remarks         string
	Title           string
	URL             string
	ParentTitle     string
	ParentURL       string
	Status          string
	Assignees       []string
}

// Repo is the owner/repo the worklog sits in, read off its own issue URL. The
// board has it as a column of its own; here it is one less thing to fetch.
func (it WorklogItem) Repo() string {
	u := it.URL
	if u == "" {
		u = it.ParentURL
	}
	i := strings.Index(u, "github.com/")
	if i < 0 {
		return ""
	}
	parts := strings.Split(strings.Trim(u[i+len("github.com/"):], "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

var projURLRe = regexp.MustCompile(`(?:github\.com/)?(orgs|users)/([\w.-]+)/projects/(\d+)`)

type projectRef struct {
	OwnerKind string
	Login     string
	Number    int
}

func ParseProjectRef(url string) (projectRef, error) {
	m := projURLRe.FindStringSubmatch(url)
	if m == nil {
		return projectRef{}, GhErr("Project URL should look like https://github.com/orgs/<org>/projects/<number>.")
	}
	var number int
	if _, err := fmt.Sscanf(m[3], "%d", &number); err != nil {
		return projectRef{}, GhErr("Invalid project number in %q.", url)
	}
	return projectRef{OwnerKind: m[1], Login: m[2], Number: number}, nil
}

// parseProjectURL pulls the org/user login and project number out of a
// github.com/orgs/<org>/projects/<n> URL (query string ignored).
func parseProjectURL(url string) (login string, number int, err error) {
	ref, err := ParseProjectRef(url)
	if err != nil {
		return "", 0, err
	}
	return ref.Login, ref.Number, nil
}

type PvFieldValue struct {
	Typename string   `json:"__typename"`
	Text     string   `json:"text"`
	Number   *float64 `json:"number"`
	Date     string   `json:"date"`
	// Name is the chosen option of a single-select field, which is how Status
	// arrives. Only single-select values carry one, so it is empty everywhere
	// else and the Field.Name below is what says which field this is.
	Name  string `json:"name"`
	Field struct {
		Name string `json:"name"`
	} `json:"field"`
}

func nameHas(n string, musts ...string) bool {
	n = strings.ToLower(n)
	for _, m := range musts {
		if !strings.Contains(n, m) {
			return false
		}
	}
	return true
}

// projectWorklogsQuery applies the same server-side query syntax as the filter
// bar in GitHub Projects. It returns only the fields Status and Report need.
const projectWorklogsQuery = `
query($login:String!,$number:Int!,$filter:String!,$after:String){
 owner:OWNER(login:$login){
  projectV2(number:$number){
   items(first:100,after:$after,query:$filter){
    nodes{id
     content{
      __typename
      ... on Issue { title url body parent { title url } assignees(first:10){ nodes{ login } } }
      ... on PullRequest { title url body }
      ... on DraftIssue { title body }
     }
     fieldValues(first:50){ nodes{
      __typename
      ... on ProjectV2ItemFieldTextValue         { text   field{ ... on ProjectV2FieldCommon { name } } }
      ... on ProjectV2ItemFieldNumberValue       { number field{ ... on ProjectV2FieldCommon { name } } }
      ... on ProjectV2ItemFieldDateValue         { date   field{ ... on ProjectV2FieldCommon { name } } }
      ... on ProjectV2ItemFieldSingleSelectValue { name   field{ ... on ProjectV2FieldCommon { name } } }
     } }
    }
    pageInfo{ hasNextPage endCursor }
   }
  }
 }
}`

type ProjectItemContent struct {
	Body   string `json:"body"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Parent *struct {
		Title string `json:"title"`
		URL   string `json:"url"`
	} `json:"parent"`
	Assignees struct {
		Nodes []struct {
			Login string `json:"login"`
		} `json:"nodes"`
	} `json:"assignees"`
}

type projectWorklogsResponse struct {
	Data struct {
		Owner *struct {
			Project *struct {
				Items struct {
					Nodes []struct {
						ID          string              `json:"id"`
						Content     *ProjectItemContent `json:"content"`
						FieldValues struct {
							Nodes []PvFieldValue `json:"nodes"`
						} `json:"fieldValues"`
					} `json:"nodes"`
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
				} `json:"items"`
			} `json:"projectV2"`
		} `json:"owner"`
	} `json:"data"`
}

func MonthBounds(month string) (string, string, error) {
	start, err := time.Parse("2006-01", month)
	if err != nil {
		return "", "", GhErr("Invalid month %q.", month)
	}
	end := start.AddDate(0, 1, -1)
	return start.Format("2006-01-02"), end.Format("2006-01-02"), nil
}

// supportCarryDays is how far back the report reads for weekend support work
// that has not yet been paid into a set.
//
// A set is seven issues run over consecutive days, so a set caught by the
// cut-off began at most six days before it. One week reaches all of it.
//
// A longer run-up is not a safer one, which is the trap here. The carry is read
// as a remainder — issues seen, modulo seven — and that is only right if the
// window opens after a completed set. Widen it and it eventually opens in the
// middle of an earlier set instead, counting a few issues that were already
// paid: measured over this account, three months of run-up reported a carry of
// zero where the true figure was four, because the window opened two days
// before an older set finished. It also took twenty seconds against four.
const supportCarryDays = 7

// ReportFetchBounds is the range the Report tab actually asks GitHub for: the
// payroll period, plus the week of run-up above. The report itself only ever
// shows the period — drawReport splits the two apart again.
func ReportFetchBounds(month string) (string, string, error) {
	from, to, err := ReportBounds(month)
	if err != nil {
		return "", "", err
	}
	start, err := time.Parse("2006-01-02", from)
	if err != nil {
		return "", "", err
	}
	return start.AddDate(0, 0, -supportCarryDays).Format("2006-01-02"), to, nil
}

// ReportBounds returns the payroll period ending in month: the 21st of the
// previous month through the 20th of the selected month.
func ReportBounds(month string) (string, string, error) {
	endMonth, err := time.Parse("2006-01", month)
	if err != nil {
		return "", "", GhErr("Invalid report month %q.", month)
	}
	start := endMonth.AddDate(0, -1, 20)
	end := endMonth.AddDate(0, 0, 19)
	return start.Format("2006-01-02"), end.Format("2006-01-02"), nil
}

func WorklogProjectFilter(owner, fromDate, toDate string) string {
	return fmt.Sprintf(`"worklog-owner-(blg-xxxx)":%s "worklog-(date)":>=%s "worklog-(date)":<=%s`,
		owner, fromDate, toDate)
}

func WorklogFromNode(content *ProjectItemContent, values []PvFieldValue) (WorklogItem, bool) {
	it := WorklogItem{}
	if content != nil {
		it.Body = content.Body
		it.Title, it.URL = content.Title, content.URL
		if content.Parent != nil {
			it.ParentTitle, it.ParentURL = content.Parent.Title, content.Parent.URL
		}
		for _, a := range content.Assignees.Nodes {
			it.Assignees = append(it.Assignees, a.Login)
		}
	}
	// Read deprecated values first, then let populated current fields win,
	// independent of the order returned by GitHub.
	ordered := make([]PvFieldValue, 0, len(values))
	for _, deprecated := range []bool{true, false} {
		for _, fv := range values {
			if deprecatedWorklogField(fv.Field.Name) == deprecated {
				ordered = append(ordered, fv)
			}
		}
	}
	for _, fv := range ordered {
		switch {
		case nameHas(fv.Field.Name, "worklog", "owner") && strings.TrimSpace(fv.Text) != "":
			it.Owner = fv.Text
		case nameHas(fv.Field.Name, "worklog", "date") && fv.Date != "":
			it.Date = fv.Date
		case nameHas(fv.Field.Name, "worklog", "min"):
			if fv.Number != nil {
				it.Minutes = int(*fv.Number)
			}
		case nameHas(fv.Field.Name, "worklog", "remark") && strings.TrimSpace(fv.Text) != "":
			it.Remarks = fv.Text
		// Status is the board's own column, not a Worklog field, so it is
		// matched on its own name rather than through the worklog prefix.
		case nameHas(fv.Field.Name, "status"):
			it.Status = fv.Name
		}
	}
	return it, it.Date != ""
}

// FetchProjectWorklogs reads a date range of an owner's worklogs directly from
// the configured project. GitHub applies the owner/date filters before sending
// results, avoiding both a full-board scan and one request per issue.
func FetchProjectWorklogs(cfg Config, ownerFilter, fromDate, toDate string, progress ...func(FetchProgress)) ([]WorklogItem, error) {
	owner := strings.TrimSpace(ownerFilter)
	if owner == "" {
		u, err := GhCurrentUser()
		if err != nil {
			return nil, err
		}
		owner = u
	}
	from, err := time.Parse("2006-01-02", fromDate)
	if err != nil {
		return nil, GhErr("Invalid start date %q.", fromDate)
	}
	to, err := time.Parse("2006-01-02", toDate)
	if err != nil || to.Before(from) {
		return nil, GhErr("Invalid end date %q.", toDate)
	}
	// Worklogs before the SOP are read off the board by their Worklog Date and
	// Owner fields; from SOPStart the issue's Logged for date (or Malaysia
	// creation day when absent) is used, whatever the board fields say.
	var items []WorklogItem
	if fromDate < SOPStart {
		urls := ProjectURLs(cfg)
		if len(urls) == 0 {
			return nil, GhErr("Set the Worklog project URL in Settings to load Status and Report from GitHub.")
		}
		legacyTo := min(toDate, AddDays(SOPStart, -1))
		filter := WorklogProjectFilter(owner, fromDate, legacyTo)
		board, err := FetchProjectBoards(urls, owner, filter, fetchOneProject, progress...)
		if err != nil {
			return nil, err
		}
		items = board
	}
	if toDate >= SOPStart {
		sop, err := FetchSOPWorklogs(owner, max(fromDate, SOPStart), toDate)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, it := range items {
			seen[it.URL] = true
		}
		for _, it := range sop {
			if !seen[it.URL] {
				items = append(items, it)
			}
		}
	}
	return items, nil
}

// Independent boards can load together. Keep a small concurrency limit and
// merge in configuration order so duplicate issues retain the same precedence.
// Any failed board still fails the whole result: partial totals could underpay.
func FetchProjectBoards(urls []string, owner, filter string,
	fetch func(string, string, string) ([]WorklogItem, error), progress ...func(FetchProgress)) ([]WorklogItem, error) {
	counter := fetchCounter{stage: "boards", changed: progress}
	counter.start(len(urls))
	type result struct {
		items []WorklogItem
		err   error
	}
	results := make([]result, len(urls))
	var wg sync.WaitGroup
	// Boards are independent GraphQL calls, so widen the concurrency: three at a
	// time serialised most fetches behind the slowest board. Eight keeps the gh
	// process from spawning a wave of workers on tokens that dislike it, while
	// still letting a report with two or three boards run all of them at once.
	limit := make(chan struct{}, 8)
	for i, url := range urls {
		wg.Add(1)
		go func(i int, url string) {
			defer wg.Done()
			defer counter.finish()
			limit <- struct{}{}
			defer func() { <-limit }()
			results[i].items, results[i].err = fetch(url, owner, filter)
		}(i, url)
	}
	wg.Wait()
	var items []WorklogItem
	seen := map[string]bool{}
	for _, result := range results {
		if result.err != nil {
			return nil, result.err
		}
		for _, it := range result.items {
			// A worklog issue can sit on two boards at once; counting it twice
			// would inflate the day.
			if it.URL != "" && seen[it.URL] {
				continue
			}
			seen[it.URL] = true
			items = append(items, it)
		}
	}
	return items, nil
}

// ProjectURLs is every board to read, the main one first. Duplicates are
// dropped so listing the same project twice does not double a day's minutes.
func ProjectURLs(cfg Config) []string {
	var out []string
	seen := map[string]bool{}
	for _, u := range append([]string{cfg.ProjectURL}, cfg.ExtraProjectURLs...) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

// ProjectForIssue picks the configured board owned by the issue's organisation.
// The first matching URL is the primary board when more than one is configured.
func ProjectForIssue(cfg Config, owner string) (projectRef, error) {
	for _, url := range ProjectURLs(cfg) {
		ref, err := ParseProjectRef(url)
		if err != nil {
			return projectRef{}, err
		}
		if strings.EqualFold(ref.Login, owner) {
			return ref, nil
		}
	}
	return projectRef{}, GhErr("No project board is configured for %s. Add one in Settings, under Project board URLs.", owner)
}

// fetchOneProject reads every page of one board's worklogs for an owner.
func fetchOneProject(projectURL, owner, filter string) ([]WorklogItem, error) {
	ref, err := ParseProjectRef(projectURL)
	if err != nil {
		return nil, err
	}
	rootField := map[string]string{"orgs": "organization", "users": "user"}[ref.OwnerKind]
	fields, err := fetchWorklogFields(ref, rootField)
	if err != nil {
		return nil, err
	}
	filter = worklogFilterForFields(filter, fields, false)
	query := strings.Replace(projectWorklogsQuery, "OWNER", rootField, 1)

	var items []WorklogItem
	after := ""
	for {
		args := []string{
			"api", "graphql", "-f", "query=" + query,
			"-f", "login=" + ref.Login,
			"-F", fmt.Sprintf("number=%d", ref.Number),
			"-f", "filter=" + filter,
		}
		if after != "" {
			args = append(args, "-f", "after="+after)
		}
		out, err := Gh(args)
		if err != nil {
			return nil, err
		}
		var resp projectWorklogsResponse
		if err := json.Unmarshal([]byte(out), &resp); err != nil {
			return nil, GhErr("Could not decode project worklogs: %v", err)
		}
		if resp.Data.Owner == nil || resp.Data.Owner.Project == nil {
			return nil, GhErr("Could not find project %d for %s.", ref.Number, ref.Login)
		}
		page := resp.Data.Owner.Project.Items
		for _, node := range page.Nodes {
			it, ok := WorklogFromNode(node.Content, node.FieldValues.Nodes)
			it.ID = node.ID
			if !ok || !strings.EqualFold(strings.TrimSpace(it.Owner), owner) {
				continue
			}
			items = append(items, it)
		}
		if !page.PageInfo.HasNextPage || page.PageInfo.EndCursor == "" {
			break
		}
		after = page.PageInfo.EndCursor
	}
	return items, nil
}

// searchCommits finds an author's commits across a whole org in one indexed
// query — far faster than listing every repo and scanning each.
func searchCommits(org, author, sinceDate, untilDate string) ([]Commit, string) {
	q := fmt.Sprintf("org:%s author:%s author-date:%s..%s", org, author, sinceDate, untilDate)
	out, err := Gh([]string{
		"api", "-X", "GET", "search/commits", "--paginate",
		"-f", "q=" + q, "-f", "per_page=100",
		"--jq", `.items[] | {sha: .sha[0:7], date: .commit.author.date, message: .commit.message, repo: .repository.full_name}`,
	})
	if err != nil {
		return nil, fmt.Sprintf("%s: %s", org, err.Error())
	}
	var got []Commit
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var c struct {
			Sha     string `json:"sha"`
			Date    string `json:"date"`
			Message string `json:"message"`
			Repo    string `json:"repo"`
		}
		if json.Unmarshal([]byte(line), &c) != nil {
			continue
		}
		first := c.Message
		if i := strings.IndexByte(c.Message, 10); i >= 0 {
			first = c.Message[:i]
		}
		issue, guessed := ParseCommitIssue(c.Message, c.Repo)
		got = append(got, Commit{
			Sha: c.Sha, Repo: c.Repo, Date: CommitWorkDate(c.Date), Time: c.Date,
			Message: first, Full: c.Message, Issue: issue, IssueGuessed: guessed,
		})
	}
	return got, ""
}

// PushRef is one branch an author pushed to, discovered from their event feed.
type PushRef struct{ Repo, Ref string }

// authorEvents is one pass over the event feed: the branches the author was
// seen pushing to, and every repo they touched by any means at all.
type authorEvents struct {
	Refs  []PushRef
	Repos []string
}

// userEvents reads the author's event feed and reports both the branches they
// pushed to and the repos they were active in.
//
// Both commit sources are blind to unmerged work: search/commits only indexes
// default branches, and repos/*/commits defaults to one. A branch-per-issue
// workflow therefore goes unreported until merge, so the event feed is used to
// decide which branches are worth listing. It keeps roughly 90 days and 300
// events, which comfortably covers any sane lookback window.
//
// The feed is best-effort, though: GitHub drops PushEvents often enough that a
// commit pushed hours ago can be missing from it while the commit itself is
// plainly on the branch. So the repos are carried out too — FetchPending walks
// their branch tips directly, which does not depend on an event arriving.
//
// Even the repo list is not trustworthy on its own: when the dropped PushEvent
// is the only thing that would have named a repo, the feed never mentions it
// and the walk skips it. reposPushedSince covers that, and this stays as a
// union partner for anything outside the configured orgs.
//
// The event window is padded because a commit is often pushed some time after
// it was authored; commits themselves are still filtered by author date later.
func userEvents(author string, since, until time.Time) (authorEvents, string) {
	out, err := Gh([]string{
		"api", "users/" + author + "/events", "-X", "GET", "--paginate",
		"-f", "per_page=100",
		"--jq", `.[] | {at: .created_at, type: .type, repo: .repo.name, ref: .payload.ref, refType: .payload.ref_type}`,
	})
	if err != nil {
		return authorEvents{}, fmt.Sprintf("events for %s: %s", author, err.Error())
	}
	return ParseAuthorEvents(out, since.AddDate(0, 0, -2), until.AddDate(0, 0, 2)), ""
}

// ParseAuthorEvents turns the streamed event lines into refs and repos. A
// CreateEvent counts as a ref too: pushing a brand new branch reports the
// branch under that type, and the PushEvent that should follow it is exactly
// the one the feed is prone to losing.
func ParseAuthorEvents(out string, lo, hi time.Time) authorEvents {
	var got authorEvents
	seenRef := map[PushRef]bool{}
	seenRepo := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var e struct {
			At      string `json:"at"`
			Type    string `json:"type"`
			Repo    string `json:"repo"`
			Ref     string `json:"ref"`
			RefType string `json:"refType"`
		}
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		at, err := time.Parse(time.RFC3339, e.At)
		if err != nil || at.Before(lo) || at.After(hi) || e.Repo == "" {
			continue
		}
		if !seenRepo[e.Repo] {
			seenRepo[e.Repo] = true
			got.Repos = append(got.Repos, e.Repo)
		}
		if e.Type != "PushEvent" && !(e.Type == "CreateEvent" && e.RefType == "branch") {
			continue
		}
		ref := strings.TrimPrefix(e.Ref, "refs/heads/")
		if ref == "" {
			continue
		}
		p := PushRef{Repo: e.Repo, Ref: ref}
		if seenRef[p] {
			continue
		}
		seenRef[p] = true
		got.Refs = append(got.Refs, p)
	}
	return got
}

// Branch activity is expensive across a whole organisation. Reuse only a
// successful scan of the same window and user while pushed_at is unchanged.
// Expire even unchanged listings in case GitHub reported activity late.
type branchActivity struct {
	author                  string
	cutoff, pushed, fetched time.Time
	branches                []string
}

func (s *Store) activeBranches(repo, author string, cutoff, pushed time.Time) ([]string, string) {
	if pushed.IsZero() {
		return repoBranchesSince(repo, author, cutoff)
	}
	if value, ok := s.activity.Load(repo); ok {
		last := value.(branchActivity)
		if last.author == author && last.cutoff.Equal(cutoff) && last.pushed.Equal(pushed) && time.Since(last.fetched) < time.Hour {
			return last.branches, ""
		}
	}
	names, err := repoBranchesSince(repo, author, cutoff)
	if err == "" {
		s.activity.Store(repo, branchActivity{author, cutoff, pushed, time.Now(), names})
	}
	return names, err
}

// repoBranchesSince lists the branches of a repo the author moved since the
// given moment. This is the backstop for a lost PushEvent: the repo's own
// activity log is kept per repository and filtered by actor server-side, so it
// still names the push the global feed dropped.
//
// The alternative — listing every branch and reading its tip date over GraphQL
// — costs a page per hundred branches, which on a repo with thousands of stale
// branches took a minute on its own.
func repoBranchesSince(repo, author string, since time.Time) ([]string, string) {
	out, err := Gh([]string{
		"api", "repos/" + repo + "/activity", "-X", "GET",
		"-f", "per_page=100", "-f", "actor=" + author,
		"--jq", `.[] | {ref: .ref, at: .timestamp, kind: .activity_type}`,
	})
	if err != nil {
		return nil, fmt.Sprintf("activity for %s: %s", repo, err.Error())
	}
	return ParseActivityRefs(out, since), ""
}

// ParseActivityRefs keeps the branches touched on or after since, newest first
// and each named once. A branch created today and pushed to an hour later is
// one branch worth listing, however it got there.
//
// The log runs newest first, so a branch whose latest entry is its deletion is
// gone: asking for its commits is a 404 and an error in front of the user. The
// work on it reached the default branch when the pull request merged, which the
// commit search already covers.
func ParseActivityRefs(out string, since time.Time) []string {
	var names []string
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var a struct {
			Ref  string `json:"ref"`
			At   string `json:"at"`
			Kind string `json:"kind"`
		}
		if json.Unmarshal([]byte(line), &a) != nil {
			continue
		}
		at, err := time.Parse(time.RFC3339, a.At)
		if err != nil || at.Before(since) {
			continue
		}
		ref := strings.TrimPrefix(a.Ref, "refs/heads/")
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		if a.Kind == "branch_deletion" {
			continue
		}
		names = append(names, ref)
	}
	return names
}

// reposPushedSince names the owner's repositories whose last push is at or
// after cutoff — the only ones that can be holding unlogged work.
//
// This is what makes the branch sweep independent of the event feed. The feed
// drops PushEvents, and when the dropped push is a repo's only appearance in
// the window, nothing else ever names it: the repo is skipped, its branch is
// never listed, and the commit stays invisible for as long as the feed stays
// wrong. Asking the organisation directly does not have that failure mode.
//
// Cost is one request, not one per repo. The listing is sorted newest-push
// first, so the walk stops at the first repo older than the cutoff — a few
// dozen active repos out of hundreds, on the first page.
func reposPushedSince(owner string, cutoff time.Time, pushed map[string]time.Time) ([]string, string) {
	// An entry in the config may be an organisation or a personal account, and
	// they are different endpoints. Try the org first; most are.
	var lastErr string
	for _, path := range []string{"orgs/" + owner + "/repos", "users/" + owner + "/repos"} {
		names, err := listReposPushedSince(path, cutoff, pushed)
		if err == "" {
			return names, ""
		}
		lastErr = err
	}
	return nil, fmt.Sprintf("repos for %s: %s", owner, lastErr)
}

// pageCap bounds the walk at ten pages. A thousand repositories pushed inside a
// lookback window is not a real account, so hitting this means the sort or the
// cutoff is wrong, and paging forever would hang the fetch rather than show it.
const pageCap = 10

func listReposPushedSince(path string, cutoff time.Time, pushed map[string]time.Time) ([]string, string) {
	var names []string
	for page := 1; page <= pageCap; page++ {
		out, err := Gh([]string{
			"api", path, "-X", "GET",
			"-f", "sort=pushed", "-f", "direction=desc", "-f", "type=all",
			"-f", "per_page=100", "-f", fmt.Sprintf("page=%d", page),
			"--jq", `.[] | {name: .full_name, at: .pushed_at}`,
		})
		if err != nil {
			return nil, err.Error()
		}
		got, more := parseReposPushedSince(out, cutoff, pushed)
		names = append(names, got...)
		if !more {
			break
		}
	}
	return names, ""
}

// ParseReposPushedSince reads one page of the listing. It returns the repos
// pushed at or after cutoff, and whether the next page is still worth asking
// for: the page is sorted newest push first, so the first repo older than the
// cutoff ends the walk, and so does a page that was not full.
//
// A repo with no push date at all — one that was created and never used —
// neither counts nor stops the walk. GitHub sorts those to one end, and taking
// a missing date as "older than the cutoff" would end the walk on the first of
// them and lose every active repo behind it.
func ParseReposPushedSince(out string, cutoff time.Time) ([]string, bool) {
	return parseReposPushedSince(out, cutoff, nil)
}

func parseReposPushedSince(out string, cutoff time.Time, pushed map[string]time.Time) ([]string, bool) {
	var names []string
	seen := 0
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var r struct {
			Name string `json:"name"`
			At   string `json:"at"`
		}
		if json.Unmarshal([]byte(line), &r) != nil {
			continue
		}
		seen++
		at, err := time.Parse(time.RFC3339, r.At)
		if err != nil {
			continue
		}
		if at.Before(cutoff) {
			return names, false
		}
		if r.Name != "" {
			names = append(names, r.Name)
			if pushed != nil {
				pushed[r.Name] = at
			}
		}
	}
	return names, seen >= 100
}

// MatchesConfig reports whether a repo falls under a configured entry, which is
// either a bare owner ("exampleorg") or an explicit "owner/repo".
func MatchesConfig(repo string, entries []string) bool {
	owner := repo
	if i := strings.IndexByte(repo, '/'); i >= 0 {
		owner = repo[:i]
	}
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if strings.EqualFold(e, repo) || strings.EqualFold(e, owner) {
			return true
		}
	}
	return false
}

// GhCurrentUser returns the login of the account gh is authenticated as.
func GhCurrentUser() (string, error) {
	out, err := Gh([]string{"api", "user", "--jq", ".login"})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// ListOrgRepos returns every "owner/repo" in an organisation the user can see,
// most recently pushed first.
//
// The order matters to the repo picker, which puts this list in a dropdown: the
// repo you want is nearly always one you have touched lately, and it should not
// be four hundred names down a list ordered by a letter. The scan that also
// calls this does not care, so one order serves both.
func ListOrgRepos(org string) ([]string, error) {
	out, err := Gh([]string{
		"api", "orgs/" + org + "/repos", "--paginate",
		"-X", "GET", "-f", "per_page=100", "-f", "type=all",
		"-f", "sort=pushed", "-f", "direction=desc",
		"--jq", ".[].full_name",
	})
	if err != nil {
		// Fall back to a user account if it isn't an org.
		out2, err2 := Gh([]string{
			"api", "users/" + org + "/repos", "--paginate",
			"-X", "GET", "-f", "per_page=100",
			"-f", "sort=pushed", "-f", "direction=desc", "--jq", ".[].full_name",
		})
		if err2 != nil {
			return nil, GhErr("could not list repos for '%s': %s", org, err.Error())
		}
		out = out2
	}
	var repos []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if s := strings.TrimSpace(line); s != "" {
			repos = append(repos, s)
		}
	}
	return repos, nil
}

// expandRepos turns bare org names into their repo list, keeping explicit
// owner/repo entries as-is. Duplicates are removed.
func expandRepos(entries []string) ([]string, []string) {
	var out, errs []string
	seen := map[string]bool{}
	add := func(r string) {
		if r != "" && !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if strings.Contains(e, "/") {
			add(e) // explicit owner/repo
			continue
		}
		repos, err := ListOrgRepos(e)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		for _, r := range repos {
			add(r)
		}
	}
	return out, errs
}

// FetchPending returns unlogged commits in the lookback window, grouped.
func (s *Store) FetchPending(cfg Config, progress ...func(FetchProgress)) (PendingResult, error) {
	days := cfg.LookbackDays
	if days < 1 {
		days = 7
	}
	// Work in local days. Stamping a local date with "Z" shifted the window by
	// the UTC offset, so commits near midnight fell outside it.
	now := time.Now().In(MalaysiaTime)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).
		AddDate(0, 0, -(days - 1))
	endExclusive := start.AddDate(0, 0, days)

	sinceDate := start.Format("2006-01-02")
	untilDate := endExclusive.AddDate(0, 0, -1).Format("2006-01-02")
	commits, errs, err := s.gatherAuthorCommits(cfg, start, endExclusive, progress...)
	if err != nil {
		return PendingResult{}, err
	}

	// Entries whose commits were rebased since follow them. If that cannot be
	// saved, the list still leaves the copies out and the next fetch retries.
	moves := s.rebasedCommits(commits, start, len(errs) == 0)
	_ = s.followRebases(moves)

	// Housekeeping only: a failure here must not cost the list. A file that cannot
	// be read is reported by the reads just below.
	_, _ = s.PruneIgnored(cfg.CleanupDays, days, now.Format("2006-01-02"))
	_, _ = s.PruneCommitRefs(cfg.CleanupDays, days, now.Format("2006-01-02"))
	groups, err := s.unloggedCommitGroups(commits, moves)
	if err != nil {
		return PendingResult{}, err
	}
	live := 0
	for _, g := range groups {
		if !g.Ignored {
			live++
		}
	}
	return PendingResult{
		Groups: groups, Errors: errs, Count: live,
		Range: []string{sinceDate, untilDate}, Local: localKeys(commits), Times: commitTimes(commits),
	}, nil
}

// UnloggedCommitsOn counts pending commits for one worklog day without cleanup
// or any other changes to the local worklog files.
func (s *Store) UnloggedCommitsOn(cfg Config, date string) (int, error) {
	return s.unloggedCommitsIn(cfg, date, date)
}

// unloggedCommitsIn counts the pending commits authored from one worklog day
// to another, both included, changing nothing.
func (s *Store) unloggedCommitsIn(cfg Config, from, to string) (int, error) {
	start, err := time.ParseInLocation(time.DateOnly, from, MalaysiaTime)
	if err != nil {
		return 0, err
	}
	end, err := time.ParseInLocation(time.DateOnly, to, MalaysiaTime)
	if err != nil {
		return 0, err
	}
	commits, scanErrors, err := s.gatherAuthorCommits(cfg, start, end.AddDate(0, 0, 1))
	if err != nil {
		return 0, err
	}
	groups, err := s.unloggedCommitGroups(commits, s.rebasedCommits(commits, start, len(scanErrors) == 0))
	if err != nil {
		return 0, err
	}
	count := 0
	for _, group := range groups {
		if group.Date >= from && group.Date <= to && !group.Ignored {
			count += len(group.Commits)
		}
	}
	if count == 0 && len(scanErrors) > 0 {
		return 0, errors.New("the commit scan was incomplete")
	}
	return count, nil
}

// PendingWork is what is still to do by a worklog day: the day itself short
// of Target, saved entries dated up to it that are not pushed yet, and
// unlogged commits over the look-back days up to it. Entries saved for later
// days are work done in advance, not owed yet.
type PendingWork struct {
	// Minutes is everything saved on the day, pushed or not. Short is the day
	// below Target: a weekday always, a weekend day only once something is
	// logged on it, since an empty one is a day off.
	Minutes int
	Short   bool
	// Drafts are the day's own entries not pushed yet, and DraftMinutes
	// their time: the part of Minutes not on the board.
	Drafts, DraftMinutes int
	Entries, Commits     int
	// EntryMinutes is the time in Entries, the saved entries dated up to the
	// day that are not pushed yet.
	EntryMinutes int `json:"entry_minutes,omitempty"`
	// Unexported is the week holding the day not exported on Log List when
	// its export is due. PendingOn leaves it to the caller, which knows when.
	Unexported bool `json:"unexported,omitempty"`
}

// PendingOn counts the PendingWork for day without cleanup or any other change
// to the local files, reading the commits from GitHub only when commits is
// set. The day and its entries are counted even when the commits cannot be
// read, so a failed scan still reports them with its error.
func (s *Store) PendingOn(cfg Config, day string, commits bool) (PendingWork, error) {
	var p PendingWork
	rows, err := s.ReadRows()
	if err != nil {
		return p, err
	}
	for _, r := range rows {
		waiting := strings.TrimSpace(r["pushed_at"]) == "" && !RowIsLegacy(r)
		if r["date"] == day {
			p.Minutes += r.Minutes()
			if waiting {
				p.Drafts++
				p.DraftMinutes += r.Minutes()
			}
		}
		if waiting && r["date"] != "" && r["date"] <= day {
			p.Entries++
			p.EntryMinutes += r.Minutes()
		}
	}
	p.Short = p.Minutes < Target && (!IsWeekend(day) || p.Minutes > 0)
	if !commits {
		return p, nil
	}
	end, err := time.ParseInLocation(time.DateOnly, day, MalaysiaTime)
	if err != nil {
		return p, err
	}
	days := cfg.LookbackDays
	if days < 1 {
		days = 7 // FetchPending's default
	}
	p.Commits, err = s.unloggedCommitsIn(cfg, end.AddDate(0, 0, -(days-1)).Format(time.DateOnly), day)
	return p, err
}

// unloggedCommitGroups is the pending list for commits. moves is the saved
// commits a rebase replaced (rebasedCommits), whose copies are not new work.
func (s *Store) unloggedCommitGroups(commits []Commit, moves []commitMove) ([]Group, error) {
	done, err := s.LoggedShas()
	if err != nil {
		return nil, err
	}
	skip, err := s.IgnoredShas()
	if err != nil {
		return nil, err
	}
	settleRebases(commits, moves, done, skip)
	return GroupPending(commits, done, skip), nil
}

// FetchWeekCommits returns every commit the author authored in the given
// inclusive date window [from, to]. Deduped by sha, merges dropped, sorted
// newest-first. Unlike FetchPending it keeps commits that are already logged —
// the Commit List tab shows what shipped, regardless of whether an entry was
// written for it.
func (s *Store) FetchWeekCommits(cfg Config, from, to string, progress ...func(FetchProgress)) ([]Commit, []string, error) {
	start, err := time.ParseInLocation("2006-01-02", from, MalaysiaTime)
	if err != nil {
		return nil, nil, err
	}
	end, err := time.ParseInLocation("2006-01-02", to, MalaysiaTime)
	if err != nil {
		return nil, nil, err
	}
	endExclusive := end.AddDate(0, 0, 1)
	commits, errs, err := s.gatherAuthorCommits(cfg, start, endExclusive, progress...)
	if err != nil {
		return nil, errs, err
	}
	seen := map[string]bool{}
	out := make([]Commit, 0, len(commits))
	for _, c := range commits {
		if seen[c.Sha] || IsMergeCommit(c) {
			continue
		}
		seen[c.Sha] = true
		// The window is padded a day when discovery reaches out to GitHub, so
		// clip to the requested range.
		if c.Date < from || c.Date > to {
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Date != b.Date {
			return a.Date > b.Date
		}
		if a.Issue != b.Issue {
			return a.Issue > b.Issue
		}
		return a.Sha < b.Sha
	})
	return out, errs, nil
}

// gatherAuthorCommits does the branch-and-search discovery shared by
// FetchPending (which then done-filters) and FetchWeekCommits (which does not).
// Returns raw commits with duplicates and merges left in — callers pick which
// filters apply.
func (s *Store) gatherAuthorCommits(cfg Config, start, endExclusive time.Time, progress ...func(FetchProgress)) ([]Commit, []string, error) {
	since := start.UTC().Format(time.RFC3339)
	until := endExclusive.Add(-time.Second).UTC().Format(time.RFC3339)

	var (
		commits []Commit
		errs    []string
		mu      sync.Mutex
		wg      sync.WaitGroup
	)
	// Author defaults to whoever gh is logged in as.
	author := strings.TrimSpace(cfg.GithubAuthor)
	if author == "" {
		if u, err := GhCurrentUser(); err == nil {
			author = u
		} else {
			return nil, nil, err
		}
	}

	// The clones are read alongside GitHub: it is all local, and done long
	// before the requests are.
	var local []Commit
	localDone := make(chan struct{})
	go func() {
		defer close(localDone)
		clones := cloneList(cfg.RepoFolders)
		s.clones.Store(&clones)
		local = localCommitsIn(clones, cfg, since, until)
	}()

	sem := make(chan struct{}, 8)
	collect := func(got []Commit, e string) {
		mu.Lock()
		commits = append(commits, got...)
		if e != "" {
			errs = append(errs, e)
		}
		mu.Unlock()
	}

	// Phase 1 — discovery. Pre-count the fixed set of listings: one event feed
	// plus one repos-pushed-since call per bare-org config entry. That total is
	// known before any request goes out, so the phase renders a percentage from
	// the first finish onward instead of the old infinite bar.
	bareOrgs := 0
	for _, entry := range cfg.Repos {
		entry = strings.TrimSpace(entry)
		if entry != "" && !strings.Contains(entry, "/") {
			bareOrgs++
		}
	}
	// The requests overlap, but the progress bar reports one stage at a
	// time. Each stage starts when its full task count is known.
	listings := fetchCounter{stage: "Discovering repositories and branches", changed: progress, end: 30}
	activity := fetchCounter{stage: "Checking repository activity", changed: progress, begin: 30, end: 70}
	scans := fetchCounter{stage: "Scanning commits", changed: progress, begin: 70, end: 90}
	issues := fetchCounter{stage: "Resolving linked issues", changed: progress, begin: 90, end: 100}
	listings.start(1 + bareOrgs)

	// Neither commit source below sees unmerged branches, so also walk every
	// branch the author worked on in the window and list it explicitly. Results
	// are unioned with the default-branch sweep and de-duplicated by sha.
	//
	// Which repos to walk comes from two places at once, because either alone
	// has a hole. The organisation listing is authoritative but only covers the
	// configured owners; the event feed reaches anything else the author touched
	// but silently loses pushes. Both are one request each, so both are asked.
	// The cutoff is padded a day: a commit authored just before midnight and
	// pushed a moment later still belongs to the window it was written in.
	cutoff := start.AddDate(0, 0, -1)
	// Consume each listing as soon as it lands. The paginated event feed
	// can take longer than listing both organisations and scanning their repos.
	type discovery struct {
		repos  []string
		pushed map[string]time.Time
		refs   []PushRef
		err    string
	}
	found := make(chan discovery, 1+bareOrgs)
	go func() {
		ev, err := userEvents(author, start, endExclusive)
		found <- discovery{repos: ev.Repos, refs: ev.Refs, err: err}
	}()
	for _, entry := range cfg.Repos {
		entry := strings.TrimSpace(entry)
		if entry == "" || strings.Contains(entry, "/") {
			continue
		}
		go func() {
			pushed := map[string]time.Time{}
			names, err := reposPushedSince(entry, cutoff, pushed)
			found <- discovery{repos: names, pushed: pushed, err: err}
		}()
	}

	// Start default branch scans alongside the listings.
	defaultScans := 0
	scan := func(entry string) {
		defer wg.Done()
		defer scans.finish()
		sem <- struct{}{}
		defer func() { <-sem }()
		if strings.Contains(entry, "/") {
			collect(repoCommits(entry, "", author, since, until))
		} else {
			collect(searchCommits(entry, author, since, until))
		}
	}
	for _, entry := range cfg.Repos {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		defaultScans++
		wg.Add(1)
		go scan(entry)
	}

	// Branch scans are started from the goroutines that discover them, so the
	// bookkeeping is shared and locked. wg.Wait below is only reached once the
	// discovery pass is done, so no scan can be added after the wait starts.
	var scanMu sync.Mutex
	scanned := map[PushRef]bool{}
	scanRef := func(p PushRef) {
		if !MatchesConfig(p.Repo, cfg.Repos) {
			return
		}
		scanMu.Lock()
		seen := scanned[p]
		scanned[p] = true
		scanMu.Unlock()
		if seen {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer scans.finish()
			sem <- struct{}{}
			defer func() { <-sem }()
			collect(repoCommits(p.Repo, p.Ref, author, since, until))
		}()
	}
	var branchWG sync.WaitGroup
	inSweep := map[string]bool{}
	for range 1 + bareOrgs {
		result := <-found
		listings.finish()
		if result.err != "" {
			collect(nil, result.err)
		}
		for _, p := range result.refs {
			scanRef(p)
		}
		for _, repo := range result.repos {
			if repo == "" || inSweep[repo] || !MatchesConfig(repo, cfg.Repos) {
				continue
			}
			inSweep[repo] = true
			pushed := result.pushed[repo]
			branchWG.Add(1)
			go func() {
				defer branchWG.Done()
				defer activity.finish()
				sem <- struct{}{}
				names, e := s.activeBranches(repo, author, cutoff, pushed)
				<-sem
				if e != "" {
					collect(nil, e)
				}
				for _, n := range names {
					scanRef(PushRef{Repo: repo, Ref: n})
				}
			}()
		}
	}
	activity.start(len(inSweep))
	branchWG.Wait()
	scans.start(defaultScans + len(scanned) + 1) // include the local clone scan
	wg.Wait()
	<-localDone
	commits = mergeLocal(commits, local)
	scans.finish()

	issues.start(1)
	// Worklog references first: a commit naming its Worklog names the issue it
	// was for through the Worklog's parent, and that beats a guess from the
	// branch.
	ResolveWorklogRefs(commits)
	ResolveCommitBranchIssues(commits)
	issues.finish()
	return commits, errs, nil
}

// GroupPending turns the fetched commits into one bubble each, dropping merges,
// duplicates and anything already logged.
//
// Commits on the same issue and day used to share a bubble. That produced a
// single block of ten bullets carrying one sha, with no way to tell which line
// came from which commit — so they are separate now.
func GroupPending(commits []Commit, done, ignored map[string]bool) []Group {
	var pending []Commit
	seenSha := map[string]bool{}
	for _, c := range commits {
		// A commit referencing its Worklog was logged when the Worklog was.
		if done[c.Sha] || seenSha[c.Sha] || c.Worklog != "" {
			continue
		}
		seenSha[c.Sha] = true
		if IsMergeCommit(c) {
			continue
		}
		pending = append(pending, c)
	}
	choreIgnored := func(c Commit) bool { return IsChoreCommit(c) && !ignored[KeptKey(c.Sha)] }
	// Newest date first, then issue descending, then sha so repeated fetches
	// present the same order.
	sort.Slice(pending, func(i, j int) bool {
		a, b := pending[i], pending[j]
		if a.Date != b.Date {
			return a.Date > b.Date
		}
		if a.Issue != b.Issue {
			return a.Issue > b.Issue
		}
		return a.Sha < b.Sha
	})
	groups := make([]Group, 0, len(pending))
	for _, c := range pending {
		cs := []Commit{c}
		groups = append(groups, Group{
			Date: c.Date, Issue: c.Issue, Commits: cs,
			Remarks: BuildRemarks(cs),
			// A chore commit starts out ignored until it is brought back.
			Ignored: ignored[c.Sha] || choreIgnored(c),
		})
	}
	return groups
}

// CommitSubject is the one line worth putting on a tile: the commit's first
// real body line, since the subject is often only the "Refs …" bookkeeping
// header that names the issue the tile already shows.
func CommitSubject(c Commit) string {
	if body := commitBody(c); len(body) > 0 {
		first, _, _ := strings.Cut(body[0], "\n")
		return first
	}
	if s := strings.TrimSpace(c.Message); s != "" {
		return s
	}
	return "Commit " + c.Sha
}

// refHeaderRe matches the bookkeeping line a commit starts with, e.g.
// "Refs exampleorg/sample-client-three/issues/483:". It names the issue the
// group is already filed under, so repeating it in the remarks says nothing.
// The reference itself must look like an issue so an ordinary subject that
// happens to begin with the word "refs" is not swallowed.
var refHeaderRe = regexp.MustCompile(`(?i)^refs?\s+([\w.-]+/[\w.-]+/issues/\d+|[\w.-]+/[\w.-]+#\d+|#?\d+)\s*:?\s*$`)

var tableDividerRe = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)

// commitBody returns one item per point. Keep Markdown tables as single
// multiline items so repeated rows survive and the divider stays under its header.
func commitBody(c Commit) []string {
	full := strings.TrimSpace(c.Full)
	if full == "" {
		full = strings.TrimSpace(c.Message)
	}
	var body []string
	lines := strings.Split(strings.ReplaceAll(full, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		ln := strings.TrimSpace(lines[i])
		if ln == "" || refHeaderRe.MatchString(ln) {
			continue
		}
		if i+1 < len(lines) && strings.Contains(ln, "|") &&
			strings.Contains(lines[i+1], "|") && tableDividerRe.MatchString(strings.TrimSpace(lines[i+1])) {
			start := i
			i++
			for i+1 < len(lines) && strings.Contains(lines[i+1], "|") {
				if _, bullet := bulletText(strings.TrimSpace(lines[i+1])); bullet {
					break
				}
				i++
			}
			body = append(body, strings.Join(lines[start:i+1], "\n"))
			continue
		}
		ln, _ = bulletText(ln)
		if ln != "" {
			body = append(body, ln)
		}
	}
	if len(body) == 0 {
		// Header-only message: fall back to the subject so the sha is still
		// traceable to something.
		if subject := strings.TrimSpace(c.Message); subject != "" {
			body = []string{subject}
		}
	}
	return body
}

func BuildRemarks(commits []Commit) string {
	seen := map[string]bool{}
	var lines []string
	previousTable := false
	for _, c := range commits {
		if IsMergeCommit(c) {
			continue
		}
		body := commitBody(c)
		if len(body) == 0 {
			body = []string{"Commit " + c.Sha}
		}
		for _, b := range body {
			key := strings.ToLower(b)
			if seen[key] {
				continue
			}
			seen[key] = true
			// No sha tag. Each bubble is one commit now, so the sha said nothing
			// the entry did not already say, and it cost characters against the
			// 1024 cap. The commit is still reachable: the sha rides on the
			// tile, links out from the editor's commit list, and is stored in
			// the row's refs column.
			table := strings.Contains(b, "\n")
			if len(lines) > 0 && (previousTable || table) {
				lines = append(lines, "")
			}
			if !table {
				b = "- " + b
			}
			lines = append(lines, b)
			previousTable = table
		}
	}
	// Deliberately uncapped. Dropping bullets here lost real work silently; the
	// editor shows a live character counter and requires the author to edit
	// over-limit remarks before saving.
	return strings.Join(lines, "\n")
}

// IsChoreCommit reports a commit whose subject (after any "Refs …:" line) is
// a conventional "chore": "chore: …", "chore(ng21): …". Such commits are
// upkeep, not work to log, so they start out ignored.
func IsChoreCommit(c Commit) bool {
	msg := c.Full
	if strings.TrimSpace(msg) == "" {
		msg = c.Message
	}
	for _, line := range strings.Split(msg, "\n") {
		line = strings.TrimSpace(refsPrefixRe.ReplaceAllString(strings.TrimSpace(line), ""))
		if line == "" {
			continue
		}
		return choreSubjectRe.MatchString(line)
	}
	return false
}

var (
	choreSubjectRe = regexp.MustCompile(`(?i)^chore(\(|!|:|\s|$)`)
	// refsPrefixRe is a leading "Refs owner/repo/issues/N, …:" with the
	// subject on the same line or none.
	refsPrefixRe = regexp.MustCompile(`(?i)^refs?\s+(?:[\w.-]+/[\w.-]+/issues/\d+|[\w.-]+/[\w.-]+#\d+|#?\d+)(?:\s*,\s*(?:[\w.-]+/[\w.-]+/issues/\d+|[\w.-]+/[\w.-]+#\d+|#?\d+))*\s*:?`)
)

// KeptKey is how a chore commit brought back from the ignored list is
// remembered in ignored.json: its sha behind a "!", which never matches a sha,
// so older versions read the file as before.
func KeptKey(sha string) string { return "!" + sha }

func IsMergeCommit(c Commit) bool {
	msg := strings.TrimSpace(c.Full)
	if msg == "" {
		msg = strings.TrimSpace(c.Message)
	}
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	msg = strings.ToLower(strings.TrimSpace(msg))
	return strings.HasPrefix(msg, "merge pull request ") ||
		strings.HasPrefix(msg, "merge branch ") ||
		strings.HasPrefix(msg, "merge remote-tracking branch ")
}

// SupportSetSize is how many qualifying issues make one complete weekend
// support set. Its payment rate comes from local settings.
const SupportSetSize = 7

// weekendSupportIssueDates takes the first work date of each qualifying issue.
func weekendSupportIssueDates(items []WorklogItem) map[string]string {
	dates := map[string]string{}
	for _, it := range items {
		title, key := it.Title, it.URL
		if !strings.Contains(strings.ToLower(title), "weekend support") &&
			strings.Contains(strings.ToLower(it.ParentTitle), "weekend support") {
			title, key = it.ParentTitle, it.ParentURL
		}
		if !strings.Contains(strings.ToLower(title), "weekend support") {
			continue
		}
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(title))
		}
		if first, seen := dates[key]; !seen || it.Date < first {
			dates[key] = it.Date
		}
	}
	return dates
}

type WeekendSupportPayment struct {
	CarriedIn, Issues, Sets int
	Bonus                   float64
	HasUnpricedSet          bool
}

// WeekendSupportForPeriod pays each set at the rate on its seventh issue.
func WeekendSupportForPeriod(cfg Config, runUp, items []WorklogItem) WeekendSupportPayment {
	prior := weekendSupportIssueDates(runUp)
	payment := WeekendSupportPayment{CarriedIn: len(prior) % SupportSetSize}
	olderIssues := 0
	for key, date := range weekendSupportIssueDates(items) {
		if _, alreadyCounted := prior[key]; alreadyCounted {
			continue
		}
		payment.Issues++
		if date < supportChangeDate {
			olderIssues++
		}
	}
	olderSets, olderBonus := WeekendSupportBonus(payment.CarriedIn, olderIssues, cfg.SupportSetPay)
	carry := (payment.CarriedIn + olderIssues) % SupportSetSize
	newerSets, newerBonus := WeekendSupportBonus(carry, payment.Issues-olderIssues, cfg.SupportSetPayFromNov30)
	payment.Sets = olderSets + newerSets
	payment.Bonus = olderBonus + newerBonus
	payment.HasUnpricedSet = (olderSets > 0 && olderBonus == 0) || (newerSets > 0 && newerBonus == 0)
	return payment
}

func (cfg Config) SupportSetPayOn(date string) float64 {
	if date < supportChangeDate {
		return cfg.SupportSetPay
	}
	return cfg.SupportSetPayFromNov30
}

// WeekendSupportBonus works out what a period owes for weekend support, given
// the issues counted inside it and the ones carried in from before it.
//
// A set is seven issues and the seven do not care where the payroll period
// ends. Four can fall before the cut-off and three after, so counting each
// period on its own reaches seven in neither and the set is paid in neither —
// the work simply disappears at the boundary. So the leftover crosses it: what
// the previous period could not make a set out of is counted first here.
//
// carriedIn is a remainder, always under a full set, so a period never pays for
// work an earlier report already paid for.
func WeekendSupportBonus(carriedIn, qualifying int, setPay float64) (sets int, bonus float64) {
	sets = (carriedIn + qualifying) / SupportSetSize
	return sets, float64(sets) * setPay
}

// ---- project discovery + writing ----

// subIssues is read so a push can resume: if creating the sub-issue succeeded
// last time but a later step failed, the retry reuses it instead of leaving a
// second orphan behind. Requires the sub_issues feature header.
const issueQuery = `
query($owner:String!,$repo:String!,$num:Int!){
 repository(owner:$owner,name:$repo){
  issue(number:$num){ id number title url body
   subIssues(first:100){ nodes{ id number title url state body } }
   projectItems(first:20){ nodes{ id
     project{ id number title
       fields(first:60){ nodes{
         ... on ProjectV2FieldCommon { id name dataType }
         ... on ProjectV2SingleSelectField { options { id name } }
         ` + issueFieldMetadata + ` } } } } } } } }
`

func SplitIssue(ref string) (owner, repo string, num int, err error) {
	m := issRe.FindStringSubmatch(strings.TrimSpace(ref))
	if m == nil {
		return "", "", 0, GhErr("Issue ref '%s' should look like owner/repo#123.", ref)
	}
	fmt.Sscanf(m[3], "%d", &num)
	return m[1], m[2], num, nil
}

type FieldOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type field struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	DataType     string        `json:"dataType"`
	Options      []FieldOption `json:"options"` // single-select only
	IsIssueField bool          `json:"isIssueField"`
	IssueField   *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"issueField"`
}

// option finds a choice on a single-select field by name.
func (f *field) option(name string) string {
	for _, o := range f.Options {
		if strings.EqualFold(strings.TrimSpace(o.Name), name) {
			return o.ID
		}
	}
	return ""
}

// exactField matches a field by its full name, unlike findField's substring
// search — "Status" must not collide with another field that merely contains it.
func exactField(fields []field, name string) *field {
	for i := range fields {
		if strings.EqualFold(strings.TrimSpace(fields[i].Name), name) {
			return &fields[i]
		}
	}
	return nil
}

type project struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	Fields struct {
		Nodes []field `json:"nodes"`
	} `json:"fields"`
}

type projectItem struct {
	ID      string  `json:"id"`
	Project project `json:"project"`
}

type SubIssue struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	State  string `json:"state"`
	Body   string `json:"body"`
}

type IssueNode struct {
	ID        string `json:"id"`
	Number    int    `json:"number"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	Body      string `json:"body"`
	SubIssues struct {
		Nodes []SubIssue `json:"nodes"`
	} `json:"subIssues"`
	ProjectItems struct {
		Nodes []projectItem `json:"nodes"`
	} `json:"projectItems"`
}

// findSubIssue returns the sub-issue with exactly this title, if one is already
// there.
//
// Closed ones count. Setting Status to Done can close the issue through a board
// workflow, so "already pushed" and "closed" routinely mean the same thing —
// skipping closed matches would make every re-push create a duplicate. An open
// match still wins when both exist.
// worklogTitle names the sub-issue for one entry. The first worklog of a day is
// "<base>"; a second entry under the same title on the same day is "<base>
// Part 2", then Part 3, and so on. base is normally "Worklog: <date>", but a
// code-review entry passes "Code Review: <date>" so the board reads it as such
// instead of as another Worklog stub.
//
// Two sub-issues may share a title as far as GitHub is concerned, but not as far
// as anyone reading the list is concerned: a day with three identical rows says
// nothing about which is which, and the board shows the title beside the
// minutes. The number is taken from the highest part already filed rather than
// from a count, so a deleted Part 2 does not hand its name to the next entry.
func WorklogTitle(node IssueNode, base string) string {
	highest := 0
	for i := range node.SubIssues.Nodes {
		if n := WorklogPartOf(node.SubIssues.Nodes[i].Title, base); n > highest {
			highest = n
		}
	}
	if highest == 0 {
		return base
	}
	return fmt.Sprintf("%s Part %d", base, highest+1)
}

// WorklogPartOf reads which part of a day's worklog a title names: 1 for the
// unnumbered first one, N for "… Part N", and 0 for a title that is not this
// day's worklog at all.
func WorklogPartOf(title, base string) int {
	title = strings.TrimSpace(title)
	if strings.EqualFold(title, base) {
		return 1
	}
	rest, ok := cutPrefixFold(title, base+" Part ")
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(rest))
	if err != nil || n < 1 {
		return 0
	}
	return n
}

// cutPrefixFold is strings.CutPrefix ignoring case. Both sides are ASCII here,
// so comparing byte-for-byte over the prefix length is safe.
func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return "", false
	}
	return s[len(prefix):], true
}

// FindSubIssueByURL picks out the sub-issue an earlier attempt on one entry
// created, by the URL that attempt recorded on the row.
//
// The URL, not the title: every worklog for a given day is titled
// "Worklog: <date>", so a title match cannot tell one entry's sub-issue from
// another's, and picking the wrong one means writing this entry's minutes over
// that one's. Only the row that created a sub-issue knows which is its own.
//
// State is not consulted. A worklog sub-issue is closed as soon as the board
// moves it to Done, so by the time anything is retried the entry's own
// sub-issue is usually closed — skipping closed ones would create a second.
func FindSubIssueByURL(node IssueNode, url string) *SubIssue {
	url = strings.TrimSpace(url)
	if url == "" {
		return nil
	}
	for i := range node.SubIssues.Nodes {
		if s := &node.SubIssues.Nodes[i]; strings.EqualFold(strings.TrimSpace(s.URL), url) {
			return s
		}
	}
	return nil
}

func GetIssueContext(ref string) (owner, repo string, num int, node IssueNode, err error) {
	owner, repo, num, err = SplitIssue(ref)
	if err != nil {
		return
	}
	out, e := Gh([]string{
		"api", "graphql", "-f", "query=" + issueQuery,
		"-F", "owner=" + owner, "-F", "repo=" + repo, "-F", fmt.Sprintf("num=%d", num),
	}, "GraphQL-Features: sub_issues")
	if e != nil {
		err = e
		return
	}
	var resp struct {
		Data struct {
			Repository struct {
				Issue *IssueNode `json:"issue"`
			} `json:"repository"`
		} `json:"data"`
	}
	if e := json.Unmarshal([]byte(out), &resp); e != nil {
		err = GhErr("could not parse issue response: %v", e)
		return
	}
	if resp.Data.Repository.Issue == nil {
		err = GhErr("Issue %s not found.", ref)
		return
	}
	node = *resp.Data.Repository.Issue
	return
}

// pickProject chooses the item whose project actually has Worklog fields.
func pickProject(items []projectItem) *projectItem {
	var best *projectItem
	for i := range items {
		for _, f := range items[i].Project.Fields.Nodes {
			if nameHas(f.Name, "worklog") {
				return &items[i]
			}
		}
		if best == nil {
			best = &items[i]
		}
	}
	return best
}

func findField(fields []field, musts ...string) *field {
	var fallback *field
	for i := range fields {
		// Issue fields may be displayed as project columns, but their values
		// belong to the issue and cannot use project item-edit.
		if fields[i].IsIssueField {
			continue
		}
		n := strings.ToLower(fields[i].Name)
		ok := true
		for _, m := range musts {
			if !strings.Contains(n, m) {
				ok = false
				break
			}
		}
		if ok {
			if deprecatedWorklogField(fields[i].Name) {
				if fallback == nil {
					fallback = &fields[i]
				}
				continue
			}
			return &fields[i]
		}
	}
	return fallback
}

// A Worklog column taken off the board (current and ZZZ (DEPRECATED) both)
// is not a failure: the push writes the rest and says the column is gone.
func setFields(projectID, itemID string, fields []field, wdate, owner string, mins int, remarks string) (done, missing, gone []string) {
	remarks = CapRemarks(remarks)
	// Worklog Date and Worklog Owner are still filled under the SOP, for now,
	// beside the Worklog's own creation date and assignee.
	type plan struct {
		f     *field
		name  string
		flag  string
		value string
	}
	plans := []plan{
		{findField(fields, "worklog", "date"), "Worklog (Date)", "--date", wdate},
		{findField(fields, "worklog", "owner"), "Worklog Owner", "--text", owner},
		{findField(fields, "worklog", "min"), "Worklog (mins)", "--number", fmt.Sprintf("%d", mins)},
		{findField(fields, "worklog", "remark"), "Worklog (Remarks)", "--text", remarks},
	}
	for _, p := range plans {
		if p.value == "" {
			continue
		}
		if p.f == nil {
			gone = append(gone, "Project field "+p.name+" no longer exists on the board, so it was skipped.")
			continue
		}
		_, err := Gh([]string{
			"project", "item-edit", "--project-id", projectID, "--id", itemID,
			"--field-id", p.f.ID, p.flag, p.value,
		})
		if err != nil {
			missing = append(missing, fmt.Sprintf("%s: %s", p.f.Name, err.Error()))
		} else {
			done = append(done, p.f.Name)
		}
	}
	return
}

var (
	issueTypeMu    sync.Mutex
	issueTypeCache = map[string]string{}
)

// issueTypeID resolves an organisation issue type by name.
//
// gh 2.93 has no --type flag on `issue create`, so the type has to be applied
// afterwards over GraphQL. Results are cached; the list rarely changes.
func issueTypeID(org, name string) (string, error) {
	key := strings.ToLower(org + "/" + name)
	issueTypeMu.Lock()
	id, cached := issueTypeCache[key]
	issueTypeMu.Unlock()
	if cached {
		return id, nil
	}
	out, err := Gh([]string{
		"api", "graphql", "-f",
		"query=query($org:String!){organization(login:$org){issueTypes(first:50){nodes{id name}}}}",
		"-F", "org=" + org,
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Data struct {
			Organization struct {
				IssueTypes struct {
					Nodes []struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					} `json:"nodes"`
				} `json:"issueTypes"`
			} `json:"organization"`
		} `json:"data"`
	}
	if e := json.Unmarshal([]byte(out), &resp); e != nil {
		return "", GhErr("could not read issue types for %s: %v", org, e)
	}
	found := ""
	issueTypeMu.Lock()
	for _, t := range resp.Data.Organization.IssueTypes.Nodes {
		issueTypeCache[strings.ToLower(org+"/"+t.Name)] = t.ID
		if strings.EqualFold(t.Name, name) {
			found = t.ID
		}
	}
	issueTypeMu.Unlock()
	if found == "" {
		return "", fmt.Errorf("%w: %s has no %q issue type", ErrNoIssueType, org, name)
	}
	return found, nil
}

// ErrNoIssueType distinguishes an undefined type from a failed lookup. A push
// that requires the Worklog type reports either failure instead of claiming
// that an untyped issue is complete.
var ErrNoIssueType = errors.New("issue type not defined")

// setIssueType applies an organisation issue type to an issue.
func setIssueType(issueID, typeID string) error {
	_, err := Gh([]string{
		"api", "graphql", "-f",
		"query=mutation($i:ID!,$t:ID!){updateIssueIssueType(input:{issueId:$i,issueTypeId:$t}){issue{number}}}",
		"-F", "i=" + issueID, "-F", "t=" + typeID,
	})
	return err
}

// SetStatusDone moves the board's Status column to Done. A worklog is written
// after the work is finished, so leaving it in the default column would keep
// reporting it as outstanding.
func SetStatusDone(projectID, itemID string, fields []field) (string, error) {
	f := exactField(fields, "Status")
	if f == nil {
		return "", GhErr("the project has no Status field, so it cannot be marked Done")
	}
	opt := f.option("Done")
	if opt == "" {
		return "", GhErr("the Status field has no \"Done\" option")
	}
	_, err := Gh([]string{
		"project", "item-edit", "--project-id", projectID, "--id", itemID,
		"--field-id", f.ID, "--single-select-option-id", opt,
	})
	if err != nil {
		return "", err
	}
	out, err := Gh([]string{
		"api", "graphql", "-f",
		"query=query($id:ID!,$name:String!){node(id:$id){... on ProjectV2Item{fieldValueByName(name:$name){... on ProjectV2ItemFieldSingleSelectValue{name}}}}}",
		"-F", "id=" + itemID, "-F", "name=Status",
	})
	if err != nil {
		return "", GhErr("Could not verify project Status: %v", err)
	}
	if err := VerifyProjectStatusDone(out); err != nil {
		return "", err
	}
	return f.Name, nil
}

func VerifyProjectStatusDone(raw string) error {
	var result struct {
		Data struct {
			Node struct {
				Value struct {
					Name string `json:"name"`
				} `json:"fieldValueByName"`
			} `json:"node"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return GhErr("Could not read project Status: %v", err)
	}
	if status := result.Data.Node.Value.Name; status != "Done" {
		return GhErr("Project Status is %q after setting Done. Retry the push.", status)
	}
	return nil
}

// pushToProject puts a sub-issue on the board and writes its Worklog fields.
// Both the create and the resume path go through here so a retry does exactly
// what the first attempt would have done.
//
// addProjectV2ItemById returns the existing item when the content is already on
// the board, so calling it again after a partial failure is safe.
func pushToProject(org, issueURL, contentID string, items []projectItem,
	wdate, owner string, mins int, remarks string, notes, problems []string,
	emit func(int, string), from, to int, minutesTo string) (PushResult, error) {

	chosen := pickProject(items)
	var fields []field
	if chosen != nil {
		fields = chosen.Project.Fields.Nodes
	}
	done, issueFailed := setWorklogIssueFields(org, contentID, fields, mins, minutesTo)
	problems = append(problems, issueFailed...)
	if chosen == nil {
		return PushResult{
			URL: issueURL, ItemID: "", Notes: notes, FieldsSet: done,
			Problems: append(problems, "Parent issue isn't in a project, so no project fields were set."),
		}, nil
	}
	proj := &chosen.Project
	// Split the [from, to] slice into three equal stretches: add / setFields /
	// setStatus. Anchoring the ticks to the slice this call was handed keeps the
	// bar moving forward whether the caller drops us in at 25 or at 70.
	span := to - from
	step := span / 3
	emit(from, "Adding to board")
	targetItem, err := addToProject(proj.ID, contentID)
	// Failing here after the sub-issue was created is exactly the case that
	// used to lose the URL and, on retry, spawn a duplicate sub-issue with the
	// next "Part N" title. The URL is folded into the result so applyPushResult
	// stores it on the row, and the retry resumes on that same sub-issue.
	if err != nil {
		return PushResult{
			URL: issueURL, ItemID: "", Notes: notes, FieldsSet: done,
			Problems: append(problems, "Could not add to project board: "+err.Error()),
		}, nil
	}

	emit(from+step, "Setting fields")
	projectDone, failed, gone := setFields(proj.ID, targetItem, proj.Fields.Nodes, wdate, owner, mins, remarks)
	notes = append(notes, gone...)
	done = append(done, projectDone...)
	problems = append(problems, failed...)

	// Status is set last: a failure here should not cost the field values.
	emit(from+2*step, "Setting status")
	if name, err := SetStatusDone(proj.ID, targetItem, proj.Fields.Nodes); err != nil {
		problems = append(problems, "Could not set Status to Done: "+err.Error())
	} else if name != "" {
		done = append(done, name+" = Done")
	}
	emit(to, "Done")
	return PushResult{
		URL: issueURL, ItemID: targetItem,
		FieldsSet: done, Notes: notes, Problems: problems,
	}, nil
}

// addToProject puts an issue in a project and returns its item there: the one
// it has already, when it is in it.
func addToProject(projectID, contentID string) (string, error) {
	out, err := Gh([]string{
		"api", "graphql", "-f",
		"query=mutation($p:ID!,$c:ID!){addProjectV2ItemById(input:{projectId:$p,contentId:$c}){item{id}}}",
		"-F", "p=" + projectID, "-F", "c=" + contentID,
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Data struct {
			Add struct{ Item struct{ ID string } } `json:"addProjectV2ItemById"`
		}
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		return "", GhErr("could not read the project item id: %v", err)
	}
	if resp.Data.Add.Item.ID == "" {
		return "", GhErr("GitHub did not return the project item.")
	}
	return resp.Data.Add.Item.ID, nil
}

// parentProjects are the projects of a Worklog's parent, whose Worklogs go on
// the same board. A parent in none is put in the project Settings names for its
// organisation, which gives it its starting Status, and note says so.
func parentProjects(cfg Config, org string, parent IssueNode) (projects []projectItem, note string, err error) {
	if len(parent.ProjectItems.Nodes) > 0 {
		return parent.ProjectItems.Nodes, "", nil
	}
	proj, err := settingsProject(cfg, org)
	if err != nil {
		return nil, "", err
	}
	projects = []projectItem{{Project: *proj}}
	if projects[0].ID, err = addToProject(proj.ID, parent.ID); err != nil {
		// The Worklog can still go on the board without it.
		return projects, fmt.Sprintf("The parent issue could not be added to %s: %v", proj.Title, err), nil
	}
	return projects, "The parent issue was in no project, so it was added to " + proj.Title + ".", nil
}

// PushResult is the outcome of writing a worklog to GitHub.
//
// Notes are informational ("reused an existing sub-issue"); Problems are things
// that did not get written. Only a push with no Problems counts as complete —
// marking a partial push as done is how entries ended up on the board with no
// field values and no way to notice.
type PushResult struct {
	URL       string   `json:"url"`
	ItemID    string   `json:"item_id"`
	FieldsSet []string `json:"fields_set"`
	Notes     []string `json:"notes"`
	Problems  []string `json:"problems"`
	// Parent is the issue (owner/repo#123) the Worklog was filed under.
	Parent string `json:"parent,omitempty"`
}

// Complete reports whether everything the push set out to write landed.
func (p PushResult) Complete() bool { return len(p.Problems) == 0 }

func viewID(url string) (string, error) {
	out, err := Gh([]string{"issue", "view", url, "--json", "id"})
	if err != nil {
		return "", err
	}
	var v struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return "", GhErr("could not read new issue id: %v", err)
	}
	return v.ID, nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// PushEntry writes a worklog to GitHub (subissue or issue mode).
//
// resume is the sub-issue URL this same entry already created, taken off the
// row's issue_url. Empty means there is nothing to pick back up and a new
// sub-issue is created — including when another entry has already filed one
// under the same title for the same day.
//
// subTitleBase overrides the sub-issue's base title. Empty falls back to the
// standard "Worklog: <date>"; code-review entries pass "Code Review: <date>"
// so the sub-issue is named for what it is on the board.
//
// issueBody is the sub-issue's description when it differs from the remarks.
// Empty means the remarks are the description too, whole; the board's Remarks
// field gets as many of their lines as fit RemarkCap.
//
// The variadic progress callbacks receive fetchProgress events at each named
// step, so a push spinner can render "Creating sub-issue — 40%" instead of
// a bare wheel. done is out of 100 in every emit — the caller need not scale.
// PushEntry is the push itself, held in a variable so tests can stand in for
// GitHub.
var PushEntry = pushEntry

func pushEntry(cfg Config, ref, wdate, owner string, mins int, remarks, issueBody, mode, resume, subTitleBase string, progress ...func(FetchProgress)) (PushResult, error) {
	emit := func(done int, stage string) {
		p := FetchProgress{Done: done, Total: 100, Stage: stage}
		for _, f := range progress {
			if f != nil {
				f(p)
			}
		}
	}
	if err := worklogPushDateError(wdate, resume); err != nil {
		return PushResult{}, err
	}
	emit(5, "Reading issue")
	o, r, _, issue, err := GetIssueContext(ref)
	if err != nil {
		return PushResult{}, err
	}
	emit(15, "Reading issue")
	var notes, problems []string
	var targetItem string
	var proj *project
	resultURL := issue.URL

	// The description takes the whole text: only the board's Remarks field
	// stops at RemarkCap (setFields).
	body := remarks
	if strings.TrimSpace(issueBody) != "" {
		body = issueBody
	}
	if len(body) > BodyCap {
		body = strings.ToValidUTF8(body[:BodyCap], "")
	}

	if mode == "subissue" {
		body = loggedForBody(body, wdate)
		var createdURL string
		// onBoard puts the Worklog on its parent's board and writes its fields.
		onBoard := func(url, id string, from int) (PushResult, error) {
			projects, note, err := parentProjects(cfg, o, issue)
			if err != nil {
				problems = append(problems, err.Error())
			} else if note != "" {
				notes = append(notes, note)
			}
			return pushToProject(o, url, id, projects, wdate, owner, mins, remarks, notes, problems, emit, from, 100, cfg.PushMinutesTo)
		}

		// Creating the sub-issue is the one step that cannot be undone, so a
		// retry must never repeat it. If a previous attempt on *this entry* got
		// that far, pick that sub-issue back up — resume is the URL the row
		// recorded when it did.
		//
		// It used to be found by title instead, which cannot tell a retry from a
		// second entry logged against the same issue on the same day: both want
		// "Worklog: 2026-08-30". The second push landed on the first one's board
		// item and overwrote its minutes and its remarks, so a 300 and a 240
		// showed up as a 240 and the 300's remarks were gone. Two entries are
		// two sub-issues now, and only the row that created one can claim it.
		// The Worklog an earlier attempt made: under the parent by its URL or
		// marker, or, when attaching it to the parent is what failed (or the
		// reply to creating it never came), found directly and attached now.
		// A lookup that fails stops the push: it cannot tell "no earlier
		// Worklog" from "could not see it", and guessing the first makes a
		// duplicate.
		lookupFailed := func(err error) (PushResult, error) {
			return PushResult{}, GhErr("Could not check GitHub for this entry's earlier Worklog, so nothing was created: %v. Push again.", err)
		}
		existing := FindSubIssueByURL(issue, resume)
		if existing == nil && strings.TrimSpace(resume) != "" {
			found, err := lookupIssue(resume)
			if err != nil {
				return lookupFailed(err)
			}
			existing, problems = adoptWorklog(issue, found, problems)
		}
		if existing == nil {
			existing = FindSubIssueByMarker(issue, issueBody)
		}
		if existing == nil {
			found, err := findIssueByMarker(o, r, issueBody, wdate)
			if err != nil {
				return lookupFailed(err)
			}
			existing, problems = adoptWorklog(issue, found, problems)
		}
		// A missing retry target can be recreated once its day has arrived.
		if existing == nil && SOPApplies(wdate) && wdate > WorkDate(time.Now()) {
			return PushResult{}, GhErr("This entry's earlier Worklog was not found under %s. A new one cannot be created before %s.", ref, wdate)
		}
		if existing != nil {
			updated := addMissingRemarkImages(existing.Body, body)
			if SOPApplies(wdate) {
				updated = loggedForBody(updated, wdate)
			}
			if updated != existing.Body {
				if _, e := Gh([]string{"issue", "edit", existing.URL, "--body", updated}); e != nil {
					problems = append(problems, "Could not update the Worklog description: "+e.Error())
				}
			}
			// A Worklog title set or edited since it was filed renames it.
			if want := strings.TrimSpace(subTitleBase); want != "" && existing.Title != "" &&
				WorklogPartOf(existing.Title, want) == 0 {
				if _, e := Gh([]string{"issue", "edit", existing.URL, "--title", want}); e != nil {
					problems = append(problems, "Could not rename the Worklog: "+e.Error())
				}
			}
			notes = append(notes, fmt.Sprintf(
				"Reused sub-issue #%d from an earlier attempt on this entry.", existing.Number))
			emit(25, "Reusing sub-issue")
			return onBoard(existing.URL, existing.ID, 25)
		}

		// Numbered only if the day already has one on this issue, so a normal
		// day's worklog keeps its plain title and a second entry is named for
		// what it is rather than turning up as a twin of the first.
		base := subTitleBase
		if strings.TrimSpace(base) == "" {
			base = "Worklog: " + wdate
		}
		title := WorklogTitle(issue, base)
		if part := WorklogPartOf(title, base); part > 1 {
			notes = append(notes, fmt.Sprintf(
				"This issue already had a %q sub-issue for %s, so this one was filed as part %d.",
				base, wdate, part))
		}

		emit(25, "Creating sub-issue")
		// The parent link and the issue type go through GraphQL rather than
		// `gh issue create` flags: gh 2.93 has neither --parent nor --type, so
		// passing them made every create fail into a fallback that silently
		// dropped the type. GraphQL works on any gh version.
		out, err := Gh([]string{
			"issue", "create", "--repo", o + "/" + r, "--title", title,
			"--body", body, "--assignee", "@me",
		})
		if err != nil {
			return PushResult{}, err
		}
		createdURL = lastLine(out)
		emit(40, "Reading new sub-issue")
		newID, e := viewID(createdURL)
		if e != nil {
			// The sub-issue exists whatever happened next, so its URL goes back
			// with the failure rather than being dropped on the floor. That is
			// what lets the retry above find it; returning a bare error here
			// left the row with nothing to resume from and the next attempt
			// created a second sub-issue for the same entry.
			return PushResult{URL: createdURL, Notes: notes, Problems: append(problems,
				"Created the sub-issue but could not read its id: "+e.Error())}, nil
		}
		emit(50, "Linking sub-issue")
		if _, e := Gh([]string{
			"api", "graphql", "-f",
			"query=mutation($p:ID!,$c:ID!){addSubIssue(input:{issueId:$p,subIssueId:$c}){issue{number}}}",
			"-F", "p=" + issue.ID, "-F", "c=" + newID,
		}, "GraphQL-Features: sub_issues"); e != nil {
			problems = append(problems, "Could not link as sub-issue: "+e.Error())
		}
		emit(60, "Setting Worklog issue fields")
		return onBoard(createdURL, newID, 70)
	} else {
		chosen := pickProject(issue.ProjectItems.Nodes)
		if chosen == nil {
			board, e := ProjectForIssue(cfg, o)
			if e != nil {
				return PushResult{}, e
			}
			emit(20, "Adding issue to board")
			if _, e := Gh([]string{"project", "item-add", strconv.Itoa(board.Number),
				"--owner", board.Login, "--url", issue.URL}); e != nil {
				return PushResult{}, GhErr("Could not add %s to project %d: %v", ref, board.Number, e)
			}
			_, _, _, issue, e = GetIssueContext(ref)
			if e != nil {
				return PushResult{}, e
			}
			chosen = pickProject(issue.ProjectItems.Nodes)
			if chosen == nil {
				return PushResult{}, GhErr("%s was added to project %d, but its board item was not returned. Retry the push.", ref, board.Number)
			}
		}
		proj = &chosen.Project
		targetItem = chosen.ID
	}

	// Standalone meetings/review batches and legacy direct rows carry the
	// Worklog type and reported minutes themselves, just like a new sub-issue.
	// Dedicated writers already send an annotated description. For a direct
	// target without that writer, prepend the date to its existing body.
	if date, _ := splitLoggedForHeader(issueBody); date != wdate {
		if updated := loggedForBody(addMissingRemarkImages(issue.Body, body), wdate); updated != issue.Body {
			if _, e := Gh([]string{"issue", "edit", issue.URL, "--body", updated}); e != nil {
				problems = append(problems, "Could not add the logged-for date: "+e.Error())
			}
		}
	}
	emit(30, "Setting fields")
	done, issueFailed := setWorklogIssueFields(o, issue.ID, proj.Fields.Nodes, mins, cfg.PushMinutesTo)
	problems = append(problems, issueFailed...)
	projectDone, failed, gone := setFields(proj.ID, targetItem, proj.Fields.Nodes, wdate, owner, mins, remarks)
	notes = append(notes, gone...)
	done = append(done, projectDone...)
	problems = append(problems, failed...)
	emit(80, "Setting status")
	if name, err := SetStatusDone(proj.ID, targetItem, proj.Fields.Nodes); err != nil {
		problems = append(problems, "Could not set Status to Done: "+err.Error())
	} else if name != "" {
		done = append(done, name+" = Done")
	}
	emit(100, "Done")
	return PushResult{
		URL: resultURL, ItemID: targetItem,
		FieldsSet: done, Notes: notes, Problems: problems,
	}, nil
}
