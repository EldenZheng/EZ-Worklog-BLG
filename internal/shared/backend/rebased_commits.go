package backend

import (
	"strings"
	"time"
)

// Commits the user rebased or amended after logging them.
//
// Git gives a rebased commit a new ID, so an entry saved before the rebase
// names a commit that is gone, and its new copy would turn up as work not
// logged yet. Git keeps the author time, though: that and the repo say which
// new commit an old one became, with the title to tell apart commits made in
// the same second. The fetch then points the entry, or the ignored commit, at
// the new one, as remapRewrite does for the app's own rewrites.
//
// Only a commit that is gone is followed. One still on a branch beside its
// copy was cherry-picked, and the copy stays listed.

// commitMove is a logged or ignored commit that was rebased: Old is gone, and
// New took its place.
type commitMove struct{ Repo, Old, New string }

// authoredAt is what a rebase leaves alone: the repo and the author time.
type authoredAt struct {
	repo string
	at   int64
}

func authoredKey(repo, stamp string) (authoredAt, bool) {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(stamp))
	if err != nil {
		return authoredAt{}, false
	}
	return authoredAt{strings.ToLower(strings.TrimSpace(repo)), t.Unix()}, true
}

func shortKey(sha string) string { return Short(strings.ToLower(strings.TrimSpace(sha))) }

// rebasedCommits pairs the logged and ignored commits that a rebase replaced
// with the fetched commits that replaced them. commits is what the fetch found
// from since on, and complete whether it read everything it asked for. Nothing
// is changed; followRebases records the moves.
func (s *Store) rebasedCommits(commits []Commit, since time.Time, complete bool) []commitMove {
	rows, err := s.ReadRows()
	if err != nil {
		return nil
	}
	ignored, err := s.IgnoredShas()
	if err != nil {
		return nil
	}
	done := loggedShas(rows)

	// fresh is the fetched commits no entry names, by repo and author time.
	fetched, seen := map[string]bool{}, map[string]bool{}
	fresh := map[authoredAt][]Commit{}
	freshShas := map[string][]string{}
	for _, c := range commits {
		fetched[shortKey(c.Sha)] = true
	}
	for _, c := range commits {
		key := CommitRef{Repo: c.Repo, Sha: shortKey(c.Sha)}.Key()
		when, ok := authoredKey(c.Repo, c.Time)
		if !ok || seen[key] || done[c.Sha] || c.Worklog != "" || IsMergeCommit(c) {
			continue
		}
		seen[key] = true
		fresh[when] = append(fresh[when], c)
		freshShas[when.repo] = append(freshShas[when.repo], c.Sha)
	}
	if len(fresh) == 0 {
		return nil
	}

	// missing is the saved commits the fetch did not find, by repo. The value
	// is the author time where the entry itself says it. A merged commit is on
	// GitHub for good, so no rebase replaced it.
	missing := map[string]map[string]string{}
	miss := func(repo, sha, stamp string) {
		sha = shortKey(sha)
		if sha == "" || fetched[sha] || len(freshShas[repo]) == 0 {
			return
		}
		if missing[repo] == nil {
			missing[repo] = map[string]string{}
		}
		if missing[repo][sha] == "" {
			missing[repo][sha] = stamp
		}
	}
	for _, r := range rows {
		refs := UnmergedRefs(r)
		stamp := ""
		if len(RowCommitRefs(r)) == 1 {
			stamp = r["commit_time"]
		}
		for _, c := range refs {
			miss(strings.ToLower(strings.TrimSpace(c.Repo)), c.Sha, stamp)
		}
	}
	// ignored.json does not say which repo a commit is of; its clone does.
	for sha := range ignored {
		for repo := range freshShas {
			miss(repo, strings.TrimPrefix(sha, KeptKey("")), "")
		}
	}

	var moves []commitMove
	for repo, shas := range missing {
		moves = append(moves, s.rebasedInRepo(repo, shas, freshShas[repo], fresh, since, complete)...)
	}
	return moves
}

// cloneCommit is what a clone knows of a commit.
type cloneCommit struct {
	when    authoredAt
	subject string
}

