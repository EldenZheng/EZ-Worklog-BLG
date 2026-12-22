package tests

import (
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/assemble"
	"worklog/internal/menus/kanban"
	"worklog/internal/menus/logwork"
	"worklog/internal/menus/sessions"
	"worklog/internal/menus/sprintcalendar"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// stubAgent stands in for Claude or Codex: it keeps what it is sent, and the
// test says what it answers.
type stubAgent struct {
	options backend.ChatOptions
	say     func(backend.ChatEvent)
	sent    []string
	images  []string
	stopped bool
	closed  bool
	refuse  error
	models  []string // those it was switched to
}

func (s *stubAgent) Send(text string, images []string) error {
	if s.refuse != nil {
		return s.refuse
	}
	s.sent, s.images = append(s.sent, text), append(s.images, images...)
	return nil
}
func (s *stubAgent) Stop() error          { s.stopped = true; return nil }
func (s *stubAgent) SetRemote(bool) error { return nil }
func (s *stubAgent) SetModel(m string) error {
	s.models = append(s.models, m)
	return nil
}
func (s *stubAgent) Close() { s.closed = true }

func (s *stubAgent) answer(text string) {
	s.say(backend.ChatEvent{Kind: backend.ChatDelta, Text: text})
	s.say(backend.ChatEvent{Kind: backend.ChatEntry, Message: backend.ChatMessage{Role: backend.RoleAgent, Text: text}})
	s.say(backend.ChatEvent{Kind: backend.ChatTurnEnd})
}

// sessionsPage is the app with two saved chats in one clone, and stub agents.
func sessionsPage(t *testing.T) (*shell.UI, *[]*stubAgent, string) {
	t.Helper()
	claude, codex, repos := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	t.Setenv("CODEX_HOME", codex)
	clone := filepath.Join(repos, "sales-applet")
	if err := os.MkdirAll(clone, 0o755); err != nil {
		t.Fatal(err)
	}
	slashed := filepath.ToSlash(clone)
	write := func(path string, lines ...string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lines := []string{`{"type":"ai-title","aiTitle":"Fix the sales total"}`}
	for i := range 60 {
		at := `"timestamp":"` + time.Now().Add(time.Duration(i-60)*time.Minute).Format(time.RFC3339) + `"`
		lines = append(lines,
			`{"type":"user",`+at+`,"cwd":"`+slashed+`","gitBranch":"main","message":{"content":"Why is the sales total wrong when a line has a discount? See https://github.com/acme/tracker/issues/42"}}`,
			`{"type":"assistant","message":{"model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_read_input_tokens":163998},"content":[{"type":"tool_use","name":"Edit","input":{"file_path":"src/total.ts"}}]}}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"npm test"}}]}}`,
			`{"type":"assistant","message":{"content":[{"type":"text","text":"The discount is taken **twice**:\n\n- once in `+"`lineTotal`"+`\n- again in `+"`invoiceTotal`"+`\n\nI removed the second one."}]}}`)
	}
	write(filepath.Join(claude, "projects", "a", "11111111-aaaa.jsonl"), lines...)
	write(filepath.Join(codex, "sessions", "2026", "12", "21", "rollout-1.jsonl"),
		`{"type":"session_meta","payload":{"id":"22222222-bbbb","cwd":"`+slashed+`","source":"vscode"}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"How does stock work?"}]}}}`)

	var agents []*stubAgent
	start, inline, fetch := backend.StartAgentChat, shell.RunAsyncInline, backend.FetchIssueInfo
	plan, installed := backend.FetchAgentPlan, backend.InstalledAgents
	backend.InstalledAgents = func() []string { return backend.Agents }
	backend.FetchAgentPlan = func(agent string) (backend.AgentPlan, error) {
		if agent == backend.AgentCodex {
			return backend.AgentPlan{Plan: "Plus", Limits: []backend.AgentLimit{{Name: "5 hours", Used: 92, Resets: time.Now().Add(time.Hour)}, {Name: "Week", Used: 28, Resets: time.Now().Add(80 * time.Hour)}}}, nil
		}
		return backend.AgentPlan{Plan: "Pro", Model: "claude-opus-5-5", Window: 1000000,
			Models: []backend.AgentModel{{ID: "default", Name: "Default (Opus 5.5)", Model: "claude-opus-5-5", Default: true}, {ID: "haiku", Name: "Haiku", Model: "claude-haiku-5-5"}},
			Limits: []backend.AgentLimit{{Name: "5 hours", Used: 78, Resets: time.Now().Add(time.Hour)}, {Name: "Week", Used: 50, Resets: time.Now().Add(80 * time.Hour)}}}, nil
	}
	backend.FetchIssueInfo = func(ref string) (backend.IssueInfo, error) {
		return backend.IssueInfo{Title: "Invoice total ignores discounts"}, nil
	}
	backend.StartAgentChat = func(o backend.ChatOptions, on func(backend.ChatEvent)) (backend.AgentChat, error) {
		s := &stubAgent{options: o, say: on}
		agents = append(agents, s)
		return s, nil
	}
	shell.RunAsyncInline = true
	a := test.NewApp()
	a.Settings().SetTheme(shell.GoldTheme{Theme: theme.DefaultTheme()})
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w, CalMonth: "2026-12", RepMonth: "2026-12"}
	ui.Cfg = backend.Config{RepoFolders: []string{repos}, SavedPaths: []backend.SavedPath{
		{Name: "Team rules", Path: clone}, {Name: "Stock notes", Path: clone, Repo: "stock-applet"}}}
	assemble.BuildAllTabs(ui)
	w.SetContent(ui.Tabs)
	w.Resize(fyne.NewSize(1300, 800))
	t.Cleanup(func() {
		backend.StartAgentChat, shell.RunAsyncInline, backend.FetchIssueInfo = start, inline, fetch
		backend.FetchAgentPlan, backend.InstalledAgents = plan, installed
		a.Quit()
	})
	ui.Tabs.SelectName(shell.SessionsTabName)
	sessions.Open(ui)
	return ui, &agents, clone
}

func shows(ui *shell.UI, text string) bool {
	return findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		switch l := o.(type) {
		case *widget.Label:
			return strings.Contains(l.Text, text)
		case *widget.RichText:
			return strings.Contains(l.String(), text)
		}
		return false
	}) != nil
}

