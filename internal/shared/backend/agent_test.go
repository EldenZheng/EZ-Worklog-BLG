package backend

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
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

// The chats of the chat folders are listed with those of the repo folders: the
// home folder's until Settings names others, without those run in the temp folder.
func TestAgentSessionsInChatFolders(t *testing.T) {
	claude, home := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	old := TempFolder
	TempFolder = func() string { return filepath.Join(home, "temp") }
	t.Cleanup(func() { TempFolder = old })
	repos, notes := filepath.Join(home, "code"), t.TempDir()
	for name, dir := range map[string]string{"1": home, "2": filepath.Join(home, "ideas", "x"), "3": filepath.Join(home, "temp", "y"), "4": filepath.Join(repos, "app"), "5": notes} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(claude, "projects", name, name+".jsonl"),
			jsonLine(t, obj{"type": "user", "cwd": dir, "message": obj{"content": "hello"}}))
	}
	for _, c := range []struct {
		about string
		cfg   Config
		want  map[string]string
	}{
		{"at first", Config{RepoFolders: []string{repos}}, map[string]string{"1": filepath.Base(home), "2": "ideas", "4": "app"}},
		{"with another", Config{ChatFolders: []string{notes}}, map[string]string{"5": filepath.Base(notes)}},
		{"with none", Config{RepoFolders: []string{repos}, ChatFolders: []string{}}, map[string]string{"4": "app"}},
	} {
		got := map[string]string{}
		for _, s := range AgentSessions(c.cfg) {
			got[s.ID] = s.Repo
		}
		if !maps.Equal(got, c.want) {
			t.Errorf("%s: listed %v, want %v", c.about, got, c.want)
		}
	}
	if !inTempFolder(`\\?\`+filepath.Join(home, "temp", "y")) || inTempFolder(home) || inTempFolder("") {
		t.Error("the temp folder is not told from others")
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
	for _, msg := range []ChatMessage{claude, codex} {
		full, data, err := msg.Pictures[0].Open()
		if err != nil || full.Bounds().Size() != image.Pt(1200, 600) || !bytes.Equal(data, raw.Bytes()) {
			t.Fatalf("did not recover the original screenshot, %v", err)
		}
	}
	if err := os.Remove(file); err != nil {
		t.Error(err)
	}
	if _, _, err := codex.Pictures[0].Open(); err == nil {
		t.Error("a missing screenshot still opened")
	}
}

func TestCodexSavedImagesSurviveMissingTempFiles(t *testing.T) {
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewNRGBA(image.Rect(0, 0, 580, 320))); err != nil {
		t.Fatal(err)
	}
	embedded := "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw.Bytes())
	remote := codexMessages([]byte(codexLine(t, obj{"type": "UserMessage", "content": []obj{
		{"type": "image", "url": embedded}, {"type": "image", "url": "https://example.invalid/image.png"},
	}})))
	remote[0].loadPictures(false)
	if len(remote[0].Pictures) != 1 || remote[0].Images != 2 {
		t.Fatal("only the image embedded by the remote client should be visible")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "a screenshot.png")
	session := AgentSession{Agent: AgentCodex, Path: filepath.Join(dir, "test.jsonl")}
	earlier := codexLine(t, obj{"type": "UserMessage", "content": []obj{{"type": "text", "text": "earlier"}}})
	local := codexLine(t, obj{"type": "UserMessage", "content": []obj{
		{"type": "local_image", "path": path}, {"type": "local_image", "path": path + ".other"}}})
	input := func(role, file string) string {
		return jsonLine(t, obj{"type": "response_item", "payload": obj{
			"type": "message", "role": role, "content": []obj{
				{"type": "input_text", "text": strings.Repeat("x", transcriptChunk)},
				{"type": "input_text", "text": `<image name=[Image #1] path="` + file + `">`},
				{"type": "input_image", "image_url": embedded},
				{"type": "input_text", "text": "</image>"},
			},
		}})
	}
	// The embedded image is on the other side of both a chunk and a page.
	writeTestFile(t, session.Path, earlier, input("user", path), local)
	got, offset, err := ReadTranscript(session, -1, 1)
	if err != nil || len(got) != 1 || got[0].Images != 2 || len(got[0].Pictures) != 1 {
		t.Fatalf("did not recover just the matching image: %v, %v", got, err)
	}
	if _, data, err := got[0].Pictures[0].Open(); err != nil || !bytes.Equal(data, raw.Bytes()) {
		t.Errorf("wrong contents for recovered picture: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("opening the picture recreated the deleted file")
	}
	if prior, _, err := ReadTranscript(session, offset, 1); err != nil || len(prior) != 1 || prior[0].Text != "earlier" {
		t.Fatalf("paging lost the earlier message: %v, %v", prior, err)
	}
	for _, line := range []string{input("user", path+".wrong"), input("assistant", path), earlier} {
		writeTestFile(t, session.Path, line, local)
		if got, _, err := ReadTranscript(session, -1, 1); err != nil || len(got) != 1 || len(got[0].Pictures) != 0 {
			t.Fatal("an unrelated image was used")
		}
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
	if line, err := terminalCommand(ChatOptions{Agent: AgentCodex, SessionID: "11111111-aaaa", Limited: true, Model: "gpt-6.3-astra", Effort: "persistent"}); err != nil ||
		line != "codex resume 11111111-aaaa -c model_reasoning_effort=persistent --model gpt-6.3-astra" {
		t.Error(line, err)
	}
	for _, agent := range Agents {
		if _, err := terminalCommand(ChatOptions{Agent: agent, Effort: "low & whoami"}); err == nil {
			t.Error("an effort with shell characters was accepted")
		}
	}
	if line, err := terminalCommand(ChatOptions{Agent: AgentClaude, Limited: true, Model: "sonnet[1m]", Effort: "max"}); err != nil || line != "claude --effort max --model sonnet[1m]" {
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

// The models come from the agents themselves: the older ones Claude Code keeps
// out of its own list are marked, and those Codex hides left out.
func TestAgentsNameTheirModels(t *testing.T) {
	var claude AgentPlan
	id, err := claude.readClaude([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"start","response":{"models":[` +
		`{"value":"default","displayName":"Default (recommended)","resolvedModel":"claude-opus-5-5","supportedEffortLevels":["low","high","max"]},{"value":"haiku","displayName":"Haiku","resolvedModel":"claude-haiku-5-5"},` +
		`{"value":"claude-opus-4-1","displayName":"Opus 4.1","overflow":true}]}}}`))
	want := []AgentModel{{ID: "default", Name: "Default (Opus 5.5)", Model: "claude-opus-5-5", Default: true, Efforts: []string{"low", "high", "max"}}, {ID: "haiku", Name: "Haiku", Model: "claude-haiku-5-5"},
		{ID: "claude-opus-4-1", Name: "Opus 4.1", Old: true}}
	if err != nil || id != "start" || !reflect.DeepEqual(claude.Models, want) {
		t.Errorf("%s %v %+v", id, err, claude.Models)
	}
	var codex codexModels
	if err := json.Unmarshal([]byte(`{"data":[{"id":"a","model":"gpt-x","displayName":"GPT X","isDefault":true,"hidden":false,`+
		`"supportedReasoningEfforts":[{"reasoningEffort":"low","description":"Fast"},{"reasoningEffort":"xhigh","description":"Deep"}],"defaultReasoningEffort":"low"},{"id":"b","model":"gpt-old","hidden":true},{"id":"gpt-y"}]}`), &codex); err != nil {
		t.Fatal(err)
	}
	if got, want := codex.list(), []AgentModel{{ID: "gpt-x", Name: "GPT X", Model: "gpt-x", Default: true, Efforts: []string{"low", "xhigh"}}, {ID: "gpt-y", Name: "gpt-y", Model: "gpt-y"}}; !reflect.DeepEqual(got, want) {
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
		`{"type":"control_response","response":{"subtype":"success","request_id":"settings","response":{"effective":{"effortLevel":"high"},"applied":{"model":"claude-opus-5-5","effort":"xhigh"}}}}`,
	} {
		if _, err := claude.readClaude([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 12, 21, 13, 50, 0, 0, time.UTC)
	if claude.Plan != "Pro" || claude.Window != 1000000 || claude.Effort != "xhigh" || len(claude.Limits) != 2 || claude.Limits[0].Used != 69 || !claude.Limits[0].Resets.Equal(at) || claude.Limits[1].Name != "Week" {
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

// input stands in for an agent's program: it is given each line sent to it.
type input func([]byte)

func (f input) Write(b []byte) (int, error) { f(b); return len(b), nil }
func (input) Close() error                  { return nil }

func TestChatsForgetLocalMessageIDsAndShowRemoteMessages(t *testing.T) {
	var shown []string
	on := func(e ChatEvent) { shown = append(shown, e.Message.Text) }
	claude := &claudeChat{sent: map[string]bool{}, on: on, p: &agentProcess{}}
	codex := &codexChat{sent: map[string]bool{}, on: on, s: &codexServer{stopped: true}}
	for i := range 100 {
		id := strconv.Itoa(i)
		claude.sent[id], codex.sent[id] = true, true
		claude.line([]byte(jsonLine(t, obj{"type": "user", "uuid": id, "message": obj{"content": "local"}})))
		codex.event("item/completed", []byte(jsonLine(t, obj{"item": obj{"type": "userMessage", "clientId": id, "content": []obj{{"type": "text", "text": "local"}}}})))
	}
	claude.line([]byte(`{"type":"user","uuid":"remote","message":{"content":"one"}}`))
	codex.event("item/completed", []byte(`{"item":{"type":"userMessage","clientId":"remote","content":[{"type":"text","text":"two"}]}}`))
	if !slices.Equal(shown, []string{"one", "two"}) {
		t.Fatalf("messages shown: %v", shown)
	}
	claude.p.asked = true
	if claude.Send("closed", nil) == nil || codex.Send("closed", nil) == nil {
		t.Fatal("a closed chat accepted a message")
	}
	if len(claude.sent) != 0 || len(codex.sent) != 0 {
		t.Fatalf("retained %d Claude and %d Codex message IDs", len(claude.sent), len(codex.sent))
	}
}

func TestCodexKeepsThePickedModelAndEffortFromThreadToTurn(t *testing.T) {
	s := &codexServer{p: &agentProcess{}, calls: map[int]chan codexReply{}, chats: map[string]*codexChat{}}
	dir := t.TempDir()
	old, oldTemp := codexShared.server, TempFolder
	codexShared.server, TempFolder = s, func() string { return dir }
	t.Cleanup(func() { codexShared.server, TempFolder = old, oldTemp })
	const model, effort = "gpt-6.3-astra", "persistent"
	var methods []string
	s.p.stdin = input(func(line []byte) {
		var req struct {
			ID     int
			Method string
			Params obj
		}
		if err := json.Unmarshal(line, &req); err != nil {
			t.Fatal(err)
		}
		methods = append(methods, req.Method)
		result := obj{}
		switch req.Method {
		case "account/rateLimits/read", "model/list":
		case "config/read":
			result["config"] = obj{"model": "gpt-6.2-sol", "model_reasoning_effort": "xhigh"}
		case "thread/start", "thread/resume":
			if req.Params["model"] != model || !reflect.DeepEqual(req.Params["config"], obj{"model_reasoning_effort": effort, "features.default_mode_request_user_input": true}) {
				t.Errorf("%s did not carry the choices: %v", req.Method, req.Params)
			}
			result = obj{"thread": obj{"id": "saved"}, "reasoningEffort": "low"}
		case "turn/start":
			if req.Params["model"] != model || req.Params["effort"] != effort || req.Params["threadId"] != "saved" {
				t.Errorf("wrong choices for the message: %v", req.Params)
			}
		default:
			t.Fatalf("unexpected request %q", req.Method)
		}
		s.line([]byte(jsonLine(t, obj{"id": req.ID, "result": result})))
	})
	if plan, err := codexPlan(); err != nil || plan.Model != "gpt-6.2-sol" || plan.Effort != "xhigh" {
		t.Fatalf("configured defaults: %+v, %v", plan, err)
	}
	methods = nil
	for _, id := range []string{"", "saved"} {
		var shown string
		c, err := startCodexChat(ChatOptions{Dir: dir, SessionID: id, Model: model, Effort: effort}, func(e ChatEvent) {
			if e.Kind == ChatEffort {
				shown = e.Text
			}
		})
		if err != nil || shown != effort {
			t.Fatalf("chat %q reports effort %q: %v", id, shown, err)
		}
		if err := c.Send("continue", nil); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(methods, []string{"thread/start", "turn/start", "thread/resume", "turn/start"}) {
		t.Fatal(methods)
	}
}

// To keep the limits up to date a chat already running is asked, and no program
// is started where that is not allowed.
func TestLimitsComeFromARunningChat(t *testing.T) {
	old := lookPath
	t.Cleanup(func() { lookPath = old })
	started := 0
	lookPath = func(string) (string, error) { started++; return "", errors.New("not found") }
	for _, agent := range Agents {
		if _, err := fetchAgentLimits(agent, false); !errors.Is(err, ErrNotRunning) || started != 0 {
			t.Errorf("%s, not running: %v, %d started", agent, err, started)
		}
	}
	answers := func(response string) *claudeChat {
		c := &claudeChat{p: &agentProcess{gone: make(chan struct{})}, on: func(e ChatEvent) { t.Errorf("the chat was told %+v", e) }}
		c.p.stdin = input(func(line []byte) {
			if response == "" {
				close(c.p.gone)
				return
			}
			if !bytes.Contains(line, []byte(`"get_usage"`)) {
				t.Errorf("asked %s", line)
			}
			go c.line([]byte(`{"type":"control_response","response":{"request_id":"usage",` + response + `}}`))
		})
		claudeChats.Store(c, true)
		t.Cleanup(func() { claudeChats.Delete(c) })
		return c
	}
	c := answers(`"subtype":"success","response":{"subscription_type":"pro","rate_limits":{"five_hour":{"utilization":12}}}`)
	for range 3 {
		if plan, err := fetchAgentLimits(AgentClaude, true); err != nil || plan.Plan != "Pro" || len(plan.Limits) != 1 || plan.Limits[0].Used != 12 {
			t.Fatalf("a running chat said %+v, %v", plan, err)
		}
	}
	c.line([]byte(`{"type":"control_response","response":{"request_id":"usage","subtype":"success"}}`)) // too late: nobody waits for it
	if started != 0 {
		t.Error("a program was started with a chat running")
	}
	claudeChats.Delete(c)
	// One that refuses, or ends before it answers, is as good as none.
	for name, response := range map[string]string{"refuses": `"subtype":"error","error":"no"`, "ends": ""} {
		c := answers(response)
		if _, err := fetchAgentLimits(AgentClaude, false); !errors.Is(err, ErrNotRunning) {
			t.Errorf("a chat that %s: %v", name, err)
		}
		claudeChats.Delete(c)
	}
	if _, err := fetchAgentLimits(AgentClaude, true); err == nil || started != 1 {
		t.Errorf("with none running: %v, %d started", err, started)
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
	path = filepath.Join(t.TempDir(), "e.jsonl")
	answered := func(model, effort string) string {
		return jsonLine(t, obj{"type": "assistant", "effort": effort, "message": obj{"model": model, "content": []obj{{"type": "text", "text": "ok"}}}})
	}
	writeTestFile(t, path, answered("claude-opus-5-6", "high"), answered("claude-opus-5-6", "max"),
		jsonLine(t, obj{"type": "assistant", "error": "rate_limit", "message": obj{"model": "<synthetic>", "content": []obj{{"type": "text", "text": "You've hit your 5-hour limit"}}}}))
	if u, err = ReadChatUsage(AgentSession{Agent: AgentClaude, Path: path}); err != nil || u.Model != "claude-opus-5-6" || u.Effort != "max" {
		t.Errorf("claude's effort: %+v %v", u, err)
	}
	path = filepath.Join(t.TempDir(), "x.jsonl")
	writeTestFile(t, path,
		jsonLine(t, obj{"timestamp": at(0), "type": "turn_context", "payload": obj{"model": "previous", "effort": "persistent"}}),
		jsonLine(t, obj{"timestamp": at(0), "type": "turn_context", "payload": obj{"model": "gpt-6.3"}}),
		codexLine(t, obj{"type": "UserMessage", "content": []obj{{"type": "text", "text": "go"}}}),
		`{"timestamp":"`+at(5)+`","type":"response_item","payload":{}}`,
		jsonLine(t, obj{"timestamp": at(9), "type": "event_msg", "payload": obj{"type": "token_count", "info": obj{"last_token_usage": obj{"total_tokens": 700}, "model_context_window": 1000}}}),
		codexLine(t, obj{"type": "FileChange", "changes": obj{"/a/b.ts": obj{}, "/a/a.ts": obj{}}}))
	if u, err = ReadChatUsage(AgentSession{Agent: AgentCodex, Path: path}); err != nil || u.Active() != 9*time.Minute || u.Messages != 1 || u.Context != 700 || u.Window != 1000 || u.Model != "gpt-6.3" || u.Effort != "" || len(u.Files) != 2 {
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
	// Left unsaid, a resumed chat stays on the model it last had.
	if args := strings.Join(claudeChatArgs(ChatOptions{SessionID: "abc", Model: claudeDefaultModel}), " "); !strings.Contains(args, "--model default") || strings.Contains(args, "--effort") {
		t.Errorf("the default model is not on the command line: %s", args)
	}
	if args := strings.Join(claudeChatArgs(ChatOptions{}), " "); strings.Contains(args, "--model") {
		t.Errorf("a model nobody picked is on the command line: %s", args)
	}
	if args := strings.Join(claudeChatArgs(ChatOptions{Effort: "max"}), " "); !strings.Contains(args, "--effort max") {
		t.Errorf("the effort is not on the command line: %s", args)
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

// Closing a chat's session ends the shell a terminal runs it in, with the agent
// it started, and leaves the app's own agents and other chats alone.
func TestChatTerminalsAreFoundByTheirSession(t *testing.T) {
	procs := readProcs("10 1 cmd.exe /k claude --resume 1234abcd-ee\n" +
		"11 10 claude.exe --resume 1234abcd-ee --dangerously-skip-permissions\n" +
		"12 2 claude.exe -p --input-format stream-json --resume 1234abcd-ee\n" +
		"13 1 codex resume 99999999-ff\n" +
		"not a process line\n")
	got := chatRoots(runningChat(procs, "1234abcd-ee"))
	if len(got) != 1 || got[0].PID != 10 {
		t.Errorf("ends %+v", got)
	}
}

func TestCloseChatTerminalsEndsTheProgram(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a program")
	}
	id := "0fa1c2e3-" + strconv.Itoa(os.Getpid())
	cmd := exec.Command("sh", "-c", "sleep 60; : "+id)
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd.exe", "/c", "ping -n 60 127.0.0.1 >nul & rem "+id)
	}
	hideConsole(cmd)
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	if n, err := CloseChatTerminals(id); err != nil || n != 1 {
		t.Fatalf("ended %d: %v", n, err)
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the program is still running")
	}
	if n, err := CloseChatTerminals(id); err != nil || n != 0 {
		t.Errorf("found %d once it ended: %v", n, err)
	}
	if _, err := CloseChatTerminals("not an id!"); err == nil {
		t.Error("a bad session ID reached the command line")
	}
}

func TestAgentVersions(t *testing.T) {
	for _, c := range []struct {
		v    AgentVersions
		want bool
	}{
		{AgentVersions{"2.1.353", "2.1.355"}, true},
		{AgentVersions{"2.1.355", "2.1.355"}, false},
		{AgentVersions{"0.180.0", "0.179.0"}, false},
		{AgentVersions{"", "2.1.355"}, false},
		{AgentVersions{"2.1.353", ""}, false},
	} {
		if got := c.v.Behind(); got != c.want {
			t.Errorf("%+v behind = %v", c.v, got)
		}
	}
	if got := programVersion.FindString("codex-cli 0.179.0\n"); got != "0.179.0" {
		t.Errorf("read %q", got)
	}
	if got := lastWords("Checking for updates...\r\x1b[32mSuccessfully updated to 2.1.355\x1b[0m\n\n"); got != "Successfully updated to 2.1.355" {
		t.Errorf("last words %q", got)
	}
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if got := claudeUpdateChannel(); got != "" {
		t.Errorf("no settings read as %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"autoUpdatesChannel":"stable"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := claudeUpdateChannel(); got != "stable" {
		t.Errorf("channel %q", got)
	}
}

// An update's download is read while it is still being written, and only its own.
func TestStagedBytes(t *testing.T) {
	dir := t.TempDir()
	for name, size := range map[string]int{"2.1.356.4242.1797992786161.f9259259": 3000, "2.1.356.99.1797992473499.4242": 500} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, name, "claude.exe"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close() // open until the sizes are read
		if _, err := f.Write(make([]byte, size)); err != nil {
			t.Fatal(err)
		}
	}
	if got := stagedBytes(dir, 4242); got != 3000 {
		t.Errorf("read %d bytes", got)
	}
	if got := stagedBytes(filepath.Join(dir, "none"), 4242); got != 0 {
		t.Errorf("read %d bytes of no download", got)
	}
}

// The Codex an update replaced is deleted, and nothing else beside it.
func TestOldCodexIsCleared(t *testing.T) {
	prefix := t.TempDir()
	dir := filepath.Join(prefix, "node_modules", "@openai")
	kept := []string{"codex", "codex-sdk", ".codex-sdk-piJsaoH2", ".codex-notes"}
	for _, name := range append([]string{".codex-piJsaoH2"}, kept...) {
		if err := os.MkdirAll(filepath.Join(dir, name, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "bin", "codex.js"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	command := filepath.Join(prefix, "codex.cmd")
	if got := codexPackages(command); got != dir {
		t.Fatalf("packages in %q, want %q", got, dir)
	}
	if got, err := filepath.EvalSymlinks(dir); err != nil || codexPackages(filepath.Join(dir, "codex", "bin", "codex.js")) != got {
		t.Errorf("a link into the package leads to %q", codexPackages(filepath.Join(dir, "codex", "bin", "codex.js")))
	}
	names := func() []string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range entries {
			out = append(out, e.Name())
		}
		slices.Sort(out)
		return out
	}

	old := lookPath
	t.Cleanup(func() { lookPath = old })
	lookPath = func(string) (string, error) { return "", errors.New("not found") }
	clearOldCodex(command)
	if !slices.Contains(names(), ".codex-piJsaoH2") {
		t.Error("the old Codex went while the new one does not run")
	}
	removeRetiredCodex(dir)
	slices.Sort(kept)
	if got := names(); !slices.Equal(got, kept) {
		t.Errorf("left %q, want %q", got, kept)
	}
}

// The real programs and their published versions, when asked for with
// WORKLOG_LIVE_AGENTS=1: it starts them and goes online.
func TestFetchAgentVersionsHere(t *testing.T) {
	if os.Getenv("WORKLOG_LIVE_AGENTS") == "" {
		t.Skip("set WORKLOG_LIVE_AGENTS=1 to read the installed agents")
	}
	for _, agent := range InstalledAgents() {
		v := FetchAgentVersions(agent)
		t.Logf("%s: %+v", agent, v)
		if v.Installed == "" || v.Latest == "" {
			t.Errorf("%s: %+v", agent, v)
		}
	}
}

// Claude says when its limit resets in an event of its own, before or after the
// message about it, and in the saved message itself.
func TestClaudeSaysWhenItsLimitResets(t *testing.T) {
	var got []ChatEvent
	c := &claudeChat{sent: map[string]bool{}, on: func(e ChatEvent) { got = append(got, e) }}
	event := `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1798208400,"rateLimitType":"five_hour"}}`
	message := `{"type":"assistant","error":"rate_limit","message":{"model":"<synthetic>","content":[{"type":"text","text":"You've hit your 5-hour limit"}]}}`
	saved := `{"type":"assistant","error":"rate_limit","quotaLimits":{"status":"rejected","resetsAt":1798208400},"message":{"model":"<synthetic>","content":[{"type":"text","text":"You've hit your 5-hour limit"}]}}`
	result := `{"type":"result","subtype":"success","is_error":true,"result":"You've hit your 5-hour limit"}`
	at := time.Unix(1798208400, 0)
	for _, lines := range [][]string{{event, message, result}, {message, event, result}, {saved, result}} {
		got = nil
		for _, line := range lines {
			c.line([]byte(line))
		}
		end := got[len(got)-1]
		if end.Kind != ChatTurnEnd || end.Err == nil || !end.Limit || !end.Resets.Equal(at) {
			t.Errorf("ended as %+v", end)
		}
	}
	got = nil
	c.line([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1798208400}}`))
	c.line([]byte(`{"type":"result","subtype":"success"}`))
	if end := got[len(got)-1]; end.Limit || !end.Resets.IsZero() {
		t.Errorf("a warning ended as %+v", end)
	}
}

