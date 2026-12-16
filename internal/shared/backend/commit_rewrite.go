package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Adding a Worklog's reference to the commits it logs.
//
// The worklog SOP has the commit for a piece of work reference its Worklog
// sub-issue. A commit pushed before its Worklog existed (a log dated for a later
// day, say) gets the reference afterwards: its message is rewritten in the
// user's own clone and the branch is force-pushed. A commit not pushed yet
// gets it before it reaches GitHub, and the branch is then pushed plainly.
//
// The rewrite never checks anything out. Each commit is recreated with
// commit-tree from its own tree, so files, the index and uncommitted edits are
// untouched whichever branch is checked out; only messages, and so commit IDs,
// change. Only the part of the branch already on GitHub, up to its newest
// logged commit, is pushed, with a lease
// on the tip read just before, and the local branch moves only if it is still
// where it was. Every step is written to a journal first, so a retry picks up
// where an interrupted run stopped instead of starting over.

// Git runs git in dir and returns its stdout. A variable so tests can watch it.
var Git = RunGit

// GitTimeout bounds one git call; a fetch or push over a slow line is the
// longest of them.
const GitTimeout = 3 * time.Minute

// RunGit is the real runner behind Git. env is added to the environment and
// stdin, when not empty, is fed to the command.
func RunGit(dir string, env []string, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), GitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	hideConsole(cmd)
	cmd.Env = append(os.Environ(), env...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("git %s did not finish within %s", args[0], GitTimeout)
	}
	if err != nil {
		var ee *exec.Error
		if errors.As(err, &ee) {
			return "", errors.New("git was not found on PATH")
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("git %s: %s", args[0], msg)
	}
	return out.String(), nil
}

func git(dir string, args ...string) (string, error) {
	out, err := Git(dir, nil, "", args...)
	return strings.TrimSpace(out), err
}

// ---- finding the user's clones ----

var remoteRepoRe = regexp.MustCompile(`(?i)github\.com[:/]+([\w.-]+)/([\w.-]+?)(?:\.git)?/?$`)

// RepoFromRemote reads owner/repo off a GitHub remote URL, https or ssh.
func RepoFromRemote(url string) string {
	m := remoteRepoRe.FindStringSubmatch(strings.TrimSpace(url))
	if m == nil {
		return ""
	}
	return m[1] + "/" + m[2]
}

// RepoClones maps each GitHub repository (lowercase owner/repo) to its first
// clone in folders (see cloneDirs for where clones are looked for). The
// remote's configured URL is read as written, so a URL rewritten by insteadOf
// still names the repository it stands for.
func RepoClones(folders []string) map[string]string {
	clones := map[string]string{}
	for _, c := range cloneList(folders) {
		if _, seen := clones[strings.ToLower(c.repo)]; !seen {
			clones[strings.ToLower(c.repo)] = c.dir
		}
	}
	return clones
}

// ClonesOf maps each GitHub repository (lowercase owner/repo) to every clone
// of it in folders, in the order found. A library can be cloned inside
// several projects, and a commit is only in the one it was made in.
func ClonesOf(folders []string) map[string][]string {
	clones := map[string][]string{}
	for _, c := range cloneList(folders) {
		key := strings.ToLower(c.repo)
		clones[key] = append(clones[key], c.dir)
	}
	return clones
}

// cloneHolding picks, of the clones of one repository, the one sha was made
// in: the first with a local branch that holds it, else the first that has
// it at all, else the first. Nothing is fetched.
func cloneHolding(dirs []string, sha string) string {
	if len(dirs) == 1 {
		return dirs[0]
	}
	has := ""
	for _, dir := range dirs {
		full, err := git(dir, "rev-parse", "--verify", "--quiet", sha+"^{commit}")
		if err != nil || full == "" {
			continue
		}
		if on, _ := git(dir, "for-each-ref", "--contains", full, "--count=1", "--format=%(refname)", "refs/heads/"); on != "" {
			return dir
		}
		if has == "" {
			has = dir
		}
	}
	if has != "" {
		return has
	}
	return dirs[0]
}

type repoClone struct{ repo, dir string }

// cloneSearchDepth is how far below a repo folder clones are looked for: deep
// enough for a library cloned inside a project's clone, such as
// <project>/micro-fe/projects/<library>.
const cloneSearchDepth = 4

// cloneSearchLimit caps the folders looked at under one repo folder, so a
// folder set too high (a whole drive) cannot stall the scan.
const cloneSearchLimit = 20000

// skipCloneSearch is a folder never searched for clones: hidden ones such as
// .git, dependencies and build output.
func skipCloneSearch(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch strings.ToLower(name) {
	case "node_modules", "bower_components", "vendor", "dist", "build", "out", "bin", "obj", "target", "coverage", "tmp":
		return true
	}
	return false
}

// cloneDirs is every folder holding a .git (a directory, or the file of a
// submodule or worktree) among folders and the folders up to
// cloneSearchDepth below each, one repo folder after another and the
// shallowest first within each, so a clone directly inside still wins over
// one nested deeper.
func cloneDirs(folders []string) []string {
	var dirs []string
	seen := map[string]bool{}
	for _, folder := range folders {
		folder = strings.TrimSpace(folder)
		if folder == "" {
			continue
		}
		level, looked := []string{folder}, 0
		for depth := 0; len(level) > 0; depth++ {
			var next []string
			for _, dir := range level {
				key := strings.ToLower(filepath.Clean(dir))
				if seen[key] {
					continue
				}
				seen[key] = true
				if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
					dirs = append(dirs, dir)
				}
				if depth == cloneSearchDepth || looked >= cloneSearchLimit {
					continue
				}
				looked++
				entries, err := os.ReadDir(dir)
				if err != nil {
					continue
				}
				for _, e := range entries {
					if e.IsDir() && !skipCloneSearch(e.Name()) {
						next = append(next, filepath.Join(dir, e.Name()))
					}
				}
			}
			level = next
		}
	}
	return dirs
}