// findObject is the first shown object, from the root down, that is wanted.
func findObject(o fyne.CanvasObject, want func(fyne.CanvasObject) bool) fyne.CanvasObject {
	if o == nil || !o.Visible() {
		return nil
	}
	if want(o) {
		return o
	}
	var kids []fyne.CanvasObject
	if c, ok := o.(*fyne.Container); ok {
		kids = c.Objects
	} else if w, ok := o.(fyne.Widget); ok {
		kids = test.WidgetRenderer(w).Objects()
	}
	for _, kid := range kids {
		if found := findObject(kid, want); found != nil {
			return found
		}
	}
	return nil
}

func canvasText(o fyne.CanvasObject) string {
	if c, ok := o.(*canvas.Text); ok {
		return c.Text
	}
	return ""
}

func hasText(ui *shell.UI, text string) bool {
	return findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool { return canvasText(o) == text }) != nil
}

func openChat(t *testing.T, ui *shell.UI, title string) {
	t.Helper()
	row := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		r, ok := o.(*shell.Tappable)
		return ok && r.Feedback != nil && findObject(r.Content, func(o fyne.CanvasObject) bool {
			l, ok := o.(*widget.Label)
			return ok && l.Text == title
		}) != nil
	})
	if row == nil {
		t.Fatalf("%q is not listed", title)
	}
	test.Tap(row.(*shell.Tappable))
}

func messageBox(t *testing.T, ui *shell.UI) fyne.Focusable {
	t.Helper()
	f := ui.Win.Canvas().Focused()
	if f == nil {
		t.Fatal("the message box has no focus")
	}
	return f
}

func pressButton(t *testing.T, ui *shell.UI, label string) {
	t.Helper()
	root := ui.Win.Canvas().Content()
	if top := ui.Win.Canvas().Overlays().Top(); top != nil {
		root = top
	}
	b := findObject(root, func(o fyne.CanvasObject) bool {
		b, ok := o.(*widget.Button)
		return ok && b.Text == label
	})
	if b == nil {
		t.Fatalf("no %q button", label)
	}
	test.Tap(b.(*widget.Button))
}

func snapshot(t *testing.T, ui *shell.UI, name string) {
	dir := os.Getenv("WORKLOG_SNAPSHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, ui.Win.Canvas().Capture()); err != nil {
		t.Fatal(err)
	}
}

// A saved chat opens at its end; a message starts its agent, resuming that
// conversation without prompts and with remote control on.
func TestSessionsOpenAndAnswer(t *testing.T) {
	ui, agents, clone := sessionsPage(t)
	if !shows(ui, "Fix the sales total") || !shows(ui, "How does stock work?") {
		t.Fatal("the saved chats are not listed")
	}
	openChat(t, ui, "Fix the sales total")
	if len(*agents) != 0 {
		t.Fatal("reading a chat started its agent")
	}
	if hasText(ui, "Stock notes") || !hasText(ui, "Team rules") {
		t.Error("the file buttons are not those of the chat's repository")
	}
	snapshot(t, ui, "sessions-open")
	test.Type(messageBox(t, ui), "And with two lines?")
	messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if len(*agents) != 1 {
		t.Fatalf("%d agents started", len(*agents))
	}
	s := (*agents)[0]
	if s.options.SessionID != "11111111-aaaa" || s.options.Limited || !s.options.Remote || s.options.Dir != filepath.ToSlash(clone) && s.options.Dir != clone {
		t.Errorf("started with %+v", s.options)
	}
	if len(s.sent) != 1 || s.sent[0] != "And with two lines?" {
		t.Errorf("sent %q", s.sent)
	}
	if sessions.Working(ui) != 1 {
		t.Error("the chat does not count as working")
	}
	s.say(backend.ChatEvent{Kind: backend.ChatRemote, On: true, URL: "https://claude.ai/code/session_x"})
	s.say(backend.ChatEvent{Kind: backend.ChatStatus, Text: "Running Bash npm test"})
	s.say(backend.ChatEvent{Kind: backend.ChatEntry, Message: backend.ChatMessage{Role: backend.RoleTool, Tool: "Bash", Text: "npm test"}})
	s.say(backend.ChatEvent{Kind: backend.ChatDelta, Text: "Two lines are"})
	if !shows(ui, "Two lines are") || !shows(ui, "Running Bash npm test") {
		t.Error("the answer being written is not shown")
	}
	// Following the answer: its last line stands clear above the message box.
	at := func(text string) (top, bottom float32) {
		o := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
			l, ok := o.(*widget.Label)
			return ok && strings.HasPrefix(l.Text, text)
		})
		y := fyne.CurrentApp().Driver().AbsolutePositionForObject(o).Y
		return y, y + o.Size().Height
	}
	if box, _ := at("Prompts"); true {
		if _, end := at("Running Bash"); end > box {
			t.Errorf("the last line ends at %.0f, behind the message box at %.0f", end, box)
		}
	}
	snapshot(t, ui, "sessions-working")
	pressButton(t, ui, "Stop")
	if !s.stopped {
		t.Error("Stop did not reach the agent")
	}
	s.answer("Two lines are fine.")
	if sessions.Working(ui) != 0 || !shows(ui, "Two lines are fine.") {
		t.Error("the finished answer is not shown")
	}
	if shows(ui, "Running Bash") {
		t.Error("the status stayed after the answer")
	}
}

