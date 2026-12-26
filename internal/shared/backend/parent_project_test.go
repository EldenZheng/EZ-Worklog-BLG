package backend

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// A Worklog goes on its parent's board. A parent in no project is put in the
// one Settings names first, on the first push and on a retry alike.
func TestAParentInNoProjectIsAddedToTheOneInSettings(t *testing.T) {
	const fields = `"fields":{"nodes":[{"id":"date","name":"Worklog (Date)"},{"id":"owner","name":"Worklog Owner"},{"id":"mins","name":"Worklog (mins)"},{"id":"remarks","name":"Worklog (Remarks)"},
 {"id":"reported","name":"Worklog Reported(mins)","isIssueField":true,"issueField":{"id":"reported-field","name":"Worklog Reported(mins)"}},
 {"id":"status","name":"Status","options":[{"id":"done","name":"Done"}]}]}`
	worklogDone := []string{"add worklog", "worklog-item date", "worklog-item owner", "worklog-item mins", "worklog-item remarks", "worklog-item status"}
	const added = "The parent issue was in no project, so it was added to Operations."
	for i, c := range []struct {
		name, in, resume string
		settings         bool
		fail             string
		writes           []string
		note, problem    string
	}{
		{name: "first push", settings: true, writes: append([]string{"create", "add parent"}, worklogDone...), note: added},
		{name: "retry", resume: "/repo/issues/2", settings: true, writes: append([]string{"add parent"}, worklogDone...), note: added},
		{name: "parent cannot be added", settings: true, fail: "add parent", writes: append([]string{"create"}, worklogDone...), note: "could not be added to Operations: no access"},
		{name: "parent in a project", in: `{"id":"parent-item","project":{"id":"board","title":"Operations",` + fields + `}}`, settings: true, writes: append([]string{"create"}, worklogDone...)},
		{name: "no project in Settings", writes: []string{"create"}, problem: "Settings"},
	} {
		t.Run(c.name, func(t *testing.T) {
			old := Gh
			t.Cleanup(func() { Gh = old })
			org := fmt.Sprintf("parent-project-tests-%d", i)
			var writes []string
			minutes := 0
			Gh = func(args []string, _ ...string) (string, error) {
				q := strings.Join(args, " ")
				write := func(name string) error {
					if name == c.fail {
						return errors.New("no access")
					}
					writes = append(writes, name)
					return nil
				}
				switch {
				case strings.Contains(q, "subIssues(first:"):
					under := ""
					if c.resume != "" {
						under = fmt.Sprintf(`{"id":"worklog","number":2,"url":"https://github.com/%s/repo/issues/2"}`, org)
					}
					return fmt.Sprintf(`{"data":{"repository":{"issue":{"id":"parent","url":"https://github.com/%s/repo/issues/1","subIssues":{"nodes":[%s]},"projectItems":{"nodes":[%s]}}}}}`, org, under, c.in), nil
				case strings.Contains(q, "projectV2(number:$number)"):
					if c.in != "" || pushFieldArg(args, "login") != org || pushFieldArg(args, "number") != "9" {
						t.Errorf("read the project %v", args)
					}
					return `{"data":{"owner":{"projectV2":{"id":"board","number":9,"title":"Operations",` + fields + `}}}}`, nil
				case strings.Contains(q, "addProjectV2ItemById"):
					if pushFieldArg(args, "p") != "board" {
						t.Errorf("added to the wrong project: %v", args)
					}
					what := pushFieldArg(args, "c")
					if err := write("add " + what); err != nil {
						return "", err
					}
					return `{"data":{"addProjectV2ItemById":{"item":{"id":"` + what + `-item"}}}}`, nil
				case strings.HasPrefix(q, "issue create "):
					return "https://github.com/" + org + "/repo/issues/2", write("create")
				case strings.HasPrefix(q, "issue view "):
					return `{"id":"worklog"}`, nil
				case strings.HasPrefix(q, "issue edit "), strings.Contains(q, "addSubIssue"), strings.Contains(q, "updateIssueIssueType"):
					return `{}`, nil
				case strings.Contains(q, "issueTypes(first:"):
					return `{"data":{"organization":{"issueTypes":{"nodes":[{"id":"worklog-type","name":"Worklog"}]}}}}`, nil
				case strings.Contains(q, "issueFields(first:"):
					return `{"data":{"organization":{"issueFields":{"nodes":[{"id":"reported-field","name":"Worklog Reported(mins)","dataType":"NUMBER"}]}}}}`, nil
				case strings.Contains(q, "setIssueFieldValue"):
					minutes++
					return `{}`, nil
				case strings.HasPrefix(q, "project item-edit "):
					return `{}`, write(pushFieldArg(args, "--id") + " " + pushFieldArg(args, "--field-id"))
				case strings.Contains(q, "fieldValueByName"):
					return `{"data":{"node":{"fieldValueByName":{"name":"Done"}}}}`, nil
				}
				t.Fatalf("unexpected GitHub call: %v", args)
				return "", nil
			}
			cfg, resume := Config{}, ""
			if c.settings {
				cfg.ProjectURL = "https://github.com/orgs/" + org + "/projects/9"
			}
			if c.resume != "" {
				resume = "https://github.com/" + org + c.resume
			}
			res, err := pushEntry(cfg, org+"/repo#1", WorkDate(time.Now()), "team-alex", 60, "- notes", "", "subissue", resume, "")
			if err != nil || minutes != 1 || res.URL == "" {
				t.Fatalf("push: %+v, %v; minutes set %d times", res, err, minutes)
			}
			if !slices.Equal(writes, c.writes) {
				t.Errorf("wrote %q, want %q", writes, c.writes)
			}
			if said := strings.Join(res.Notes, "\n"); !strings.Contains(said, c.note) || c.note == "" && strings.Contains(said, "project") {
				t.Errorf("notes %q", res.Notes)
			}
			if said := strings.Join(res.Problems, "\n"); res.Complete() != (c.problem == "") || !strings.Contains(said, c.problem) {
				t.Errorf("problems %q", res.Problems)
			}
		})
	}
}
