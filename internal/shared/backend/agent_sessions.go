package backend

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// AgentSession is one saved conversation with Claude Code or Codex, read from
// the files those programs keep themselves. The app never writes to them.
type AgentSession struct {
	Agent string
	ID    string // what the agent resumes it by
	Path  string // the conversation's file
	Dir   string // the folder it ran in
	Repo  string // the repository's folder name, from Settings > Repo folders
	Title string
	// IssueURL is the first GitHub issue or pull request the user named in it.
	IssueURL string
	Branch   string
	Updated  time.Time
	// Missing says Dir is gone, such as a worktree since removed.
	Missing bool
}

func agentHome(env, folder string) string {
	if dir := os.Getenv(env); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, folder)
}

func claudeHome() string { return agentHome("CLAUDE_CONFIG_DIR", ".claude") }
func codexHome() string  { return agentHome("CODEX_HOME", ".codex") }

// AgentSessions lists the conversations held in cfg's repo folders and chat
// folders, newest first. Of those in a chat folder, one held in the temp folder
// is left out: programs run agents there for work of their own.
func AgentSessions(cfg Config) []AgentSession {
	folders := ChatFolders(cfg)
	return agentSessions(func(dir string) string {
		if repo := AgentRepo(cfg.RepoFolders, dir); repo != "" || inTempFolder(dir) {
			return repo
		}
		return AgentRepo(folders, dir)
	})
}

// ChatFolders are the folders besides the repo folders whose chats are listed:
// the user's home folder, where a terminal opens, until Settings names others.
// They are for chats alone. No clone is looked for in them, and no commit there
// is rewritten.
func ChatFolders(cfg Config) []string {
	if cfg.ChatFolders != nil {
		return cfg.ChatFolders
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{home}
}

// ProjectFolder is the folder of the project dir is in: the top of its git
// clone, a worktree's own clone, or dir itself where there is no repository. One
// kept in the user's home folder, for its settings, is not a project.
func ProjectFolder(dir string) string {
	dir = filepath.Clean(plainPath(dir))
	slashed := filepath.ToSlash(dir) + "/"
	if i := strings.Index(slashed, "/"+worktreeFolder+"/"); i > 0 {
		dir = filepath.Clean(dir[:i])
	}
	home, _ := os.UserHomeDir()
	for at := dir; ; at = filepath.Dir(at) {
		if home != "" && sameStoragePath(at, home) || at == filepath.Dir(at) {
			return dir
		}
		if _, err := os.Stat(filepath.Join(at, ".git")); err == nil {
			return at
		}
	}
}

// IsClone says dir is in a git repository.
func IsClone(dir string) bool {
	_, err := os.Stat(filepath.Join(ProjectFolder(dir), ".git"))
	return err == nil
}

// ProjectName is what a project's folder is called: its last part, or for a
// whole drive the drive.
func ProjectName(folder string) string {
	if folder == filepath.Dir(folder) {
		return folder
	}
	return filepath.Base(folder)
}

// agentSessions lists the conversations held in the folders repoOf names, ""
// leaving one out. Only the start and end of each file are read, so it stays
// quick with hundreds of long ones.
func agentSessions(repoOf func(dir string) string) []AgentSession {
	type job struct {
		agent, path string
		info        os.FileInfo
	}
	var jobs []job
	add := func(agent, path string, d os.DirEntry) {
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return
		}
		if info, err := d.Info(); err == nil && info.Size() > 0 {
			jobs = append(jobs, job{agent, path, info})
		}
	}
	// A sub-agent's file is a folder deeper, so it is not listed.
	projects := filepath.Join(claudeHome(), "projects")
	folders, _ := os.ReadDir(projects)
	for _, folder := range folders {
		if folder.IsDir() {
			files, _ := os.ReadDir(filepath.Join(projects, folder.Name()))
			for _, f := range files {
				add(AgentClaude, filepath.Join(projects, folder.Name(), f.Name()), f)
			}
		}
	}
	_ = filepath.WalkDir(filepath.Join(codexHome(), "sessions"), func(path string, d os.DirEntry, err error) error {
		if err == nil {
			add(AgentCodex, path, d)
		}
		return nil
	})
	names := codexNames()
	found := make([]*AgentSession, len(jobs))
	var wg sync.WaitGroup
	slots := make(chan struct{}, min(8, max(2, runtime.NumCPU()/2)))
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if j.agent == AgentClaude {
				found[i] = readClaudeSession(j.path, repoOf)
			} else {
				found[i] = readCodexSession(j.path, repoOf, names)
			}
			if s := found[i]; s != nil {
				s.Agent, s.Path, s.Updated = j.agent, j.path, j.info.ModTime()
				_, err := os.Stat(s.Dir)
				s.Missing = err != nil
			}
		}()
	}
	wg.Wait()
	var out []AgentSession
	for _, s := range found {
		if s != nil {
			out = append(out, *s)
		}
	}
	slices.SortStableFunc(out, func(a, b AgentSession) int { return b.Updated.Compare(a.Updated) })
	return out
}