// What an agent says between two answers does not count as work: nothing would
// say when that work ends, and the chat's row would keep its loading bar.
func TestNothingAfterAnAnswerCountsAsWork(t *testing.T) {
	var got []ChatEvent
	on := func(e ChatEvent) { got = append(got, e) }
	claude := &claudeChat{sent: map[string]bool{}, on: on}
	claude.stream = &cliStream{label: "Claude", events: true, status: claude.status}
	begins := `{"type":"system","subtype":"init","session_id":"a","model":"claude-opus-5-5"}`
	refused := `{"type":"assistant","error":"rate_limit","message":{"model":"<synthetic>","content":[{"type":"text","text":"You've hit your 5-hour limit"}]}}`
	ends := `{"type":"result","subtype":"success","is_error":true,"result":"You've hit your 5-hour limit"}`
	remote := `{"type":"system","subtype":"bridge_state","state":"reconnecting"}`
	last := func(want ChatEventKind, what string) {
		t.Helper()
		if len(got) == 0 || got[len(got)-1].Kind != want {
			t.Errorf("%s: heard %+v", what, got)
		}
	}
	claude.line([]byte(remote))
	if len(got) != 0 {
		t.Errorf("heard %+v before the first message", got)
	}
	claude.line([]byte(begins))
	last(ChatStatus, "an answer begins")
	got = nil
	claude.line([]byte(remote))
	last(ChatStatus, "remote control in an answer")
	claude.line([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1798208400}}`))
	claude.line([]byte(refused))
	claude.line([]byte(ends))
	claude.line([]byte(remote))
	claude.line([]byte(`{"type":"system","subtype":"api_retry","attempt":1,"max_retries":10,"error_status":429,"error":"rate_limit"}`))
	last(ChatTurnEnd, "after the limit")
	// Claude Code gives the reset once, not with the next message it refuses.
	for _, line := range []string{begins, refused, ends} {
		claude.line([]byte(line))
	}
	if end := got[len(got)-1]; end.Kind != ChatTurnEnd || !end.Limit || !end.Resets.Equal(time.Unix(1798208400, 0)) {
		t.Errorf("the second refusal ended as %+v", end)
	}

	got = nil
	codex := &codexChat{sent: map[string]bool{}, on: on}
	codex.event("turn/started", []byte(`{"turn":{"id":"one"}}`))
	last(ChatStatus, "a Codex turn begins")
	codex.event("error", []byte(`{"turnId":"one","willRetry":false,"error":{"message":"You've hit your usage limit."}}`))
	codex.event("turn/completed", []byte(`{"turn":{"id":"one","status":"failed","error":{"message":"You've hit your usage limit.","codexErrorInfo":"usageLimitExceeded"}}}`))
	last(ChatTurnEnd, "the Codex limit")
	if end := got[len(got)-1]; !end.Limit {
		t.Errorf("Codex ended as %+v", end)
	}
	codex.event("item/started", []byte(`{"turnId":"one","item":{"type":"commandExecution","command":"npm start"}}`))
	last(ChatTurnEnd, "a Codex command left running")
	codex.event("turn/started", []byte(`{"turn":{"id":"two"}}`))
	last(ChatStatus, "the next Codex turn")
}