// rebasedInRepo is rebasedCommits for one repo: missing is its saved commits
// the fetch did not find, and freshShas the fetched ones no entry names.
func (s *Store) rebasedInRepo(repo string, missing map[string]string, freshShas []string,
	fresh map[authoredAt][]Commit, since time.Time, complete bool) []commitMove {
	ask := append([]string(nil), freshShas...)
	for sha := range missing {
		ask = append(ask, sha)
	}
	var dirs []string
	var known []map[string]cloneCommit
	for _, c := range s.lastClones() {
		if strings.EqualFold(c.repo, repo) {
			dirs = append(dirs, c.dir)
			known = append(known, commitsInClone(c.dir, repo, ask))
		}
	}

	// old is the missing commits sharing their author time with a fresh one.
	old := map[authoredAt]map[string]string{}
	for sha, stamp := range missing {
		when, ok := authoredKey(repo, stamp)
		subject := ""
		for _, k := range known {
			if c, has := k[sha]; has {
				when, subject, ok = c.when, c.subject, true
				break
			}
		}
		if !ok || len(fresh[when]) == 0 {
			continue
		}
		if old[when] == nil {
			old[when] = map[string]string{}
		}
		old[when][sha] = subject
	}

	// gone reports whether before was replaced by after. The clone the rebase
	// was made in has both, and knows if a branch still holds the old one.
	// Without such a clone the fetch decides, when it would have found it.
	gone := func(before, after string, when authoredAt) bool {
		both := false
		for i, k := range known {
			_, hasOld := k[before]
			_, hasNew := k[shortKey(after)]
			if !hasOld || !hasNew {
				continue
			}
			both = true
			if on, err := git(dirs[i], "for-each-ref", "--contains", before, "--count=1",
				"--format=%(refname)", "refs/heads/", "refs/remotes/"); err == nil && on == "" {
				return true
			}
		}
		return !both && complete && when.at >= since.Unix()
	}

	var moves []commitMove
	for when, shas := range old {
		for sha, subject := range shas {
			after := replacementOf(subject, fresh[when], len(shas))
			if after != "" && gone(sha, after, when) {
				moves = append(moves, commitMove{Repo: repo, Old: sha, New: after})
			}
		}
	}
	return moves
}

// replacementOf picks which of the fresh commits authored in the same second
// replaced the one titled subject: the only one with its title, or the only one
// there is when nothing else competes for it (an amend can change the title).
func replacementOf(subject string, fresh []Commit, olds int) string {
	match, matches := "", 0
	for _, c := range fresh {
		if subject != "" && CommitSubject(c) == subject {
			match = c.Sha
			matches++
		}
	}
	if matches == 1 {
		return match
	}
	if len(fresh) == 1 && olds == 1 {
		return fresh[0].Sha
	}
	return ""
}

// commitsInClone reads which of shas the clone at dir has, by short ID. A
// commit a rebase left behind is still there until git cleans it up.
func commitsInClone(dir, repo string, shas []string) map[string]cloneCommit {
	found := map[string]cloneCommit{}
	localScanSlots <- struct{}{}
	defer func() { <-localScanSlots }()
	out, err := Git(dir, nil, strings.Join(shas, "\n")+"\n", "log", "--no-walk=unsorted", "--ignore-missing", "--stdin",
		"--format=%H%x1f%aI%x1f%B%x1e")
	if err != nil {
		return found
	}
	for _, rec := range strings.Split(out, "\x1e") {
		f := strings.SplitN(strings.TrimLeft(rec, "\n"), "\x1f", 3)
		if len(f) != 3 {
			continue
		}
		if when, ok := authoredKey(repo, f[1]); ok {
			first, _, _ := strings.Cut(f[2], "\n")
			found[shortKey(f[0])] = cloneCommit{when, CommitSubject(Commit{Message: first, Full: f[2]})}
		}
	}
	return found
}

// followRebases points the saved entries and ignored commits at the commits
// that replaced theirs.
func (s *Store) followRebases(moves []commitMove) error {
	if len(moves) == 0 {
		return nil
	}
	return s.remapCommits(func(repo, sha string) string {
		for _, m := range moves {
			if m.Old == shortKey(sha) && (repo == "" || strings.EqualFold(repo, m.Repo)) {
				return m.New
			}
		}
		return ""
	})
}

// settleRebases carries what is known of a commit over to its copy in done and
// skip, the logged and the ignored commits, so the pending list has each piece
// of work once: for moves, and for a branch rebased here but not pushed yet,
// where GitHub lists the old commits and the clone the new ones. Of those two
// GitHub's is the one listed, as for any commit in both places.
func settleRebases(commits []Commit, moves []commitMove, done, skip map[string]bool) {
	carry := func(from, to string) {
		done[to] = done[to] || done[from]
		skip[to] = skip[to] || skip[from]
		if skip[KeptKey(from)] {
			skip[KeptKey(to)] = true
		}
	}
	for _, m := range moves {
		carry(m.Old, m.New)
	}
	type place struct {
		when            authoredAt
		branch, subject string
	}
	at := func(c Commit) (place, bool) {
		when, ok := authoredKey(c.Repo, c.Time)
		return place{when, strings.TrimPrefix(c.Branch, "refs/heads/"), CommitSubject(c)}, ok && c.Branch != ""
	}
	onGitHub := map[place]Commit{}
	for _, c := range commits {
		if p, ok := at(c); ok && !c.Local {
			onGitHub[p] = c
		}
	}
	for _, c := range commits {
		if p, ok := at(c); ok && c.Local {
			if pushed, both := onGitHub[p]; both {
				carry(c.Sha, pushed.Sha)
				done[c.Sha] = true
			}
		}
	}
}
