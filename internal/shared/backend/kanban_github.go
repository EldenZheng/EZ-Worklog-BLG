package backend

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
)

var SprintBoardURLs = []string{
	"https://github.com/orgs/bigledger/projects/9",
	"https://github.com/orgs/BigLedger-Support/projects/1",
}

func SameSprintProject(a, b string) bool {
	x, e := ParseProjectRef(a)
	y, f := ParseProjectRef(b)
	return e == nil && f == nil && strings.EqualFold(x.Login, y.Login) && x.Number == y.Number && x.OwnerKind == y.OwnerKind
}

type SprintIteration struct {
	ID, Title, StartDate string
	Duration             int
}

func (s SprintIteration) Contains(date string) bool {
	start, err := time.Parse("2006-01-02", s.StartDate)
	return err == nil && date >= s.StartDate && date < start.AddDate(0, 0, s.Duration).Format("2006-01-02")
}

type SprintField struct {
	ID, Name      string
	Options       []FieldOption
	Configuration struct{ Iterations, CompletedIterations []SprintIteration }
}

type SprintItem struct {
	ID, Title, URL, Status, SprintID, Complexity string
	Effort                                       int
	Kind                                         string `json:",omitempty"`
	// The issue this one is a sub-issue of, when it has one.
	ParentTitle string `json:",omitempty"`
	ParentURL   string `json:",omitempty"`
	// Closed is a closed issue or a closed or merged pull request, whatever
	// its Status says.
	Closed bool `json:",omitempty"`
}

func (it SprintItem) Key(projectID string) string {
	if it.URL != "" {
		return it.URL
	}
	return projectID + "/" + it.ID
}

type SprintBoard struct {
	ID, Title, URL, Filter string
	Fields                 []SprintField
	Items                  []SprintItem
	// Loaded, when set, names the sprints whose items have been fetched, by
	// sprint ID ("" for the items in no sprint). Nil means every item is here.
	// Counts is how many items each sprint has on GitHub, so a sprint not
	// fetched yet can still say how many it holds.
	Loaded map[string]bool `json:"-"`
	Counts map[string]int  `json:"-"`
	// DoneCounts is how many of Counts are Done.
	DoneCounts map[string]int `json:"-"`
	// SearchCounts is Counts for the search SearchFor: how many items in each
	// sprint not fetched yet answer it. SearchDoneCounts is how many of those
	// are Done.
	SearchCounts     map[string]int `json:"-"`
	SearchDoneCounts map[string]int `json:"-"`
	SearchFor        string         `json:"-"`
}

// IsDoneStatus says a status is Done, whatever its case or spacing.
func IsDoneStatus(status string) bool {
	return strings.EqualFold(strings.TrimSpace(status), "Done")
}

func (b SprintBoard) Field(name string) SprintField {
	for _, f := range b.Fields {
		if strings.EqualFold(f.Name, name) {
			return f
		}
	}
	return SprintField{}
}

func (b SprintBoard) Iterations() []SprintIteration {
	f := b.Field("Sprint")
	return append(append([]SprintIteration{}, f.Configuration.CompletedIterations...), f.Configuration.Iterations...)
}

func (b SprintBoard) Current(date string) SprintIteration {
	for _, s := range b.Iterations() {
		if s.Contains(date) {
			return s
		}
	}
	return SprintIteration{}
}

// HiddenDone keeps Done work for the current sprint and the one that ended
// last, and is never asked for theirs. Older sprints, sprints not started,
// unscheduled items and unknown iterations keep theirs hidden.
func (b SprintBoard) HiddenDone(it SprintItem, date string) bool {
	if !IsDoneStatus(it.Status) {
		return false
	}
	if it.SprintID == "" {
		return true
	}
	for _, sprint := range b.Iterations() {
		if sprint.ID == it.SprintID {
			if _, err := time.Parse("2006-01-02", sprint.StartDate); err != nil || sprint.Duration <= 0 {
				return true
			}
			previous, _ := b.NeighbourSprints(date)
			return !sprint.Contains(date) && sprint.ID != previous.ID
		}
	}
	return true
}

// CurrentDoneFilter turns a source filter into one that finds the current
// sprint's Done items, so they show even when the source filter hides them
// (-status:Done, is:open). Status, state and sprint terms are replaced; the
// rest (assignee, repo, label…) still narrows the result.
func CurrentDoneFilter(filter string) string {
	return DoneFilter(filter) + " sprint:@current"
}

// DoneFilter retains ownership/repository/label constraints while allowing
// closed Done work from all started sprints, even with an is:open source filter.
func DoneFilter(filter string) string {
	var kept []string
	for _, term := range filterTerms(filter) {
		key := strings.ToLower(strings.TrimPrefix(term, "-"))
		if k, _, ok := strings.Cut(key, ":"); ok {
			switch k {
			case "status", "is", "sprint", "iteration":
				continue
			case "no", "has":
				if v := strings.Trim(key[len(k)+1:], `"`); v == "status" || v == "sprint" {
					continue
				}
			}
		}
		kept = append(kept, term)
	}
	return strings.TrimSpace(strings.Join(append(kept, "status:Done"), " "))
}