// Shift+Enter is a new line, a prompt button writes its text filled in, and a
// file button names its path. Neither sends.
func TestSessionsPromptAndFileButtons(t *testing.T) {
	ui, agents, clone := sessionsPage(t)
	openChat(t, ui, "Fix the sales total")
	tap := func(name string) {
		chip := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
			r, ok := o.(*shell.Tappable)
			return ok && findObject(r.Content, func(o fyne.CanvasObject) bool { return canvasText(o) == name }) != nil
		})
		if chip == nil {
			t.Fatalf("no %q button", name)
		}
		test.Tap(chip.(*shell.Tappable))
	}
	tap("Fix this issue")
	tap("Team rules")
	box := messageBox(t, ui).(interface{ SelectedText() string })
	messageBox(t, ui).(fyne.Shortcutable).TypedShortcut(&fyne.ShortcutSelectAll{})
	text := box.SelectedText()
	if !strings.Contains(text, "https://github.com/acme/tracker/issues/42") || strings.Contains(text, "{issue") || !strings.Contains(text, `Check this folder: "`+clone+`"`) {
		t.Errorf("the buttons wrote %q", text)
	}
	if len(*agents) != 0 {
		t.Error("a button sent the message")
	}
	snapshot(t, ui, "sessions-buttons")
}

// chip presses a prompt or file button.
func chip(t *testing.T, ui *shell.UI, name string) {
	t.Helper()
	b := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		r, ok := o.(*shell.Tappable)
		return ok && findObject(r.Content, func(o fyne.CanvasObject) bool { return canvasText(o) == name }) != nil
	})
	if b == nil {
		t.Fatalf("no %q button", name)
	}
	test.Tap(b.(*shell.Tappable))
}

// The list is found by an issue's title too, and can be grouped by issue, the
// chats that name none last.
func TestSessionsByIssue(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	snapshot(t, ui, "sessions-repos")
	if !shows(ui, "sales-applet (2)") || !shows(ui, "#42 Invoice total ignores discounts") {
		t.Error("the list by repository does not name the chat's issue")
	}
	tabs := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		u, ok := o.(*shell.UnderlineTabs)
		return ok && len(u.Options) == 2 && u.Options[1] == "Issues"
	})
	if tabs == nil {
		t.Fatal("no Repos and Issues tabs")
	}
	tabs.(*shell.UnderlineTabs).SetSelected("Issues")
	snapshot(t, ui, "sessions-issues")
	if !shows(ui, "Invoice total ignores discounts (1)") || !shows(ui, "tracker#42") || !shows(ui, "No issue named (1)") {
		t.Error("the list by issue lacks a heading")
	}
	search := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		e, ok := o.(*widget.Entry)
		return ok && e.PlaceHolder == "Search chats"
	})
	search.(*widget.Entry).SetText("ignores discounts")
	if !shows(ui, "Fix the sales total") || shows(ui, "How does stock work?") {
		t.Error("searching for the issue's title does not find its chat alone")
	}
}

// Asked for a worklog, the answer has a button that fills in Log Work's form
// and saves nothing by itself.
func TestSessionsCreateWorklog(t *testing.T) {
	ui, agents, _ := sessionsPage(t)
	openChat(t, ui, "Fix the sales total")
	send := func(text, reply string) {
		test.Type(messageBox(t, ui), text)
		messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
		(*agents)[0].answer(reply)
	}
	has := func() bool {
		return findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
			b, ok := o.(*widget.Button)
			return ok && b.Text == "Create worklog"
		}) != nil
	}
	send("what is left?", "- Test it.\n- Push it.")
	if has() {
		t.Error("an answer nobody asked to be a worklog offers one")
	}
	send("create a worklog for me", "I'd log 45 minutes.\n\n- Found the discount taken twice.\n- Removed the second.\n\n| Task | Minutes |\n|---|---|\n| Fix | 45 |\n| **Total** | **45** |")
	snapshot(t, ui, "sessions-worklog")
	if !has() {
		t.Fatal("the worklog has no Create worklog button")
	}
	pressButton(t, ui, "Create worklog")
	if ui.Tabs.Selected().Text != shell.LogWorkTabName {
		t.Fatalf("on %q", ui.Tabs.Selected().Text)
	}
	time.Sleep(700 * time.Millisecond) // the form slides in
	snapshot(t, ui, "logwork-filled")
	filled := func(want string) bool {
		return findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
			switch e := o.(type) {
			case *widget.Entry:
				return e.Text == want
			case *logwork.RemarkEntry:
				return e.Text == want
			}
			return false
		}) != nil
	}
	points := "- Found the discount taken twice.\n- Removed the second."
	for _, want := range []string{"https://github.com/acme/tracker/issues/42", "45", points, "| Task | Minutes |\n|---|---|\n| Fix | 45 |\n| **Total** | **45** |\n\n" + points} {
		if !filled(want) {
			t.Errorf("the form does not hold %q", want)
		}
	}
	if rows, _ := ui.Store.ReadRows(); len(rows) != 0 {
		t.Errorf("%d entries saved before anyone pressed Save", len(rows))
	}
	// A second worklog asks before it replaces what is there.
	ui.Tabs.SelectName(shell.SessionsTabName)
	pressButton(t, ui, "Create worklog")
	if ui.Win.Canvas().Overlays().Top() == nil {
		t.Fatal("the form was replaced without asking")
	}
	pressButton(t, ui, "Keep it")
}

// A prompt that needs a link asks for it in a chat that names no issue.
func TestSessionsPromptAsksForItsLink(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	ui.Cfg.PromptTemplates = []backend.PromptTemplate{{Name: "Review Translation", Text: "review this PR: {issue_url}"}}
	fyne.CurrentApp().Clipboard().SetContent("https://github.com/acme/sales-applet/pull/7/files")
	openChat(t, ui, "How does stock work?")
	chip(t, ui, "Review Translation")
	if ui.Win.Canvas().Overlays().Top() == nil {
		t.Fatal("it did not ask for the link")
	}
	time.Sleep(700 * time.Millisecond)
	snapshot(t, ui, "sessions-link")
	pressButton(t, ui, "Use this link")
	time.Sleep(600 * time.Millisecond)
	box := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		s, ok := o.(interface{ SelectedText() string })
		f, focusable := o.(fyne.Shortcutable)
		if !ok || !focusable {
			return false
		}
		f.TypedShortcut(&fyne.ShortcutSelectAll{})
		return s.SelectedText() == "review this PR: https://github.com/acme/sales-applet/pull/7"
	})
	if box == nil {
		t.Error("the message does not hold the prompt with its link")
	}
}