// cloneList is every clone in folders with the repository it is of, in the
// order cloneDirs finds them, so the first clone of a repository wins as
// before. The remotes share the small local-scan budget with git log reads,
// so a folder with many clones does not launch a core's worth of git
// processes at startup.
func cloneList(folders []string) []repoClone {
	dirs := cloneDirs(folders)
	repos := make([]string, len(dirs))
	var wg sync.WaitGroup
	for i, dir := range dirs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			localScanSlots <- struct{}{}
			defer func() { <-localScanSlots }()
			if url, err := git(dir, "config", "--get", "remote.origin.url"); err == nil {
				repos[i] = RepoFromRemote(url)
			}
		}()
	}
	wg.Wait()
	var out []repoClone
	for i, repo := range repos {
		if repo != "" {
			out = append(out, repoClone{repo, dirs[i]})
		}
	}
	return out
}

// ---- which entries need their refs ----

// Reference states of an entry whose commits must reference its Worklog.
const (
	RefIncomplete = "incomplete" // not added yet; ref_note says why
	RefLocalSync  = "local-sync" // on GitHub; the local branch still has the old commits
	RefComplete   = "complete"   // every commit references the Worklog
)

// refsLockedNote ends the note of an entry whose commits can never be changed:
// already on the default branch, or in a merged pull request.
const refsLockedNote = "cannot be changed."

// branchMergedNote ends the note earlier versions left on every entry of a
// branch when any pull request from a branch of that name had merged. A branch
// used again after its pull request merged holds commits that are in none, so
// the note says nothing about the entry's own commits and Add refs is offered.
const branchMergedNote = "'s pull request is already merged, so its commits " + refsLockedNote

// RefNote is why r's commits do not name its Worklog yet, or "" when there is
// no reason to show.
func RefNote(r Row) string {
	if strings.HasSuffix(r["ref_note"], branchMergedNote) {
		return ""
	}
	return r["ref_note"]
}

// RefsLocked reports whether r's commits can never get its Worklog's
// reference because they are already merged: found by the rewrite after the
// push, or before it when every commit is in merged_refs (merged_commits.go).
func RefsLocked(r Row) bool {
	if r["ref_state"] == RefIncomplete && strings.HasSuffix(RefNote(r), refsLockedNote) {
		return true
	}
	return SOPApplies(r["date"]) && !RowIsLegacy(r) && r["ref_state"] != RefComplete && AllRefsMerged(r)
}

// NeedsWorklogRefs reports whether r's commits still have to be given its
// Worklog's reference: an SOP entry pushed with commits, not legacy.
func NeedsWorklogRefs(r Row) bool {
	return SOPApplies(r["date"]) && !RowIsLegacy(r) && strings.TrimSpace(r["refs"]) != "" &&
		r["pushed_at"] != "" && WorklogRef(r["issue_url"]) != "" &&
		(r["ref_state"] == "" || r["ref_state"] == RefIncomplete) && RowPushMode(r) == "subissue" &&
		len(UnmergedRefs(r)) > 0
}

// ---- the plan for one branch ----

// RewriteCommit is one commit of a batch, in order, oldest first.
type RewriteCommit struct {
	Old     string   `json:"old"`
	New     string   `json:"new,omitempty"`
	Subject string   `json:"subject"`
	Refs    []string `json:"refs,omitempty"` // Worklogs this commit gains, as owner/repo#N
	// Replaces is the issues the Worklogs are filed under. A Refs line at the
	// top of the message naming one of them gives way to the Worklog's, so a
	// commit keeps one Refs line instead of stacking a second.
	Replaces []string `json:"replaces,omitempty"`
	// Extra is a merge commit's other parents, kept as they are: only the
	// branch's own line (each commit's first parent) is rewritten.
	Extra []string `json:"extra,omitempty"`
}

// RewriteBatch is every commit to rewrite on one branch, and the journal entry
// for doing it. Problem, when set, is why it cannot be done; the entries are
// left incomplete with that note.
type RewriteBatch struct {
	ID        string          `json:"id"`
	Repo      string          `json:"repo"`
	Dir       string          `json:"dir"`
	Branch    string          `json:"branch"`
	OldRemote string          `json:"old_remote"`
	OldLocal  string          `json:"old_local,omitempty"`
	NewRemote string          `json:"new_remote,omitempty"`
	NewLocal  string          `json:"new_local,omitempty"`
	Sign      bool            `json:"sign,omitempty"`
	Commits   []RewriteCommit `json:"commits"`
	RowIDs    []string        `json:"row_ids"`
	Stage     string          `json:"stage"` // built, pushed, local-sync
	// PushOld is the commit whose rewritten twin is pushed as GitHub's tip.
	// Empty in journals written before it: GitHub's old tip, as then.
	PushOld string `json:"push_old,omitempty"`
	Problem string `json:"-"`
	// Done is a batch whose commits name their Worklogs already: nothing to
	// rewrite, and its entries are complete.
	Done bool `json:"-"`
}

// Short is a commit ID as the app stores it.
func Short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

type refTarget struct {
	repo, sha, worklog, rowID string
	parent                    string // the issue the Worklog is filed under
}

