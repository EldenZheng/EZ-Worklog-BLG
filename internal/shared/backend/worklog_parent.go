package backend

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// A meeting or a bulk review creates its own Worklog issue. The SOP counts a
// Worklog only as a sub-issue of the issue worked on, so each is filed under a
// parent of its own, the way an Independent batch is: a Task for a review, the
// meeting itself for a meeting.

// issueTitleCap is the longest issue title GitHub accepts.
const issueTitleCap = 256

// worklogParentMu keeps the check for a parent and its creation together, so
// two entries on one daily issue cannot each create one.
var worklogParentMu sync.Mutex

// parentTaskTitle puts the Settings name before a parent Task's title.
func parentTaskTitle(cfg Config, title string) string {
	if name := DisplayName(cfg); name != "" {
		return name + ": " + title
	}
	return title
}

// WorklogParentTitle names the parent Task of a meeting or bulk review:
// "Alex: Meeting: 2026-12-16 - <title>" or "Alex: 2026-12-16 Code Reviews:
// <what>". It ends with what the work was: the meeting's title, or the bulk
// review's own parent title, or else the applets it reviewed.
func WorklogParentTitle(cfg Config, r Row) string {
	cfg.WorklogOwner = OrDefault(r["owner"], cfg.WorklogOwner)
	title := "Meeting: " + r["date"] + " - " + OrDefault(r["meeting_title"], r["description"])
	switch {
	case RowIsBulkCodeReview(r):
		title = r["date"] + " Code Reviews: " + OrDefault(r["parent_title"], reviewedApplets(r["issue_body"], r["remarks"]))
	case r["type"] == KindIndependent:
		return clipIssueTitle(IndependentParentTitle(cfg, r["date"], r["parent_title"]))
	}
	return clipIssueTitle(parentTaskTitle(cfg, title))
}

// clipIssueTitle puts a title on one line, no longer than GitHub accepts.
func clipIssueTitle(title string) string {
	runes := []rune(strings.Join(strings.Fields(title), " "))
	return strings.TrimSpace(string(runes[:min(len(runes), issueTitleCap)]))
}