// Past the limit a message waits, and goes once another chat is done. One the
// agent refuses comes back to the box.
func TestSessionsWaitTheirTurn(t *testing.T) {
	ui, agents, _ := sessionsPage(t)
	ui.Cfg.AgentsAtOnce = 1
	send := func(title, text string) {
		openChat(t, ui, title)
		test.Type(messageBox(t, ui), text)
		messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyEnter})
	}
	send("Fix the sales total", "one")
	send("How does stock work?", "two")
	if len(*agents) != 1 || sessions.Working(ui) != 2 || !shows(ui, "Waiting: 1 chat working") {
		t.Fatalf("%d agents started, %d chats busy", len(*agents), sessions.Working(ui))
	}
	(*agents)[0].answer("Done.")
	if len(*agents) != 2 || (*agents)[1].sent[0] != "two" || (*agents)[1].options.Agent != backend.AgentCodex {
		t.Fatal("the waiting message did not go")
	}
	if !shows(ui, "New answer") {
		t.Error("the list does not mark the chat that answered")
	}
	(*agents)[1].answer("Done too.")
	(*agents)[1].refuse = errors.New("the chat has closed")
	test.Type(messageBox(t, ui), "three")
	messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	messageBox(t, ui).(fyne.Shortcutable).TypedShortcut(&fyne.ShortcutSelectAll{})
	if got := messageBox(t, ui).(interface{ SelectedText() string }).SelectedText(); got != "three" || !shows(ui, "Not sent: the chat has closed") {
		t.Errorf("the refused message came back as %q", got)
	}
	if sessions.Working(ui) != 0 {
		t.Error("a refused message left the chat working")
	}
}

// A Kanban issue opens the form with its prompt filled in and its clone
// suggested, and Start sends it in a worktree of its own.
func TestSessionsStartFromKanban(t *testing.T) {
	ui, agents, clone := sessionsPage(t)
	issueRemote(t, clone)
	shell.Hooks.StartSession(ui, shell.SessionIssue{Title: "Sales applet: total is wrong", URL: "https://github.com/acme/tracker/issues/42"})
	if ui.Win.Canvas().Overlays().Top() == nil {
		t.Fatal("no form opened")
	}
	time.Sleep(50 * time.Millisecond)
	snapshot(t, ui, "sessions-start")
	findObject(ui.Win.Canvas().Overlays().Top(), func(o fyne.CanvasObject) bool {
		if s, ok := o.(*container.Scroll); ok && s.Content.MinSize().Width > s.Size().Width {
			t.Errorf("the form needs %.0f and has %.0f", s.Content.MinSize().Width, s.Size().Width)
		}
		return false
	})
	agent := findObject(ui.Win.Canvas().Overlays().Top(), func(o fyne.CanvasObject) bool { _, ok := o.(*shell.GoldSelect); return ok })
	if agent.(*shell.GoldSelect).Selected == "" {
		t.Skip("neither agent is installed here")
	}
	pressButton(t, ui, "Start chat")
	if len(*agents) != 1 {
		t.Fatalf("%d agents started", len(*agents))
	}
	s := (*agents)[0]
	if !strings.Contains(filepath.ToSlash(s.options.Dir), "/.claude/worktrees/issue-42-sales-applet") || s.options.SessionID != "" {
		t.Errorf("started with %+v", s.options)
	}
	if got := backend.CloneBranch(s.options.Dir); got != "acme/tracker/issues/42" {
		t.Errorf("it works on %q", got)
	}
	if !shows(ui, "On acme/tracker/issues/42, linked to the issue on GitHub.") {
		t.Error("the chat does not say the branch is linked")
	}
	if hasButton(ui, "Create branch") {
		t.Error("a chat on the issue's branch offers to create it")
	}
	if len(s.sent) != 1 || !strings.Contains(s.sent[0], "Sales applet: total is wrong") || !strings.Contains(s.sent[0], "issues/42") {
		t.Errorf("sent %q", s.sent)
	}
	snapshot(t, ui, "sessions-started")
}

// issueRemote makes dir a clone of a repository on this computer that GitHub's
// links stand for, and has the stubbed GitHub make branches in it.
func issueRemote(t *testing.T, dir string) {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "acme", "sales-applet.git")
	if err := os.MkdirAll(remote, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) {
		t.Helper()
		if _, err := backend.Git(dir, nil, "", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...); err != nil {
			t.Skip("git: ", err)
		}
	}
	run(remote, "init", "--bare", "-b", "main")
	run(dir, "init", "-b", "main")
	run(dir, "remote", "add", "origin", "https://github.com/acme/sales-applet.git")
	run(dir, "config", "url."+filepath.ToSlash(root)+"/.insteadOf", "https://github.com/")
	run(dir, "commit", "--allow-empty", "-m", "one")
	run(dir, "push", "-u", "origin", "main")
	old := backend.Gh
	t.Cleanup(func() { backend.Gh = old })
	backend.Gh = func(args []string, headers ...string) (string, error) {
		q := strings.Join(args, " ")
		switch {
		case strings.Contains(q, "createLinkedBranch"):
			got := map[string]string{}
			for _, a := range args {
				if k, v, ok := strings.Cut(a, "="); ok && len(k) == 1 {
					got[k] = v
				}
			}
			run(remote, "branch", got["b"], got["o"])
			return `{"data":{"createLinkedBranch":{"linkedBranch":{"ref":{"name":"x"}}}}}`, nil
		case strings.Contains(q, "code:repository"):
			return `{"data":{"issue":{"issue":{"id":"ISSUE"}},"code":{"id":"CODE"}}}`, nil
		}
		return old(args, headers...)
	}
}

func hasButton(ui *shell.UI, label string) bool {
	return findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		b, ok := o.(*widget.Button)
		return ok && b.Text == label
	}) != nil
}

