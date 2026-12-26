package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AgentVersions is the agent's program as installed here and the newest
// published on the release channel it follows. A blank one was not read.
type AgentVersions struct{ Installed, Latest string }

// Behind says a newer version is out than the one installed.
func (v AgentVersions) Behind() bool {
	return v.Installed != "" && NewerRelease(v.Latest, v.Installed)
}

// agentPackages are where each agent is published. Claude Code's own installer
// and Codex's both take their versions from these.
var agentPackages = map[string]string{AgentClaude: "@anthropic-ai/claude-code", AgentCodex: "@openai/codex"}

var programVersion = regexp.MustCompile(`\d+\.\d+\.\d+`)

// FetchAgentVersions reads both versions. It asks the program and the
// package's public listing, and sends nothing of the user's. A variable so
// tests can stand in for it.
var FetchAgentVersions = func(agent string) AgentVersions {
	return AgentVersions{Installed: installedAgentVersion(agent), Latest: latestAgentVersion(agent)}
}

func installedAgentVersion(agent string) string {
	path, err := lookPath(agent)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	hideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return programVersion.FindString(string(out))
}

// latestAgentVersion is the newest on the channel the agent updates from:
// Claude Code's autoUpdatesChannel setting ("latest" unless it says
// "stable"), and Codex's latest.
func latestAgentVersion(agent string) string {
	pkg := agentPackages[agent]
	if pkg == "" {
		return ""
	}
	channel := "latest"
	if agent == AgentClaude {
		channel = OrDefault(claudeUpdateChannel(), channel)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get("https://registry.npmjs.org/-/package/" + pkg + "/dist-tags")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var tags map[string]string
	if json.NewDecoder(resp.Body).Decode(&tags) != nil {
		return ""
	}
	return programVersion.FindString(tags[channel])
}

// claudeUpdateChannel is the channel the user's Claude Code settings name.
func claudeUpdateChannel() string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".claude")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return ""
	}
	var settings struct {
		Channel string `json:"autoUpdatesChannel"`
	}
	if json.Unmarshal(raw, &settings) != nil {
		return ""
	}
	return strings.TrimSpace(settings.Channel)
}

// updateTime is how long an agent's update may take. Claude Code is over 300 MB
// and starts from nothing when it is stopped, so a slow connection needs long.
const updateTime = time.Hour

// UpdateProgress is told each second how much of an update is downloaded and
// about how much there is of it. Both are 0 while the download cannot be seen.
type UpdateProgress func(got, about int64)

// UpdateAgent runs the agent's own update command (claude update, codex
// update) and returns its last words. Codex's process is stopped first: a
// running program cannot be replaced on Windows. The app's chats with the
// agent must be closed before this is called. on is called from another
// goroutine. A variable so tests can stand in.
var UpdateAgent = func(agent string, on UpdateProgress) (string, error) {
	if _, ok := agentPackages[agent]; !ok {
		return "", GhErr("%s cannot be updated from the app", AgentLabel(agent))
	}
	path, err := lookPath(agent)
	if err != nil {
		return "", GhErr("%s is not installed, or not on PATH", AgentLabel(agent))
	}
	if agent == AgentCodex {
		stopCodexServer()
		clearOldCodex(path) // what an update outside the app left
	}
	ctx, cancel := context.WithTimeout(context.Background(), updateTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "update")
	hideConsole(cmd)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = 5 * time.Second // what it started may hold its output open
	if err := cmd.Start(); err != nil {
		return "", err
	}
	stop := make(chan struct{})
	go watchUpdate(agent, path, cmd.Process.Pid, on, stop)
	err = cmd.Wait()
	close(stop)
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // it ended well
	}
	said := lastWords(out.String())
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", GhErr("it was not done after an hour")
	}
	if err != nil {
		if said != "" {
			return "", GhErr("%s", said)
		}
		return "", err
	}
	if agent == AgentCodex {
		clearOldCodex(path)
	}
	return said, nil
}

// retiredCodex is the name npm gives the Codex it replaces: a dot, the name and
// eight characters of a hash.
var retiredCodex = regexp.MustCompile(`^\.codex-[A-Za-z0-9]{8}$`)

// clearOldCodex deletes the Codex an npm update replaced, over 400 MB. npm
// cannot on Windows, as the update runs from it. It is left alone while the
// installed one does not run: npm puts the old one back when an update fails.
func clearOldCodex(path string) {
	if installedAgentVersion(AgentCodex) != "" {
		removeRetiredCodex(codexPackages(path))
	}
}

// codexPackages is the folder npm keeps Codex in, from the command on PATH: a
// link into the package on a Mac, a script beside node_modules on Windows.
func codexPackages(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		if pkg := filepath.Dir(filepath.Dir(real)); filepath.Base(pkg) == "codex" && filepath.Base(filepath.Dir(pkg)) == "@openai" {
			return filepath.Dir(pkg)
		}
	}
	return filepath.Join(filepath.Dir(path), "node_modules", "@openai")
}

// removeRetiredCodex deletes the replaced copies in a folder. One that a
// terminal still runs stays until the next update.
func removeRetiredCodex(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() || !retiredCodex.MatchString(e.Name()) {
			continue
		}
		// Windows lets go of a program a moment after it ends.
		for try := 0; os.RemoveAll(filepath.Join(dir, e.Name())) != nil && try < 3; try++ {
			time.Sleep(time.Second)
		}
	}
}

// watchUpdate tells on how an update goes, until stop. Only Claude's download
// can be seen: the program installed now stands for the size of the new one,
// which its updater does not print.
func watchUpdate(agent, path string, pid int, on UpdateProgress, stop <-chan struct{}) {
	var staging string
	var got, about int64
	if home, err := os.UserHomeDir(); err == nil && agent == AgentClaude {
		staging = filepath.Join(OrDefault(os.Getenv("XDG_CACHE_HOME"), filepath.Join(home, ".cache")), "claude", "staging")
		if info, err := os.Stat(path); err == nil {
			about = info.Size()
		}
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			if staging != "" {
				got = max(got, stagedBytes(staging, pid)) // it moves the file once it is whole
			}
			if got == 0 {
				on(0, 0)
			} else {
				on(got, about)
			}
		}
	}
}

// stagedBytes is how much the updater with this process ID has downloaded. It
// keeps its download in a folder named version.pid.time.random.
func stagedBytes(staging string, pid int) int64 {
	files, _ := filepath.Glob(filepath.Join(staging, "*."+strconv.Itoa(pid)+".*.*", "*"))
	var total int64
	for _, file := range files {
		// Not the size the folder lists: Windows leaves that at 0 while the
		// file is being written.
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total
}

// lastWords is the last line a program printed that says something.
func lastWords(out string) string {
	lines := strings.Split(strings.ReplaceAll(out, "\r", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(ansiCodes.ReplaceAllString(lines[i], "")); line != "" {
			return line
		}
	}
	return ""
}

var ansiCodes = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// stopCodexServer ends the Codex process the chats share. The next chat starts
// another.
func stopCodexServer() {
	codexShared.Lock()
	s := codexShared.server
	codexShared.server = nil
	codexShared.Unlock()
	if s != nil {
		s.p.close()
	}
}