// PlanWorklogRefs works out, branch by branch, what adding the references of
// rows' Worklogs to their commits would rewrite. It fetches each clone first,
// and stops a branch (Problem) when the rewrite would not be safe.
func PlanWorklogRefs(cfg Config, rows []Row) []RewriteBatch {
	byRepo := map[string][]refTarget{}
	var repos []string
	for _, r := range rows {
		if !NeedsWorklogRefs(r) {
			continue
		}
		worklog := strings.TrimPrefix(WorklogRef(r["issue_url"]), "Refs ")
		// Merged commits are left as they are: the Worklog links them.
		for _, c := range UnmergedRefs(r) {
			repo := c.Repo
			key := strings.ToLower(repo)
			if byRepo[key] == nil {
				repos = append(repos, key)
			}
			byRepo[key] = append(byRepo[key], refTarget{repo: repo, sha: c.Sha, worklog: worklog, rowID: r["id"], parent: r["issue"]})
		}
	}
	sort.Strings(repos)
	clones := ClonesOf(cfg.RepoFolders)
	var batches []RewriteBatch
	for _, key := range repos {
		targets := byRepo[key]
		dirs := clones[key]
		if len(dirs) == 0 {
			batches = append(batches, RewriteBatch{Repo: targets[0].repo, RowIDs: rowIDsOf(targets),
				Problem: fmt.Sprintf("No clone of %s in Settings > Repo folders.", targets[0].repo)})
			continue
		}
		// Each commit is rewritten in the clone it was made in, so that
		// clone's branch moves with GitHub's.
		var order []string
		byDir := map[string][]refTarget{}
		for _, t := range targets {
			dir := cloneHolding(dirs, t.sha)
			if byDir[dir] == nil {
				order = append(order, dir)
			}
			byDir[dir] = append(byDir[dir], t)
		}
		for _, dir := range order {
			batches = append(batches, planRepo(dir, targets[0].repo, byDir[dir])...)
		}
	}
	return batches
}

func rowIDsOf(targets []refTarget) []string {
	var ids []string
	seen := map[string]bool{}
	for _, t := range targets {
		if !seen[t.rowID] {
			seen[t.rowID] = true
			ids = append(ids, t.rowID)
		}
	}
	return ids
}

func planRepo(dir, repo string, targets []refTarget) []RewriteBatch {
	stop := func(ts []refTarget, branch, why string) RewriteBatch {
		return RewriteBatch{Repo: repo, Dir: dir, Branch: branch, RowIDs: rowIDsOf(ts), Problem: why}
	}
	if _, err := git(dir, "fetch", "--quiet", "origin"); err != nil {
		return []RewriteBatch{stop(targets, "", "Could not fetch "+repo+": "+err.Error())}
	}
	def := defaultBranch(dir)
	type found struct {
		full string
		t    refTarget
	}
	byBranch := map[string][]found{}
	pushedBranch := map[string]bool{}
	var branches []string
	var batches []RewriteBatch
	for _, t := range targets {
		full, err := git(dir, "rev-parse", "--verify", "--quiet", t.sha+"^{commit}")
		if err != nil || full == "" {
			batches = append(batches, stop([]refTarget{t}, "", fmt.Sprintf("Commit %s is not in the clone at %s.", t.sha, dir)))
			continue
		}
		if def != "" {
			if _, err := git(dir, "merge-base", "--is-ancestor", full, "refs/remotes/origin/"+def); err == nil {
				batches = append(batches, stop([]refTarget{t}, def, fmt.Sprintf("Commit %s is already on %s, so it %s", t.sha, def, refsLockedNote)))
				continue
			}
		}
		out, _ := git(dir, "for-each-ref", "--contains", full, "--format=%(refname)", "refs/remotes/origin/")
		var on []string
		for _, ref := range strings.Fields(out) {
			name := strings.TrimPrefix(ref, "refs/remotes/origin/")
			if name != "HEAD" && name != def {
				on = append(on, name)
			}
		}
		onGitHub := len(on) > 0
		if !onGitHub {
			// Not pushed yet: the local branch that holds it, if just one.
			out, _ := git(dir, "for-each-ref", "--contains", full, "--format=%(refname:short)", "refs/heads/")
			on = strings.Fields(out)
		}
		switch len(on) {
		case 0:
			batches = append(batches, stop([]refTarget{t}, "", fmt.Sprintf("Commit %s is on no branch on GitHub or in the clone.", t.sha)))
			continue
		case 1:
		default:
			batches = append(batches, stop([]refTarget{t}, "", fmt.Sprintf("Commit %s is on several branches (%s); rewriting one would leave the others behind.", t.sha, strings.Join(on, ", "))))
			continue
		}
		if byBranch[on[0]] == nil {
			branches = append(branches, on[0])
		}
		byBranch[on[0]] = append(byBranch[on[0]], found{full, t})
		// A branch with any of its commits on GitHub is rewritten as one,
		// and its unpushed commits after GitHub's tip go along.
		pushedBranch[on[0]] = pushedBranch[on[0]] || onGitHub
	}
	sort.Strings(branches)
	// Merged commits go first: an entry that also has a commit still to be
	// given its reference then ends on that commit's outcome, not locked.
	var locked []RewriteBatch
	for _, branch := range branches {
		mergedIn := map[string]string{}
		if pushedBranch[branch] {
			var fulls []string
			for _, f := range byBranch[branch] {
				fulls = append(fulls, f.full)
			}
			var err error
			if mergedIn, err = mergedPulls(dir, repo, branch, fulls); err != nil {
				var ts []refTarget
				for _, f := range byBranch[branch] {
					ts = append(ts, f.t)
				}
				batches = append(batches, stop(ts, branch, "Could not check whether the commits on "+branch+" are merged: "+err.Error()))
				continue
			}
		}
		var ts []refTarget
		refs := map[string][]string{}
		parents := map[string][]string{}
		for _, f := range byBranch[branch] {
			if pr := mergedIn[f.full]; pr != "" {
				locked = append(locked, stop([]refTarget{f.t}, branch, fmt.Sprintf("Commit %s is in pull request #%s, already merged, so it %s", f.t.sha, pr, refsLockedNote)))
				continue
			}
			ts = append(ts, f.t)
			if f.t.parent != "" && !containsFold(parents[f.full], f.t.parent) {
				parents[f.full] = append(parents[f.full], f.t.parent)
			}
			if !containsFold(refs[f.full], f.t.worklog) {
				refs[f.full] = append(refs[f.full], f.t.worklog)
			}
		}
		if len(ts) == 0 {
			continue
		}
		// A commit that already names its Worklog (typed in by hand, or
		// rewritten before) gains nothing.
		for full, wanted := range refs {
			msg, _ := Git(dir, nil, "", "log", "-1", "--format=%B", full)
			var missing []string
			for _, ref := range wanted {
				if !MessageNamesIssue(msg, ref) {
					missing = append(missing, ref)
				}
			}
			if len(missing) == 0 {
				delete(refs, full)
			} else {
				refs[full] = missing
			}
		}
		if len(refs) == 0 {
			batches = append(batches, RewriteBatch{Repo: repo, Dir: dir, Branch: branch, RowIDs: rowIDsOf(ts), Done: true})
			continue
		}
		plan := planBranch
		if !pushedBranch[branch] {
			plan = func(dir, repo, branch string, refs map[string][]string) (RewriteBatch, string) {
				return planLocalBranch(dir, repo, branch, def, refs)
			}
		}
		b, why := plan(dir, repo, branch, refs)
		if why != "" {
			batches = append(batches, stop(ts, branch, why))
			continue
		}
		for i := range b.Commits {
			if len(b.Commits[i].Refs) > 0 {
				b.Commits[i].Replaces = parents[b.Commits[i].Old]
			}
		}
		b.RowIDs = rowIDsOf(ts)
		batches = append(batches, b)
	}
	return append(locked, batches...)
}