// A chat already held about an issue can be put on the issue's branch.
func TestChatMovesToItsIssuesBranch(t *testing.T) {
	ui, _, clone := sessionsPage(t)
	issueRemote(t, clone)
	openChat(t, ui, "How does stock work?")
	if hasButton(ui, "Create branch") {
		t.Error("a chat about no issue offers a branch")
	}
	openChat(t, ui, "Fix the sales total")
	snapshot(t, ui, "chat-create-branch")
	pressButton(t, ui, "Create branch")
	snapshot(t, ui, "chat-create-branch-ask")
	if got := backend.CloneBranch(clone); got != "main" {
		t.Fatalf("on %q before the user agreed", got)
	}
	pressButton(t, ui, "Create branch")
	if got := backend.CloneBranch(clone); got != "acme/tracker/issues/42" {
		t.Errorf("on %q", got)
	}
	// The chat's file still says main, and must not bring the button back.
	sessions.Open(ui)
	if hasButton(ui, "Create branch") || !shows(ui, "linked to the issue on GitHub") {
		t.Error("the chat does not know its branch")
	}
}

// The model is changed in the chat: for an agent at work, and for one started
// later.
func TestChatModelIsChanged(t *testing.T) {
	ui, agents, _ := sessionsPage(t)
	openChat(t, ui, "Fix the sales total")
	picker := func() *shell.GoldSelect {
		s := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
			s, ok := o.(*shell.GoldSelect)
			return ok && s.Visible() && len(s.Options) == 2 && s.Options[1] == "Haiku"
		})
		if s == nil {
			t.Fatal("the chat lists no models")
		}
		return s.(*shell.GoldSelect)
	}
	snapshot(t, ui, "chat-model")
	if got := picker().Selected; got != "Default (Opus 5.5)" {
		t.Errorf("shows %q", got)
	}
	picker().SetSelected("Haiku")
	test.Type(messageBox(t, ui), "hi")
	pressButton(t, ui, "Send")
	agent := (*agents)[0]
	if agent.options.Model != "haiku" || len(agent.models) != 0 {
		t.Errorf("started on %q", agent.options.Model)
	}
	picker().SetSelected("Default (Opus 5.5)")
	if len(agent.models) != 1 || agent.models[0] != "default" {
		t.Errorf("switched to %q", agent.models)
	}
	agent.say(backend.ChatEvent{Kind: backend.ChatModel, Err: errors.New("not on this plan")})
	if !shows(ui, "not on this plan") {
		t.Error("a refused model goes unsaid")
	}
}

func TestSessionsSettingsAndTempFiles(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	old := backend.TempFolder
	dir := t.TempDir()
	backend.TempFolder = func() string { return dir }
	t.Cleanup(func() { backend.TempFolder = old })
	month := time.Now().Add(-30 * 24 * time.Hour)
	for _, name := range []string{"old-build", "report.tmp", "today.log"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, make([]byte, 5000), 0o644); err != nil {
			t.Fatal(err)
		}
		if name != "today.log" {
			_ = os.Chtimes(path, month, month)
		}
	}
	ui.Tabs.SelectName(shell.SettingsTabName)
	ui.Win.Resize(fyne.NewSize(1300, 3500))
	snapshot(t, ui, "settings")
	ui.Win.Resize(fyne.NewSize(1300, 800))
	fold := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		r, ok := o.(*shell.Tappable)
		return ok && findObject(r.Content, func(o fyne.CanvasObject) bool { return canvasText(o) == "Space Management" }) != nil
	})
	if fold == nil {
		t.Fatal("Settings has no Space Management section")
	}
	test.Tap(fold.(*shell.Tappable))
	time.Sleep(700 * time.Millisecond) // the fold's slide
	pressButton(t, ui, "Find temp files")
	time.Sleep(50 * time.Millisecond)
	snapshot(t, ui, "temp-files")
	pressButton(t, ui, "Delete")
	pressButton(t, ui, "Delete")
	left, _ := os.ReadDir(dir)
	if len(left) != 1 || left[0].Name() != "today.log" {
		t.Errorf("left behind: %v", left)
	}
}

// The figures beside a chat say what is left of the limits and what the chat
// holds, and stay away once hidden.
func TestChatFigures(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	if !shows(ui, "Claude Pro") || !shows(ui, "78% used") || !shows(ui, "Codex Plus") {
		t.Error("the limits do not show before a chat is open")
	}
	if _, err := ui.Store.AppendRows([]backend.Row{{"date": "2026-12-20", "minutes": "95", "issue": "acme/tracker#42"}}); err != nil {
		t.Fatal(err)
	}
	openChat(t, ui, "Fix the sales total")
	snapshot(t, ui, "chats-figures")
	for _, want := range []string{"164k of 1M", "59m", "1h 35m", "Files changed", "Opus 5.5"} {
		if !shows(ui, want) {
			t.Errorf("the chat's figures lack %q", want)
		}
	}
	toggle := func() {
		tip := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
			c, ok := o.(*shell.TipCaption)
			return ok && strings.HasPrefix(c.Text, "Show or hide the limits")
		})
		if tip == nil {
			t.Fatal("no way to hide the figures")
		}
		tip.(*shell.TipCaption).Tapped(nil)
	}
	toggle()
	if shows(ui, "Claude Pro") {
		t.Error("the figures did not hide")
	}
	if cfg, _ := ui.Store.LoadConfig(); !cfg.ChatFiguresOff {
		t.Error("hiding them is not remembered")
	}
	toggle()
	if !shows(ui, "Claude Pro") {
		t.Error("the figures did not come back")
	}
	ui.Win.Resize(fyne.NewSize(900, 700))
	snapshot(t, ui, "chats-narrow")
	if shows(ui, "Claude Pro") {
		t.Error("a narrow window squeezes the chat for the figures")
	}
}

