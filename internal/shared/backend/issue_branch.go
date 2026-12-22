package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// An issue is worked on in a branch named after it, "owner/repo/issues/123",
// in whichever repository holds the code. GitHub lists the branch under the
// issue's Development only when GitHub makes it, so it is made there and then
// followed by the one on this computer.

var issueLink = regexp.MustCompile(`^https://github\.com/([\w.-]+)/([\w.-]+)/issues/(\d+)`)

// IssueBranch names the branch the issue at link is worked on in; "" for a pull
// request, which has one, and for anything else.
func IssueBranch(link string) string {
	m := issueLink.FindStringSubmatch(strings.TrimSpace(link))
	if m == nil {
		return ""
	}
	return m[1] + "/" + m[2] + "/issues/" + m[3]
}

// OnIssueBranch says branch is the one for the issue at link, or a further one
// for it ("…/issues/123-2").
func OnIssueBranch(branch, link string) bool {
	want := IssueBranch(link)
	rest, ok := strings.CutPrefix(strings.ToLower(branch), strings.ToLower(want))
	return want != "" && ok && (rest == "" || rest[0] == '-')
}

func hasBranch(dir, ref string) bool {
	_, err := git(dir, "rev-parse", "--verify", "--quiet", ref)
	return err == nil
}

// issueRemote is the remote the clone's branches go to and its repository.
func issueRemote(dir string) (remote, repo string, err error) {
	names, err := git(dir, "remote")
	if err != nil {
		return "", "", err
	}
	for _, name := range append([]string{"origin"}, strings.Fields(names)...) {
		// Read as written: insteadOf may turn it into something else.
		url, err := git(dir, "config", "--get", "remote."+name+".url")
		if repo := RepoFromRemote(url); err == nil && repo != "" {
			return name, repo, nil
		}
	}
	return "", "", errors.New("the clone has no GitHub remote")
}

// SwitchToIssueBranch puts dir on branch: the one there is, here or on GitHub,
// else a new one from the commit dir is on. Changes not committed go along; git
// refuses, and nothing changes, when they would be lost.
func SwitchToIssueBranch(dir, branch string) error {
	if CloneBranch(dir) == branch {
		return nil
	}
	if hasBranch(dir, "refs/heads/"+branch) {
		_, err := git(dir, "switch", branch)
		return err
	}
	if remote, _, err := issueRemote(dir); err == nil {
		// One a colleague, or another computer, has made since the last fetch.
		_, _ = quietGit(dir, "fetch", "--no-tags", remote, "+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch)
		if hasBranch(dir, "refs/remotes/"+remote+"/"+branch) {
			_, err := git(dir, "switch", "--track", "-c", branch, remote+"/"+branch)
			return err
		}
	}
	_, err := git(dir, "switch", "-c", branch)
	return err
}

// quietGit is git for a remote, failing rather than asking for a password.
func quietGit(dir string, args ...string) (string, error) {
	return Git(dir, []string{"GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -oBatchMode=yes"}, "", args...)
}

// LinkIssueBranch makes branch, checked out in dir, on GitHub as well, under
// the issue's Development, and has the local one follow it. Nothing is pushed:
// it starts from the newest commit of dir's that GitHub has. One already on
// GitHub is only followed, which note says, as GitHub cannot link it any more.
func LinkIssueBranch(dir, branch, link string) (note string, err error) {
	owner, name, number, err := SplitIssue(IssueURLRef(link))
	if err != nil {
		return "", err
	}
	remote, repo, err := issueRemote(dir)
	if err != nil {
		return "", err
	}
	there, err := quietGit(dir, "ls-remote", "--heads", remote, "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(there) != "" {
		note = branch + " was already on GitHub, so it is used as it is. If the issue does not list it, link it under Development there."
		return note, followBranch(dir, remote, branch)
	}
	from, err := newestOnRemote(dir, remote)
	if err != nil {
		return "", err
	}
	codeOwner, codeName, _ := strings.Cut(repo, "/")
	out, err := Gh([]string{"api", "graphql", "-f",
		"query=query($io:String!,$in:String!,$n:Int!,$co:String!,$cn:String!){issue:repository(owner:$io,name:$in){issue(number:$n){id}} code:repository(owner:$co,name:$cn){id}}",
		"-f", "io=" + owner, "-f", "in=" + name, "-F", "n=" + strconv.Itoa(number), "-f", "co=" + codeOwner, "-f", "cn=" + codeName})
	if err != nil {
		return "", err
	}
	var ids struct {
		Data struct {
			Issue struct{ Issue struct{ ID string } }
			Code  struct{ ID string }
		}
	}
	if err := json.Unmarshal([]byte(out), &ids); err != nil {
		return "", err
	}
	if ids.Data.Issue.Issue.ID == "" || ids.Data.Code.ID == "" {
		return "", fmt.Errorf("GitHub does not show %s/%s#%d or %s", owner, name, number, repo)
	}
	out, err = Gh([]string{"api", "graphql", "-f",
		"query=mutation($i:ID!,$o:GitObjectID!,$b:String!,$r:ID!){createLinkedBranch(input:{issueId:$i,oid:$o,name:$b,repositoryId:$r}){linkedBranch{ref{name}}}}",
		"-f", "i=" + ids.Data.Issue.Issue.ID, "-f", "o=" + from, "-f", "b=" + branch, "-f", "r=" + ids.Data.Code.ID})
	if err != nil {
		return "", err
	}
	var made struct {
		Data struct {
			Create struct {
				Linked *struct{ Ref struct{ Name string } } `json:"linkedBranch"`
			} `json:"createLinkedBranch"`
		}
	}
	if err := json.Unmarshal([]byte(out), &made); err != nil {
		return "", err
	}
	if made.Data.Create.Linked == nil {
		return "", errors.New("GitHub did not make the branch; you may not be allowed to push to " + repo)
	}
	return "", followBranch(dir, remote, branch)
}

// followBranch has the local branch follow the one of the same name on remote.
func followBranch(dir, remote, branch string) error {
	if _, err := quietGit(dir, "fetch", "--no-tags", remote, "+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch); err != nil {
		return err
	}
	_, err := git(dir, "branch", "--set-upstream-to="+remote+"/"+branch, branch)
	return err
}

// newestOnRemote is the newest commit of the checked out branch that remote
// had when it was last fetched.
func newestOnRemote(dir, remote string) (string, error) {
	// The first commits of its history that no remote branch has; what comes
	// before the oldest of them is on the remote.
	own, err := git(dir, "rev-list", "--first-parent", "HEAD", "--not", "--remotes="+remote)
	if err != nil {
		return "", err
	}
	if own == "" {
		return git(dir, "rev-parse", "HEAD")
	}
	commits := strings.Fields(own)
	from, err := git(dir, "rev-parse", "--verify", "--quiet", commits[len(commits)-1]+"^")
	if err != nil {
		return "", errors.New("none of this branch's commits are on GitHub yet")
	}
	return from, nil
}