// mergedPulls maps each of fulls that went into a merged pull request from
// branch to that pull request's number. A merged pull request from a branch of
// the same name is not enough: the branch may have been used again since, and
// its new commits can still be changed. The commit has to be in what was
// merged, so it is looked for in the history of the pull request's last commit.
func mergedPulls(dir, repo, branch string, fulls []string) (map[string]string, error) {
	out, err := Gh([]string{"pr", "list", "--repo", repo, "--head", branch, "--state", "merged",
		"--json", "number,headRefOid", "--jq", `.[] | "\(.number) \(.headRefOid)"`})
	if err != nil {
		return nil, err
	}
	merged := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		number, head, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			return nil, fmt.Errorf("unexpected answer from GitHub: %s", line)
		}
		// GitHub keeps a pull request's commits after its branch moves on or
		// is deleted; the clone may never have had them.
		if _, err := git(dir, "cat-file", "-e", head+"^{commit}"); err != nil {
			if _, err := git(dir, "fetch", "--quiet", "origin", "refs/pull/"+number+"/head"); err != nil {
				return nil, fmt.Errorf("could not fetch pull request #%s: %w", number, err)
			}
		}
		for _, full := range fulls {
			if _, err := git(dir, "merge-base", "--is-ancestor", full, head); err == nil {
				merged[full] = number
			}
		}
	}
	return merged, nil
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func defaultBranch(dir string) string {
	if out, err := git(dir, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		return strings.TrimPrefix(out, "refs/remotes/origin/")
	}
	for _, name := range []string{"main", "master"} {
		if _, err := git(dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+name); err == nil {
			return name
		}
	}
	return ""
}

// planBranch checks one branch and lists the commits from the oldest target to
// the tip. refs maps each target's full ID to the Worklogs it gains.
func planBranch(dir, repo, branch string, refs map[string][]string) (RewriteBatch, string) {
	b := RewriteBatch{Repo: repo, Dir: dir, Branch: branch}
	// Escaped: a # in the name (owner/repo#12) would end the address there.
	if out, err := Gh([]string{"api", "repos/" + repo + "/branches/" + pathRef(branch), "--jq", ".protected"}); err != nil {
		return b, "Could not check whether " + branch + " is protected: " + err.Error()
	} else if strings.TrimSpace(out) == "true" {
		return b, branch + " is a protected branch."
	}
	return planRange(dir, b, refs, true)
}

// planLocalBranch plans a branch whose commits to rewrite are all still only
// in the clone. Nothing on GitHub changes: the branch is pushed afterwards
// with its new commits on top of what GitHub has, an ordinary push. Never the
// default branch: work goes there by pull request, not by the app pushing it.
func planLocalBranch(dir, repo, branch, def string, refs map[string][]string) (RewriteBatch, string) {
	b := RewriteBatch{Repo: repo, Dir: dir, Branch: branch}
	if def != "" && branch == def {
		return b, "These commits are on " + branch + ", the default branch, and not pushed yet. Push them yourself."
	}
	return planRange(dir, b, refs, false)
}