// An issue's chat button opens the chat about it, with its issue unfolded in
// the list; an issue without one gets the form.
func TestIssueOpensItsChat(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	if ui.ChatIcon("No issue", "not a link") != nil {
		t.Error("something that is no issue has a chat button")
	}
	has := ui.ChatIcon("Invoice total", "acme/tracker#42").(*shell.ChatIcon)
	none := ui.ChatIcon("Another", "https://github.com/acme/tracker/issues/43").(*shell.ChatIcon)
	if !has.Has() || none.Has() {
		t.Fatalf("has a chat: %v and %v", has.Has(), none.Has())
	}
	ui.Tabs.SelectName(shell.KanbanTabName)
	has.Tapped(nil)
	if ui.Tabs.Selected().Text != shell.SessionsTabName || ui.Win.Canvas().Overlays().Top() != nil {
		t.Fatal("the chat did not open")
	}
	if !shows(ui, "tracker#42") || !shows(ui, "I removed the second one.") {
		t.Error("the chat is not on screen beside its issue")
	}
	none.Tapped(nil)
	if ui.Win.Canvas().Overlays().Top() == nil {
		t.Fatal("no form opened for an issue without a chat")
	}
}

// EZ Chats stands in the middle of the bar, or beside its neighbours when the
// window leaves no room there.
func TestChatsTabStandsInTheMiddle(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	at := func(name string) (left, right float32) {
		for i, item := range ui.Tabs.Items {
			if item.Text == name {
				p := fyne.CurrentApp().Driver().AbsolutePositionForObject(ui.Tabs.Views[i])
				return p.X, p.X + ui.Tabs.Views[i].Size().Width
			}
		}
		t.Fatalf("no %s tab", name)
		return 0, 0
	}
	for _, width := range []float32{1000, 1300, 1920} {
		ui.Win.Resize(fyne.NewSize(width, 800))
		left, right := at(shell.SessionsTabName)
		next, _ := at(shell.KanbanTabName)
		if right > next {
			t.Errorf("at %.0f it runs into Kanban: %.0f past %.0f", width, right, next)
		}
		if _, end := at(shell.ReportTabName); width >= 1300 && left < end {
			t.Errorf("at %.0f it covers Report: %.0f before %.0f", width, left, end)
		}
		if middle := (left + right) / 2; width == 1920 && (middle < 959 || middle > 961) {
			t.Errorf("at %.0f its middle is at %.0f", width, middle)
		}
	}
	snapshot(t, ui, "bar-wide")
}

// Every card of an issue has its chat button: Kanban's, the Sprint Calendar's
// (a block too short for one goes without) and those that sum up an issue.
func TestIssueCardsHaveAChatButton(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	k := ui.Kanban
	b := doneHistoryBoard()
	b.Items = nil
	for _, n := range []string{"42", "43"} {
		b.Items = append(b.Items, backend.SprintItem{ID: "I" + n, Title: "Invoice total ignores discounts on issue " + n,
			URL: "https://github.com/acme/tracker/issues/" + n, Status: "Created", SprintID: "current"})
	}
	k.Plan.Boards = []backend.SprintBoard{b}
	k.Plan.Tasks = map[string]backend.SprintTask{}
	var cards []fyne.CanvasObject
	add := func(name string, card fyne.CanvasObject, want int) {
		n := 0
		walkCanvas(card, func(o fyne.CanvasObject) {
			if c, ok := o.(*shell.ChatIcon); ok && c.Visible() {
				n++
			}
		})
		if n != want {
			t.Errorf("%s: %d chat buttons, want %d", name, n, want)
		}
		cards = append(cards, card)
	}
	host := container.NewWithoutLayout()
	ui.Win.SetContent(host)
	place := func(o fyne.CanvasObject) fyne.CanvasObject {
		host.Add(o)
		o.Move(fyne.NewPos(float32(10+(len(cards)%4)*320), float32(10+(len(cards)/4)*190)))
		for range 2 { // wrapped text knows its height once it has its width
			o.Resize(fyne.NewSize(300, o.MinSize().Height))
		}
		return o
	}
	for _, it := range b.Items {
		add("Kanban", place(shell.HoverBubble(shell.PlannerPlanColor, kanban.CardContents(k, b, it))), 1)
		add("summary", place(ui.IssueSummaryCard(it.URL, it.Title, "60m", nil, false)), 1)
	}
	for i, minutes := range []int{15, 30, 60, 120} {
		it := b.Items[i%2]
		c := backend.SprintCandidate{Key: it.Key(b.ID), Item: it}
		k.Plan.Tasks[c.Key] = backend.SprintTask{Blocks: []backend.PlanBlock{{Date: "2026-12-21", Start: 540, Minutes: minutes}}}
		want := 1
		if minutes <= 30 {
			want = 0
		}
		add("a block of "+strconv.Itoa(minutes), place(sprintcalendar.PlannerCard(k, c, 0)), want)
	}
	snapshot(t, ui, "chat-buttons")
}

// enhancementPage is sessionsPage with the app's source beside a stand-in for
// the running app, and one chat already held in it.
func enhancementPage(t *testing.T) (*shell.UI, *[]*stubAgent, string) {
	t.Helper()
	root := tempDir(t)
	exe := filepath.Join(root, "Worklog.exe")
	write := func(path string, lines ...string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "worklog-go", "go.mod"), "module worklog")
	write(filepath.Join(root, "worklog-go", "main.go"), "package main")
	write(filepath.Join(root, "AGENTS.md"), "rules")
	write(exe, "old")
	path, build, relaunch, quit := backend.ExecutablePath, backend.BuildApp, backend.Relaunch, sessions.QuitForRebuild
	backend.ExecutablePath = func() (string, error) { return exe, nil }
	t.Cleanup(func() {
		backend.ExecutablePath, backend.BuildApp, backend.Relaunch, sessions.QuitForRebuild = path, build, relaunch, quit
	})
	ui, agents, _ := sessionsPage(t)
	write(filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", "b", "33333333-cccc.jsonl"),
		`{"type":"ai-title","aiTitle":"Softer lines"}`,
		`{"type":"user","cwd":"`+filepath.ToSlash(root)+`","message":{"content":"Make the lines softer"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Which lines?"}]}}`)
	ui.Tabs.SelectName(shell.EnhancementTabName)
	sessions.OpenEnhancement(ui)
	return ui, agents, exe
}