// filterTerms splits a project filter on spaces outside double quotes.
func filterTerms(filter string) []string {
	var terms []string
	var cur strings.Builder
	quoted := false
	for _, r := range filter {
		switch {
		case r == '"':
			quoted = !quoted
			cur.WriteRune(r)
		case r == ' ' && !quoted:
			if cur.Len() > 0 {
				terms = append(terms, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		terms = append(terms, cur.String())
	}
	return terms
}

// Personal open issues are an app-owned filter, independent of shared views.
const SprintProjectFilter = "assignee:@me is:open"

const SprintMetadataQuery = `query($login:String!,$number:Int!){
 owner:OWNER(login:$login){projectV2(number:$number){id title
 fields(first:100){nodes{
 ... on ProjectV2SingleSelectField{id name options{id name}}
 ... on ProjectV2IterationField{id name configuration{iterations{id title startDate duration} completedIterations{id title startDate duration}}}
 }}}}}`

const sprintItemsQuery = `query($id:ID!,$filter:String!,$after:String){node(id:$id){... on ProjectV2{
 items(first:100,after:$after,query:$filter){nodes{id
 content{__typename ... on Issue{title url state parent{title url}} ... on PullRequest{title url state} ... on DraftIssue{title}}
 fieldValues(first:100){nodes{
 ... on ProjectV2ItemFieldSingleSelectValue{name field{... on ProjectV2FieldCommon{name}}}
 ... on ProjectV2ItemFieldNumberValue{number field{... on ProjectV2FieldCommon{name}}}
 ... on ProjectV2ItemFieldIterationValue{iterationId field{... on ProjectV2FieldCommon{name}}}
 }}}
 pageInfo{hasNextPage endCursor}
 }}}}`

func FetchSprintBoard(rawURL string) (SprintBoard, error) {
	return FetchSprintBoardWithFilter(rawURL, SprintProjectFilter)
}

func FetchSprintBoardWithFilter(rawURL, filter string) (SprintBoard, error) {
	return FetchSprintBoardTracked(rawURL, filter, nil)
}

// SprintBoardSteps is how many requests a board starts out needing: its
// details and the first page of its items. More turn up as it is read.
const SprintBoardSteps = 2

// FetchSprintBoardTracked is FetchSprintBoardWithFilter reporting as it goes,
// so a progress bar can count requests: step says how many requests have just
// finished and how many more it has found it needs. step may be nil.
func FetchSprintBoardTracked(rawURL, filter string, step func(done, more int)) (SprintBoard, error) {
	if step == nil {
		step = func(int, int) {}
	}
	b, err := fetchSprintMeta(rawURL, filter, step)
	if err != nil {
		return b, err
	}
	today := WorkDate(time.Now())
	seen := map[string]bool{}
	keep := func(it SprintItem) {
		if !seen[it.ID] && !b.HiddenDone(it, today) {
			seen[it.ID] = true
			b.Items = append(b.Items, it)
		}
	}
	if err = fetchSprintItems(b.ID, b.Filter, keep, step); err != nil {
		return b, err
	}
	for _, sprint := range b.Iterations() {
		if b.HiddenDone(SprintItem{Status: "Done", SprintID: sprint.ID}, today) {
			continue
		}
		step(0, 1) // one additional pass for current and previous finished work
		if err = fetchSprintItems(b.ID, DoneFilter(b.Filter), keep, step); err != nil {
			return b, err
		}
		break
	}
	return b, nil
}

// fetchSprintMeta reads a board's details: its title, fields and sprints, but
// none of its items.
func fetchSprintMeta(rawURL, filter string, step func(done, more int)) (SprintBoard, error) {
	b := SprintBoard{URL: rawURL}
	ref, err := ParseProjectRef(rawURL)
	if err != nil {
		return b, err
	}
	out, err := Gh([]string{"api", "graphql", "-f", "query=" + strings.Replace(SprintMetadataQuery, "OWNER", map[string]string{"orgs": "organization", "users": "user"}[ref.OwnerKind], 1), "-f", "login=" + ref.Login, "-F", fmt.Sprintf("number=%d", ref.Number)})
	if err != nil {
		return b, err
	}
	var meta struct {
		Data struct {
			Owner struct {
				Project *struct {
					ID, Title string
					Fields    struct{ Nodes []SprintField }
				} `json:"projectV2"`
			}
		}
	}
	if err = json.Unmarshal([]byte(out), &meta); err != nil {
		return b, err
	}
	step(1, 0)
	p := meta.Data.Owner.Project
	if p == nil {
		return b, fmt.Errorf("project unavailable: %s", rawURL)
	}
	b.ID, b.Title, b.Filter, b.Fields = p.ID, p.Title, filter, p.Fields.Nodes
	return b, nil
}

// RefreshSprint fetches one iteration (or unscheduled items for an empty key)
// and retains other cached iterations.
func RefreshSprint(b SprintBoard, key string, step func(int, int)) (SprintBoard, error) {
	sprint := b.SprintByKey(key)
	if key != "" && sprint.ID == "" {
		return b, fmt.Errorf("sprint is no longer available")
	}
	if step == nil {
		step = func(int, int) {}
	}
	fresh, err := fetchSprintScope(b, key, sprint, step)
	if err != nil {
		return b, err
	}
	return mergeSprint(b, sprint.ID, fresh), nil
}

// sprintScope is the board's filter narrowed to one sprint (or to the items in
// none, for an empty key), and the scope term it ends with.
func sprintScope(b SprintBoard, key string, sprint SprintIteration) (filter, scope string) {
	var terms []string
	for _, term := range filterTerms(b.Filter) {
		field, value, _ := strings.Cut(strings.ToLower(strings.TrimPrefix(term, "-")), ":")
		if field == "sprint" || field == "iteration" || ((field == "no" || field == "has") && strings.Trim(value, `"`) == "sprint") {
			continue
		}
		terms = append(terms, term)
	}
	scope = "no:sprint"
	if key != "" {
		scope = "sprint:" + strconv.Quote(sprint.Title)
	}
	return strings.TrimSpace(strings.Join(terms, " ") + " " + scope), scope
}

// fetchSprintScope fetches one sprint's items: those the filter finds, and,
// once the sprint has started, its Done ones too.
func fetchSprintScope(b SprintBoard, key string, sprint SprintIteration, step func(int, int)) ([]SprintItem, error) {
	filter, scope := sprintScope(b, key, sprint)
	today := WorkDate(time.Now())
	// What the filter finds and, once the sprint has started, its Done items:
	// two searches, run side by side, then put together in that order.
	searches := []string{filter}
	if key != "" && !b.HiddenDone(SprintItem{Status: "Done", SprintID: sprint.ID}, today) {
		step(0, 1)
		searches = append(searches, DoneFilter(b.Filter)+" "+scope)
	}
	found := make([][]SprintItem, len(searches))
	errs := make([]error, len(searches))
	eachAtOnce(len(searches), len(searches), func(i int) {
		errs[i] = fetchSprintItems(b.ID, searches[i], func(it SprintItem) { found[i] = append(found[i], it) }, step)
	})
	var fresh []SprintItem
	seen := map[string]bool{}
	for i := range searches {
		if errs[i] != nil {
			return nil, errs[i]
		}
		for _, it := range found[i] {
			if it.SprintID == sprint.ID && !seen[it.ID] && !b.HiddenDone(it, today) {
				seen[it.ID] = true
				fresh = append(fresh, it)
			}
		}
	}
	return fresh, nil
}

// mergeSprint puts one sprint's freshly fetched items in place of the ones the
// board held for it, and marks that sprint fetched.
func mergeSprint(b SprintBoard, id string, fresh []SprintItem) SprintBoard {
	seen := map[string]bool{}
	for _, it := range fresh {
		seen[it.ID] = true
	}
	items := append([]SprintItem{}, fresh...)
	for _, it := range b.Items {
		if it.SprintID != id && !seen[it.ID] {
			items = append(items, it)
		}
	}
	b.Items = items
	if b.Loaded != nil {
		loaded := make(map[string]bool, len(b.Loaded)+1)
		for k, v := range b.Loaded {
			loaded[k] = v
		}
		loaded[id] = true
		b.Loaded = loaded
	}
	return b
}

// fetchSprintItems pages through the project items matching filter and hands
// each issue or pull request to keep.
// step runs after each page: one request done, and one more when another page
// follows.
func fetchSprintItems(projectID, filter string, keep func(SprintItem), step func(done, more int)) error {
	after := ""
	for {
		args := []string{"api", "graphql", "-f", "query=" + sprintItemsQuery, "-f", "id=" + projectID, "-f", "filter=" + filter}
		if after != "" {
			args = append(args, "-f", "after="+after)
		}
		out, err := Gh(args)
		if err != nil {
			return err
		}
		var page struct {
			Data struct {
				Node struct {
					Items struct {
						Nodes []struct {
							ID      string
							Content *struct {
								Title, URL, State string
								Kind              string `json:"__typename"`
								Parent            *struct{ Title, URL string }
							}
							FieldValues struct {
								Nodes []struct {
									Name, IterationID string
									Number            *float64
									Field             struct{ Name string }
								}
							}
						}
						PageInfo struct {
							HasNextPage bool
							EndCursor   string
						}
					}
				}
			}
		}
		if err = json.Unmarshal([]byte(out), &page); err != nil {
			return err
		}
		for _, n := range page.Data.Node.Items.Nodes {
			if n.Content == nil || n.Content.Kind == "DraftIssue" {
				continue
			}
			it := SprintItem{ID: n.ID, Title: n.Content.Title, URL: n.Content.URL, Kind: n.Content.Kind, Closed: n.Content.State != "" && n.Content.State != "OPEN"}
			if p := n.Content.Parent; p != nil {
				it.ParentTitle, it.ParentURL = p.Title, p.URL
			}
			for _, v := range n.FieldValues.Nodes {
				switch v.Field.Name {
				case "Status":
					it.Status = v.Name
				case "Sprint":
					it.SprintID = v.IterationID
				case "Complexity":
					it.Complexity = v.Name
				case "Estimated Effort (Mins)":
					if v.Number != nil {
						it.Effort = int(*v.Number)
					}
				}
			}
			keep(it)
		}
		pi := page.Data.Node.Items.PageInfo
		if !pi.HasNextPage {
			step(1, 0)
			break
		}
		step(1, 1)
		if pi.EndCursor == "" || pi.EndCursor == after {
			return fmt.Errorf("project pagination did not advance")
		}
		after = pi.EndCursor
	}
	return nil
}

// IDs are always resolved against the source project; identical sprint titles
// and status names on the two boards have different GitHub IDs.
func updateSprintItem(b SprintBoard, it SprintItem, kind, value string) error {
	args, err := SprintItemMutation(b, it, kind, value)
	if err != nil {
		return err
	}
	_, err = Gh(args)
	return err
}

func SprintItemMutation(b SprintBoard, it SprintItem, kind, value string) ([]string, error) {
	if kind != "status" && kind != "sprint" {
		return nil, fmt.Errorf("unknown project field %s", kind)
	}
	name := "Status"
	if kind == "sprint" {
		name = "Sprint"
	}
	f := b.Field(name)
	if f.ID == "" {
		return nil, fmt.Errorf("%s has no %s field", b.Title, name)
	}
	var id string
	if kind == "status" {
		for _, o := range f.Options {
			if o.Name == value {
				id = o.ID
			}
		}
	} else {
		for _, s := range b.Iterations() {
			if s.ID == value {
				id = s.ID
			}
		}
	}
	if value != "" && id == "" {
		return nil, fmt.Errorf("%s is not available on %s", value, b.Title)
	}
	query := `mutation($project:ID!,$item:ID!,$field:ID!){clearProjectV2ItemFieldValue(input:{projectId:$project,itemId:$item,fieldId:$field}){projectV2Item{id}}}`
	args := []string{"api", "graphql", "-f", "project=" + b.ID, "-f", "item=" + it.ID, "-f", "field=" + f.ID}
	if value != "" {
		typ := "singleSelectOptionId"
		if kind == "sprint" {
			typ = "iterationId"
		}
		query = `mutation($project:ID!,$item:ID!,$field:ID!,$value:String!){updateProjectV2ItemFieldValue(input:{projectId:$project,itemId:$item,fieldId:$field,value:{` + typ + `:$value}}){projectV2Item{id}}}`
		args = append(args, "-f", "value="+id)
	}
	return append(args, "-f", "query="+query), nil
}

func (it SprintItem) ItemType() string {
	if it.Kind == "PullRequest" {
		return KanbanPullRequests
	}
	// Older local snapshots predate the GraphQL type field.
	if u, err := url.Parse(it.URL); err == nil {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) >= 4 && parts[2] == "pull" {
			return KanbanPullRequests
		}
	}
	return KanbanIssues
}

func (it SprintItem) TypeIcon() fyne.Resource {
	if it.ItemType() == KanbanPullRequests {
		return kanbanPullRequestIcon
	}
	return kanbanIssueIcon
}

func (it SprintItem) RepositoryNumber(b SprintBoard) string {
	if u, err := url.Parse(it.URL); err == nil {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) >= 4 && (parts[2] == "issues" || parts[2] == "pull") {
			return parts[0] + "/" + parts[1] + "#" + parts[3]
		}
	}
	return OrDefault((WorklogItem{URL: it.URL}).Repo(), ProjectShortName(b))
}

// ---- making GitHub writes from the Kanban visible while they run ----

// PushSprintItem sends one field change to GitHub. A variable so tests can
// stand in for the gh CLI.
var PushSprintItem = updateSprintItem

func (b SprintBoard) SprintByKey(key string) SprintIteration {
	for _, s := range b.Iterations() {
		if SprintKey(s) == key {
			return s
		}
	}
	return SprintIteration{}
}
