package backend

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A weekend support slate groups daily Worklogs under the user's weekly epic,
// which sits under the team's epic. Each Worklog is titled with its shift and
// carries the questions the day is reported against.

// WeekendSupportRemarks is the Worklog (Remarks) every day of the slate carries.
const WeekendSupportRemarks = "Weekend Support"

const (
	KindWeekendSupport    = "weekend_support"
	KindWeekdaySupport    = "weekday_support"
	WeekdaySupportRemarks = "Weekday Support"
	WeekdaySupportDays    = 5
)

func RowIsSupportSlate(r Row) bool {
	return r["type"] == KindWeekendSupport || r["type"] == KindWeekdaySupport
}

type supportSlate struct {
	kind, label string
	days        int
}

var (
	weekendSlate = supportSlate{KindWeekendSupport, WeekendSupportRemarks, SupportSetSize}
	weekdaySlate = supportSlate{KindWeekdaySupport, WeekdaySupportRemarks, WeekdaySupportDays}
)

// WeekendSupportShift is the hours a day is covered: all day on a weekend or a
// public holiday, otherwise either side of office hours.
func WeekendSupportShift(ds string, holiday bool) string {
	if holiday || IsWeekend(ds) {
		return "(8am - 11pm)"
	}
	return "(8am - 9am) and (5pm-11pm)"
}

// IsWeekend reports whether a YYYY-MM-DD date is a Saturday or Sunday.
func IsWeekend(ds string) bool {
	t, err := time.Parse("2006-01-02", ds)
	return err == nil && (t.Weekday() == time.Saturday || t.Weekday() == time.Sunday)
}

