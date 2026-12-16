package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"worklog/internal/shared/backend"
)

// rebaseFixture is the rewrite fixture with one commit, W, on its own branch
// and on GitHub, main moved on under it, and a GitHub that lists what the
// fixture's remote really holds.
type rebaseFixture struct {
	*rewriteFixture
	cfg backend.Config
	w   string
}

func commitAt(t *testing.T, dir, name, msg string, at time.Time) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(msg+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "add", name)
	gitT(t, dir, "commit", "--quiet", "--date="+at.Format(time.RFC3339), "-m", msg)
	return gitT(t, dir, "rev-parse", "HEAD")
}

func newRebaseFixture(t *testing.T) *rebaseFixture {
	f := &rebaseFixture{rewriteFixture: newRewriteFixture(t)}
	f.cfg = backend.Config{GithubAuthor: "dev", LookbackDays: 3, Repos: []string{"rw-org/app"},
		RepoFolders: []string{filepath.Dir(f.clone)}}
	gitT(t, f.clone, "stash", "--quiet")
	gitT(t, f.clone, "checkout", "--quiet", "-b", "work", "main")
	f.w = commitAt(t, f.clone, "w.txt", "User profile work", time.Now().Add(-time.Hour))
	gitT(t, f.clone, "push", "--quiet", "-u", "origin", "work")
	f.moveMain(t)

	offline := backend.Gh
	backend.Gh = func(args []string, more ...string) (string, error) {
		joined := strings.Join(args, " ")
		now := time.Now().UTC().Format(time.RFC3339)
		switch {
		case strings.Contains(joined, "users/dev/events"):
			return `{"at":"` + now + `","type":"PushEvent","repo":"rw-org/app","ref":"refs/heads/work"}`, nil
		case strings.Contains(joined, "repos/rw-org/app/commits "):
			branch := "main"
			for _, a := range args {
				if name, ok := strings.CutPrefix(a, "sha="); ok {
					branch = name
				}
			}
			return f.remoteCommits(t, branch), nil
		case strings.Contains(joined, "repos/rw-org/app/activity"):
			return "", nil
		}
		return offline(args, more...)
	}
	return f
}

func (f *rebaseFixture) remoteCommits(t *testing.T, branch string) string {
	out, err := exec.Command("git", "-C", f.remote, "log", "--format=%h%x1f%aI%x1f%B%x1e", "--abbrev=7", branch).Output()
	if err != nil {
		return "[]"
	}
	list := []map[string]string{}
	for _, rec := range strings.Split(string(out), "\x1e") {
		if p := strings.SplitN(strings.TrimSpace(rec), "\x1f", 3); len(p) == 3 {
			list = append(list, map[string]string{"sha": p[0], "date": p[1], "message": p[2]})
		}
	}
	data, err := json.Marshal(list)
	if err != nil {
		t.Error(err)
	}
	return string(data)
}

// draft saves an unpushed entry for shas.
func (f *rebaseFixture) draft(t *testing.T, store *backend.Store, shas ...string) {
	t.Helper()
	var refs []string
	for _, sha := range shas {
		refs = append(refs, "rw-org/app@"+backend.Short(sha))
	}
	if _, err := store.AppendRows([]backend.Row{{"date": backend.WorkDate(time.Now()), "type": "commit", "minutes": "180",
		"mode": "subissue", "issue": "rw-org/app#1990", "refs": strings.Join(refs, ",")}}); err != nil {
		t.Fatal(err)
	}
}

func (f *rebaseFixture) rebase(t *testing.T) string {
	t.Helper()
	gitT(t, f.clone, "rebase", "--quiet", "origin/main")
	return gitT(t, f.clone, "rev-parse", "HEAD")
}

