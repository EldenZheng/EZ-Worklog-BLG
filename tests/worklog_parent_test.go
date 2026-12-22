package tests

import (
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"worklog/internal/menus/logwork"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// Pushing a meeting or a bulk review from Saved locally files its Worklog
// under a parent Task, named after the meeting or the typed parent title.
func TestPushingAMeetingOrBulkReviewAddsItsParentTask(t *testing.T) {
	for _, c := range []struct {
		row  backend.Row
		want string
	}{
		{backend.Row{"type": backend.KindMeeting, "meeting_title": "Sprint planning", "remarks": "- plan"}, "Meeting: " + shell.Today() + " - Sprint planning"},
		{backend.Row{"type": backend.KindBulkReview, "remarks": reviewFirst, "parent_title": "Customer and accounts fixes"}, shell.Today() + " Code Reviews: Customer and accounts fixes"},
	} {
		t.Run(c.row["type"], func(t *testing.T) {
			ui := weekUI(t)
			defer fyne.CurrentApp().Quit()
			oldGh, oldPush, oldInline := backend.Gh, backend.PushEntry, shell.RunAsyncInline
			shell.RunAsyncInline = true
			t.Cleanup(func() { backend.Gh, backend.PushEntry, shell.RunAsyncInline = oldGh, oldPush, oldInline })
			org := "parent-ui-" + strings.ReplaceAll(c.row["type"], "_", "-")
			var created []string
			attached := false
			backend.Gh = func(args []string, headers ...string) (string, error) {
				q := strings.Join(args, " ")
				switch {
				case strings.Contains(q, "parent{url title body}"):
					return `{"data":{"repository":{"issue":{"id":"worklog","parent":null}}}}`, nil
				case strings.Contains(q, "projectItems(first:20)"):
					return `{"data":{"repository":{"issue":{"url":"https://github.com/` + org + `/tasks/issues/1","body":""}}}}`, nil
				case strings.HasPrefix(q, "api user"):
					return "alex", nil
				case strings.Contains(q, "filterBy:{createdBy:"):
					return `{"data":{"repository":{"issues":{"nodes":[]}}}}`, nil
				case strings.HasPrefix(q, "issue create "):
					created = append(created, args[slices.Index(args, "--title")+1])
					return "https://github.com/" + org + "/tasks/issues/2", nil
				case strings.HasPrefix(q, "issue view "):
					return `{"id":"task"}`, nil
				case strings.Contains(q, "issueTypes(first:"):
					return `{"data":{"organization":{"issueTypes":{"nodes":[{"id":"task-type","name":"Task"}]}}}}`, nil
				case strings.Contains(q, "addSubIssue"):
					attached = strings.Contains(q, "p=task") && strings.Contains(q, "c=worklog")
				}
				return `{}`, nil
			}
			backend.PushEntry = func(_ backend.Config, _, _, _ string, _ int, _, _, mode, _, _ string, _ ...func(backend.FetchProgress)) (backend.PushResult, error) {
				if mode != "issue" {
					t.Fatalf("the Worklog keeps its own issue, got mode %q", mode)
				}
				return backend.PushResult{URL: "https://github.com/" + org + "/tasks/issues/1", ItemID: "item"}, nil
			}
			row := backend.Row{"date": shell.Today(), "minutes": "30", "mode": "issue", "owner": "team-alex", "issue": org + "/tasks#1"}
			for k, v := range c.row {
				row[k] = v
			}
			if _, err := ui.Store.AppendRows([]backend.Row{row}); err != nil {
				t.Fatal(err)
			}
			logwork.DrawRecent(ui)
			push := buttonNamed(ui.RecentBox, "Push")
			if push == nil {
				push = buttonNamed(ui.WeekBox, "Push")
			}
			if push == nil {
				t.Fatal("the saved entry needs a push button")
			}
			test.Tap(push)
			rows, err := ui.Store.ReadRows()
			if err != nil || len(rows) != 1 || rows[0]["pushed_at"] == "" {
				t.Fatalf("not pushed: %v %v", rows, err)
			}
			if len(created) != 1 || !strings.HasSuffix(created[0], c.want) || !attached {
				t.Fatalf("parents created %q, attached %v", created, attached)
			}
		})
	}
}

// The parent title is typed on the Bulk Review sheet, and edited there later.
func TestBulkReviewSheetKeepsItsParentTitle(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	const placeholder = "Leave blank to name the applets reviewed"
	made, err := ui.Store.AppendRows([]backend.Row{{"type": backend.KindBulkReview, "date": shell.Today(), "minutes": "10", "mode": "issue",
		"issue_body": "https://github.com/exampleorg/accounts/pull/16 (10m)\n- checked", "remarks": "https://github.com/exampleorg/accounts/pull/16 (10m)",
		"parent_title": "Accounts fix"}})
	if err != nil {
		t.Fatal(err)
	}
	form := logwork.RowEditor(ui, made[0], func() {}, func() {}).All()
	ui.Win.SetContent(form)
	entry := entryByPlaceholder(form, placeholder)
	if entry.Text != "Accounts fix" {
		t.Fatalf("editor opened with %q", entry.Text)
	}
	entry.SetText("Accounts rounding fix")
	tapButton(t, form, "Save")
	rows, err := ui.Store.ReadRows()
	if err != nil || rows[0]["parent_title"] != "Accounts rounding fix" {
		t.Fatalf("saved %q: %v", rows[0]["parent_title"], err)
	}
}
