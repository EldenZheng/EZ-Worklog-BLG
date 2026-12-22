package backend

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

const parentTestPRs = "https://github.com/o/blg-applet-wavelet-asset-register-applet/pull/15 (10m)\n- checked it\n\n" +
	"https://github.com/o/blg-applet-core-akaun-platform-applet-store/pull/19 (15m)\n- checked it\n\n" +
	"https://github.com/o/blg-applet-wavelet-asset-register-applet/pull/16 (5m)\n- checked it"

func parentTestRow(org, kind string) Row {
	r := Row{"id": "abc123", "type": kind, "mode": "issue", "date": "2026-12-16", "issue": org + "/repo#1", "owner": "blg-alex"}
	if kind == KindMeeting {
		r["meeting_title"] = "ERP Phase 2"
	} else {
		r["issue_body"] = parentTestPRs
	}
	return r
}

// parentGitHub stands in for GitHub: a Worklog #1 whose parent and whose
// author's earlier issues are given as JSON. It returns the writes made. The
// organisation has a meeting type and label unless its name says "plain", and
// the Worklog is on a board when its name says "board".
func parentGitHub(t *testing.T, org, parent, earlier string, fail string) *[]string {
	t.Helper()
	old := Gh
	t.Cleanup(func() { Gh = old })
	var writes []string
	Gh = func(args []string, _ ...string) (string, error) {
		q := strings.Join(args, " ")
		write := func(name string) (string, error) {
			if name == fail {
				return "", errors.New(name + " failed")
			}
			writes = append(writes, name)
			return `{}`, nil
		}
		switch {
		case strings.Contains(q, "parent{url title body}"):
			boards := `[]`
			if strings.Contains(org, "board") {
				boards = `[{"id":"worklog-item","project":{"id":"board","title":"Operations","fields":{"nodes":[{"id":"status","name":"Status","options":[{"id":"done","name":"Done"}]}]}}}]`
			}
			return `{"data":{"repository":{"issue":{"id":"worklog","parent":` + parent + `,"projectItems":{"nodes":` + boards + `}}}}}`, nil
		case strings.Contains(q, "label(name:$label)"):
			if strings.Contains(org, "plain") {
				return `{"data":{"repository":{"label":null}}}`, nil
			}
			return `{"data":{"repository":{"label":{"name":"meeting"}}}}`, nil
		case strings.HasPrefix(q, "api user"):
			return "alex", nil
		case strings.Contains(q, "filterBy:{createdBy:"):
			return `{"data":{"repository":{"issues":{"nodes":[` + earlier + `]}}}}`, nil
		case strings.HasPrefix(q, "issue create "):
			if !strings.Contains(q, entryMarker("parent-abc123")) {
				t.Fatal("the parent has no retry marker")
			}
			name := "create: " + args[slices.Index(args, "--title")+1]
			if i := slices.Index(args, "--label"); i >= 0 {
				name += " [" + args[i+1] + "]"
			}
			_, err := write(name)
			return "https://github.com/" + org + "/repo/issues/2", err
		case strings.HasPrefix(q, "issue view "):
			return `{"id":"task"}`, nil
		case strings.Contains(q, "issueTypes(first:"):
			meeting := `,{"id":"meeting-type","name":"Meeting / Training"}`
			if strings.Contains(org, "plain") {
				meeting = ""
			}
			return `{"data":{"organization":{"issueTypes":{"nodes":[{"id":"task-type","name":"Task"}` + meeting + `]}}}}`, nil
		case strings.Contains(q, "addProjectV2ItemById"):
			if _, err := write("board: " + pushFieldArg(args, "p") + " < " + pushFieldArg(args, "c")); err != nil {
				return "", err
			}
			return `{"data":{"addProjectV2ItemById":{"item":{"id":"parent-item"}}}}`, nil
		case strings.HasPrefix(q, "project item-edit "):
			return write("status: " + pushFieldArg(args, "--id") + " " + pushFieldArg(args, "--single-select-option-id"))
		case strings.Contains(q, "fieldValueByName"):
			return `{"data":{"node":{"fieldValueByName":{"name":"Done"}}}}`, nil
		case strings.Contains(q, "updateIssueIssueType"):
			return write("type: " + pushFieldArg(args, "t"))
		case strings.Contains(q, "addSubIssue"):
			return write("attach: " + pushFieldArg(args, "p") + " > " + pushFieldArg(args, "c"))
		case strings.HasPrefix(q, "issue close "):
			return write("close: " + args[2][strings.LastIndex(args[2], "/")+1:])
		case strings.HasPrefix(q, "issue edit "):
			return write("rename: " + args[slices.Index(args, "--title")+1])
		}
		t.Fatalf("unexpected GitHub call: %v", args)
		return "", nil
	}
	return &writes
}

