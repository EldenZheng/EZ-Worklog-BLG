package backend

import (
	"encoding/json"
	"fmt"
	"strings"
)

// DailyReviewPush is a proposed update of the day's shared review issue. The
// saved row remains one batch; only the GitHub payload contains the day total.
type DailyReviewPush struct {
	URL  string
	Body string
	// Remarks is the compact PR list for the board; Count is how many PRs.
	Remarks         string
	Count           int
	Minutes         int
	ExistingMinutes int
	// OtherCount and OtherMinutes are the PRs GitHub already lists for the day
	// that this entry does not.
	OtherCount   int
	OtherMinutes int
	NeedsCombine bool
	row          Row
	before       dailyReviewState
}

type dailyReviewState struct {
	URL, Title, Body, ItemID string
	Worklog                  WorklogItem
}

const dailyReviewQuery = `query($owner:String!,$repo:String!,$num:Int!){
 repository(owner:$owner,name:$repo){issue(number:$num){url title body
  projectItems(first:20){nodes{id
   project{id number fields(first:60){nodes{
    ... on ProjectV2FieldCommon{id name dataType}
    ... on ProjectV2SingleSelectField{options{id name}}
    ` + issueFieldMetadata + `
   }}}
   fieldValues(first:50){nodes{
    ... on ProjectV2ItemFieldTextValue{text field{... on ProjectV2FieldCommon{name}}}
    ... on ProjectV2ItemFieldNumberValue{number field{... on ProjectV2FieldCommon{name}}}
    ... on ProjectV2ItemFieldDateValue{date field{... on ProjectV2FieldCommon{name}}}
   }}
  }}
 }}
}`