// AgentRepo is the repository folder that holds dir: the repo folder itself
// when it is a clone, else the folder directly inside it. "" when dir is
// outside them all.
func AgentRepo(folders []string, dir string) string {
	if dir == "" {
		return ""
	}
	dir = plainPath(dir)
	for _, root := range folders {
		root = strings.TrimSpace(root)
		if root == "" || !containedPath(root, dir) {
			continue
		}
		rootAbs, err1 := filepath.Abs(root)
		dirAbs, err2 := filepath.Abs(dir)
		if err1 != nil || err2 != nil {
			continue
		}
		rel, err := filepath.Rel(rootAbs, dirAbs)
		if err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(rootAbs, ".git")); err == nil || rel == "." {
			return filepath.Base(rootAbs)
		}
		first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		return first
	}
	return ""
}

// plainPath drops the \\?\ Codex writes in front of some Windows paths.
func plainPath(p string) string { return strings.TrimPrefix(p, `\\?\`) }

// How much of a file is read to describe it: enough at the start to reach the
// first message past a long set-up, and at the end for the latest title.
const (
	sessionHead = 4 << 20
	sessionTail = 128 << 10
)

// eachLine calls f with each line of r until f says stop or limit bytes are read.
func eachLine(r io.Reader, limit int, f func([]byte) bool) {
	br := bufio.NewReaderSize(r, 64<<10)
	for read := 0; read < limit; {
		line, err := br.ReadBytes('\n')
		read += len(line)
		if len(bytes.TrimSpace(line)) > 0 && !f(line) {
			return
		}
		if err != nil {
			return
		}
	}
}

// tailLines is the whole lines in the last size bytes of f.
func tailLines(f *os.File, size int64) [][]byte {
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	from := max(0, info.Size()-size)
	raw := make([]byte, info.Size()-from)
	n, _ := f.ReadAt(raw, from)
	raw = raw[:n]
	if from > 0 {
		_, raw, _ = bytes.Cut(raw, []byte("\n"))
	}
	return bytes.Split(raw, []byte("\n"))
}

var issueURL = regexp.MustCompile(`https://github\.com/[\w.-]+/[\w.-]+/(?:issues|pull)/\d+`)

// FirstIssueURL is the first link to a GitHub issue or pull request in text.
func FirstIssueURL(text string) string { return issueURL.FindString(text) }

// LastIssueURL is the last one.
func LastIssueURL(text string) string {
	all := issueURL.FindAllString(text, -1)
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1]
}

// IssueURLRef is a link to an issue or pull request as owner/repo#123, "" for
// anything else.
func IssueURLRef(link string) string {
	m := githubPathRe.FindStringSubmatch(strings.TrimSpace(link))
	if m == nil {
		return ""
	}
	return m[1] + "/" + m[2] + "#" + m[4]
}

// sessionTitle shortens a first message to one line.
func sessionTitle(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 120 {
		text = strings.TrimSpace(string(r[:120])) + "…"
	}
	return text
}

// issueScans is how far each conversation without an issue has been read for
// one. The files only grow, so each part is read once.
var issueScans = struct {
	sync.Mutex
	upTo map[string]int64
	url  map[string]string
}{upTo: map[string]int64{}, url: map[string]string{}}

// issueNamedLater is the first issue a user's message in the file names, for a
// chat whose first message names none.
func issueNamedLater(agent string, f *os.File) string {
	issueScans.Lock()
	from, found := issueScans.upTo[f.Name()], issueScans.url[f.Name()]
	issueScans.Unlock()
	info, err := f.Stat()
	if err != nil || found != "" || info.Size() == from {
		return found
	}
	if info.Size() < from {
		from = 0
	}
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return ""
	}
	br := bufio.NewReaderSize(f, 256<<10)
	for found == "" {
		line, err := br.ReadBytes('\n')
		if err != nil {
			break // the end, or a line still being written
		}
		from += int64(len(line))
		if !bytes.Contains(line, []byte("github.com/")) {
			continue
		}
		if start := line[:min(len(line), 4<<10)]; !bytes.Contains(start, []byte(`"user"`)) && !bytes.Contains(start, []byte("UserMessage")) {
			continue
		}
		for _, m := range transcriptLine(agent, line) {
			if m.Role == RoleUser && found == "" {
				found = FirstIssueURL(m.Text)
			}
		}
	}
	issueScans.Lock()
	issueScans.upTo[f.Name()], issueScans.url[f.Name()] = from, found
	issueScans.Unlock()
	return found
}