// planRange lists the commits from the oldest target to the tip of the local
// branch (or GitHub's, with no local one) and picks how far to push. onGitHub
// says the branch must be on GitHub already.
func planRange(dir string, b RewriteBatch, refs map[string][]string, onGitHub bool) (RewriteBatch, string) {
	branch := b.Branch
	if busy := operationInProgress(dir); busy != "" {
		return b, busy
	}
	remote, err := git(dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch)
	if err != nil || remote == "" {
		if onGitHub {
			return b, branch + " is not on GitHub any more."
		}
		remote = ""
	}
	b.OldRemote = remote
	local, _ := git(dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if local != "" {
		if remote != "" {
			if _, err := git(dir, "merge-base", "--is-ancestor", remote, local); err != nil {
				return b, "Your local " + branch + " and GitHub's have diverged. Pull it first."
			}
		}
		b.OldLocal = local
	}
	tip := OrDefault(local, remote)
	if tip == "" {
		return b, branch + " is not in the clone any more."
	}
	// The oldest target is the one with the most commits after it.
	oldest, most := "", -1
	for full := range refs {
		out, err := git(dir, "rev-list", "--count", full+".."+tip)
		if err != nil {
			return b, "Could not read " + branch + ": " + err.Error()
		}
		var n int
		fmt.Sscanf(out, "%d", &n)
		if n > most {
			oldest, most = full, n
		}
	}
	base, err := git(dir, "rev-parse", "--verify", "--quiet", oldest+"^")
	if err != nil || base == "" {
		return b, "Commit " + Short(oldest) + " is the first in its repository and cannot be rewritten here."
	}
	// The branch's own line, each commit's first parent: a merge from
	// another branch (main merged in to settle a conflict) is rebuilt on the
	// rewritten line with the same files, and what it merged in is left as it is.
	commits, why := firstParentLine(dir, branch, base, tip, oldest)
	if why != "" {
		return b, why
	}
	for _, c := range commits {
		c.Refs = refs[c.Old]
		b.Commits = append(b.Commits, c)
	}
	for full := range refs {
		if !b.hasCommit(full) {
			return b, "Commit " + Short(full) + " came into " + branch + " through a merge from another branch, so it cannot be rewritten here."
		}
	}
	// GitHub's tip is rewritten with the rest, or lies under them; one that a
	// merge brought in from the side would drop off GitHub's branch.
	if remote != "" && !b.hasCommit(remote) {
		if _, err := git(dir, "merge-base", "--is-ancestor", remote, base); err != nil {
			return b, "GitHub's " + branch + " came into your local one through a merge. Pull it with --rebase first."
		}
	}
	if out, _ := git(dir, "config", "--bool", "commit.gpgsign"); out == "true" {
		b.Sign = true
	}
	b.choosePush()
	return b, ""
}

// firstParentLine lists the commits from just after from up to to, oldest
// first, following each commit's first parent: the branch's own line. A merge
// on it keeps its other parents in Extra. Problem (named after name) when the
// line does not run back to from, or when a merge brings oldest, the first
// commit to be rewritten, in again from the side: the old commits would then
// stay in the branch beside their rewritten twins.
func firstParentLine(dir, name, from, to, oldest string) ([]RewriteCommit, string) {
	out, err := git(dir, "rev-list", "--reverse", "--first-parent", "--parents", from+".."+to)
	if err != nil {
		return nil, "Could not read " + name + ": " + err.Error()
	}
	var line []RewriteCommit
	prev := from
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		if len(f) < 2 || f[1] != prev {
			return nil, fmt.Sprintf("The commits on %s after %s came in through a merge from another branch, so they cannot be rewritten here.", name, Short(from))
		}
		for _, side := range f[2:] {
			if _, err := git(dir, "merge-base", "--is-ancestor", oldest, side); err == nil {
				return nil, fmt.Sprintf("A merge on %s brings %s in again from another branch; rewriting it would leave the old commits there too.", name, Short(oldest))
			}
		}
		subject, _ := git(dir, "log", "-1", "--format=%s", f[0])
		line = append(line, RewriteCommit{Old: f[0], Subject: subject, Extra: f[2:]})
		prev = f[0]
	}
	return line, ""
}

// choosePush sets PushOld, the commit whose rewritten twin becomes GitHub's
// tip: GitHub's own tip, or the newest commit gaining a reference when that
// one is past it, so a logged commit not pushed yet goes up with its
// reference. Unlogged commits after it stay only in the clone.
func (b *RewriteBatch) choosePush() {
	at := -1
	for i, c := range b.Commits {
		if c.Old == b.OldRemote {
			at = i
		}
	}
	for i, c := range b.Commits {
		if len(c.Refs) > 0 && i > at {
			at = i
		}
	}
	if at >= 0 {
		b.PushOld = b.Commits[at].Old
	}
}

// Unpushed reports whether every commit gaining a reference is past GitHub's
// tip: nothing on GitHub is rewritten, and the push only adds commits.
func (b RewriteBatch) Unpushed() bool {
	for _, c := range b.Commits {
		if c.Old == b.OldRemote {
			return false
		}
	}
	return true
}

func (b RewriteBatch) hasCommit(full string) bool {
	for _, c := range b.Commits {
		if c.Old == full {
			return true
		}
	}
	return false
}

// operationInProgress names a rebase, merge, cherry-pick or revert under way
// in any worktree of the clone, or "".
func operationInProgress(dir string) string {
	out, err := git(dir, "worktree", "list", "--porcelain")
	if err != nil {
		return "Could not read the clone's worktrees: " + err.Error()
	}
	var trees []string
	for _, line := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(strings.TrimSpace(line), "worktree "); ok {
			trees = append(trees, p)
		}
	}
	for _, tree := range trees {
		gitDir, err := git(tree, "rev-parse", "--absolute-git-dir")
		if err != nil {
			continue
		}
		for _, mark := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD"} {
			if _, err := os.Stat(filepath.Join(gitDir, mark)); err == nil {
				return "A rebase, merge or cherry-pick is in progress in " + tree + ". Finish it first."
			}
		}
	}
	return ""
}

