package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"worklog/internal/shared/backend"
)

// moveMain puts a commit on GitHub's main from a second clone and fetches it
// into the fixture's clone, returning it.
func (f *rewriteFixture) moveMain(t *testing.T) string {
	other := filepath.Join(filepath.Dir(f.clone), "main-mover")
	gitT(t, filepath.Dir(f.clone), "clone", "--quiet", "-b", "main", f.remote, other)
	gitT(t, other, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "--quiet", "--allow-empty", "-m", "Main moved")
	gitT(t, other, "push", "--quiet", "origin", "main")
	gitT(t, f.clone, "fetch", "--quiet", "origin")
	return gitT(t, other, "rev-parse", "HEAD")
}

// A branch that merged main in (to settle a conflict) is rewritten along its
// own line: the merge is rebuilt on the rewritten commits with the same files
// and the same commit from main, and a logged commit after the merge gets its
// reference in the same force-push.
func TestWorklogRefsRewriteThroughAMergeFromMain(t *testing.T) {
	f := newRewriteFixture(t)
	mainNew := f.moveMain(t)
	gitT(t, f.clone, "merge", "--quiet", "--no-edit", "origin/main")
	merge := gitT(t, f.clone, "rev-parse", "HEAD")
	gitT(t, f.clone, "commit", "--quiet", "--allow-empty", "-m", "Commit D, after the merge")
	d := gitT(t, f.clone, "rev-parse", "HEAD")
	gitT(t, f.clone, "push", "--quiet", "origin", "feat")
	gitT(t, f.clone, "fetch", "--quiet", "origin")

	store := backend.NewStore(tempDir(t))
	made, err := store.AppendRows([]backend.Row{{"date": "2026-11-24", "type": "commit", "minutes": "60", "mode": "subissue",
		"issue": "rw-org/app#5185", "refs": "rw-org/app@" + backend.Short(f.a) + ",rw-org/app@" + backend.Short(d),
		"pushed_at": "2026-11-24T10:00:00", "issue_url": "https://github.com/rw-org/app/issues/6001"}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := backend.Config{RepoFolders: []string{filepath.Dir(f.clone)}}
	batches := backend.PlanWorklogRefs(cfg, made)
	if len(batches) != 1 || batches[0].Problem != "" {
		t.Fatalf("a merge from main should not stop the rewrite: %+v", batches)
	}
	b := batches[0]
	var subjects []string
	for _, c := range b.Commits {
		subjects = append(subjects, c.Subject)
	}
	if len(b.Commits) != 5 || b.Commits[3].Old != merge || len(b.Commits[3].Extra) != 1 || b.Commits[3].Extra[0] != mainNew {
		t.Fatalf("the branch's own line, with the merge keeping main's commit: %v %+v", subjects, b.Commits)
	}
	if len(b.Commits[0].Refs) != 1 || len(b.Commits[4].Refs) != 1 || len(b.Commits[3].Refs) != 0 {
		t.Fatalf("A and D gain the reference, the merge does not: %+v", b.Commits)
	}
	done, err := store.RunWorklogRefs(b)
	if err != nil {
		t.Fatal(err)
	}
	tip := gitT(t, f.remote, "rev-parse", "refs/heads/feat")
	if tip != done.NewRemote || tip != done.Commits[4].New {
		t.Fatalf("GitHub should end on the rewritten D, got %s", gitT(t, f.remote, "log", "--format=%s", "feat"))
	}
	for _, sha := range []string{done.Commits[0].New, done.Commits[4].New} {
		if msg := gitT(t, f.remote, "log", "-1", "--format=%B", sha); !strings.HasPrefix(msg, "Refs rw-org/app/issues/6001:\n") {
			t.Fatalf("logged commits should reference the Worklog:\n%s", msg)
		}
	}
	newMerge := done.Commits[3].New
	parents := strings.Fields(gitT(t, f.remote, "log", "-1", "--format=%P", newMerge))
	if len(parents) != 2 || parents[0] != done.Commits[2].New || parents[1] != mainNew {
		t.Fatalf("the merge should sit on the rewritten C and keep main's commit, parents %v", parents)
	}
	if gitT(t, f.remote, "rev-parse", newMerge+"^{tree}") != gitT(t, f.clone, "rev-parse", merge+"^{tree}") ||
		gitT(t, f.remote, "rev-parse", tip+"^{tree}") != gitT(t, f.clone, "rev-parse", d+"^{tree}") {
		t.Fatal("the files must be exactly as they were")
	}
	if gitT(t, f.remote, "log", "-1", "--format=%B", newMerge) != gitT(t, f.clone, "log", "-1", "--format=%B", merge) {
		t.Fatal("the merge's message is unchanged")
	}
	if gitT(t, f.clone, "rev-parse", "refs/heads/feat") != tip {
		t.Fatal("the local branch should move onto the rewritten commits")
	}
	rows, _ := store.ReadRows()
	want := "rw-org/app@" + backend.Short(done.Commits[0].New) + ",rw-org/app@" + backend.Short(done.Commits[4].New)
	if rows[0]["refs"] != want || rows[0]["ref_state"] != backend.RefComplete {
		t.Fatalf("the entry should point at both rewritten commits and be complete: %v", rows[0])
	}
}

// A merge that brings a commit being rewritten in again from another branch
// would leave the old commit in the branch beside its twin: stopped.
func TestWorklogRefsStopAtAMergeBringingTheOldCommitsBack(t *testing.T) {
	f := newRewriteFixture(t)
	gitT(t, f.clone, "branch", "side", f.a)
	gitT(t, f.clone, "update-ref", "refs/heads/side",
		gitT(t, f.clone, "commit-tree", f.a+"^{tree}", "-p", f.a, "-m", "Side work"))
	gitT(t, f.clone, "merge", "--quiet", "--no-edit", "--no-ff", "side")
	gitT(t, f.clone, "push", "--quiet", "origin", "feat")
	gitT(t, f.clone, "fetch", "--quiet", "origin")
	store, cfg, made := f.store(t, f.a)
	batches := backend.PlanWorklogRefs(cfg, made)
	if len(batches) != 1 || !strings.Contains(batches[0].Problem, "brings "+backend.Short(f.a)+" in again") {
		t.Fatalf("a merge bringing A back must stop the rewrite: %+v", batches)
	}
	_ = store
}