func readDailyReview(ref string) (dailyReviewState, error) {
	o, r, n, err := SplitIssue(ref)
	if err != nil {
		return dailyReviewState{}, err
	}
	out, err := Gh([]string{"api", "graphql", "-f", "query=" + dailyReviewQuery,
		"-f", "owner=" + o, "-f", "repo=" + r, "-F", fmt.Sprintf("num=%d", n)})
	if err != nil {
		return dailyReviewState{}, err
	}
	var response struct {
		Data struct {
			Repository struct {
				Issue *struct {
					URL, Title   string
					Body         string
					ProjectItems struct {
						Nodes []struct {
							projectItem
							FieldValues struct{ Nodes []PvFieldValue }
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &response); err != nil {
		return dailyReviewState{}, GhErr("Could not read existing code review: %v", err)
	}
	issue := response.Data.Repository.Issue
	if issue == nil {
		return dailyReviewState{}, GhErr("Could not read existing code review %s.", ref)
	}
	state := dailyReviewState{URL: issue.URL, Title: issue.Title, Body: issue.Body}
	var items []projectItem
	for _, item := range issue.ProjectItems.Nodes {
		items = append(items, item.projectItem)
	}
	if chosen := pickProject(items); chosen != nil {
		state.ItemID = chosen.ID
		for _, item := range issue.ProjectItems.Nodes {
			if item.ID == chosen.ID {
				state.Worklog, _ = WorklogFromNode(nil, item.FieldValues.Nodes)
				break
			}
		}
	}
	return state, nil
}

// MergeCodeReviewItems keeps each PR once, making a retry safe even if only
// the description was written before a failed board update. Conflicting time
// for the same PR needs an explicit edit, rather than guessing which to keep.
// Notes come from the last list that has any, so an edit to them wins.
func MergeCodeReviewItems(lists ...string) ([]CodeReviewItem, error) {
	var merged []CodeReviewItem
	seen := map[string]int{}
	for _, text := range lists {
		if strings.TrimSpace(text) == "" {
			continue
		}
		items, err := ParseCodeReviewItems(WorklogRemarks(text))
		if err != nil {
			return nil, GhErr("Cannot safely combine code reviews: %v. Check the existing description and worklog remarks first.", err)
		}
		for _, item := range items {
			key := strings.ToLower(item.URL)
			if at, exists := seen[key]; exists {
				if merged[at].Minutes != item.Minutes {
					return nil, GhErr("%s already has %d minutes, but this list says %d. Edit that PR's existing review time before pushing.", item.URL, merged[at].Minutes, item.Minutes)
				}
				if len(item.Notes) > 0 {
					merged[at].Notes = item.Notes
				}
				if len(item.Issues) > 0 {
					merged[at].Issues = item.Issues
				}
				continue
			}
			seen[key] = len(merged)
			merged = append(merged, item)
		}
	}
	return merged, nil
}

// PrepareDailyReviewPush reads GitHub, including reviews pushed by another
// session, before offering the user a combined total. No GitHub writes here.
func PrepareDailyReviewPush(row Row) (*DailyReviewPush, error) {
	state, err := readDailyReview(row["issue"])
	if err != nil {
		return nil, err
	}
	if state.Worklog.Date != "" && state.Worklog.Date != row["date"] {
		return nil, GhErr("This review is already filed on %s. Use that day's entry or choose another date.", state.Worklog.Date)
	}
	if state.Worklog.Owner != "" && !strings.EqualFold(strings.TrimSpace(state.Worklog.Owner), strings.TrimSpace(row["owner"])) {
		return nil, GhErr("This review belongs to %s. Its time was left unchanged.", state.Worklog.Owner)
	}
	existing, err := MergeCodeReviewItems(state.Body, state.Worklog.Remarks)
	if err != nil {
		return nil, err
	}
	if state.Worklog.Minutes > CodeReviewMinutes(existing) {
		return nil, GhErr("The board has %d review minutes, but its PR lists explain only %d. Check the existing issue before combining.", state.Worklog.Minutes, CodeReviewMinutes(existing))
	}
	items, err := MergeCodeReviewItems(state.Body, state.Worklog.Remarks, row["issue_body"], row["remarks"])
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, GhErr("There are no PR reviews to push.")
	}
	// A PR list past RemarkCap is not refused: the board's Remarks keep the
	// PRs that fit and the description lists every one (setFields).
	body := CodeReviewBody(items)
	if len(body) > BodyCap {
		return nil, GhErr("The combined PR notes are %d characters; the description allows %d. Nothing was overwritten.", len(body), BodyCap)
	}
	// Only PRs on GitHub that this entry does not list need the user's say.
	// A retry, or a push of the same list again, rewrites what is there.
	own, err := MergeCodeReviewItems(row["issue_body"], row["remarks"])
	if err != nil {
		return nil, err
	}
	mine := map[string]bool{}
	for _, item := range own {
		mine[strings.ToLower(item.URL)] = true
	}
	var others []CodeReviewItem
	for _, item := range existing {
		if !mine[strings.ToLower(item.URL)] {
			others = append(others, item)
		}
	}
	return &DailyReviewPush{URL: state.URL, Body: body, Remarks: CodeReviewList(items), Count: len(items),
		Minutes:         CodeReviewMinutes(items),
		ExistingMinutes: CodeReviewMinutes(existing),
		OtherCount:      len(others), OtherMinutes: CodeReviewMinutes(others),
		NeedsCombine: len(others) > 0,
		row:          row, before: state}, nil
}

// title is the day's title with what was reviewed after the date, so no two
// days read alike: the parent title typed on the sheet, or else what the issue
// already says, or else the applets reviewed. A list of applets the app wrote
// before is written again, as PRs may have joined it.
func (plan *DailyReviewPush) title(cfg Config) string {
	date := plan.row["date"]
	what := strings.TrimSpace(plan.row["parent_title"])
	if what == "" {
		_, what, _ = strings.Cut(plan.before.Title, ": "+date+bulkTitleSeparator)
		if what == "" || what == reviewedApplets(plan.before.Body) {
			what = reviewedApplets(plan.Body)
		}
	}
	title := BulkCodeReviewTitle(cfg, date, plan.Count)
	if what != "" {
		title += bulkTitleSeparator + what
	}
	return clipIssueTitle(title)
}

// PushDailyReview rechecks the approved snapshot before updating both copies
// of the PR list and the board total. It never adds minutes to a stored total.
func PushDailyReview(cfg Config, plan *DailyReviewPush, progress ...func(FetchProgress)) (PushResult, error) {
	current, err := readDailyReview(plan.row["issue"])
	if err != nil {
		return PushResult{}, err
	}
	if current.Body != plan.before.Body || current.ItemID != plan.before.ItemID ||
		current.Worklog.Date != plan.before.Worklog.Date || current.Worklog.Owner != plan.before.Worklog.Owner ||
		current.Worklog.Minutes != plan.before.Worklog.Minutes || current.Worklog.Remarks != plan.before.Worklog.Remarks {
		return PushResult{}, GhErr("The code review changed on GitHub while you were choosing. Push again to check the new combined total.")
	}
	r := plan.row
	// PushEntry refuses a future SOP Worklog. Check that before
	// the description is rewritten, or the issue is left half updated.
	if err := worklogPushDateError(r["date"], r["issue_url"]); err != nil {
		return PushResult{}, err
	}
	body := loggedForBody(plan.Body, r["date"])
	// The title carries the day's PR count, so it follows the combined list.
	if _, err := Gh([]string{"issue", "edit", plan.URL, "--body", body,
		"--title", plan.title(cfg)}); err != nil {
		return PushResult{}, err
	}
	return PushEntry(cfg, r["issue"], r["date"], r["owner"], plan.Minutes,
		plan.Remarks, body, "issue", r["issue_url"], "", progress...)
}