func readClaudeSession(path string, repoOf func(dir string) string) *AgentSession {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	s := &AgentSession{ID: strings.TrimSuffix(filepath.Base(path), ".jsonl")}
	first, outside := "", false
	eachLine(f, sessionHead, func(line []byte) bool {
		var rec claudeRecord
		if json.Unmarshal(line, &rec) != nil {
			return true
		}
		if s.Dir == "" && rec.Cwd != "" {
			s.Dir = plainPath(rec.Cwd)
			if s.Repo = repoOf(s.Dir); s.Repo == "" {
				outside = true
				return false
			}
		}
		if first == "" {
			for _, m := range rec.messages() {
				if m.Role == RoleUser && m.Text != "" {
					first = m.Text
				}
			}
		}
		return s.Dir == "" || first == ""
	})
	if outside || s.Dir == "" || first == "" {
		return nil // elsewhere, or nothing was ever asked
	}
	s.IssueURL = OrDefault(FirstIssueURL(first), issueNamedLater(AgentClaude, f))
	var named, titled string
	for _, line := range tailLines(f, sessionTail) {
		if !bytes.Contains(line, []byte(`-title"`)) && !bytes.Contains(line, []byte(`"gitBranch"`)) {
			continue
		}
		var rec struct {
			Type, AiTitle, CustomTitle, GitBranch string
		}
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		named = OrDefault(rec.CustomTitle, named)
		titled = OrDefault(rec.AiTitle, titled)
		s.Branch = OrDefault(rec.GitBranch, s.Branch)
	}
	s.Title = OrDefault(named, OrDefault(titled, sessionTitle(first)))
	return s
}

// codexNames is the title Codex gave each conversation, by its ID. Later
// lines rename earlier ones.
func codexNames() map[string]string {
	names := map[string]string{}
	f, err := os.Open(filepath.Join(codexHome(), "session_index.jsonl"))
	if err != nil {
		return names
	}
	defer f.Close()
	eachLine(f, 32<<20, func(line []byte) bool {
		var rec struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(line, &rec) == nil && rec.ID != "" && strings.TrimSpace(rec.Name) != "" {
			names[rec.ID] = strings.TrimSpace(rec.Name)
		}
		return true
	})
	return names
}

func readCodexSession(path string, repoOf func(dir string) string, names map[string]string) *AgentSession {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var s *AgentSession
	first := ""
	eachLine(f, sessionHead, func(line []byte) bool {
		if s == nil {
			var rec struct {
				Type    string
				Payload struct {
					ID     string
					Cwd    string
					Source json.RawMessage
					Git    struct{ Branch string }
				}
			}
			if json.Unmarshal(line, &rec) != nil || rec.Type != "session_meta" {
				return false
			}
			dir := plainPath(rec.Payload.Cwd)
			repo := repoOf(dir)
			// A sub-agent's source is an object naming its parent.
			if repo == "" || bytes.HasPrefix(bytes.TrimSpace(rec.Payload.Source), []byte("{")) {
				return false
			}
			s = &AgentSession{ID: rec.Payload.ID, Dir: dir, Repo: repo, Branch: rec.Payload.Git.Branch}
			return true
		}
		for _, m := range codexMessages(line) {
			if m.Role == RoleUser && m.Text != "" {
				first = m.Text
				return false
			}
		}
		return true
	})
	if s == nil || s.ID == "" || first == "" {
		return nil
	}
	s.IssueURL = OrDefault(FirstIssueURL(first), issueNamedLater(AgentCodex, f))
	s.Title = OrDefault(names[s.ID], sessionTitle(first))
	return s
}