// pending is the IDs the fetch lists as work titled title, ignored ones apart.
func (f *rebaseFixture) pending(t *testing.T, store *backend.Store, title string) (live, ignored []string) {
	t.Helper()
	res, err := store.FetchPending(f.cfg)
	if err != nil || len(res.Errors) > 0 {
		t.Fatalf("fetch: %v %v", err, res.Errors)
	}
	for _, g := range res.Groups {
		for _, c := range g.Commits {
			if c.Message != title {
				continue
			}
			if g.Ignored {
				ignored = append(ignored, c.Sha)
			} else {
				live = append(live, c.Sha)
			}
		}
	}
	return live, ignored
}

func refsIn(t *testing.T, store *backend.Store) string {
	t.Helper()
	rows, err := store.ReadRows()
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %v, %v", rows, err)
	}
	return rows[0]["refs"]
}

const workTitle = "User profile work"

// The reported bug: a draft saved, its branch rebased and force-pushed, and the
// rebased commit back on the list as work not logged yet.
func TestDraftFollowsItsCommitThroughARebase(t *testing.T) {
	f := newRebaseFixture(t)
	store := backend.NewStore(tempDir(t))
	f.draft(t, store, f.w)
	after := f.rebase(t)
	if after == f.w {
		t.Fatal("the fixture's rebase changed nothing")
	}

	// Not pushed yet: GitHub still has the old commit, so the entry keeps it,
	// and the new one in the clone is not more work.
	if live, _ := f.pending(t, store, workTitle); len(live) != 0 {
		t.Fatalf("a rebase not pushed yet listed %v", live)
	}
	if got := refsIn(t, store); got != "rw-org/app@"+backend.Short(f.w) {
		t.Fatalf("the entry should keep GitHub's commit until the push: %s", got)
	}

	gitT(t, f.clone, "push", "--quiet", "--force", "origin", "work")
	day := backend.WorkDate(time.Now().Add(-time.Hour))
	before, err := store.UnloggedCommitsOn(f.cfg, day)
	if err != nil {
		t.Fatal(err)
	}
	if got := refsIn(t, store); got != "rw-org/app@"+backend.Short(f.w) {
		t.Fatalf("counting must change nothing: %s", got)
	}
	if live, _ := f.pending(t, store, workTitle); len(live) != 0 {
		t.Fatalf("the rebased commit is logged already, listed %v", live)
	}
	if got := refsIn(t, store); got != "rw-org/app@"+backend.Short(after) {
		t.Fatalf("the entry should name the rebased commit %s: %s", backend.Short(after), got)
	}
	if now, err := store.UnloggedCommitsOn(f.cfg, day); err != nil || now != before {
		t.Fatalf("the count before the entry moved was %d, after it %d, %v", before, now, err)
	}
}

// A commit on no clone is followed from the entry's own commit time.
func TestDraftFollowsARebaseWithoutAClone(t *testing.T) {
	f := newRebaseFixture(t)
	store := backend.NewStore(tempDir(t))
	f.draft(t, store, f.w)
	rows, _ := store.ReadRows()
	stamp := gitT(t, f.clone, "log", "-1", "--format=%aI", f.w)
	if filled, err := store.FillCommitTimes(map[string]string{backend.CommitTimeKey("rw-org/app", f.w): stamp}); err != nil || filled != 1 {
		t.Fatalf("no commit time on %v: %d, %v", rows, filled, err)
	}
	after := f.rebase(t)
	gitT(t, f.clone, "push", "--quiet", "--force", "origin", "work")
	f.cfg.RepoFolders = nil
	if live, _ := f.pending(t, store, workTitle); len(live) != 0 {
		t.Fatalf("listed %v", live)
	}
	if got := refsIn(t, store); got != "rw-org/app@"+backend.Short(after) {
		t.Fatalf("entry on %s, want %s", got, backend.Short(after))
	}
}

// Amending is the same: a new ID, and here a new title, for the same work.
func TestDraftFollowsAnAmendedCommit(t *testing.T) {
	f := newRebaseFixture(t)
	store := backend.NewStore(tempDir(t))
	f.draft(t, store, f.w)
	gitT(t, f.clone, "commit", "--quiet", "--amend", "-m", "Retitled")
	after := gitT(t, f.clone, "rev-parse", "HEAD")
	gitT(t, f.clone, "push", "--quiet", "--force", "origin", "work")
	if live, _ := f.pending(t, store, "Retitled"); len(live) != 0 {
		t.Fatalf("listed %v", live)
	}
	if got := refsIn(t, store); got != "rw-org/app@"+backend.Short(after) {
		t.Fatalf("entry on %s, want %s", got, backend.Short(after))
	}
}