// ---- doing it ----

// RunWorklogRefs carries out a planned batch: it recreates the commits with
// their Worklog references, pushes the part that was on GitHub, moves the local
// branch, and updates the commit IDs the app has saved. Each stage is written
// to the journal first; a failure leaves the batch there for ResumeWorklogRefs.
func (s *Store) RunWorklogRefs(b RewriteBatch) (RewriteBatch, error) {
	if b.Problem != "" {
		return b, errors.New(b.Problem)
	}
	if _, err := git(b.Dir, "fetch", "--quiet", "origin"); err != nil {
		return b, err
	}
	// Nothing may have moved since the plan was shown.
	if remote, _ := git(b.Dir, "rev-parse", "--verify", "refs/remotes/origin/"+b.Branch); remote != b.OldRemote {
		return b, errors.New(b.Branch + " changed on GitHub since this was checked. Try again.")
	}
	if local, _ := git(b.Dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+b.Branch); local != b.OldLocal {
		return b, errors.New("Your local " + b.Branch + " changed since this was checked. Try again.")
	}
	if busy := operationInProgress(b.Dir); busy != "" {
		return b, errors.New(busy)
	}
	parent, err := git(b.Dir, "rev-parse", b.Commits[0].Old+"^")
	if err != nil {
		return b, err
	}
	newOf := map[string]string{}
	for i, c := range b.Commits {
		made, err := recreateCommit(b.Dir, c.Old, append([]string{parent}, c.Extra...), c.Refs, c.Replaces, b.Sign)
		if err != nil {
			return b, err
		}
		b.Commits[i].New = made
		newOf[c.Old] = made
		parent = made
	}
	b.NewRemote = newOf[OrDefault(b.PushOld, b.OldRemote)]
	if b.OldLocal != "" {
		b.NewLocal = newOf[b.OldLocal]
	}
	if b.NewRemote == "" {
		return b, errors.New("GitHub's tip of " + b.Branch + " was not in the rewritten range.")
	}
	b.ID = newID()
	b.Stage = "built"
	if err := s.saveRewrite(b); err != nil {
		return b, err
	}
	return s.ResumeWorklogRefs(b)
}

// ResumeWorklogRefs takes a journalled batch on from the stage it reached.
func (s *Store) ResumeWorklogRefs(b RewriteBatch) (RewriteBatch, error) {
	if b.Stage == "built" {
		if err := pushRewrite(b); err != nil {
			// The branch moved on GitHub, so these rewritten commits can never
			// be pushed. Forget them; the next try plans afresh.
			if errors.Is(err, errRemoteMoved) {
				_ = s.dropRewrite(b.ID)
			}
			return b, err
		}
		b.Stage = "pushed"
		if err := s.saveRewrite(b); err != nil {
			return b, err
		}
	}
	// GitHub has the references from here on; the app's own records follow.
	if err := s.remapRewrite(b); err != nil {
		return b, err
	}
	state := RefComplete
	err := s.syncLocal(&b)
	// Commits carried across get new IDs too.
	if rerr := s.remapRewrite(b); rerr != nil {
		return b, rerr
	}
	if err != nil {
		b.Stage = "local-sync"
		state = RefLocalSync
		_ = s.saveRewrite(b)
		_ = s.setRefState(b.RowIDs, state, err.Error())
		return b, nil
	}
	if err := s.setRefState(b.RowIDs, state, ""); err != nil {
		return b, err
	}
	return b, s.dropRewrite(b.ID)
}

// pushRewrite pushes the rewritten twin of PushOld (GitHub's old tip, or the
// newest logged commit past it), and nothing past that, with a lease on the
// old tip.
func pushRewrite(b RewriteBatch) error {
	ref := "refs/heads/" + b.Branch
	// With no old tip (a branch not on GitHub yet) the lease is that the
	// branch must not exist there; past an old tip it is a fast-forward.
	_, err := git(b.Dir, "push", "--quiet", "origin",
		"--force-with-lease="+ref+":"+b.OldRemote, b.NewRemote+":"+ref)
	if err == nil {
		if b.OldRemote == "" {
			// A first push: let a plain git push follow it from here.
			if up, _ := git(b.Dir, "rev-parse", "--abbrev-ref", b.Branch+"@{upstream}"); up == "" {
				_, _ = git(b.Dir, "branch", "--set-upstream-to=origin/"+b.Branch, b.Branch)
			}
		}
		return nil
	}
	// The outcome may be unknown (a dropped connection). If GitHub's branch
	// already holds the new commits, the push happened.
	if _, ferr := git(b.Dir, "fetch", "--quiet", "origin"); ferr == nil {
		if _, aerr := git(b.Dir, "merge-base", "--is-ancestor", b.NewRemote, "refs/remotes/origin/"+b.Branch); aerr == nil {
			return nil
		}
	}
	if cur, _ := git(b.Dir, "rev-parse", "--verify", "refs/remotes/origin/"+b.Branch); cur != b.OldRemote {
		return fmt.Errorf("%w: %s changed on GitHub; GitHub is unchanged by this. Try again", errRemoteMoved, b.Branch)
	}
	verb := "Force-pushing"
	if b.Unpushed() {
		verb = "Pushing"
	}
	return fmt.Errorf("%s %s failed, so GitHub is unchanged: %v", verb, b.Branch, err)
}

var errRemoteMoved = errors.New("branch moved on GitHub")