// supportDay is a date the way the slate writes it: "09th Nov".
func supportDay(t time.Time) string {
	d := t.Day()
	suffix := "th"
	if d < 11 || d > 13 {
		switch d % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return fmt.Sprintf("%02d%s %s", d, suffix, t.Format("Jan"))
}

// WeekendSupportRange is the week as the epics name it: "09 Nov - 15 Nov".
func WeekendSupportRange(weekStart string) string {
	return supportRange(weekStart, weekendSlate.days)
}

func supportRange(weekStart string, days int) string {
	t, err := time.Parse("2006-01-02", weekStart)
	if err != nil {
		return weekStart
	}
	return t.Format("02 Jan") + " - " + t.AddDate(0, 0, days-1).Format("02 Jan")
}

// WeekendSupportEpicTitle names the user's own epic for the week.
func WeekendSupportEpicTitle(cfg Config, weekStart string) string {
	return weekendSlate.epicTitle(cfg, weekStart)
}

func (s supportSlate) epicTitle(cfg Config, weekStart string) string {
	return fmt.Sprintf("%s Worklog: %s (%s)", DisplayName(cfg), s.label, supportRange(weekStart, s.days))
}

func (s supportSlate) dayPrefix(cfg Config, date string) string {
	if s.kind == KindWeekdaySupport {
		t, _ := time.Parse(time.DateOnly, date)
		return fmt.Sprintf("%s (%s)", SupportTitlePrefix(cfg), supportDay(t))
	}
	return weekendSupportDayPrefix(cfg, date)
}

func (s supportSlate) dayTitle(cfg Config, date string, holiday bool) string {
	if s.kind == KindWeekdaySupport {
		return s.dayPrefix(cfg, date)
	}
	return WeekendSupportDayTitle(cfg, date, holiday)
}

// weekendSupportDayPrefix is the part of a day's title that does not depend on
// whether it was a holiday, so a day filed once is found again either way.
func weekendSupportDayPrefix(cfg Config, ds string) string {
	t, _ := time.Parse("2006-01-02", ds)
	return fmt.Sprintf("%s : Weekend Support Time: %s,", DisplayName(cfg), supportDay(t))
}

// WeekendSupportDayTitle names one day's worklog:
// "Elden : Weekend Support Time: 12th Nov, (8am - 9am) and (5pm-11pm)".
func WeekendSupportDayTitle(cfg Config, ds string, holiday bool) string {
	return weekendSupportDayPrefix(cfg, ds) + " " + WeekendSupportShift(ds, holiday)
}

// WeekendSupportDayBody is one day's description: the shift, then the
// questions the day is reported against, all unanswered.
func WeekendSupportDayBody(ds string, holiday bool) string {
	t, _ := time.Parse("2006-01-02", ds)
	return fmt.Sprintf("Weekend Support Time: %s, %s, %d %s MYT\n\n"+
		"Which customers reported issues before 9 a.m.?\n\nAnswer: \n\n"+
		"Which customers reported issues after 6 p.m.?\n\nAnswer: \n\n"+supportBodyTail,
		t.Weekday(), supportDay(t), t.Year(), WeekendSupportShift(ds, holiday))
}

const supportBodyTail = "Active Customers I Communicated With: \nActive Customers (No Direct Communication): \n\n" +
	"Category::\n\nCreated issues "

func (s supportSlate) dayBody(date string, holiday bool) string {
	if s.kind == KindWeekdaySupport {
		t, _ := time.Parse(time.DateOnly, date)
		return fmt.Sprintf("Weekday Support: %s, %s, %d MYT\n\n", t.Weekday(), supportDay(t), t.Year()) +
			"Which customers reported issues during your support shift?\n\nAnswer: \n\n" + supportBodyTail
	}
	return WeekendSupportDayBody(date, holiday)
}

// PendingWeekendSupportItems represents unpushed daily drafts for projections.
// A partially pushed draft already present in the fetched Worklogs counts once.
func PendingWeekendSupportItems(cfg Config, rows []Row, fetched []WorklogItem, from, to string) []WorklogItem {
	seenURLs := make(map[string]bool)
	seenTitles := make(map[string]bool)
	titleKey := func(repo, date, title string) string {
		// The shift can change from workday to holiday without creating another day.
		base, _, _ := strings.Cut(strings.TrimSpace(title), ", (")
		return strings.ToLower(repo + "|" + date + "|" + base)
	}
	for _, it := range fetched {
		if it.URL != "" {
			seenURLs[strings.ToLower(it.URL)] = true
		}
		if repo := it.Repo(); repo != "" && strings.Contains(strings.ToLower(it.Title), "weekend support") {
			seenTitles[titleKey(repo, it.Date, it.Title)] = true
		}
	}
	seenDrafts := make(map[string]bool)
	var pending []WorklogItem
	for _, row := range rows {
		date := row["date"]
		if row["type"] != KindWeekendSupport || row["pushed_at"] != "" || date < from || date > to || !ValidPlannerDate(date) {
			continue
		}
		owner := strings.TrimSpace(OrDefault(row["owner"], cfg.WorklogOwner))
		if cfg.WorklogOwner != "" && !strings.EqualFold(owner, strings.TrimSpace(cfg.WorklogOwner)) {
			continue
		}
		org, repo, _, err := SplitIssue(row["issue"])
		if err != nil {
			continue
		}
		key := "local-support/" + strings.ToLower(row["issue"]+"/"+date+"/"+owner)
		title := OrDefault(row["worklog_title"], WeekendSupportDayTitle(cfg, date, false))
		if seenDrafts[key] || seenURLs[strings.ToLower(row["issue_url"])] || seenTitles[titleKey(org+"/"+repo, date, title)] {
			continue
		}
		seenDrafts[key] = true
		pending = append(pending, WorklogItem{Date: date, Title: WeekendSupportRemarks, URL: key, Minutes: row.Minutes(), Owner: owner})
	}
	return pending
}

var supportRangeRe = regexp.MustCompile(`\((\d{1,2}) ([A-Za-z]{3}) - (\d{1,2}) ([A-Za-z]{3})\)`)

// WeekendSupportWeekFromTitle reads the week out of an epic's title, "… (09 Nov
// - 15 Nov)", as the Monday it starts on. The title carries no year, so the one
// that puts the week nearest today is taken. Empty when there is no range.
func WeekendSupportWeekFromTitle(title string, today time.Time) string {
	m := supportRangeRe.FindStringSubmatch(title)
	if m == nil {
		return ""
	}
	var best time.Time
	for _, y := range []int{today.Year() - 1, today.Year(), today.Year() + 1} {
		t, err := time.Parse("2 Jan 2006", fmt.Sprintf("%s %s %d", m[1], m[2], y))
		if err != nil {
			return ""
		}
		if best.IsZero() || absDuration(t.Sub(today)) < absDuration(best.Sub(today)) {
			best = t
		}
	}
	return WeekStartOf(best.Format("2006-01-02"))
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// SaveWeekendSupportSlate adds local drafts for the missing days. A repeated
// save preserves any existing answers, minutes, and push state.
func (s *Store) SaveWeekendSupportSlate(cfg Config, parentLink, week string, holidays map[string]bool) ([]Row, error) {
	return s.saveSupportSlate(cfg, parentLink, week, holidays, weekendSlate)
}

// SaveWeekdaySupportSlate adds missing workday drafts at the configured shift length.
func (s *Store) SaveWeekdaySupportSlate(cfg Config, parentLink, week string, holidays map[string]bool) ([]Row, error) {
	return s.saveSupportSlate(cfg, parentLink, week, holidays, weekdaySlate)
}

func (s *Store) saveSupportSlate(cfg Config, parentLink, week string, holidays map[string]bool, slate supportSlate) ([]Row, error) {
	ref, err := IssueRefFromAny(parentLink)
	if err != nil {
		return nil, err
	}
	if !ValidPlannerDate(week) || WeekStartOf(week) != week {
		return nil, GhErr("Choose a valid support week.")
	}
	if DisplayName(cfg) == "" {
		return nil, GhErr("Set the worklog owner or display name in Settings before saving the slate.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.readRowsLocked()
	if err != nil {
		return nil, err
	}
	saved := make(map[string]bool)
	for _, row := range rows {
		if row["type"] == slate.kind && strings.EqualFold(row["issue"], ref) {
			saved[row["date"]] = true
		}
	}
	var drafts []Row
	for i := 0; i < slate.days; i++ {
		date := AddDays(week, i)
		if saved[date] || slate.kind == KindWeekdaySupport && holidays[date] {
			continue
		}
		title := slate.dayTitle(cfg, date, holidays[date])
		draft := Row{
			"type": slate.kind, "date": date, "issue": ref, "mode": "subissue",
			"owner": strings.TrimSpace(cfg.WorklogOwner), "description": title, "worklog_title": title,
			"remarks": slate.label, "issue_body": slate.dayBody(date, holidays[date]),
		}
		if slate.kind == KindWeekdaySupport {
			draft["minutes"] = strconv.Itoa(cfg.WeekdaySupportMinutes(date))
		}
		drafts = append(drafts, draft)
	}
	if len(drafts) == 0 {
		return nil, nil
	}
	return s.appendRowsLocked(rows, drafts)
}

func findSupportEpic(parent IssueNode, title string) *SubIssue {
	for i, sub := range parent.SubIssues.Nodes {
		if strings.EqualFold(strings.TrimSpace(sub.Title), title) {
			return &parent.SubIssues.Nodes[i]
		}
	}
	return nil
}

func readSupportEpic(url string) (IssueNode, error) {
	ref, err := IssueRefFromAny(url)
	if err != nil {
		return IssueNode{}, err
	}
	_, _, _, epic, err := GetIssueContext(ref)
	return epic, err
}

func (s supportSlate) findDay(cfg Config, epic IssueNode, date string) *SubIssue {
	prefix := strings.ToLower(s.dayPrefix(cfg, date))
	for i, sub := range epic.SubIssues.Nodes {
		if sub.URL != "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(sub.Title)), prefix) {
			return &epic.SubIssues.Nodes[i]
		}
	}
	return nil
}

var supportPushMu sync.Mutex

// PushWeekendSupportDraft files just this draft under the user's weekly epic.
// The weekly epic is created lazily, at the first daily push.
func PushWeekendSupportDraft(cfg Config, row Row, progress ...func(FetchProgress)) (PushResult, error) {
	return pushSupportDraft(cfg, row, weekendSlate, progress...)
}

// PushSupportDraft files a weekday or weekend Worklog under its weekly epic.
func PushSupportDraft(cfg Config, row Row, progress ...func(FetchProgress)) (PushResult, error) {
	if row["type"] == KindWeekdaySupport {
		return pushSupportDraft(cfg, row, weekdaySlate, progress...)
	}
	return PushWeekendSupportDraft(cfg, row, progress...)
}

func pushSupportDraft(cfg Config, row Row, slate supportSlate, progress ...func(FetchProgress)) (PushResult, error) {
	emit := func(done int, stage string) {
		for _, f := range progress {
			if f != nil {
				f(FetchProgress{Done: done, Total: 100, Stage: stage})
			}
		}
	}
	date := row["date"]
	if !ValidPlannerDate(date) {
		return PushResult{}, GhErr("Choose a valid support date first.")
	}
	if slate.kind == KindWeekdaySupport && IsWeekend(date) {
		return PushResult{}, GhErr("Weekday support must be dated Monday through Friday.")
	}
	if !RowPushable(row, WorkDate(time.Now())) {
		return PushResult{}, GhErr("This support day is dated %s, in the future. Push it on or after that day.", date)
	}
	if row.Minutes() < 0 {
		return PushResult{}, GhErr("Worklog minutes cannot be negative.")
	}
	if DisplayName(cfg) == "" {
		return PushResult{}, GhErr("Set the worklog owner or display name in Settings first.")
	}
	supportPushMu.Lock()
	defer supportPushMu.Unlock()
	weekStart := WeekStartOf(date)
	emit(5, "Reading the team epic")
	o, repo, _, parent, err := GetIssueContext(row["issue"])
	if err != nil {
		return PushResult{}, err
	}
	epicTitle := slate.epicTitle(cfg, weekStart)
	var epicURL string
	var notes, problems []string
	if sub := findSupportEpic(parent, epicTitle); sub != nil {
		epicURL = sub.URL
	} else {
		mark := sha256.Sum256([]byte(parent.ID + "\n" + weekStart + "\n" + epicTitle))
		kind := strings.ReplaceAll(slate.kind, "_", "-")
		body := entryMarker(fmt.Sprintf("%s-%x", kind, mark))
		found, err := findIssueByMarker(o, repo, body, weekStart)
		if err != nil {
			return PushResult{}, err
		}
		var id string
		if found != nil {
			_, problems = adoptWorklog(parent, found, nil)
			if len(problems) > 0 {
				return PushResult{}, GhErr("Could not link the weekly epic %s under the team epic. %s", found.URL, strings.Join(problems, " "))
			}
			epicURL, id = found.URL, found.ID
			problems = setWeekendSupportEpicType(o, id)
		} else {
			emit(10, "Creating the weekly epic")
			url, issueID, linked, issues, err := createSlateIssue(o, repo, parent.ID, epicTitle, body)
			if err != nil {
				return PushResult{}, err
			}
			if !linked {
				return PushResult{}, GhErr("Could not link the weekly epic %s under the team epic. %s", url, strings.Join(issues, " "))
			}
			epicURL, id = url, issueID
			problems = append(issues, setWeekendSupportEpicType(o, id)...)
		}
	}
	epic, err := readSupportEpic(epicURL)
	if err != nil {
		return PushResult{}, err
	}
	projects, projectErr := weekendSupportProjects(cfg, o, epic, parent)
	if projectErr != nil {
		problems = append(problems, projectErr.Error())
	}
	if chosen := pickProject(projects); chosen != nil && pickProject(epic.ProjectItems.Nodes) == nil {
		problems = append(problems, placeWeekendSupportEpicOnBoard(&chosen.Project, epic.ID)...)
	}
	remarks := OrDefault(row["remarks"], slate.label)
	body := loggedForBody(OrDefault(WorklogIssueBody(row, remarks), remarks), date)
	title := OrDefault(row["worklog_title"], row["description"])
	existing := FindSubIssueByURL(epic, row["issue_url"])
	if existing == nil {
		existing = FindSubIssueByMarker(epic, body)
	}
	if existing == nil && row["issue_url"] != "" {
		found, err := lookupIssue(row["issue_url"])
		if err != nil {
			return PushResult{}, err
		}
		existing, problems = adoptWorklog(epic, found, problems)
	}
	if existing == nil {
		existing = slate.findDay(cfg, epic, date)
		if slate.kind == KindWeekendSupport && existing != nil && row.Minutes() == 0 && remarks == slate.label &&
			isUnchangedSupportDraft(cfg, row, date, title) {
			return PushResult{URL: existing.URL, Notes: []string{"This day already has a support Worklog on GitHub."}, Problems: problems}, nil
		}
	}
	if existing == nil {
		found, err := findIssueByMarker(o, repo, body, date)
		if err != nil {
			return PushResult{}, err
		}
		existing, problems = adoptWorklog(epic, found, problems)
	}
	owner := OrDefault(row["owner"], cfg.WorklogOwner)
	if existing != nil {
		// A fresh draft template must not erase answers entered on an older
		// slate before it moved to Saved locally.
		text := strings.TrimSpace(row["issue_body"])
		if strings.TrimSpace(existing.Body) != "" && (text == strings.TrimSpace(slate.dayBody(date, false)) || text == strings.TrimSpace(slate.dayBody(date, true))) {
			body = loggedForBody(existing.Body, date)
		}
		if body != existing.Body || title != existing.Title {
			if _, err := Gh([]string{"issue", "edit", existing.URL, "--title", title, "--body", body}); err != nil {
				problems = append(problems, "Could not update the support Worklog: "+err.Error())
			}
		}
		notes = append(notes, fmt.Sprintf("Reused the support Worklog for %s.", date))
		return pushToProject(o, existing.URL, existing.ID, projects, date, owner,
			row.Minutes(), remarks, notes, problems, emit, 45, 100, cfg.PushMinutesTo)
	}
	if date > WorkDate(time.Now()) {
		return PushResult{}, GhErr("A new support Worklog cannot be created before %s.", date)
	}
	emit(30, "Creating the daily Worklog")
	url, id, _, issues, err := createSlateIssue(o, repo, epic.ID, title, body)
	if err != nil {
		return PushResult{}, err
	}
	problems = append(problems, issues...)
	if id == "" {
		return PushResult{URL: url, Problems: problems}, nil
	}
	return pushToProject(o, url, id, projects, date, owner,
		row.Minutes(), remarks, notes, problems, emit, 55, 100, cfg.PushMinutesTo)
}

func weekendSupportProjects(cfg Config, org string, epic, team IssueNode) ([]projectItem, error) {
	if len(epic.ProjectItems.Nodes) > 0 {
		return epic.ProjectItems.Nodes, nil
	}
	if len(team.ProjectItems.Nodes) > 0 {
		return team.ProjectItems.Nodes, nil
	}
	ref, err := ProjectForIssue(cfg, org)
	if err != nil {
		return nil, err
	}
	root := map[string]string{"orgs": "organization", "users": "user"}[ref.OwnerKind]
	p, err := fetchWorklogProject(ref, root)
	if err != nil {
		return nil, err
	}
	if p.ID == "" {
		return nil, GhErr("Could not read the ID of project %d for %s.", ref.Number, ref.Login)
	}
	return []projectItem{{Project: *p}}, nil
}

func isUnchangedSupportDraft(cfg Config, row Row, date, title string) bool {
	for _, holiday := range []bool{false, true} {
		if title == WeekendSupportDayTitle(cfg, date, holiday) &&
			strings.TrimSpace(row["issue_body"]) == strings.TrimSpace(WeekendSupportDayBody(date, holiday)) {
			return true
		}
	}
	return false
}

// createSlateIssue files one issue assigned to the user and links it under
// parentID. Only a failed create is an error: the issue is
// there whatever goes wrong after, so later steps come back as problems.
func createSlateIssue(owner, repo, parentID, title, body string) (url, id string, linked bool, problems []string, err error) {
	out, err := Gh([]string{
		"issue", "create", "--repo", owner + "/" + repo, "--title", title,
		"--body", body, "--assignee", "@me",
	})
	if err != nil {
		return "", "", false, nil, err
	}
	url = lastLine(out)
	if id, err = viewID(url); err != nil {
		return url, "", false, []string{title + ": created but could not read its id: " + err.Error()}, nil
	}
	if _, e := Gh([]string{
		"api", "graphql", "-f",
		"query=mutation($p:ID!,$c:ID!){addSubIssue(input:{issueId:$p,subIssueId:$c}){issue{number}}}",
		"-F", "p=" + parentID, "-F", "c=" + id,
	}, "GraphQL-Features: sub_issues"); e != nil {
		problems = append(problems, title+": could not link as sub-issue: "+e.Error())
	} else {
		linked = true
	}
	return url, id, linked, problems, nil
}

func setWeekendSupportEpicType(org, id string) []string {
	typeID, err := issueTypeID(org, "Epic")
	if errors.Is(err, ErrNoIssueType) {
		return nil
	}
	if err == nil {
		err = setIssueType(id, typeID)
	}
	if err != nil {
		return []string{"Could not set the weekly issue's Epic type: " + err.Error()}
	}
	return nil
}

// placeWeekendSupportEpicOnBoard puts the weekly epic in the Created column.
func placeWeekendSupportEpicOnBoard(proj *project, contentID string) (problems []string) {
	if contentID == "" {
		return nil
	}
	out, err := Gh([]string{
		"api", "graphql", "-f",
		"query=mutation($p:ID!,$c:ID!){addProjectV2ItemById(input:{projectId:$p,contentId:$c}){item{id}}}",
		"-F", "p=" + proj.ID, "-F", "c=" + contentID,
	})
	if err != nil {
		return []string{"Could not add to the project board: " + err.Error()}
	}
	var resp struct {
		Data struct {
			Add struct {
				Item struct {
					ID string `json:"id"`
				} `json:"item"`
			} `json:"addProjectV2ItemById"`
		} `json:"data"`
	}
	if e := json.Unmarshal([]byte(out), &resp); e != nil || resp.Data.Add.Item.ID == "" {
		return []string{"Could not read the project item id."}
	}
	item := resp.Data.Add.Item.ID
	fields := proj.Fields.Nodes
	if f := exactField(fields, "Status"); f != nil {
		if opt := f.option("Created"); opt != "" {
			if _, e := Gh([]string{"project", "item-edit", "--project-id", proj.ID, "--id", item,
				"--field-id", f.ID, "--single-select-option-id", opt}); e != nil {
				problems = append(problems, "Could not set Status to Created: "+e.Error())
			}
		}
	}
	return problems
}