// EZ Worklog Enhancement holds the app's own chats, tells the agent the app
// stays open, and once it says it is done, builds the app and swaps it in.
func TestEnhancementRebuildsTheApp(t *testing.T) {
	ui, agents, exe := enhancementPage(t)
	if !shows(ui, "Softer lines") || shows(ui, "Fix the sales total") {
		t.Error("the menu lists the wrong chats")
	}
	ui.Tabs.SelectName(shell.SessionsTabName)
	sessions.Open(ui)
	if shows(ui, "Softer lines") || !shows(ui, "Fix the sales total") {
		t.Error("the app's own chats are in EZ Chats too")
	}
	ui.Tabs.SelectName(shell.EnhancementTabName)

	plus := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		b, ok := o.(*widget.Button)
		return ok && b.Visible() && b.Icon != nil && b.Icon.Name() == theme.ContentAddIcon().Name()
	})
	test.Tap(plus.(*widget.Button))
	form := ui.Win.Canvas().Overlays().Top()
	if form == nil || contains(labels(form), "Repository") {
		t.Fatal("the form did not open, or asks which repository")
	}
	snapshot(t, ui, "enhancement-form")
	box := findObject(form, func(o fyne.CanvasObject) bool {
		e, ok := o.(interface{ SetPlaceHolder(string) })
		_, focus := o.(fyne.Focusable)
		return ok && e != nil && focus
	})
	test.Type(box.(fyne.Focusable), "Add a dark blue theme")
	pressButton(t, ui, "Start chat")
	if len(*agents) != 1 {
		t.Fatalf("%d agents started", len(*agents))
	}
	agent := (*agents)[0]
	if agent.options.Dir != filepath.Dir(exe) || agent.options.Brief != backend.EnhancementBrief {
		t.Errorf("the agent works in %s, told %q", agent.options.Dir, agent.options.Brief)
	}
	agent.say(backend.ChatEvent{Kind: backend.ChatStarted, Text: "44444444-dddd"})
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(filepath.Dir(exe), "worklog-go", "main.go"), later, later); err != nil {
		t.Fatal(err)
	}
	if ui.Tabs.BesideShown() {
		t.Error("the app can be rebuilt while the agent is still at work")
	}
	agent.answer("Added it. For the worklog:\n\n- Added the theme.\n- Tested it.\n\nEnhancement complete")
	time.Sleep(50 * time.Millisecond)
	snapshot(t, ui, "enhancement-complete")
	if !ui.Tabs.BesideShown() {
		t.Fatal("the app cannot be rebuilt once the work is done")
	}
	if hasButton(ui, "Create worklog") {
		t.Error("work on the app itself offers a worklog")
	}
	// It stands beside the menu's own tab, whatever menu is open.
	ui.Tabs.SelectName(shell.SettingsTabName)
	bar := fyne.CurrentApp().Driver()
	button := findObject(ui.Tabs, func(o fyne.CanvasObject) bool {
		b, ok := o.(*widget.Button)
		return ok && b.Text == "Close and rebuild"
	})
	for i, item := range ui.Tabs.Items {
		if item.Text != shell.EnhancementTabName {
			continue
		}
		tab := ui.Tabs.Views[i]
		if gap := bar.AbsolutePositionForObject(button).X - bar.AbsolutePositionForObject(tab).X - tab.Size().Width; gap < 0 || gap > 30 {
			t.Errorf("Close and rebuild is %.0f from the tab", gap)
		}
	}
	ui.Tabs.SelectName(shell.EnhancementTabName)

	// A build that fails changes nothing, and the agent can be told why.
	backend.BuildApp = func(backend.AppSource) (string, error) {
		return "", backend.ErrBuild{Output: "main.go:3:1: undefined: blue"}
	}
	quit := false
	sessions.QuitForRebuild = func() { quit = true }
	pressButton(t, ui, "Close and rebuild")
	snapshot(t, ui, "enhancement-failed")
	if raw, _ := os.ReadFile(exe); quit || string(raw) != "old\n" || findObject(ui.Win.Canvas().Overlays().Top(), func(o fyne.CanvasObject) bool {
		l, ok := o.(*widget.Label)
		return ok && strings.Contains(l.Text, "undefined: blue")
	}) == nil {
		t.Error("a failed build touched the app, or was not reported")
	}
	pressButton(t, ui, "Ask to fix it")
	if last := agent.sent[len(agent.sent)-1]; !strings.Contains(last, "undefined: blue") {
		t.Errorf("the agent was sent %q", last)
	}
	agent.answer("Fixed.\n\n**Enhancement complete**")

	backend.BuildApp = func(backend.AppSource) (string, error) {
		path := filepath.Join(tempDir(t), "Worklog.exe")
		return path, os.WriteFile(path, []byte("new"), 0o755)
	}
	// A new app that does not start is taken out again.
	backend.Relaunch = func(string) error { return errors.New("access is denied") }
	pressButton(t, ui, "Close and rebuild")
	if raw, _ := os.ReadFile(exe); quit || string(raw) != "old\n" {
		t.Errorf("the app is %q after a new one that would not start", raw)
	}
	if hasButtonIn(ui.Win.Canvas().Overlays().Top(), "Ask to fix it") {
		t.Error("an agent is offered what is not its fault")
	}
	pressButton(t, ui, "Close")
	started := ""
	backend.Relaunch = func(path string) error { started = path; return nil }
	pressButton(t, ui, "Close and rebuild")
	if raw, _ := os.ReadFile(exe); !quit || started != exe || string(raw) != "new" {
		t.Errorf("quit %v, started %q, app %q", quit, started, raw)
	}
}

func hasButtonIn(o fyne.CanvasObject, label string) bool {
	return findObject(o, func(o fyne.CanvasObject) bool { b, ok := o.(*widget.Button); return ok && b.Text == label }) != nil
}

