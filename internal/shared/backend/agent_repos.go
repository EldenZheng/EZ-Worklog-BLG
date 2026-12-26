package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// LocalClone is one of the user's clones, for picking where an agent works.
type LocalClone struct {
	Repo string // owner/repo
	Dir  string
	Name string // shown in lists: its folder, with its parent when two share one
}

// LocalClones is every clone in cfg's repo folders, by name.
func LocalClones(cfg Config) []LocalClone {
	var out []LocalClone
	count := map[string]int{}
	for _, c := range cloneList(cfg.RepoFolders) {
		name := filepath.Base(c.dir)
		count[strings.ToLower(name)]++
		out = append(out, LocalClone{Repo: c.repo, Dir: c.dir, Name: name})
	}
	for i, c := range out {
		if count[strings.ToLower(c.Name)] < 2 {
			continue
		}
		// A library cloned inside several projects: say which project's it is.
		if project := AgentRepo(cfg.RepoFolders, c.Dir); project != "" && !strings.EqualFold(project, c.Name) {
			out[i].Name = c.Name + " (in " + project + ")"
		} else {
			out[i].Name = c.Name + " (" + filepath.Base(filepath.Dir(c.Dir)) + ")"
		}
	}
	slices.SortStableFunc(out, func(a, b LocalClone) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

var wordRe = regexp.MustCompile(`[a-z0-9]+`)

func titleWords(s string) []string { return wordRe.FindAllString(strings.ToLower(s), -1) }

// genericRepoWords are in most applets' names, so they say nothing about which.
var genericRepoWords = map[string]bool{"blg": true, "senwave": true, "applet": true, "applets": true, "akaun": true,
	"wavelet": true, "platform": true, "core": true, "internal": true, "app": true, "v2": true, "v3": true, "v4": true}

// wordsAt is where run stands in words, one after another, or -1.
func wordsAt(words, run []string) int {
	for i := 0; len(run) > 0 && i+len(run) <= len(words); i++ {
		if slices.Equal(words[i:i+len(run)], run) {
			return i
		}
	}
	return -1
}

// SuggestClones is the clones an issue looks to be about, likeliest first: one
// its title names in full, then one whose applet the title names ("Sales
// Invoice - ..."), then the issue's own repository. An applet's name can be an
// ordinary word in a title, so this is only ever offered, never acted on.
func SuggestClones(clones []LocalClone, title, issueURL string) []LocalClone {
	words := titleWords(title)
	own := ""
	if m := FirstIssueURL(issueURL); m != "" {
		if parts := strings.Split(strings.TrimPrefix(m, "https://github.com/"), "/"); len(parts) > 1 {
			own = strings.ToLower(parts[0] + "/" + parts[1])
		}
	}
	where := append(titleWords(own), words...)
	type hit struct {
		clone LocalClone
		score int
	}
	var hits []hit
	for _, c := range clones {
		name := titleWords(c.Repo[strings.LastIndexByte(c.Repo, '/')+1:])
		var core []string
		for _, w := range name {
			if !genericRepoWords[w] {
				core = append(core, w)
			}
		}
		score := 0
		switch at := wordsAt(words, core); {
		case len(name) > 1 && wordsAt(words, name) >= 0:
			score = 1000
		case at < 0:
		case len(core) > 1:
			score = 100 * len(core)
		case at+1 < len(words) && words[at+1] == "applet":
			// One word alone ("supplier") is too common; "supplier applet" is not.
			score = 100
		}
		if own != "" && strings.EqualFold(c.Repo, own) {
			score += 50
		}
		if score == 0 {
			continue
		}
		// The same applet cloned from two owners: the one the issue is about.
		if len(name) > 0 && slices.Contains(where, name[0]) {
			score += 20
		}
		hits = append(hits, hit{c, score})
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.score - a.score })
	var out []LocalClone
	for _, h := range hits {
		out = append(out, h.clone)
	}
	return out
}

// CloneBranch is the branch checked out in dir, "" when none is.
func CloneBranch(dir string) string {
	branch, _ := git(dir, "branch", "--show-current")
	return branch
}

var notBranchName = regexp.MustCompile(`[^a-z0-9]+`)

// WorktreeName names a worktree and its branch after an issue:
// "issue-123-sales-invoice-shows". Without an issue it is dated.
func WorktreeName(title, issueURL string, now time.Time) string {
	name := "chat-" + now.Format("0102-1504")
	if m := FirstIssueURL(issueURL); m != "" {
		name = "issue-" + m[strings.LastIndexByte(m, '/')+1:]
	}
	slug := strings.Trim(notBranchName.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(slug) > 32 {
		slug = slug[:32]
		if i := strings.LastIndexByte(slug, '-'); i > 0 {
			slug = slug[:i]
		}
	}
	return strings.TrimSuffix(name+"-"+slug, "-")
}

// worktreeFolder holds the worktrees the app makes, in the clone itself where
// Claude Code keeps its own. Being hidden, it is not searched for clones.
const worktreeFolder = ".claude/worktrees"

// NewWorktree checks out a branch of the clone in dir in a folder of its own,
// called name. The branch is new, from the commit the clone is on, and called
// name too; or it is issueBranch, when given, which may be there already. The
// clone's files and uncommitted work are left alone. note says what could not
// be set up in it, if anything.
func NewWorktree(dir, name, issueBranch string) (path, note string, err error) {
	// The way up to the clone's top, so the path keeps the spelling Settings
	// has: git's own can differ, and the chat would then not be listed.
	up, err := git(dir, "rev-parse", "--show-cdup")
	if err != nil {
		return "", "", err
	}
	root := filepath.Join(dir, filepath.FromSlash(up))
	branch := name
	for n := 2; ; n++ {
		path = filepath.Join(root, filepath.FromSlash(worktreeFolder), branch)
		_, statErr := os.Stat(path)
		if statErr != nil && (issueBranch != "" || !hasBranch(root, "refs/heads/"+branch)) {
			break
		}
		if n > 99 {
			return "", "", fmt.Errorf("too many worktrees named %s", name)
		}
		branch = name + "-" + strconv.Itoa(n)
	}
	if issueBranch != "" {
		// Git checks a branch out in one folder at a time, so a second chat about
		// the issue gets a branch of its own.
		used, err := git(root, "worktree", "list", "--porcelain")
		if err != nil {
			return "", "", err
		}
		branch = issueBranch
		for n := 2; slices.Contains(strings.Split(strings.ReplaceAll(used, "\r", ""), "\n"), "branch refs/heads/"+branch); n++ {
			branch = issueBranch + "-" + strconv.Itoa(n)
		}
	}
	if err := hideWorktrees(root); err != nil {
		return "", "", err
	}
	add := []string{"worktree", "add", "-b", branch, path}
	if issueBranch != "" {
		if remote, _, err := issueRemote(root); err == nil {
			_, _ = quietGit(root, "fetch", "--no-tags", remote, "+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch)
			if hasBranch(root, "refs/remotes/"+remote+"/"+branch) {
				add = []string{"worktree", "add", "--track", "-b", branch, path, remote + "/" + branch}
			}
		}
		if hasBranch(root, "refs/heads/"+branch) {
			add = []string{"worktree", "add", path, branch}
		}
	}
	if _, err := git(root, add...); err != nil {
		return "", "", err
	}
	if _, err := os.Stat(filepath.Join(path, ".gitmodules")); err == nil {
		if _, err := Git(path, []string{"GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -oBatchMode=yes"}, "", "submodule", "update", "--init"); err != nil {
			note = "The worktree's submodules could not be fetched: " + err.Error()
		}
	}
	return path, note, nil
}

// hideWorktrees keeps the worktree folder out of the clone's git status, in
// the clone's own exclude file: nothing in the repository changes.
func hideWorktrees(root string) error {
	if _, err := git(root, "check-ignore", "-q", worktreeFolder+"/x"); err == nil {
		return nil
	}
	exclude, err := git(root, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(exclude) {
		exclude = filepath.Join(root, exclude)
	}
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		return err
	}
	had, err := os.ReadFile(exclude)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	line := "/" + worktreeFolder + "/\n"
	if len(had) > 0 && had[len(had)-1] != '\n' {
		line = "\n" + line
	}
	f, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// cloneRepoTime bounds a clone; the largest repositories take minutes.
const cloneRepoTime = 20 * time.Minute

// CloneRepo clones owner/repo into folder through gh and returns its folder.
func CloneRepo(ctx context.Context, repo, folder string) (string, error) {
	if !ValidRepo(repo) {
		return "", fmt.Errorf("%q is not owner/repo", repo)
	}
	dir := filepath.Join(folder, repo[strings.IndexByte(repo, '/')+1:])
	if _, err := os.Stat(dir); err == nil {
		return "", fmt.Errorf("%s is already there", dir)
	}
	ctx, cancel := context.WithTimeout(ctx, cloneRepoTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "repo", "clone", repo, dir)
	hideConsole(cmd)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", fmt.Errorf("cloning %s was stopped; delete %s before trying again", repo, dir)
	}
	if err != nil {
		return "", fmt.Errorf("cannot clone %s: %s", repo, OrDefault(lastLine(strings.TrimSpace(string(out))), err.Error()))
	}
	return dir, nil
}
