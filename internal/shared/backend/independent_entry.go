package backend

import (
	"fmt"
	"strings"
)

// IndependentIssueTitle applies the optional prefix, with the name Settings
// give (DisplayName), to the current worklog date.
func IndependentIssueTitle(cfg Config, r Row) string {
	title := strings.TrimSpace(r["parent_title"])
	if title == "" || r["independent_ad_hoc"] != "1" {
		return title
	}
	cfg.WorklogOwner = OrDefault(r["owner"], cfg.WorklogOwner)
	base := fmt.Sprintf("%s - Ad Hocs: %s", r["date"], title)
	if name := DisplayName(cfg); name != "" {
		return name + ": " + base
	}
	return base
}

func IndependentParentTitle(cfg Config, date, title string) string {
	base := fmt.Sprintf("%s Ad Hoc: %s", date, strings.TrimSpace(title))
	if name := DisplayName(cfg); name != "" {
		return name + ": " + base
	}
	return base
}

func IndependentWorklogTitle(cfg Config, r Row) string {
	title := strings.TrimSpace(r["worklog_title"])
	if title == "" && r["issue_url"] == "" {
		title = strings.TrimSpace(r["parent_title"])
	}
	if title == "" || r["independent_ad_hoc"] != "1" {
		return title
	}
	cfg.WorklogOwner = OrDefault(r["owner"], cfg.WorklogOwner)
	return strings.TrimSpace(fmt.Sprintf("%s %s Ad Hoc %s: %s", DisplayName(cfg), r["date"], OrDefault(r["independent_number"], "1"), title))
}

func independentIssueBody(r Row) string {
	body := TrimRemarks(OrDefault(r["issue_body"], OrDefault(r["remarks"], r["description"])))
	if id := r["id"]; id != "" {
		footer := worklogAppSection + "\n" + entryMarker(id)
		body = body[:min(len(body), BodyCap-len(footer)-2)]
		body = TrimRemarks(body + "\n\n" + footer)
	}
	return strings.ToValidUTF8(loggedForBody(body, r["date"]), "")
}

func ensureIndependentIssue(r Row) (Row, error) {
	if strings.TrimSpace(r["issue"]) != "" {
		return nil, nil
	}
	repo := strings.TrimSpace(r["parent_repo"])
	if !ValidRepo(repo) {
		return nil, GhErr("Pick a repository for this independent worklog.")
	}
	owner, name, _ := strings.Cut(repo, "/")
	since := r["date"]
	if savedDay, _, _ := strings.Cut(r["logged_at"], "T"); ValidPlannerDate(savedDay) && savedDay < since {
		since = savedDay
	}
	if r["mode"] == "issue" && r["id"] != "" {
		// A previous build may have created the standalone issue before saving its ref.
		found, err := findIssueByMarker(owner, name, entryMarker(r["id"]), since)
		if err != nil {
			return nil, err
		}
		if found != nil {
			return Row{"issue": fmt.Sprintf("%s#%d", repo, found.Number), "mode": "issue"}, nil
		}
	}
	marker := ""
	if id := OrDefault(r["independent_batch"], r["id"]); id != "" {
		marker = entryMarker("parent-" + id)
		found, err := findIssueByMarker(owner, name, marker, since)
		if err != nil {
			return nil, err
		}
		if found != nil {
			return Row{"issue": fmt.Sprintf("%s#%d", repo, found.Number), "mode": "subissue"}, nil
		}
	}
	if err := worklogPushDateError(r["date"], ""); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(r["parent_title"])
	if title == "" || strings.ContainsAny(title, "\r\n") || len(title) > 256 {
		return nil, GhErr("Enter an issue title of 1 to 256 characters on one line, including the prefix.")
	}
	_, ref, err := createTypedIssue(repo, title, marker, "Task")
	if ref == "" {
		return nil, err
	}
	return Row{"issue": ref, "mode": "subissue"}, nil
}

// PushIndependentEntry writes edits and worklog fields to the issue itself.
func PushIndependentEntry(cfg Config, r Row, progress ...func(FetchProgress)) (PushResult, error) {
	if err := worklogPushDateError(r["date"], r["issue_url"]); err != nil {
		return PushResult{}, err
	}
	owner, repo, number, err := SplitIssue(r["issue"])
	if err != nil {
		return PushResult{}, err
	}
	issueURL := fmt.Sprintf("https://github.com/%s/%s/issues/%d", owner, repo, number)
	body := independentIssueBody(r)
	args := []string{"issue", "edit", issueURL, "--body", body}
	if title := IndependentIssueTitle(cfg, r); title != "" {
		args = append(args, "--title", title)
	}
	if _, err := Gh(args); err != nil {
		return PushResult{}, err
	}
	remarks := TrimRemarks(OrDefault(r["remarks"], r["description"]))
	return PushEntry(cfg, r["issue"], r["date"], r["owner"], r.Minutes(), remarks, body, "issue", r["issue_url"], "", progress...)
}
