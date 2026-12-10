package tests

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/logwork"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

const independentPrefixText = "Add Ad Hoc prefix"

func TestIndependentIssueTitleUsesTheSettingsName(t *testing.T) {
	cfg := backend.Config{DisplayName: "Alex"}
	r := backend.Row{"parent_title": "Fix login", "date": "2026-12-11", "independent_ad_hoc": "1"}
	if got := backend.IndependentIssueTitle(cfg, r); got != "Alex: 2026-12-11 - Ad Hocs: Fix login" {
		t.Fatalf("prefixed title = %q", got)
	}
	r["independent_ad_hoc"] = ""
	if got := backend.IndependentIssueTitle(cfg, r); got != "Fix login" {
		t.Fatalf("plain title = %q", got)
	}
}

func TestIndependentBatchPushesNumberedWorklogsUnderOneTask(t *testing.T) {
	t.Run("prefixed parent", func(t *testing.T) { checkIndependentBatch(t, true) })
	t.Run("plain parent", func(t *testing.T) { checkIndependentBatch(t, false) })
}

func checkIndependentBatch(t *testing.T, parentPrefixed bool) {
	t.Helper()
	const ref = "independent-tests/repo#42"
	const issueURL = "https://github.com/independent-tests/repo/issues/42"
	oldGh, oldPush := backend.Gh, backend.PushEntry
	t.Cleanup(func() { backend.Gh, backend.PushEntry = oldGh, oldPush })
	var parents, titles, resumes []string
	flagValue := func(args []string, flag string) string {
		i := slices.Index(args, flag)
		if i < 0 || i+1 == len(args) {
			t.Fatalf("missing %s in %v", flag, args)
		}
		return args[i+1]
	}
	backend.Gh = func(args []string, headers ...string) (string, error) {
		query := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(query, "api orgs/independent-tests/repos "):
			return "independent-tests/repo\n", nil
		case strings.HasPrefix(query, "api user "):
			return "elden", nil
		case strings.Contains(query, "filterBy:{createdBy:"):
			return `{"data":{"repository":{"issues":{"nodes":[]}}}}`, nil
		case strings.HasPrefix(query, "issue create "):
			parents = append(parents, flagValue(args, "--title"))
			if !strings.Contains(flagValue(args, "--body"), "worklog-entry:parent-") {
				t.Fatal("parent is missing its retry marker")
			}
			return issueURL, nil
		case strings.HasPrefix(query, "issue view "):
			return `{"id":"parent-task"}`, nil
		case strings.Contains(query, "issueTypes(first:"):
			return `{"data":{"organization":{"issueTypes":{"nodes":[{"id":"task-type","name":"Task"}]}}}}`, nil
		case strings.Contains(query, "updateIssueIssueType"):
			if !slices.Contains(args, "t=task-type") {
				t.Fatalf("parent has the wrong issue type: %v", args)
			}
			return `{}`, nil
		}
		return oldGh(args, headers...)
	}
	backend.PushEntry = func(_ backend.Config, issue, date, owner string, mins int, remarks, body, mode, resume, title string, _ ...func(backend.FetchProgress)) (backend.PushResult, error) {
		if issue != ref || mode != "subissue" || mins <= 0 || remarks == "" || backend.WorklogRemarks(body) != remarks {
			t.Fatalf("worklog filed against %s in mode %q: %d minutes, %q, %q", issue, mode, mins, remarks, body)
		}
		titles = append(titles, title)
		resumes = append(resumes, resume)
		return backend.PushResult{URL: backend.OrDefault(resume, fmt.Sprintf("https://github.com/independent-tests/repo/issues/%d", 42+len(titles)))}, nil
	}

	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	ui.Cfg = backend.Config{Repos: []string{"independent-tests"}, WorklogOwner: "team-elden", TitleCLI: "codex"}
	form := logwork.BuildLogTab(ui)
	ui.Win.SetContent(form)
	manualKindPicker(t, form).SetSelected("Independent")
	walk(form, func(o fyne.CanvasObject) {
		if pick, ok := o.(*shell.GoldSelect); ok && pick.PlaceHolder == "Repository" {
			pick.SetSelected("independent-tests/repo")
		}
	})
	tapButton(t, form, "Add worklog")
	entryByPlaceholder(form, "Leave blank to combine the worklog titles").SetText("Release prep")
	ui.Win.Resize(fyne.NewSize(680, 820))
	var worklogTitles, minutes, remarks []*widget.Entry
	var checks []*widget.Check
	var suggestions int
	walk(form, func(o fyne.CanvasObject) {
		switch v := o.(type) {
		case *widget.Entry:
			switch v.PlaceHolder {
			case "Title for this worklog":
				worklogTitles = append(worklogTitles, v)
			case "Worklog minutes":
				minutes = append(minutes, v)
			case "- what you did on this worklog":
				remarks = append(remarks, v)
			}
		case *widgets.ChoiceFeedback:
			if check, ok := v.Content.(*widget.Check); ok && check.Text == independentPrefixText {
				checks = append(checks, check)
			}
		case *widget.Button:
			if v.Text == "Suggest" {
				suggestions++
			}
		}
	})
	if len(worklogTitles) != 2 || len(minutes) != 2 || len(remarks) != 2 || len(checks) != 3 || suggestions < 3 {
		t.Fatalf("missing worklog controls: titles=%d minutes=%d remarks=%d checks=%d Suggest=%d",
			len(worklogTitles), len(minutes), len(remarks), len(checks), suggestions)
	}
	if !checks[0].Checked || checks[1].Checked || checks[2].Checked {
		t.Fatal("parent and child prefix defaults should be independent")
	}
	driver := fyne.CurrentApp().Driver()
	for i, title := range []string{"Prepare release notes", "Review release checklist"} {
		if size := minutes[i].Size(); size.Width < 100 ||
			driver.AbsolutePositionForObject(minutes[i]).Y+size.Height > driver.AbsolutePositionForObject(checks[i+1]).Y {
			t.Fatalf("worklog %d minutes field has size %v or overlaps its prefix checkbox", i+1, size)
		}
		worklogTitles[i].SetText(title)
		minutes[i].SetText("45")
		remarks[i].SetText("- " + title)
	}
	checks[0].SetChecked(parentPrefixed)
	checks[1].SetChecked(true)
	tapButton(t, form, "Save & push")

	readRows := func() []backend.Row {
		t.Helper()
		rows, err := ui.Store.ReadRows()
		if err != nil || len(rows) != 2 {
			t.Fatalf("expected two Independent entries, got %v: %v", rows, err)
		}
		return rows
	}
	rows := readRows()
	date := rows[0]["date"]
	wantParent := "Release prep"
	if parentPrefixed {
		wantParent = "Elden: " + date + " Ad Hoc: " + wantParent
	}
	if !slices.Equal(parents, []string{wantParent}) ||
		!slices.Equal(titles, []string{"Elden " + date + " Ad Hoc 1: Prepare release notes", "Review release checklist"}) {
		t.Fatalf("unexpected GitHub titles: parent %v, worklogs %v", parents, titles)
	}
	for _, row := range rows {
		if row["issue"] != ref || row["issue_url"] == "" || row["pushed_at"] == "" {
			t.Fatalf("worklog was not saved under the parent: %v", row)
		}
	}
	editor := logwork.RowEditor(ui, rows[1], func() {}, nil).All()
	check := independentPrefixCheck(t, editor)
	if check.Checked {
		t.Fatal("the second worklog inherited the first worklog's prefix choice")
	}
	check.SetChecked(true)
	tapButton(t, editor, "Save & push")
	if len(parents) != 1 || len(titles) != 3 || titles[2] != "Elden "+date+" Ad Hoc 2: Review release checklist" || resumes[2] != rows[1]["issue_url"] {
		t.Fatalf("expected an edit to the second worklog, got parents %v, worklogs %v, resumed %v", parents, titles, resumes)
	}
}

func independentPrefixCheck(t *testing.T, form fyne.CanvasObject) *widget.Check {
	t.Helper()
	var found *widget.Check
	walk(form, func(o fyne.CanvasObject) {
		if feedback, ok := o.(*widgets.ChoiceFeedback); ok {
			if check, ok := feedback.Content.(*widget.Check); ok && check.Text == independentPrefixText {
				found = check
			}
		}
	})
	if found == nil {
		t.Fatal("Independent is missing the Ad Hoc prefix checkbox")
	}
	return found
}
