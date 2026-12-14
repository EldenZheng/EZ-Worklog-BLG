package backend

import (
	"strings"
	"testing"
	"time"
)

func TestBranchActivityReusesOnlyUnchangedListings(t *testing.T) {
	old := Gh
	defer func() { Gh = old }()
	calls := 0
	Gh = func(args []string, headers ...string) (string, error) {
		calls++
		if calls == 1 {
			return "", GhErr("offline")
		}
		return `{"ref":"refs/heads/work","at":"2026-12-11T10:00:00Z","kind":"push"}`, nil
	}
	store := NewStore(t.TempDir())
	start := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	push := start.Add(34 * time.Hour)
	const repo = "exampleorg/app"
	store.activeBranches(repo, "me", start, push)
	for range 2 {
		names, err := store.activeBranches(repo, "me", start, push)
		if err != "" || len(names) != 1 || names[0] != "work" {
			t.Fatalf("branches %v, error %s", names, err)
		}
	}
	if calls != 2 {
		t.Fatalf("expected a retry then a cache hit, got %d calls", calls)
	}
	push = push.Add(time.Minute)
	store.activeBranches(repo, "me", start, push)
	store.activeBranches(repo, "other", start, push)
	store.activeBranches(repo, "other", start.Add(time.Hour), push)
	store.activeBranches(repo, "other", start.Add(time.Hour), time.Time{})
	if calls != 6 {
		t.Fatalf("push, author, date or unknown listing reused old results: %d calls", calls)
	}
}

func TestWorklogLookupAlsoSuppliesPendingTitle(t *testing.T) {
	const ref = "title-probe/app#42"
	old := Gh
	defer func() { Gh = old; worklogRefMu.Lock(); delete(worklogRefCache, ref); worklogRefMu.Unlock() }()
	Gh = func(args []string, headers ...string) (string, error) {
		if !strings.Contains(strings.Join(args, " "), "title") {
			t.Fatal("missing title in worklog query")
		}
		return `{"data":{"r0":{"issue":{"title":"Build updates"}}}}`, nil
	}
	lookupWorklogRefs([]string{ref})
	info, ok := LinkedIssueInfo(ref)
	if !ok || info.Title != "Build updates" || info.URL != "https://github.com/title-probe/app/issues/42" {
		t.Fatalf("wrong batched title: %+v", info)
	}
}

func TestPartialWorklogResponseKeepsValidIssuesWithoutRetryingBatch(t *testing.T) {
	old := Gh
	refs := []string{"partial-probe/app#11", "partial-probe/app#12", "partial-probe/app#13"}
	defer func() {
		Gh = old
		worklogRefMu.Lock()
		defer worklogRefMu.Unlock()
		for _, ref := range refs {
			delete(worklogRefCache, ref)
		}
	}()
	calls := 0
	Gh = func(args []string, headers ...string) (string, error) {
		calls++
		return "", &GhError{msg: "Could not resolve to an Issue", partial: `{
 "data":{"r0":{"issue":{"title":"Valid","issueType":{"name":"Worklog"},"parent":{"url":"https://github.com/partial-probe/app/issues/22"}}},"r1":{"issue":null},"r2":null},
 "errors":[{"type":"NOT_FOUND","path":["r1","issue"]},{"type":"FORBIDDEN","path":["r2"]}]}`}
	}
	commits := []Commit{{Issue: refs[0]}, {Issue: refs[1]}, {Issue: refs[2]}}
	ResolveWorklogRefs(commits)
	if calls != 1 || commits[0].Worklog != refs[0] || commits[0].Issue != "partial-probe/app#22" {
		t.Fatalf("calls %d, commits %+v", calls, commits)
	}
	if _, ok := worklogRefCache[refs[1]]; !ok {
		t.Fatal("missing issue will be fetched again")
	}
	if _, ok := worklogRefCache[refs[2]]; ok {
		t.Fatal("inaccessible repo cached as missing")
	}
}

func TestQualifiedRefDoesNotAlsoQueryTheCommitRepo(t *testing.T) {
	refs := commitIssueRefs(Commit{Repo: "org/app", Full: "Refs org/tracker#42 and #15"})
	if strings.Join(refs, ",") != "org/tracker#42,org/app#15" {
		t.Fatalf("refs %v", refs)
	}
}

func TestActivityScanStartsBeforeEventFeedCompletes(t *testing.T) {
	old := Gh
	defer func() { Gh = old }()
	activity := make(chan struct{}, 1)
	Gh = func(args []string, headers ...string) (string, error) {
		switch args[1] {
		case "orgs/exampleorg/repos":
			return `{"name":"exampleorg/app","at":"2026-12-11T12:00:00Z"}`, nil
		case "repos/exampleorg/app/activity":
			activity <- struct{}{}
		case "users/me/events":
			select {
			case <-activity:
			case <-time.After(3 * time.Second):
				t.Error("activity waited for events")
			}
		}
		return "", nil
	}
	start := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	_, _, err := NewStore(t.TempDir()).gatherAuthorCommits(Config{GithubAuthor: "me", Repos: []string{"exampleorg"}}, start, start.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
}

func TestCommitProgressWithLateBranches(t *testing.T) {
	old := Gh
	defer func() { Gh = old }()
	early := make(chan struct{})
	Gh = func(args []string, headers ...string) (string, error) {
		switch args[1] {
		case "orgs/exampleorg/repos":
			return `{"name":"exampleorg/app","at":"2026-12-11T12:00:00Z"}`, nil
		case "repos/exampleorg/app/activity":
			return `{"ref":"refs/heads/first","at":"2026-12-11T10:00:00Z","kind":"push"}`, nil
		case "repos/exampleorg/app/commits":
			close(early)
		case "users/me/events":
			// Discovery is still running when the first branch is scanned.
			select {
			case <-early:
			case <-time.After(3 * time.Second):
				t.Error("first scan blocked on discovery")
			}
			return `{"repo":"exampleorg/second","at":"2026-12-11T12:00:00Z","ref":"refs/heads/late","type":"PushEvent"}`, nil
		case "repos/exampleorg/second/activity":
			return `{"ref":"refs/heads/late","at":"2026-12-11T12:00:00Z","kind":"push"}
{"ref":"refs/heads/another","at":"2026-12-11T11:00:00Z","kind":"push"}`, nil
		}
		return "", nil
	}
	var updates []FetchProgress
	_, errs, err := NewStore(t.TempDir()).FetchWeekCommits(Config{GithubAuthor: "me", Repos: []string{"exampleorg"}}, "2026-12-11", "2026-12-11", func(p FetchProgress) { updates = append(updates, p) })
	if err != nil || len(errs) > 0 {
		t.Fatalf("fetch: %v, %v", err, errs)
	}
	var stages []string
	last := 0
	for _, p := range updates {
		if p.Total != 100 || p.Done < last || p.Done > 100 {
			t.Fatalf("progress went backwards or out of range: %+v", updates)
		}
		if len(stages) == 0 || stages[len(stages)-1] != p.Stage {
			stages = append(stages, p.Stage)
		}
		last = p.Done
	}
	if last != 100 || updates[0].Done != 0 || strings.Join(stages, "/") != "Discovering repositories and branches/Checking repository activity/Scanning commits/Resolving linked issues" {
		t.Fatalf("incomplete fetch progress: %+v", updates)
	}
}