func TestStandaloneWorklogsAreFiledUnderAParentTask(t *testing.T) {
	const attach, closed = "attach: task > worklog", "close: 2"
	marker := entryMarker("parent-abc123")
	reviews := "Alex: 2026-12-16 Code Reviews: asset-register, akaun-platform-applet-store"
	for i, c := range []struct {
		name, kind, parent, earlier string
		edit                        Row
		want                        []string
	}{
		{"meeting", KindMeeting, "null", "", nil,
			[]string{"create: Alex: Meeting: 2026-12-16 - ERP Phase 2 [meeting]", "type: meeting-type", attach, closed}},
		{"bulk review", KindBulkReview, "null", "", nil, []string{"create: " + reviews, "type: task-type", attach, closed}},
		{"typed parent title", KindBulkReview, "null", "", Row{"parent_title": "Mobile layouts"},
			[]string{"create: Alex: 2026-12-16 Code Reviews: Mobile layouts", "type: task-type", attach, closed}},
		{"parent an earlier attempt left", KindMeeting, "null",
			fmt.Sprintf(`{"id":"task","number":2,"state":"OPEN","url":"https://github.com/o/repo/issues/2","body":%q}`, marker), nil,
			[]string{attach, closed}},
		{"parent chosen on GitHub", KindMeeting, `{"url":"u","title":"Weekly meetings","body":""}`, "", nil, nil},
		{"own parent, same title", KindMeeting, fmt.Sprintf(`{"url":"u","title":"Alex: Meeting: 2026-12-16 - ERP Phase 2","body":%q}`, marker), "", nil, nil},
		{"own parent, new title", KindMeeting, fmt.Sprintf(`{"url":"u","title":"Old","body":%q}`, marker), "", nil,
			[]string{"rename: Alex: Meeting: 2026-12-16 - ERP Phase 2"}},
		{"parent picked in the app", KindMeeting, "null", "", Row{"parent_issue": "team/board#7"}, []string{attach}},
		{"picked after its own parent was made", KindMeeting, fmt.Sprintf(`{"url":"https://github.com/o/repo/issues/2","title":"Old","body":%q}`, marker), "",
			Row{"parent_issue": "https://github.com/team/board/issues/7", "parent_ref": "o/repo#2"}, []string{attach}},
		{"already under the one picked", KindMeeting, `{"url":"https://github.com/team/board/issues/7","title":"Weekly","body":""}`, "", Row{"parent_issue": "team/board#7"}, nil},
		{"moved on GitHub since", KindMeeting, `{"url":"https://github.com/team/board/issues/9","title":"Weekly","body":""}`, "",
			Row{"parent_issue": "team/board#7", "parent_ref": "team/board#7"}, nil},
		{"own parent, no typed title", KindBulkReview, fmt.Sprintf(`{"url":"u","title":"Written by hand","body":%q}`, marker), "", nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			org := fmt.Sprintf("parent-tests-%d", i)
			writes := parentGitHub(t, org, c.parent, c.earlier, "")
			r := parentTestRow(org, c.kind)
			for k, v := range c.edit {
				r[k] = v
			}
			if res := AddWorklogParent(Config{}, r, PushResult{}); !res.Complete() || !slices.Equal(*writes, c.want) {
				t.Fatalf("problems %v, writes %q; want %q", res.Problems, *writes, c.want)
			}
		})
	}
}

// A meeting's parent is filed as the meeting: its type and label where the
// organisation has them, and on the Worklog's board as Done. A review's parent
// stays a plain Task.
func TestAMeetingParentIsFiledAsTheMeeting(t *testing.T) {
	const create, attach, closed = "create: Alex: Meeting: 2026-12-16 - ERP Phase 2", "attach: task > worklog", "close: 2"
	for _, c := range []struct {
		org, kind string
		want      []string
	}{
		{"parent-board-tests", KindMeeting, []string{create + " [meeting]", "type: meeting-type", attach, closed, "board: board < task", "status: parent-item done"}},
		{"parent-plain-tests", KindMeeting, []string{create, "type: task-type", attach, closed}},
		{"parent-review-board-tests", KindBulkReview, []string{"create: Alex: 2026-12-16 Code Reviews: asset-register, akaun-platform-applet-store", "type: task-type", attach, closed}},
	} {
		writes := parentGitHub(t, c.org, "null", "", "")
		if res := AddWorklogParent(Config{}, parentTestRow(c.org, c.kind), PushResult{}); !res.Complete() || !slices.Equal(*writes, c.want) {
			t.Fatalf("%s: problems %v, writes %q; want %q", c.org, res.Problems, *writes, c.want)
		}
	}
	// One that cannot join the board is still filed.
	writes := parentGitHub(t, "parent-board-fail-tests", "null", "", "board: board < task")
	res := AddWorklogParent(Config{}, parentTestRow("parent-board-fail-tests", KindMeeting), PushResult{})
	if !res.Complete() || len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "could not be added to Operations") || !slices.Contains(*writes, attach) {
		t.Fatalf("result = %+v, writes %q", res, *writes)
	}
}

