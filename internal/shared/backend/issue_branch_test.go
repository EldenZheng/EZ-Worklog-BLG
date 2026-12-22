package backend

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIssueBranchNames(t *testing.T) {
	for link, want := range map[string]string{
		"https://github.com/acme/tracker/issues/42":                "acme/tracker/issues/42",
		"https://github.com/acme/tracker/issues/42#issuecomment-1": "acme/tracker/issues/42",
		"https://github.com/acme/app/pull/7":                       "",
		"":                                                         "",
	} {
		if got := IssueBranch(link); got != want {
			t.Errorf("%q gives %q", link, got)
		}
	}
	link := "https://github.com/acme/tracker/issues/42"
	for branch, on := range map[string]bool{"acme/tracker/issues/42": true, "Acme/tracker/issues/42-2": true, "acme/tracker/issues/421": false, "main": false} {
		if OnIssueBranch(branch, link) != on {
			t.Errorf("%s counts as the issue's: %v", branch, !on)
		}
	}
}

// issueClone is a clone whose GitHub remote is a folder here, with a commit that
// was never pushed. made is run in place of GitHub making a branch at a commit.
func issueClone(t *testing.T, made func(remote, branch, commit string) (string, error)) (dir, remote string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	remote, dir = filepath.Join(root, "acme", "app.git"), filepath.Join(root, "app")
	for _, d := range []string{remote, dir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	testGit(t, remote, "init", "--bare", "-b", "main")
	testGit(t, dir, "init", "-b", "main")
	testGit(t, dir, "remote", "add", "origin", "https://github.com/acme/app.git")
	testGit(t, dir, "config", "url."+filepath.ToSlash(root)+"/.insteadOf", "https://github.com/")
	testGit(t, dir, "commit", "--allow-empty", "-m", "pushed")
	testGit(t, dir, "push", "-u", "origin", "main")
	testGit(t, dir, "commit", "--allow-empty", "-m", "only here")
	old := Gh
	t.Cleanup(func() { Gh = old })
	Gh = func(args []string, _ ...string) (string, error) {
		q := strings.Join(args, " ")
		if strings.Contains(q, "createLinkedBranch") {
			if pushFieldArg(args, "i") != "ISSUE" || pushFieldArg(args, "r") != "CODE" {
				t.Errorf("asked for %v", args)
			}
			return made(remote, pushFieldArg(args, "b"), pushFieldArg(args, "o"))
		}
		return `{"data":{"issue":{"issue":{"id":"ISSUE"}},"code":{"id":"CODE"}}}`, nil
	}
	return dir, remote
}

const testIssue = "https://github.com/acme/tracker/issues/42"

func TestIssueBranchIsMadeOnGitHubAndFollowed(t *testing.T) {
	dir, remote := issueClone(t, func(remote, branch, commit string) (string, error) {
		_, err := git(remote, "branch", branch, commit)
		return `{"data":{"createLinkedBranch":{"linkedBranch":{"ref":{"name":"x"}}}}}`, err
	})
	writeTestFile(t, filepath.Join(dir, "a.txt"), "not committed")
	branch := IssueBranch(testIssue)
	if err := SwitchToIssueBranch(dir, branch); err != nil {
		t.Fatal(err)
	}
	if note, err := LinkIssueBranch(dir, branch, testIssue); err != nil || note != "" {
		t.Fatal(note, err)
	}
	if got := CloneBranch(dir); got != branch {
		t.Errorf("on %q", got)
	}
	if got := testGit(t, dir, "log", "-1", "--format=%s"); got != "only here" {
		t.Errorf("the branch starts from %q", got)
	}
	// GitHub's starts from what it has: nothing was pushed for the user.
	if got := testGit(t, remote, "log", "-1", "--format=%s", branch); got != "pushed" {
		t.Errorf("GitHub's branch is at %q", got)
	}
	if got := testGit(t, dir, "rev-parse", "--abbrev-ref", "@{u}"); got != "origin/"+branch {
		t.Errorf("it follows %q", got)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "a.txt")); strings.TrimSpace(string(raw)) != "not committed" {
		t.Errorf("the uncommitted file holds %q", raw)
	}
	// Again, from another clone's point of view: it is there, so it is used.
	if note, err := LinkIssueBranch(dir, branch, testIssue); err != nil || !strings.Contains(note, "already on GitHub") {
		t.Error(note, err)
	}
}

// A second chat about the issue, and a branch only GitHub has.
func TestWorktreeOnTheIssueBranch(t *testing.T) {
	dir, remote := issueClone(t, nil)
	branch := IssueBranch(testIssue)
	testGit(t, remote, "branch", branch, "main")
	first, _, err := NewWorktree(dir, "issue-42-total", branch)
	if err != nil {
		t.Fatal(err)
	}
	if got := CloneBranch(first); got != branch || filepath.Base(first) != "issue-42-total" {
		t.Errorf("%s is on %q", first, got)
	}
	if got := testGit(t, first, "rev-parse", "--abbrev-ref", "@{u}"); got != "origin/"+branch {
		t.Errorf("it follows %q", got)
	}
	second, _, err := NewWorktree(dir, "issue-42-total", branch)
	if err != nil {
		t.Fatal(err)
	}
	if got := CloneBranch(second); got != branch+"-2" || filepath.Base(second) != "issue-42-total-2" {
		t.Errorf("%s is on %q", second, got)
	}
	// Its folder gone, the branch is checked out again with its work.
	testGit(t, second, "commit", "--allow-empty", "-m", "work")
	testGit(t, dir, "worktree", "remove", second)
	third, _, err := NewWorktree(dir, "issue-42-total", branch)
	if err != nil {
		t.Fatal(err)
	}
	if got := testGit(t, third, "log", "-1", "--format=%s"); got != "work" {
		t.Errorf("the branch lost its work: %q", got)
	}
}

func TestIssueBranchNotMadeOnGitHub(t *testing.T) {
	dir, _ := issueClone(t, func(_, _, _ string) (string, error) {
		return `{"data":{"createLinkedBranch":{"linkedBranch":null}}}`, nil
	})
	branch := IssueBranch(testIssue)
	if err := SwitchToIssueBranch(dir, branch); err != nil {
		t.Fatal(err)
	}
	if _, err := LinkIssueBranch(dir, branch, testIssue); err == nil {
		t.Error("a refusal passed for a branch")
	}
	Gh = func([]string, ...string) (string, error) { return "", errors.New("offline") }
	if _, err := LinkIssueBranch(dir, branch, testIssue); err == nil || err.Error() != "offline" {
		t.Error(err)
	}
}