// syncLocal moves the local branch onto the rewritten commits. It never
// discards anything: it moves the branch only from where it is known to be,
// and commits made on it since are carried across rather than overwritten.
// Carried commits and the tip they end on are journalled before the branch
// moves, so a run cut short can always tell where it got to.
func (s *Store) syncLocal(b *RewriteBatch) error {
	if b.OldLocal == "" {
		return nil
	}
	ref := "refs/heads/" + b.Branch
	cur, _ := git(b.Dir, "rev-parse", "--verify", "--quiet", ref)
	if cur == "" || cur == b.NewLocal {
		return nil // deleted locally, or already moved
	}
	// Moved by an earlier run that stopped before recording it, with commits
	// made on top since.
	if _, err := git(b.Dir, "merge-base", "--is-ancestor", b.NewLocal, cur); err == nil {
		return nil
	}
	// Checked before every move: a branch must not change under a merge or
	// rebase the user is in the middle of.
	if busy := operationInProgress(b.Dir); busy != "" {
		return errors.New(busy)
	}
	if cur == b.OldLocal {
		_, err := git(b.Dir, "update-ref", ref, b.NewLocal, b.OldLocal)
		return err
	}
	if _, err := git(b.Dir, "merge-base", "--is-ancestor", b.OldLocal, cur); err != nil {
		return fmt.Errorf("Your local %s no longer contains the old commits. Pull it with --rebase.", b.Branch)
	}
	line, why := firstParentLine(b.Dir, "your local "+b.Branch, b.OldLocal, cur, b.Commits[0].Old)
	if why != "" {
		return fmt.Errorf("%s Move it across with git pull --rebase.", why)
	}
	parent := b.NewLocal
	var carried []RewriteCommit
	for _, c := range line {
		made, err := recreateCommit(b.Dir, c.Old, append([]string{parent}, c.Extra...), nil, nil, b.Sign)
		if err != nil {
			return err
		}
		c.New = made
		carried = append(carried, c)
		parent = made
	}
	b.Commits = append(b.Commits, carried...)
	b.OldLocal, b.NewLocal = cur, parent
	if err := s.saveRewrite(*b); err != nil {
		return err
	}
	_, err := git(b.Dir, "update-ref", ref, b.NewLocal, b.OldLocal)
	return err
}

