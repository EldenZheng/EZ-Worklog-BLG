package backend

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func jsonLine(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

type obj = map[string]any

func codexLine(t *testing.T, item obj) string {
	return jsonLine(t, obj{"timestamp": "x", "type": "event_msg", "payload": obj{"type": "item_completed", "item": item}})
}

// Only conversations held in the repo folders are listed, newest first, with
// the title their own program gave them.
func TestAgentSessionsReadsBothAgents(t *testing.T) {
	claude, codex, repos := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	t.Setenv("CODEX_HOME", codex)
	applet := filepath.Join(repos, "sales-applet")
	if err := os.MkdirAll(filepath.Join(applet, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	user := func(cwd, text string) string {
		return jsonLine(t, obj{"type": "user", "cwd": cwd, "gitBranch": "main", "message": obj{"role": "user", "content": text}})
	}
	one := filepath.Join(claude, "projects", "a", "11111111-aaaa.jsonl")
	writeTestFile(t, one,
		jsonLine(t, obj{"type": "mode"}),
		jsonLine(t, obj{"type": "user", "isMeta": true, "cwd": applet, "message": obj{"content": "caveat"}}),
		user(applet, "fix https://github.com/acme/tracker/issues/42 please"),
		jsonLine(t, obj{"type": "ai-title", "aiTitle": "Old title"}),
		jsonLine(t, obj{"type": "ai-title", "aiTitle": "Fix the sales total"}))
	writeTestFile(t, filepath.Join(claude, "projects", "b", "22222222-bbbb.jsonl"), user(t.TempDir(), "somewhere else"))
	writeTestFile(t, filepath.Join(claude, "projects", "a", "11111111-aaaa", "subagents", "agent-1.jsonl"), user(applet, "sub-agent"))
	two := filepath.Join(codex, "sessions", "2026", "12", "21", "rollout-1.jsonl")
	writeTestFile(t, two,
		jsonLine(t, obj{"type": "session_meta", "payload": obj{"id": "33333333-cccc", "cwd": `\\?\` + filepath.Join(applet, "src"), "source": "vscode", "git": obj{"branch": "dev"}}}),
		codexLine(t, obj{"type": "UserMessage", "content": []obj{{"type": "text", "text": "how does stock work"}}}))
	writeTestFile(t, filepath.Join(codex, "sessions", "2026", "12", "21", "rollout-2.jsonl"),
		jsonLine(t, obj{"type": "session_meta", "payload": obj{"id": "44444444-dddd", "cwd": applet, "source": obj{"subagent": "review"}}}),
		codexLine(t, obj{"type": "UserMessage", "content": []obj{{"type": "text", "text": "sub-agent"}}}))
	writeTestFile(t, filepath.Join(codex, "session_index.jsonl"),
		jsonLine(t, obj{"id": "33333333-cccc", "thread_name": "Stock"}), jsonLine(t, obj{"id": "33333333-cccc", "thread_name": "How stock works"}))
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(one, old, old); err != nil {
		t.Fatal(err)
	}
	got := AgentSessions(Config{RepoFolders: []string{repos}})
	if len(got) != 2 {
		t.Fatalf("got %d sessions, want 2: %+v", len(got), got)
	}
	if s := got[0]; s.Agent != AgentCodex || s.ID != "33333333-cccc" || s.Title != "How stock works" || s.Repo != "sales-applet" || s.Branch != "dev" || s.Missing {
		t.Errorf("codex session = %+v", s)
	}
	if s := got[1]; s.Agent != AgentClaude || s.ID != "11111111-aaaa" || s.Title != "Fix the sales total" || s.Repo != "sales-applet" ||
		s.Branch != "main" || s.IssueURL != "https://github.com/acme/tracker/issues/42" {
		t.Errorf("claude session = %+v", s)
	}
}

// An issue the user names only later is found, and once found it is kept
// without reading the file again; a file that grew is read on from there.
func TestSessionIssueNamedLater(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	user := func(text string) string {
		return jsonLine(t, obj{"type": "user", "message": obj{"content": text}})
	}
	find := func() string {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		return issueNamedLater(AgentClaude, f)
	}
	lines := []string{user("why is it slow"), jsonLine(t, obj{"type": "assistant", "message": obj{"content": []obj{{"type": "text", "text": "See https://github.com/acme/other/issues/1"}}}})}
	writeTestFile(t, path, lines...)
	if got := find(); got != "" {
		t.Errorf("the agent's own link counted: %q", got)
	}
	writeTestFile(t, path, append(lines, user("it is for https://github.com/acme/tracker/pull/42/files"))...)
	if got := find(); got != "https://github.com/acme/tracker/pull/42" {
		t.Errorf("found %q", got)
	}
	if got := IssueURLRef("https://github.com/acme/tracker/pull/42"); got != "acme/tracker#42" {
		t.Errorf("ref %q", got)
	}
}

// Images in a saved message come back to be shown, from the message itself or
// from the file it names; one that is gone is only counted.
func TestTranscriptPictures(t *testing.T) {
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewNRGBA(image.Rect(0, 0, 1200, 600))); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(file, raw.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	read := func(agent, line string) ChatMessage {
		path := filepath.Join(dir, agent+".jsonl")
		writeTestFile(t, path, line)
		got, _, err := ReadTranscript(AgentSession{Agent: agent, Path: path}, -1, 10)
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %v %v", agent, got, err)
		}
		return got[0]
	}
	claude := read(AgentClaude, jsonLine(t, obj{"type": "user", "message": obj{"content": []obj{
		{"type": "image", "source": obj{"type": "base64", "media_type": "image/png", "data": base64.StdEncoding.EncodeToString(raw.Bytes())}}}}}))
	codex := read(AgentCodex, codexLine(t, obj{"type": "UserMessage", "content": []obj{
		{"type": "local_image", "path": file}, {"type": "local_image", "path": filepath.Join(dir, "gone.png")}}}))
	if claude.Images != 1 || len(claude.Pictures) != 1 || claude.Pictures[0].Small.Bounds().Dx() != chatPictureSide {
		t.Errorf("claude: %d images, %d shown", claude.Images, len(claude.Pictures))
	}
	if codex.Images != 2 || len(codex.Pictures) != 1 {
		t.Errorf("codex: %d images, %d shown", codex.Images, len(codex.Pictures))
	}
	if got, err := codex.Pictures[0].File(); err != nil || got != file {
		t.Errorf("opens %q, %v", got, err)
	}
	if got, err := claude.Pictures[0].File(); err != nil {
		t.Error(err)
	} else {
		os.Remove(got)
	}
}

// A long conversation opens at its end and pages back to its first message,
// past a line far longer than one read, with nothing lost or repeated.
func TestReadTranscriptPagesBackwards(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	var lines []string
	const count = 400
	for i := range count {
		lines = append(lines, jsonLine(t, obj{"type": "user", "message": obj{"content": fmt.Sprintf("message %d %s", i, strings.Repeat("x", 3000))}}))
		if i == 200 {
			lines = append(lines, jsonLine(t, obj{"type": "user", "message": obj{"content": []obj{
				{"type": "tool_result", "content": strings.Repeat("y", 3*transcriptChunk)}}}}))
		}
	}
	writeTestFile(t, path, lines...)
	s := AgentSession{Agent: AgentClaude, Path: path}
	var all []ChatMessage
	end := int64(-1)
	for pages := 0; end != 0; pages++ {
		if pages > 50 {
			t.Fatal("paging never reached the start")
		}
		page, start, err := ReadTranscript(s, end, 40)
		if err != nil {
			t.Fatal(err)
		}
		all, end = append(page, all...), start
	}
	if len(all) != count {
		t.Fatalf("read %d messages, want %d", len(all), count)
	}
	for i, m := range all {
		if !strings.HasPrefix(m.Text, fmt.Sprintf("message %d ", i)) {
			t.Fatalf("message %d is %.20q", i, m.Text)
		}
	}
}

func TestTranscriptLines(t *testing.T) {
	claude := func(kind string, content any) string {
		return jsonLine(t, obj{"type": kind, "message": obj{"content": content}})
	}
	for _, c := range []struct {
		name, agent, line string
		want              []ChatMessage
	}{
		{"claude text and tool", AgentClaude, claude("assistant", []obj{{"type": "thinking", "thinking": "hm"}, {"type": "text", "text": "Done."}, {"type": "tool_use", "name": "Bash", "input": obj{"command": "npm  test\nnow", "description": "x"}}}),
			[]ChatMessage{{Role: RoleAgent, Text: "Done."}, {Role: RoleTool, Tool: "Bash", Text: "npm test now"}}},
		{"claude image", AgentClaude, claude("user", []obj{{"type": "image", "source": obj{}}, {"type": "text", "text": "<system-reminder>no</system-reminder>look"}}),
			[]ChatMessage{{Role: RoleUser, Text: "look", Images: 1}}},
		{"claude command output", AgentClaude, claude("user", "<local-command-stdout>x</local-command-stdout>"), nil},
		{"claude stopped", AgentClaude, claude("user", []obj{{"type": "text", "text": "[Request interrupted by user]"}}), []ChatMessage{{Role: RoleNote, Text: "Stopped."}}},
		{"claude tool result", AgentClaude, claude("user", []obj{{"type": "tool_result", "content": "x"}}), nil},
		{"codex command", AgentCodex, codexLine(t, obj{"type": "CommandExecution", "command": []string{"pwsh", "-Command", "npm test"}}), []ChatMessage{{Role: RoleTool, Tool: "Shell", Text: "npm test"}}},
		{"codex change", AgentCodex, codexLine(t, obj{"type": "FileChange", "changes": obj{"/a/b.ts": obj{}, "/a/a.ts": obj{}}}), []ChatMessage{{Role: RoleTool, Tool: "Edit", Text: "a.ts, b.ts"}}},
		{"codex answer", AgentCodex, codexLine(t, obj{"type": "AgentMessage", "content": []obj{{"type": "Text", "text": "Hi"}}}), []ChatMessage{{Role: RoleAgent, Text: "Hi"}}},
		{"codex reasoning", AgentCodex, codexLine(t, obj{"type": "Reasoning"}), nil},
		{"codex model record", AgentCodex, jsonLine(t, obj{"type": "response_item", "payload": obj{"type": "message", "role": "developer"}}), nil},
	} {
		if got := transcriptLine(c.agent, []byte(c.line)); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
	// A live command comes as one line, with the shell it runs through.
	if got := codexCommand(json.RawMessage(`"\"C:\\WINDOWS\\System32\\WindowsPowerShell\\v1.0\\powershell.exe\" -Command 'echo hi'"`)); got != "echo hi" {
		t.Errorf("live command = %q", got)
	}
}

func TestSuggestClones(t *testing.T) {
	var clones []LocalClone
	for _, repo := range []string{"acme/blg-applet-wavelet-internal-sales-invoice-applet", "acme/blg-applet-wavelet-stock-transfer-applet",
		"other/senwave-applet-wavelet-stock-transfer-applet", "acme/blg-applet-akaun-platform-supplier-applet",
		"acme/blg-applet-core-akaun-platform-akaun-organisation-applet-v3", "acme/tracker"} {
		clones = append(clones, LocalClone{Repo: repo, Name: repo[strings.IndexByte(repo, '/')+1:]})
	}
	for _, c := range []struct{ title, url, want string }{
		{"Sales Invoice - Item has stock of 1 unit", "https://github.com/Support/shop-operations/issues/3", "blg-applet-wavelet-internal-sales-invoice-applet"},
		{"[P1] senwave-applet-wavelet-stock-transfer-applet: deploy a build", "https://github.com/acme/tracker/issues/3", "senwave-applet-wavelet-stock-transfer-applet"},
		{"Stock transfer shows the wrong branch", "https://github.com/acme/tracker/issues/3", "blg-applet-wavelet-stock-transfer-applet"},
		{"Bring the team onto the senwave GitHub organisation", "https://github.com/Support/x/issues/3", ""},
		{"FE: Member Point tab in Organisation applet", "https://github.com/Support/x/issues/3", "blg-applet-core-akaun-platform-akaun-organisation-applet-v3"},
		{"Update the wiki", "https://github.com/acme/tracker/issues/3", "tracker"},
	} {
		got := ""
		if s := SuggestClones(clones, c.title, c.url); len(s) > 0 {
			got = s[0].Name
		}
		if got != c.want {
			t.Errorf("%q suggests %q, want %q", c.title, got, c.want)
		}
	}
}

func TestFillPromptKeepsWhatIsNotKnown(t *testing.T) {
	for _, c := range []struct {
		facts PromptFacts
		want  string
	}{
		{PromptFacts{}, "Fix: {issue_title}\n{issue_url}\nin {repo}"},
		{PromptFacts{IssueTitle: "Total is off", IssueURL: "https://x/1", Repo: "sales"}, "Fix: Total is off\nhttps://x/1\nin sales"},
		{PromptFacts{IssueURL: "https://x/1"}, "Fix:\nhttps://x/1\nin {repo}"},
		{PromptFacts{IssueTitle: "Total is off"}, "Fix: Total is off\nin {repo}"},
	} {
		if got := FillPrompt("Fix: {issue_title}\n{issue_url}\nin {repo}", c.facts); got != c.want {
			t.Errorf("%+v fills in %q, want %q", c.facts, got, c.want)
		}
	}
	if len(PromptTemplates(Config{})) == 0 || len(PromptTemplates(Config{PromptTemplates: []PromptTemplate{}})) != 0 {
		t.Fatal("defaults show only until a list is saved")
	}
	if !ForRepo("", "a") || !ForRepo("acme/sales", "Sales") || ForRepo("sales", "stock") {
		t.Fatal("ForRepo")
	}
}

// Both limits are off by default: an agent skips permission prompts and can be
// reached remotely unless the user says otherwise.
func TestAgentCommandLines(t *testing.T) {
	args := strings.Join(claudeChatArgs(ChatOptions{SessionID: "abc"}), " ")
	if !strings.Contains(args, "--dangerously-skip-permissions") || !strings.Contains(args, "--resume abc") {
		t.Error(args)
	}
	if args := strings.Join(claudeChatArgs(ChatOptions{Limited: true}), " "); strings.Contains(args, "dangerously") {
		t.Error(args)
	}
	if line, err := terminalCommand(ChatOptions{Agent: AgentClaude, SessionID: "11111111-aaaa", Remote: true}); err != nil ||
		line != "claude --resume 11111111-aaaa --dangerously-skip-permissions --remote-control" {
		t.Error(line, err)
	}
	if line, err := terminalCommand(ChatOptions{Agent: AgentCodex, SessionID: "11111111-aaaa", Limited: true}); err != nil || line != "codex resume 11111111-aaaa" {
		t.Error(line, err)
	}
	if line, err := terminalCommand(ChatOptions{Agent: AgentClaude, Limited: true, Model: "sonnet[1m]"}); err != nil || line != "claude --model sonnet[1m]" {
		t.Error(line, err)
	}
	if _, err := terminalCommand(ChatOptions{Agent: AgentCodex, Model: "gpt & del *"}); err == nil {
		t.Error("a model that is a command got through")
	}
	if _, err := terminalCommand(ChatOptions{Agent: AgentClaude, SessionID: "x & del *"}); err == nil {
		t.Error("a session ID with shell characters was accepted")
	}
}

func testGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

// A worktree leaves the clone's branch, files and status as they were.
func TestNewWorktreeLeavesTheCloneAlone(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	// The long form of the path, as git gives it.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	testGit(t, dir, "init", "-b", "main")
	writeTestFile(t, filepath.Join(dir, "a.txt"), "one")
	testGit(t, dir, "add", ".")
	testGit(t, dir, "commit", "-m", "one")
	writeTestFile(t, filepath.Join(dir, "a.txt"), "being edited")
	name := WorktreeName("Sales Invoice: total is wrong", "https://github.com/acme/tracker/issues/42", time.Now())
	if name != "issue-42-sales-invoice-total-is-wrong" {
		t.Fatal(name)
	}
	first, note, err := NewWorktree(dir, name, "")
	if err != nil || note != "" {
		t.Fatal(err, note)
	}
	second, _, err := NewWorktree(dir, name, "")
	if err != nil || first == second {
		t.Fatal(second, err)
	}
	if got := testGit(t, first, "branch", "--show-current"); got != name {
		t.Errorf("worktree is on %q", got)
	}
	if raw, _ := os.ReadFile(filepath.Join(first, "a.txt")); strings.TrimSpace(string(raw)) != "one" {
		t.Errorf("worktree holds %q", raw)
	}
	if got := testGit(t, dir, "status", "--porcelain"); got != "M a.txt" {
		t.Errorf("clone's status = %q", got)
	}
	if got := AgentRepo([]string{filepath.Dir(dir)}, first); got != filepath.Base(dir) {
		t.Errorf("a chat in the worktree is listed under %q", got)
	}
}

// The models come from the agents themselves, without the older ones Claude
// Code keeps out of its own list and those Codex hides.
func TestAgentsNameTheirModels(t *testing.T) {
	var claude AgentPlan
	id, err := claude.readClaude([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"start","response":{"models":[` +
		`{"value":"default","displayName":"Default (recommended)","resolvedModel":"claude-opus-5-5"},{"value":"haiku","displayName":"Haiku","resolvedModel":"claude-haiku-5-5"},` +
		`{"value":"claude-opus-4-1","displayName":"Opus 4.1","overflow":true}]}}}`))
	want := []AgentModel{{ID: "default", Name: "Default (Opus 5.5)", Model: "claude-opus-5-5", Default: true}, {ID: "haiku", Name: "Haiku", Model: "claude-haiku-5-5"}}
	if err != nil || id != "start" || !slices.Equal(claude.Models, want) {
		t.Errorf("%s %v %+v", id, err, claude.Models)
	}
	var codex codexModels
	if err := json.Unmarshal([]byte(`{"data":[{"id":"a","model":"gpt-x","displayName":"GPT X","isDefault":true,"hidden":false},{"id":"b","model":"gpt-old","hidden":true},{"id":"gpt-y"}]}`), &codex); err != nil {
		t.Fatal(err)
	}
	if got, want := codex.list(), []AgentModel{{ID: "gpt-x", Name: "GPT X", Model: "gpt-x", Default: true}, {ID: "gpt-y", Name: "gpt-y", Model: "gpt-y"}}; !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestSaveChatImageShrinks(t *testing.T) {
	var big bytes.Buffer
	if err := png.Encode(&big, image.NewNRGBA(image.Rect(0, 0, 3000, 1500))); err != nil {
		t.Fatal(err)
	}
	path, err := SaveChatImage(big.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	raw, _ := os.ReadFile(path)
	if c, err := png.DecodeConfig(bytes.NewReader(raw)); err != nil || c.Width != 2000 || c.Height != 1000 {
		t.Fatal(c, err)
	}
	if _, err := SaveChatImage([]byte("not an image")); err == nil {
		t.Fatal("text was saved as an image")
	}
}

// Clearing deletes only what is named, follows no link out of the temp
// folder, and leaves whole anything open or changed since it was measured.
func TestClearTemp(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	old := TempFolder
	TempFolder = func() string { return dir }
	defer func() { TempFolder = old }()
	writeTestFile(t, filepath.Join(outside, "keep.txt"), "keep")
	for _, f := range []string{"old/a.txt", "old/deep/b.txt", "work/.git/HEAD", "fresh/a.txt", "open/a.txt", "changed/a.txt"} {
		writeTestFile(t, filepath.Join(dir, filepath.FromSlash(f)), "x")
	}
	readOnly := filepath.Join(dir, "old", "deep", "b.txt")
	if err := os.Chmod(readOnly, 0o444); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "old", "link")
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %s", out)
		}
	} else if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	month := time.Now().Add(-30 * 24 * time.Hour)
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && p != dir && !strings.Contains(p, "fresh") && p != link {
			_ = os.Chtimes(p, month, month)
		}
		return nil
	})
	items, err := ScanTemp(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	byName, suggested := map[string]TempItem{}, []string{}
	for _, it := range items {
		byName[it.Name] = it
		if it.Old(time.Now()) {
			suggested = append(suggested, it.Name)
		}
	}
	if len(items) != 5 || !byName["work"].Git || byName["work"].Old(time.Now()) || byName["fresh"].Old(time.Now()) || !byName["changed"].Old(time.Now()) {
		t.Fatalf("scan = %+v, suggested %v", items, suggested)
	}
	if byName["old"].Bytes != 4 {
		t.Errorf("old is %d bytes: the link was followed", byName["old"].Bytes)
	}
	open, err := os.Open(filepath.Join(dir, "open", "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	now := time.Now()
	if err := os.Chtimes(filepath.Join(dir, "changed"), now, now); err != nil {
		t.Fatal(err)
	}
	result := ClearTemp(context.Background(), []TempItem{byName["old"], byName["changed"], byName["open"],
		{Name: "..", Folder: true, Newest: now}, {Name: `..\` + filepath.Base(outside), Folder: true, Newest: now}, {Name: "gone"}}, nil)
	if _, err := os.Stat(filepath.Join(dir, "old")); err == nil {
		t.Error("old is still there")
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.txt")); err != nil {
		t.Error("the link's target was deleted")
	}
	if _, err := os.Stat(filepath.Join(dir, "changed", "a.txt")); err != nil {
		t.Error("an item changed since the scan was deleted")
	}
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(filepath.Join(dir, "open", "a.txt")); err != nil || result.Cleared != 1 || len(result.InUse) != 2 {
			t.Errorf("open item: %v, result %+v", err, result)
		}
	}
	if len(result.Failed) != 0 {
		t.Errorf("failed: %v", result.Failed)
	}
}

// The limits are read out of what each agent's own program answers.
func TestAgentLimits(t *testing.T) {
	var claude AgentPlan
	for _, line := range []string{
		`{"type":"control_response","response":{"subtype":"success","request_id":"usage","response":{"subscription_type":"pro","rate_limits":{"five_hour":{"utilization":69,"resets_at":"2026-12-21T13:50:00+00:00"},"seven_day":{"utilization":50.5,"resets_at":null},"seven_day_opus":null}}}}`,
		`{"type":"control_response","response":{"subtype":"success","request_id":"context","response":{"model":"claude-opus-5-5","maxTokens":1000000}}}`,
	} {
		if _, err := claude.readClaude([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 12, 21, 13, 50, 0, 0, time.UTC)
	if claude.Plan != "Pro" || claude.Window != 1000000 || len(claude.Limits) != 2 || claude.Limits[0].Used != 69 || !claude.Limits[0].Resets.Equal(at) || claude.Limits[1].Name != "Week" {
		t.Errorf("claude: %+v", claude)
	}
	if _, err := claude.readClaude([]byte(`{"response":{"subtype":"error","request_id":"usage","error":"not signed in"}}`)); err == nil || err.Error() != "not signed in" {
		t.Errorf("a refusal reads as %v", err)
	}
	var codex codexLimits
	if err := json.Unmarshal([]byte(`{"rateLimits":{"primary":{"usedPercent":43,"windowDurationMins":300,"resetsAt":1797862497},"secondary":{"usedPercent":28,"windowDurationMins":10080,"resetsAt":null},"planType":"plus"}}`), &codex); err != nil {
		t.Fatal(err)
	}
	if p := codex.plan(); p.Plan != "Plus" || len(p.Limits) != 2 || p.Limits[0].Name != "5 hours" || p.Limits[0].Used != 43 || p.Limits[1].Name != "Week" || !p.Limits[1].Resets.IsZero() {
		t.Errorf("codex: %+v", p)
	}
}

// A chat's figures leave out long pauses, and a file that grew is read on from
// where it was.
func TestReadChatUsage(t *testing.T) {
	start := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)
	at := func(minutes int) string { return start.Add(time.Duration(minutes) * time.Minute).Format(time.RFC3339) }
	claude := func(minutes int, kind string, message obj) string {
		return jsonLine(t, obj{"type": kind, "timestamp": at(minutes), "message": message})
	}
	edit := func(minutes int, path string, size int) string {
		return claude(minutes, "assistant", obj{"model": "claude-opus-5-5", "usage": obj{"input_tokens": 1, "cache_read_input_tokens": size - 1},
			"content": []obj{{"type": "tool_use", "name": "Edit", "input": obj{"file_path": path}}}})
	}
	path := filepath.Join(t.TempDir(), "c.jsonl")
	lines := []string{claude(0, "user", obj{"content": "fix it"}), edit(10, "a.go", 5000), claude(12, "user", obj{"content": []obj{{"type": "tool_result", "content": "ok"}}})}
	writeTestFile(t, path, lines...)
	s := AgentSession{Agent: AgentClaude, Path: path}
	u, err := ReadChatUsage(s)
	if err != nil || u.Active() != 12*time.Minute || u.Messages != 1 || u.Context != 5000 || u.Model != "claude-opus-5-5" || len(u.Files) != 1 {
		t.Fatalf("first read: %+v %v", u, err)
	}
	writeTestFile(t, path, append(lines, claude(120, "user", obj{"content": "more"}), edit(125, "b.go", 9000), edit(126, "a.go", 9500))...)
	if u, err = ReadChatUsage(s); err != nil || u.Active() != 18*time.Minute || u.Messages != 2 || u.Context != 9500 || len(u.Files) != 2 {
		t.Errorf("second read: %+v %v", u, err)
	}
	path = filepath.Join(t.TempDir(), "x.jsonl")
	writeTestFile(t, path,
		jsonLine(t, obj{"timestamp": at(0), "type": "turn_context", "payload": obj{"model": "gpt-6.3"}}),
		codexLine(t, obj{"type": "UserMessage", "content": []obj{{"type": "text", "text": "go"}}}),
		`{"timestamp":"`+at(5)+`","type":"response_item","payload":{}}`,
		jsonLine(t, obj{"timestamp": at(9), "type": "event_msg", "payload": obj{"type": "token_count", "info": obj{"last_token_usage": obj{"total_tokens": 700}, "model_context_window": 1000}}}),
		codexLine(t, obj{"type": "FileChange", "changes": obj{"/a/b.ts": obj{}, "/a/a.ts": obj{}}}))
	if u, err = ReadChatUsage(AgentSession{Agent: AgentCodex, Path: path}); err != nil || u.Active() != 9*time.Minute || u.Messages != 1 || u.Context != 700 || u.Window != 1000 || u.Model != "gpt-6.3" || len(u.Files) != 2 {
		t.Errorf("codex: %+v %v", u, err)
	}
}

// The app's source is found beside the running app, and counts as changed only
// by what the app is built from.
func TestAppSource(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "Worklog.exe")
	old := ExecutablePath
	ExecutablePath = func() (string, error) { return exe, nil }
	defer func() { ExecutablePath = old }()
	writeTestFile(t, exe, "app")
	if _, ok := FindAppSource(); ok {
		t.Fatal("found a source that is not there")
	}
	code := filepath.Join(root, "worklog-go")
	writeTestFile(t, filepath.Join(code, "go.mod"), "module worklog", "", "go 1.26")
	if s, ok := FindAppSource(); !ok || s.Dir != code || s.Code != code {
		t.Errorf("without AGENTS.md: %+v %v", s, ok)
	}
	writeTestFile(t, filepath.Join(root, "AGENTS.md"), "rules")
	s, ok := FindAppSource()
	if !ok || s.Dir != root || s.Code != code {
		t.Fatalf("source = %+v %v", s, ok)
	}
	if !s.Holds(root) || !s.Holds(filepath.Join(code, "internal")) || s.Holds(filepath.Dir(root)) || s.Holds("") || s.Holds(root+"-other") {
		t.Error("the wrong folders are the app's own")
	}
	built := time.Now().Add(-time.Hour)
	touch := func(path string, at time.Time) {
		t.Helper()
		if _, err := os.Stat(path); err != nil {
			writeTestFile(t, path, "x")
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	touch(filepath.Join(code, "go.mod"), built.Add(-time.Hour))
	touch(filepath.Join(code, "main.go"), built.Add(-time.Hour))
	touch(exe, built)
	for _, path := range []string{"tests/a_test.go", "internal/x_test.go", "README.md", ".build/cursors/worklog.mod", ".git/index"} {
		touch(filepath.Join(code, filepath.FromSlash(path)), time.Now())
	}
	if s.Changed() {
		t.Error("tests, notes and build files count as a change to the app")
	}
	touch(filepath.Join(code, "main.go"), time.Now())
	if !s.Changed() {
		t.Error("a change to the app goes unseen")
	}
}

func TestEnhancementWords(t *testing.T) {
	for text, want := range map[string]bool{
		"All tests pass.\n\nEnhancement complete":           true,
		"Done.\n\n**Enhancement complete.**\n":              true,
		"✅ enhancement complete":                            true,
		"I will write Enhancement complete once it is done": false,
		"Enhancement complete\n\nShall I also do X?":        false,
		"": false,
	} {
		if got := SaysEnhancementDone(text); got != want {
			t.Errorf("SaysEnhancementDone(%q) = %v", text, got)
		}
	}
	if strings.ContainsAny(EnhancementBrief, "\n\"%") {
		t.Error("the brief cannot go on a command line")
	}
	if args := strings.Join(claudeChatArgs(ChatOptions{Model: "haiku"}), " "); !strings.Contains(args, "--model haiku") {
		t.Errorf("the model is not on the command line: %s", args)
	}
	if args := strings.Join(claudeChatArgs(ChatOptions{Model: claudeDefaultModel}), " "); strings.Contains(args, "--model") {
		t.Errorf("Claude's own choice is on the command line: %s", args)
	}
	if args := claudeChatArgs(ChatOptions{Brief: "be brief"}); !strings.Contains(strings.Join(args, " "), "--append-system-prompt be brief") {
		t.Errorf("Claude is not told: %v", args)
	}
	if got := codexInstructions("be brief", "/tmp/x"); !strings.HasPrefix(got, "be brief ") || !strings.Contains(got, "/tmp/x") {
		t.Errorf("Codex is told %q", got)
	}
	out := buildOutput("# worklog\r\nld.exe: .rsrc merge failure: multiple non-default manifests\r\nmain.go:3:1: undefined: x\r\nBuild failed\r\nAt D:\\build.ps1:50 char:30\r\n+ throw")
	if out != "# worklog\nmain.go:3:1: undefined: x\nBuild failed" {
		t.Errorf("build output = %q", out)
	}
}

// Only what is in a chat's own folders is listed and deleted: where they are is
// read from Claude Code's record, not from what was said, and never outside the
// temp folder.
func TestChatTempFiles(t *testing.T) {
	temp, outside := t.TempDir(), t.TempDir()
	old := TempFolder
	TempFolder = func() string { return temp }
	defer func() { TempFolder = old }()
	mine, other := filepath.Join(temp, "claude", "s", "1", "scratchpad"), filepath.Join(temp, "claude", "s", "2", "scratchpad")
	writeTestFile(t, filepath.Join(mine, "probe.py"), "print()")
	writeTestFile(t, filepath.Join(mine, "clone", ".git", "HEAD"), strings.Repeat("x", 500))
	writeTestFile(t, filepath.Join(other, "keep.txt"), "x")
	writeTestFile(t, filepath.Join(outside, "scratchpad", "keep.txt"), "x")
	const id = "11111111-aaaa"
	writeTestFile(t, filepath.Join(temp, "claude", "abc", id, "tasks", "b1.output"), "log")
	picture := filepath.Join(temp, "ez-worklog-chat", "image-1.png")
	writeTestFile(t, picture, "png")
	writeTestFile(t, filepath.Join(temp, "ez-worklog-chat", "image-2.png"), "someone else's")
	record := func(dir string) string {
		return jsonLine(t, obj{"type": "attachment", "attachment": obj{"type": "environment", "snapshot": obj{"scratchpadDirectory": dir}}})
	}
	path := filepath.Join(t.TempDir(), "c.jsonl")
	writeTestFile(t, path, jsonLine(t, obj{"type": "user", "message": obj{"content": record(other)}}), record(mine))
	s := AgentSession{Agent: AgentClaude, ID: id, Path: path}
	names := func(files []ChatTempFile) string {
		var out []string
		for _, f := range files {
			out = append(out, f.Name)
		}
		return strings.Join(out, " ")
	}
	files := ChatTempFiles(s, []string{picture})
	if got := names(files); got != "clone probe.py b1.output image-1.png" || !files[0].Git {
		t.Fatalf("temp files = %q, %+v", got, files)
	}
	if r := ClearChatTemp(files); r.Cleared != 4 || len(r.InUse)+len(r.Failed) > 0 {
		t.Errorf("clearing: %+v", r)
	}
	if left := ChatTempFiles(s, []string{picture}); len(left) > 0 {
		t.Errorf("still there: %+v", left)
	}
	if entries, _ := os.ReadDir(mine); len(entries) > 0 {
		t.Error("something was left under another name")
	}
	for _, keep := range []string{mine, filepath.Join(other, "keep.txt"), filepath.Join(temp, "ez-worklog-chat", "image-2.png")} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("%s was deleted", keep)
		}
	}
	for _, dir := range []string{filepath.Join(outside, "scratchpad"), temp, filepath.Join(temp, "claude")} {
		writeTestFile(t, path, record(dir))
		if got := ChatTempFiles(s, nil); len(got) > 0 {
			t.Errorf("a record naming %s lists %q", dir, names(got))
		}
	}

	dir, err := newCodexTempFolder()
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, chatMark), "thread-0001")
	writeTestFile(t, filepath.Join(dir, "out.log"), "log")
	if got := names(ChatTempFiles(AgentSession{Agent: AgentCodex, ID: "thread-0001"}, nil)); got != "out.log" {
		t.Errorf("codex temp files = %q", got)
	}
	if got := ChatTempFiles(AgentSession{Agent: AgentCodex, ID: "thread-0002"}, nil); len(got) > 0 {
		t.Errorf("another chat's files: %q", names(got))
	}
}