// Commits made in the same second are told apart by title, and only the logged
// one is taken off the list.
func TestRebaseKeepsUnloggedCommitsOfTheSameSecondListed(t *testing.T) {
	f := newRebaseFixture(t)
	store := backend.NewStore(tempDir(t))
	at, err := time.Parse(time.RFC3339, gitT(t, f.clone, "log", "-1", "--format=%aI", f.w))
	if err != nil {
		t.Fatal(err)
	}
	commitAt(t, f.clone, "x.txt", "Other work", at)
	gitT(t, f.clone, "push", "--quiet", "origin", "work")
	f.draft(t, store, f.w)
	other := f.rebase(t)
	gitT(t, f.clone, "push", "--quiet", "--force", "origin", "work")

	if live, _ := f.pending(t, store, "Other work"); len(live) != 1 || live[0] != backend.Short(other) {
		t.Fatalf("the unlogged commit must stay listed once, got %v", live)
	}
	if live, _ := f.pending(t, store, workTitle); len(live) != 0 {
		t.Fatalf("listed %v", live)
	}
	if got := refsIn(t, store); got != "rw-org/app@"+backend.Short(gitT(t, f.clone, "rev-parse", "HEAD^")) {
		t.Fatalf("entry on the wrong commit: %s", got)
	}
}

// A cherry-picked commit has the same author time, but the first one is still
// on its branch: both are real, so the entry stays and the copy is listed.
func TestCherryPickIsNotTakenForARebase(t *testing.T) {
	f := newRebaseFixture(t)
	store := backend.NewStore(tempDir(t))
	f.draft(t, store, f.w)
	gitT(t, f.clone, "checkout", "--quiet", "-b", "hotfix", "origin/main")
	gitT(t, f.clone, "cherry-pick", f.w)
	pick := gitT(t, f.clone, "rev-parse", "HEAD")
	if live, _ := f.pending(t, store, workTitle); len(live) != 1 || live[0] != backend.Short(pick) {
		t.Fatalf("want the cherry-pick %s listed, got %v", backend.Short(pick), live)
	}
	if got := refsIn(t, store); got != "rw-org/app@"+backend.Short(f.w) {
		t.Fatalf("the entry must stay on its own commit: %s", got)
	}
}

// An ignored commit stays ignored after a rebase.
func TestIgnoredCommitStaysIgnoredThroughARebase(t *testing.T) {
	f := newRebaseFixture(t)
	store := backend.NewStore(tempDir(t))
	if err := store.SetIgnored(backend.Short(f.w), true); err != nil {
		t.Fatal(err)
	}
	after := f.rebase(t)
	gitT(t, f.clone, "push", "--quiet", "--force", "origin", "work")
	live, ignored := f.pending(t, store, workTitle)
	if len(live) != 0 || len(ignored) != 1 || ignored[0] != backend.Short(after) {
		t.Fatalf("listed %v, ignored %v, want %s ignored", live, ignored, backend.Short(after))
	}
	set, err := store.IgnoredShas()
	if err != nil || !set[backend.Short(after)] || set[backend.Short(f.w)] {
		t.Fatalf("ignored.json should name the rebased commit only: %v, %v", set, err)
	}
}

// A branch rebased before anything was logged, and not pushed, lists its
// commit once.
func TestUnpushedRebaseListsUnloggedWorkOnce(t *testing.T) {
	f := newRebaseFixture(t)
	store := backend.NewStore(tempDir(t))
	f.rebase(t)
	if live, _ := f.pending(t, store, workTitle); len(live) != 1 || live[0] != backend.Short(f.w) {
		t.Fatalf("want GitHub's %s once, got %v", backend.Short(f.w), live)
	}
}