// recreateCommit makes old's twin on parents (a merge has several): the same
// tree, author and committer, with refs added to its message (see
// AddWorklogRefs).
func recreateCommit(dir, old string, parents, refs, replaces []string, sign bool) (string, error) {
	raw, err := Git(dir, nil, "", "cat-file", "commit", old)
	if err != nil {
		return "", err
	}
	header, message, _ := strings.Cut(raw, "\n\n")
	var tree, author, committer string
	for _, line := range strings.Split(header, "\n") {
		switch {
		case strings.HasPrefix(line, "tree "):
			tree = strings.TrimPrefix(line, "tree ")
		case strings.HasPrefix(line, "author "):
			author = strings.TrimPrefix(line, "author ")
		case strings.HasPrefix(line, "committer "):
			committer = strings.TrimPrefix(line, "committer ")
		case strings.HasPrefix(line, "encoding "):
			return "", fmt.Errorf("Commit %s uses a non-UTF-8 message encoding this version does not rewrite.", Short(old))
		}
	}
	env := append(identityEnv("AUTHOR", author), identityEnv("COMMITTER", committer)...)
	args := []string{"commit-tree", tree}
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	args = append(args, "-F", "-")
	if sign {
		args = append(args, "-S")
	}
	out, err := Git(dir, env, AddWorklogRefs(message, refs, replaces...), args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

var identityRe = regexp.MustCompile(`^(.*) <([^>]*)> (\d+ [+-]\d{4})$`)

func identityEnv(role, line string) []string {
	m := identityRe.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	return []string{"GIT_" + role + "_NAME=" + m[1], "GIT_" + role + "_EMAIL=" + m[2], "GIT_" + role + "_DATE=" + m[3]}
}

// MessageNamesIssue reports whether message names the issue ref (owner/repo#N)
// as a whole, in either spelling (owner/repo#N or owner/repo/issues/N):
// owner/repo#60010 does not name owner/repo#6001.
func MessageNamesIssue(message, ref string) bool {
	pattern := regexp.QuoteMeta(ref)
	if owner, repo, num, err := SplitIssue(ref); err == nil {
		pattern = regexp.QuoteMeta(owner+"/"+repo) + fmt.Sprintf(`(?:#|/issues/)%d`, num)
	}
	re, err := regexp.Compile(`(?i)(?:^|[^\w.-])` + pattern + `(?:\D|$)`)
	return err == nil && re.MatchString(message)
}

// issuePath is owner/repo#N written as owner/repo/issues/N, the spelling the
// team's commit messages use.
func issuePath(ref string) string {
	owner, repo, num, err := SplitIssue(ref)
	if err != nil {
		return ref
	}
	return fmt.Sprintf("%s/%s/issues/%d", owner, repo, num)
}

// refsHeaderRe is a "Refs owner/repo/issues/N, …:" line at the top of a
// message, with the subject after it on the same line or on the next.
var refsHeaderRe = regexp.MustCompile(`^Refs\s+([^:]+):\s*(.*)$`)

// AddWorklogRefs puts "Refs owner/repo/issues/N:" as the first line of the
// message, for each Worklog it does not name already, with the rest of the
// message following unchanged. A Refs line already at the top is merged into
// that one line, and the issues in replaces (the ones the Worklogs are filed
// under) drop out of it: a commit ends with one Refs line, never two.
func AddWorklogRefs(message string, refs []string, replaces ...string) string {
	var add []string
	for _, ref := range refs {
		if !MessageNamesIssue(message, ref) {
			add = append(add, issuePath(ref))
		}
	}
	if len(add) == 0 {
		return message
	}
	lines := strings.Split(strings.Trim(message, "\n"), "\n")
	named := append([]string{}, add...)
	for len(lines) > 0 {
		m := refsHeaderRe.FindStringSubmatch(strings.TrimRight(lines[0], "\r"))
		if m == nil {
			break
		}
		var keep []string
		parsed := true
		for _, part := range strings.Split(m[1], ",") {
			ref, err := IssueRefFromAny(strings.TrimSpace(part))
			if err != nil {
				parsed = false
				break
			}
			if !containsFold(replaces, ref) && !containsFold(named, issuePath(ref)) {
				keep = append(keep, issuePath(ref))
			}
		}
		if !parsed {
			break
		}
		named = append(named, keep...)
		if m[2] != "" {
			lines[0] = m[2]
			break
		}
		lines = lines[1:]
	}
	body := strings.Join(lines, "\n")
	return "Refs " + strings.Join(named, ", ") + ":\n" + body + "\n"
}

// ---- the app's records ----

func (s *Store) rewriteJournalPath() string { return filepath.Join(s.Dir, "rewrite-journal.json") }

// RewriteJournal is the batches started and not yet finished.
func (s *Store) RewriteJournal() ([]RewriteBatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readRewritesLocked()
}

func (s *Store) readRewritesLocked() ([]RewriteBatch, error) {
	data, err := os.ReadFile(s.rewriteJournalPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var batches []RewriteBatch
	if err := json.Unmarshal(data, &batches); err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", s.rewriteJournalPath(), err)
	}
	return batches, nil
}

func (s *Store) writeRewritesLocked(batches []RewriteBatch) error {
	if len(batches) == 0 {
		err := os.Remove(s.rewriteJournalPath())
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	data, err := json.MarshalIndent(batches, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.rewriteJournalPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.rewriteJournalPath())
}

func (s *Store) saveRewrite(b RewriteBatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	batches, err := s.readRewritesLocked()
	if err != nil {
		return err
	}
	replaced := false
	for i := range batches {
		if batches[i].ID == b.ID {
			batches[i], replaced = b, true
		}
	}
	if !replaced {
		batches = append(batches, b)
	}
	return s.writeRewritesLocked(batches)
}

func (s *Store) dropRewrite(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	batches, err := s.readRewritesLocked()
	if err != nil {
		return err
	}
	kept := batches[:0]
	for _, b := range batches {
		if b.ID != id {
			kept = append(kept, b)
		}
	}
	return s.writeRewritesLocked(kept)
}

// remapRewrite points every saved entry and ignored commit at the rewritten
// commits. Saved IDs are short, so each is matched by prefix.
func (s *Store) remapRewrite(b RewriteBatch) error {
	return s.remapCommits(func(repo, sha string) string {
		if sha == "" || (repo != "" && !strings.EqualFold(repo, b.Repo)) {
			return ""
		}
		for _, c := range b.Commits {
			if strings.HasPrefix(c.Old, strings.ToLower(sha)) {
				return c.New[:min(len(sha), len(c.New))]
			}
		}
		return ""
	})
}

// remapCommits points every saved entry and ignored commit at what newOf says
// its commit is now, or leaves it when that is empty. repo is empty when the
// record does not name one. Run twice, it finds nothing left to change.
func (s *Store) remapCommits(newOf func(repo, sha string) string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.readRowsLocked()
	if err != nil {
		return err
	}
	changed := false
	for _, r := range rows {
		refs := ParseCommitRefs(r["refs"])
		if len(refs) == 0 {
			continue
		}
		touched := false
		parts := make([]string, 0, len(refs))
		for _, c := range refs {
			if n := newOf(c.Repo, c.Sha); n != "" {
				c.Sha, touched = n, true
			}
			// Two versions of one commit on an entry become the one they are.
			if ref := FormatCommitRef(c.Repo, c.Sha); !slices.Contains(parts, ref) {
				parts = append(parts, ref)
			}
		}
		if touched {
			r["refs"] = strings.Join(parts, ",")
			changed = true
		}
	}
	if changed {
		if err := s.writeRowsLocked(rows); err != nil {
			return err
		}
	}
	ignored, err := s.readIgnoredLocked()
	if err != nil {
		return err
	}
	dates, err := s.readIgnoredDatesLocked()
	if err != nil {
		return err
	}
	moved := false
	for sha, on := range ignored {
		bare := strings.TrimPrefix(sha, KeptKey(""))
		if n := newOf("", bare); n != "" {
			n = strings.TrimSuffix(sha, bare) + n
			delete(ignored, sha)
			ignored[n] = on
			if d, ok := dates[sha]; ok {
				delete(dates, sha)
				dates[n] = d
			}
			moved = true
		}
	}
	if !moved {
		return nil
	}
	if err := s.writeIgnoredLocked(ignored); err != nil {
		return err
	}
	return s.writeIgnoredDatesLocked(dates)
}

func (s *Store) setRefState(ids []string, state, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.readRowsLocked()
	if err != nil {
		return err
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for _, r := range rows {
		if want[r["id"]] {
			r["ref_state"], r["ref_note"] = state, note
		}
	}
	return s.writeRowsLocked(rows)
}

// MarkRefsComplete records that a batch's entries' commits name their Worklogs.
func (s *Store) MarkRefsComplete(b RewriteBatch) error {
	return s.setRefState(b.RowIDs, RefComplete, "")
}

// MarkRefsIncomplete records why a batch's entries could not get their refs.
func (s *Store) MarkRefsIncomplete(b RewriteBatch, why string) error {
	return s.setRefState(b.RowIDs, RefIncomplete, why)
}