// reviewedApplets lists what the PR lists cover by repository, without the
// parts every applet's repository name shares, and counts those left out.
func reviewedApplets(lists ...string) string {
	items, err := MergeCodeReviewItems(lists...)
	if err != nil {
		return ""
	}
	var names []string
	seen := map[string]bool{}
	for _, item := range items {
		m := githubPathRe.FindStringSubmatch(item.URL)
		if m == nil {
			continue
		}
		name := strings.TrimPrefix(m[2], "blg-")
		for _, prefix := range []string{"applet-", "wavelet-", "core-"} {
			name = strings.TrimPrefix(name, prefix)
		}
		name = strings.TrimSuffix(name, "-applet")
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	const room = 180
	for shown := len(names); shown > 0; shown-- {
		list := strings.Join(names[:shown], ", ")
		if left := len(names) - shown; left > 0 {
			list += fmt.Sprintf(" and %d more", left)
		}
		if len(list) <= room || shown == 1 {
			return list
		}
	}
	return ""
}

// worklogParentBody says what the Task is for and carries the entry's parent
// marker, which is how a retry finds it instead of creating another.
func worklogParentBody(r Row) string {
	text := "Meeting on " + r["date"] + ". The notes, recording and time are on the Worklog sub-issue."
	switch {
	case RowIsBulkCodeReview(r):
		text = "Code reviews done on " + r["date"] + ". The pull requests, review notes and time are on the Worklog sub-issue."
	case r["type"] == KindIndependent:
		text = "Work done on " + r["date"] + ". The details and time are on the Worklog sub-issue."
	}
	return text + "\n\n" + entryMarker("parent-"+r["id"])
}

// HasWorklogParent says r's Worklog is its own issue and has to go under a
// parent.
func HasWorklogParent(r Row) bool {
	return SOPApplies(r["date"]) && RowCreatesOwnIssue(r) && RowPushMode(r) == "issue"
}

// AddWorklogParent files the pushed r under its parent and adds what happened
// to res. A failure is a problem, so the entry stays retryable.
func AddWorklogParent(cfg Config, r Row, res PushResult) PushResult {
	parent, note, err := ensureWorklogParent(cfg, r)
	res.Parent = IssueURLRef(parent)
	if err != nil {
		res.Problems = append(res.Problems, "Could not file the Worklog under a parent: "+err.Error())
	} else if note != "" {
		res.Notes = append(res.Notes, note)
	}
	return res
}

// The Worklog's boards are read too: a meeting's parent joins it there.
const worklogParentQuery = `query($owner:String!,$repo:String!,$num:Int!){
 repository(owner:$owner,name:$repo){issue(number:$num){id parent{url title body}
  projectItems(first:20){nodes{id project{id number title
   fields(first:60){nodes{
    ... on ProjectV2FieldCommon{id name dataType}
    ... on ProjectV2SingleSelectField{options{id name}}}}}}}}}
}`

// ensureWorklogParent returns the link of the parent r's Worklog is under, and
// what was done to put it there, if anything.
func ensureWorklogParent(cfg Config, r Row) (parentURL, note string, err error) {
	if !HasWorklogParent(r) || r["id"] == "" {
		return "", "", nil
	}
	owner, repo, num, err := SplitIssue(r["issue"])
	if err != nil {
		return "", "", err
	}
	worklogParentMu.Lock()
	defer worklogParentMu.Unlock()

	out, err := Gh([]string{"api", "graphql", "-f", "query=" + worklogParentQuery,
		"-f", "owner=" + owner, "-f", "repo=" + repo, "-F", fmt.Sprintf("num=%d", num)}, "GraphQL-Features: sub_issues")
	if err != nil {
		return "", "", err
	}
	var resp struct {
		Data struct {
			Repository struct {
				Issue *struct {
					ID           string
					Parent       *struct{ URL, Title, Body string }
					ProjectItems struct{ Nodes []projectItem }
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		return "", "", GhErr("could not read %s: %v", r["issue"], err)
	}
	issue := resp.Data.Repository.Issue
	if issue == nil || issue.ID == "" {
		return "", "", GhErr("could not read %s", r["issue"])
	}
	attach := func(parentID string) error {
		_, err := Gh([]string{
			"api", "graphql", "-f",
			"query=mutation($p:ID!,$c:ID!){addSubIssue(input:{issueId:$p,subIssueId:$c,replaceParent:true}){issue{number}}}",
			"-F", "p=" + parentID, "-F", "c=" + issue.ID,
		}, "GraphQL-Features: sub_issues")
		return err
	}
	// One picked in the app wins, unless a push has already put the Worklog
	// there: where it is now was then chosen on GitHub.
	chosen, _ := IssueRefFromAny(r["parent_issue"])
	moved := issue.Parent != nil && (strings.EqualFold(chosen, r["parent_ref"]) || strings.EqualFold(chosen, IssueURLRef(issue.Parent.URL)))
	if chosen != "" && !moved {
		if strings.EqualFold(chosen, r["issue"]) {
			return "", "", GhErr("%s is the Worklog itself, so it cannot be its own parent", chosen)
		}
		url := issueURLOf(chosen)
		id, err := viewID(url)
		if err != nil {
			return "", "", err
		}
		if err := attach(id); err != nil {
			return "", "", err
		}
		return url, "Filed under " + url + ".", nil
	}
	marker, title := entryMarker("parent-"+r["id"]), WorklogParentTitle(cfg, r)
	if p := issue.Parent; p != nil {
		// A parent chosen on GitHub is left alone. This entry's own follows a
		// title the user has since typed, but not one worked out here.
		typed := OrDefault(r["meeting_title"], r["parent_title"])
		if strings.Contains(p.Body, marker) && typed != "" && p.Title != title {
			_, err = Gh([]string{"issue", "edit", p.URL, "--title", title})
		}
		return p.URL, "", err
	}

	// An earlier attempt may have created the Task and not attached it.
	parent, err := findIssueByMarker(owner, repo, marker, r["date"])
	if err != nil {
		return "", "", err
	}
	if parent == nil {
		url, ref, typeErr := createTypedIssue(owner+"/"+repo, title, worklogParentBody(r), worklogParentType(owner, r), worklogParentLabels(owner, repo, r)...)
		if ref == "" {
			return "", "", typeErr
		}
		if typeErr != nil {
			note = " " + typeErr.Error()
		}
		id, err := viewID(url)
		if err != nil {
			return "", "", err
		}
		parent = &SubIssue{ID: id, URL: url, State: "OPEN"}
	}
	if err := attach(parent.ID); err != nil {
		return "", "", err
	}
	note = "Filed under its parent " + parent.URL + "." + note
	// The meeting or review is over by the time it is logged, so its parent is
	// closed as the Worklog is. One left open is untidy, not a failed push.
	if !strings.EqualFold(parent.State, "closed") {
		if _, err := Gh([]string{"issue", "close", parent.URL, "--reason", "completed"}); err != nil {
			note += " It could not be closed: " + err.Error()
		}
	}
	if r["type"] == KindMeeting {
		note += putParentOnBoard(issue.ProjectItems.Nodes, parent.ID)
	}
	return parent.URL, note, nil
}

// A meeting's parent is the meeting as it would be filed by hand: typed
// Meeting / Training and labelled meeting, where the organisation and the
// repository have them, and on the Worklog's board.
const (
	meetingParentType  = "Meeting / Training"
	meetingParentLabel = "meeting"
)

// worklogParentType is the issue type a new parent gets: the meeting type for
// a meeting, where the organisation has it, and otherwise Task.
func worklogParentType(owner string, r Row) string {
	if r["type"] == KindMeeting {
		if _, err := issueTypeID(owner, meetingParentType); err == nil {
			return meetingParentType
		}
	}
	return "Task"
}

// worklogParentLabels are the labels a new parent gets, of those its
// repository has. A label GitHub does not know would stop the issue being
// created.
func worklogParentLabels(owner, repo string, r Row) []string {
	if r["type"] != KindMeeting {
		return nil
	}
	out, err := Gh([]string{"api", "graphql", "-f",
		"query=query($owner:String!,$repo:String!,$label:String!){repository(owner:$owner,name:$repo){label(name:$label){name}}}",
		"-f", "owner=" + owner, "-f", "repo=" + repo, "-f", "label=" + meetingParentLabel})
	if err != nil {
		return nil
	}
	var resp struct {
		Data struct {
			Repository struct{ Label *struct{ Name string } }
		}
	}
	if json.Unmarshal([]byte(out), &resp) != nil || resp.Data.Repository.Label == nil || resp.Data.Repository.Label.Name == "" {
		return nil
	}
	return []string{resp.Data.Repository.Label.Name}
}

// putParentOnBoard adds a parent to the board its Worklog is on, as Done, and
// says what could not be done. One left off the board is untidy, not a failed
// push.
func putParentOnBoard(boards []projectItem, parentID string) string {
	board := pickProject(boards)
	if board == nil {
		return ""
	}
	out, err := Gh([]string{"api", "graphql", "-f",
		"query=mutation($p:ID!,$c:ID!){addProjectV2ItemById(input:{projectId:$p,contentId:$c}){item{id}}}",
		"-F", "p=" + board.Project.ID, "-F", "c=" + parentID})
	if err != nil {
		return " It could not be added to " + board.Project.Title + ": " + err.Error()
	}
	var resp struct {
		Data struct {
			Add struct{ Item struct{ ID string } } `json:"addProjectV2ItemById"`
		}
	}
	if json.Unmarshal([]byte(out), &resp) != nil || resp.Data.Add.Item.ID == "" {
		return " It could not be added to " + board.Project.Title + "."
	}
	if _, err := SetStatusDone(board.Project.ID, resp.Data.Add.Item.ID, board.Project.Fields.Nodes); err != nil {
		return " It could not be marked Done on " + board.Project.Title + ": " + err.Error()
	}
	return ""
}