// The push says where the Worklog is, for the entry to keep.
func TestParentIsReported(t *testing.T) {
	parentGitHub(t, "parent-report-tests", "null", "", "")
	r := parentTestRow("parent-report-tests", KindMeeting)
	if res := AddWorklogParent(Config{}, r, PushResult{}); res.Parent != "parent-report-tests/repo#2" {
		t.Errorf("made %q", res.Parent)
	}
	r["parent_issue"] = "team/board#7"
	if res := AddWorklogParent(Config{}, r, PushResult{}); res.Parent != "team/board#7" {
		t.Errorf("picked %q", res.Parent)
	}
	r["parent_issue"] = r["issue"]
	if res := AddWorklogParent(Config{}, r, PushResult{}); res.Complete() {
		t.Error("a Worklog was put under itself")
	}
}

// Entries from before the SOP, and ones already filed under an issue, get no parent.
func TestOnlySOPStandaloneWorklogsGetAParent(t *testing.T) {
	old := Gh
	t.Cleanup(func() { Gh = old })
	Gh = func(args []string, _ ...string) (string, error) {
		t.Fatalf("GitHub should not be asked: %v", args)
		return "", nil
	}
	for _, edit := range []Row{{"date": "2026-11-20"}, {"type": KindOther}, {"type": KindCommit}, {"type": KindIndependent, "mode": "subissue"}} {
		r := parentTestRow("o", KindMeeting)
		for k, v := range edit {
			r[k] = v
		}
		if res := AddWorklogParent(Config{}, r, PushResult{}); !res.Complete() || len(res.Notes) > 0 {
			t.Fatalf("%v: %+v", edit, res)
		}
	}
}

func TestAFailedParentKeepsTheEntryRetryable(t *testing.T) {
	for i, fail := range []string{"create: Alex: Meeting: 2026-12-16 - ERP Phase 2 [meeting]", "attach: task > worklog"} {
		org := fmt.Sprintf("parent-fail-tests-%d", i)
		parentGitHub(t, org, "null", "", fail)
		if res := AddWorklogParent(Config{}, parentTestRow(org, KindMeeting), PushResult{}); res.Complete() {
			t.Fatalf("%q left no problem to retry", fail)
		}
	}
	// A Task that stays open is untidy, not a failed push.
	parentGitHub(t, "parent-close-tests", "null", "", "close: 2")
	res := AddWorklogParent(Config{}, parentTestRow("parent-close-tests", KindMeeting), PushResult{})
	if !res.Complete() || len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "could not be closed") {
		t.Fatalf("result = %+v", res)
	}
}

func TestParentTitleFitsGitHub(t *testing.T) {
	r := parentTestRow("o", KindBulkReview)
	var body []string
	for i := range 40 {
		body = append(body, fmt.Sprintf("https://github.com/o/blg-applet-wavelet-some-long-name-%d-applet/pull/1 (10m)", i))
	}
	r["issue_body"] = strings.Join(body, "\n")
	if got := WorklogParentTitle(Config{}, r); len(got) > issueTitleCap || !strings.Contains(got, "some-long-name-0, ") || !strings.HasSuffix(got, " more") {
		t.Fatalf("title = %q", got)
	}
	r["parent_title"] = strings.Repeat("é", 300)
	if got := []rune(WorklogParentTitle(Config{}, r)); len(got) != issueTitleCap {
		t.Fatalf("typed title is %d characters", len(got))
	}
}

// The day's review says what was reviewed after its date.
func TestBulkReviewTitleSaysWhatWasReviewed(t *testing.T) {
	const day = "Alex - Bulk (2) Code Reviews: 2026-12-16"
	const applets = " - asset-register, akaun-platform-applet-store"
	one, _, _ := strings.Cut(parentTestPRs, "\n\n")
	for name, c := range map[string]struct{ typed, title, body, want string }{
		"typed":                 {"Mobile layouts", day, "", day + " - Mobile layouts"},
		"typed over GitHub's":   {"Mobile layouts", day + " - Old", "", day + " - Mobile layouts"},
		"nothing typed":         {"", day, "", day + applets},
		"written on GitHub":     {"", day + " - RMA fix, i18n", one, day + " - RMA fix, i18n"},
		"applets before a join": {"", day + " - asset-register", one, day + applets},
	} {
		plan := &DailyReviewPush{Body: parentTestPRs, Count: 2, row: Row{"date": "2026-12-16", "parent_title": c.typed},
			before: dailyReviewState{Title: c.title, Body: c.body}}
		if got := plan.title(Config{DisplayName: "Alex"}); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