// Settings takes EZ Worklog Enhancement off the bar and brings it back, with
// what is beside it.
func TestEnhancementMenuCanBeHidden(t *testing.T) {
	ui, _, exe := enhancementPage(t)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(filepath.Dir(exe), "worklog-go", "main.go"), later, later); err != nil {
		t.Fatal(err)
	}
	sessions.OpenEnhancement(ui)
	if !ui.Tabs.BesideShown() {
		t.Fatal("the app cannot be rebuilt")
	}
	ui.Tabs.SelectName(shell.SettingsTabName)
	ui.Win.Resize(fyne.NewSize(1300, 3500))
	tick := func() *widget.Check {
		c := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
			c, ok := o.(*widget.Check)
			return ok && c.Text == shell.EnhancementTabName
		})
		if c == nil {
			t.Fatal("Settings has no tick for the menu")
		}
		return c.(*widget.Check)
	}
	tick().SetChecked(false)
	snapshot(t, ui, "enhancement-off")
	if ui.Tabs.TabShown(shell.EnhancementTabName) || ui.Tabs.BesideShown() {
		t.Error("the menu stays on the bar")
	}
	if cfg, _ := ui.Store.LoadConfig(); !cfg.EnhancementOff {
		t.Error("hiding it is not remembered")
	}
	tick().SetChecked(true)
	if !ui.Tabs.TabShown(shell.EnhancementTabName) || !ui.Tabs.BesideShown() {
		t.Error("the menu did not come back")
	}
	// Off when the app starts, it never shows.
	ui.Cfg.EnhancementOff = true
	assemble.BuildAllTabs(ui)
	if ui.Tabs.TabShown(shell.EnhancementTabName) || !ui.Tabs.TabShown(shell.SessionsTabName) {
		t.Error("the bar starts with the wrong menus")
	}
}

// Rebuilding asks first while another chat is still working.
func TestRebuildWaitsForOtherChats(t *testing.T) {
	ui, agents, exe := enhancementPage(t)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(filepath.Dir(exe), "worklog-go", "main.go"), later, later); err != nil {
		t.Fatal(err)
	}
	built := false
	backend.BuildApp = func(backend.AppSource) (string, error) { built = true; return "", errors.New("stop here") }
	ui.Tabs.SelectName(shell.SessionsTabName)
	openChat(t, ui, "Fix the sales total")
	test.Type(messageBox(t, ui), "carry on")
	pressButton(t, ui, "Send")
	if len(*agents) != 1 {
		t.Fatal("the other chat did not start")
	}
	ui.Tabs.SelectName(shell.EnhancementTabName)
	sessions.OpenEnhancement(ui)
	pressButton(t, ui, "Close and rebuild")
	popup := ui.Win.Canvas().Overlays().Top()
	if built || popup == nil {
		t.Fatal("it did not ask before cutting a chat short")
	}
	pressButton(t, ui, "Rebuild anyway")
	if !built {
		t.Error("it did not build once told to")
	}
}

// A message sent while the app builds does not cost the rebuild: the new
// build waits for that chat to finish, then goes in without asking again.
func TestRebuildWaitsForAMessageSentWhileBuilding(t *testing.T) {
	ui, agents, exe := enhancementPage(t)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(filepath.Dir(exe), "worklog-go", "main.go"), later, later); err != nil {
		t.Fatal(err)
	}
	ui.Tabs.SelectName(shell.SessionsTabName)
	openChat(t, ui, "Fix the sales total")
	test.Type(messageBox(t, ui), "carry on")
	ui.Tabs.SelectName(shell.EnhancementTabName)
	sessions.OpenEnhancement(ui)
	backend.BuildApp = func(backend.AppSource) (string, error) {
		ui.Tabs.SelectName(shell.SessionsTabName) // the user writes to a chat meanwhile
		pressButton(t, ui, "Send")
		ui.Tabs.SelectName(shell.EnhancementTabName)
		path := filepath.Join(tempDir(t), "Worklog.exe")
		return path, os.WriteFile(path, []byte("new"), 0o755)
	}
	quit, started := false, ""
	sessions.QuitForRebuild = func() { quit = true }
	backend.Relaunch = func(path string) error { started = path; return nil }
	pressButton(t, ui, "Close and rebuild")
	if len(*agents) != 1 {
		t.Fatal("the message was not sent")
	}
	if quit || ui.Win.Canvas().Overlays().Top() != nil || !hasButton(ui, "Rebuilds when chats finish") {
		t.Fatal("the new build should wait for the chat, without asking")
	}
	(*agents)[0].answer("Done.")
	if raw, _ := os.ReadFile(exe); !quit || started != exe || string(raw) != "new" {
		t.Errorf("the new build did not go in once the chat finished: quit %v, %q", quit, raw)
	}
}

// A chat's temp files are listed beside it, and deleted once agreed to.
func TestChatTempFilesAreListedAndDeleted(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	temp := tempDir(t)
	old := backend.TempFolder
	backend.TempFolder = func() string { return temp }
	t.Cleanup(func() { backend.TempFolder = old })
	tasks := filepath.Join(temp, "claude", "x", "11111111-aaaa", "tasks")
	if err := os.MkdirAll(tasks, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 8 {
		if err := os.WriteFile(filepath.Join(tasks, "a rather long name of a log "+strconv.Itoa(i)+".txt"), make([]byte, 1000*(i+1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	openChat(t, ui, "Fix the sales total")
	snapshot(t, ui, "chat-temp")
	if !shows(ui, "Temp files") || !shows(ui, "and 2 more") || !shows(ui, "35.2 KiB") {
		t.Fatal("the temp files are not listed")
	}
	pressButton(t, ui, "Delete all")
	popup := ui.Win.Canvas().Overlays().Top()
	if entries, _ := os.ReadDir(tasks); len(entries) != 8 || popup == nil {
		t.Fatal("deleting did not ask first")
	}
	snapshot(t, ui, "chat-temp-ask")
	pressButton(t, ui, "Delete")
	if entries, _ := os.ReadDir(tasks); len(entries) != 0 || !shows(ui, "None left by this chat.") {
		t.Errorf("%d left, or still listed", len(entries))
	}
}
