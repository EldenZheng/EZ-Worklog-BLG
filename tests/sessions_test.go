package tests

import (
	"errors"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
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
	efforts []string // as models
	remotes []bool   // as models
}

func (s *stubAgent) Send(text string, images []string) error {
	if s.refuse != nil {
		return s.refuse
	}
	s.sent, s.images = append(s.sent, text), append(s.images, images...)
	return nil
}
func (s *stubAgent) Stop() error { s.stopped = true; return nil }
func (s *stubAgent) SetRemote(on bool) error {
	s.remotes = append(s.remotes, on)
	return nil
}
func (s *stubAgent) SetModel(m string) error {
	s.models = append(s.models, m)
	return nil
}
func (s *stubAgent) SetEffort(e string) error {
	s.efforts = append(s.efforts, e)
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

	agents, w := stubAgents(t)
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w, CalMonth: "2026-12", RepMonth: "2026-12"}
	ui.Cfg = backend.Config{RepoFolders: []string{repos}, SavedPaths: []backend.SavedPath{
		{Name: "Team rules", Path: clone}, {Name: "Stock notes", Path: clone, Repo: "stock-applet"}}}
	assemble.BuildAllTabs(ui)
	w.SetContent(ui.Tabs)
	w.Resize(fyne.NewSize(1300, 800))
	ui.Tabs.SelectName(shell.SessionsTabName)
	sessions.Open(ui)
	return ui, agents, clone
}

// stubAgents puts stub agents in the place of Claude and Codex, with a window
// for the page that chats with them.
func stubAgents(t *testing.T) (*[]*stubAgent, fyne.Window) {
	t.Helper()
	var agents []*stubAgent
	start, inline, fetch := backend.StartAgentChat, shell.RunAsyncInline, backend.FetchIssueInfo
	plan, installed, versions, update := backend.FetchAgentPlan, backend.InstalledAgents, backend.FetchAgentVersions, backend.UpdateAgent
	limits := backend.FetchAgentLimits
	backend.FetchAgentLimits = func(string, bool) (backend.AgentPlan, error) { return backend.AgentPlan{}, backend.ErrNotRunning }
	backend.InstalledAgents = func() []string { return backend.Agents }
	backend.FetchAgentVersions = func(agent string) backend.AgentVersions {
		if agent == backend.AgentCodex {
			return backend.AgentVersions{Installed: "0.179.0", Latest: "0.179.0"}
		}
		return backend.AgentVersions{Installed: "2.1.353", Latest: "2.1.355"}
	}
	backend.UpdateAgent = func(agent string, _ backend.UpdateProgress) (string, error) {
		t.Fatalf("%s was updated", agent)
		return "", nil
	}
	backend.FetchAgentPlan = func(agent string) (backend.AgentPlan, error) {
		if agent == backend.AgentCodex {
			return backend.AgentPlan{Plan: "Plus", Limits: []backend.AgentLimit{{Name: "5 hours", Used: 92, Resets: time.Now().Add(time.Hour)}, {Name: "Week", Used: 28, Resets: time.Now().Add(80 * time.Hour)}}}, nil
		}
		return backend.AgentPlan{Plan: "Pro", Model: "claude-opus-5-5", Window: 1000000,
			Models: []backend.AgentModel{{ID: "default", Name: "Default (Opus 5.5)", Model: "claude-opus-5-5", Default: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}},
				{ID: "haiku", Name: "Haiku", Model: "claude-haiku-5-5", Efforts: []string{"low", "high"}}}, Effort: "xhigh",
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
	t.Cleanup(func() {
		backend.StartAgentChat, shell.RunAsyncInline, backend.FetchIssueInfo = start, inline, fetch
		backend.FetchAgentPlan, backend.InstalledAgents, backend.FetchAgentLimits = plan, installed, limits
		backend.FetchAgentVersions, backend.UpdateAgent = versions, update
		a.Quit()
	})
	return &agents, a.NewWindow("t")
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
// conversation without prompts and out of remote control's reach.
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
	if s.options.SessionID != "11111111-aaaa" || s.options.Limited || s.options.Remote || s.options.Dir != filepath.ToSlash(clone) && s.options.Dir != clone {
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
	box := fyne.CurrentApp().Driver().AbsolutePositionForObject(messageBox(t, ui).(fyne.CanvasObject)).Y
	if _, end := at("Running Bash"); end > box {
		t.Errorf("the last line ends at %.0f, behind the message box at %.0f", end, box)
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
	// An answer to a message that asks for none is not a worklog, however it
	// is written.
	send("what is left now?", "- Ship it.\n- Tell the team.")
	offers := 0
	findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		if b, ok := o.(*widget.Button); ok && b.Text == "Create worklog" {
			offers++
		}
		return false
	})
	if offers != 1 {
		t.Errorf("%d answers offer a worklog, want the one asked for", offers)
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

// The model and effort can be picked in the form, before the chat starts, even
// when the agent says its models only once the form is open.
func TestNewChatStartsOnTheModelPicked(t *testing.T) {
	ui, agents, clone := sessionsPage(t)
	issueRemote(t, clone)
	known, _ := backend.FetchAgentPlan(backend.AgentClaude)
	backend.FetchAgentPlan = func(string) (backend.AgentPlan, error) { return backend.AgentPlan{}, nil }
	readLimitsAgain(t, ui)
	shell.Hooks.StartSession(ui, shell.SessionIssue{Title: "Sales applet: total is wrong", URL: "https://github.com/acme/tracker/issues/42"})
	picker := func(named string) *shell.GoldSelect {
		s, _ := findObject(ui.Win.Canvas().Overlays().Top(), func(o fyne.CanvasObject) bool {
			s, ok := o.(*shell.GoldSelect)
			return ok && s.PlaceHolder == named
		}).(*shell.GoldSelect)
		return s
	}
	if picker("Model") != nil || picker("Effort") != nil {
		t.Error("the form offers models before any are known")
	}
	backend.FetchAgentPlan = func(agent string) (backend.AgentPlan, error) {
		if agent == backend.AgentCodex {
			return backend.AgentPlan{Models: []backend.AgentModel{{ID: "gpt-x", Name: "GPT X", Model: "gpt-x", Default: true, Efforts: []string{"low"}}}}, nil
		}
		return known, nil
	}
	readLimitsAgain(t, ui)
	if model, effort := picker("Model"), picker("Effort"); model == nil || effort == nil ||
		model.Selected != "Default (Opus 5.5)" || effort.Selected != "Extra high effort" {
		t.Fatalf("the form shows %+v and %+v", model, effort)
	}
	time.Sleep(50 * time.Millisecond)
	snapshot(t, ui, "sessions-start-model")

	// Another agent has models of its own, and forgets what was picked.
	agent := picker("Pick an agent")
	picker("Effort").SetSelected("Max effort")
	agent.SetSelected(backend.AgentLabel(backend.AgentCodex))
	if got := picker("Model").Options; !slices.Equal(got, []string{"GPT X"}) {
		t.Errorf("Codex offers %q", got)
	}
	agent.SetSelected(backend.AgentLabel(backend.AgentClaude))
	if got := picker("Effort").Selected; got != "Extra high effort" {
		t.Errorf("back on Claude at %q", got)
	}

	// A model that cannot think at the level picked drops it.
	picker("Effort").SetSelected("Max effort")
	picker("Model").SetSelected("Haiku")
	if got := picker("Effort"); got.Selected != "" || len(got.Options) != 2 {
		t.Errorf("on Haiku: %q of %q", got.Selected, got.Options)
	}
	picker("Effort").SetSelected("High effort")
	pressButton(t, ui, "Start chat")
	if len(*agents) != 1 {
		t.Fatalf("%d agents started", len(*agents))
	}
	if o := (*agents)[0].options; o.Agent != backend.AgentClaude || o.Model != "haiku" || o.Effort != "high" {
		t.Errorf("started %s on %q at %q", o.Agent, o.Model, o.Effort)
	}
	for _, want := range []string{"Haiku", "High effort"} {
		if findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
			s, ok := o.(*shell.GoldSelect)
			return ok && s.Selected == want
		}) == nil {
			t.Errorf("the chat does not show %s", want)
		}
	}
}

// readLimitsAgain presses the refresh button over the limits.
func readLimitsAgain(t *testing.T, ui *shell.UI) {
	t.Helper()
	again := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		b, ok := o.(*widget.Button)
		return ok && b.Text == "" && b.Icon != nil && b.Icon.Name() == theme.ViewRefreshIcon().Name()
	})
	if again == nil {
		t.Fatal("the limits cannot be read again")
	}
	test.Tap(again.(*widget.Button))
}

// Claude resumes a chat on the model it last had, even one since replaced, so
// it is started on the one the picker shows.
func TestSavedChatRunsOnTheModelShown(t *testing.T) {
	model := func(id, name, resolved string) backend.AgentModel {
		return backend.AgentModel{ID: id, Name: name, Model: resolved, Default: id == "default"}
	}
	newer := []backend.AgentModel{model("default", "Default (Opus 5.6)", "claude-opus-5-6"), model("sonnet", "Sonnet 5.6", "claude-sonnet-5-6")}
	sonnet := []backend.AgentModel{model("default", "Default (Sonnet 5.6)", "claude-sonnet-5-6"), model("opus", "Opus 5.6", "claude-opus-5-6")}
	old := model("claude-opus-5-5", "Opus 5.5", "claude-opus-5-5")
	old.Old = true
	// The saved chat was last answered by Opus 5.5.
	for name, c := range map[string]struct {
		plan        backend.AgentPlan
		shown, told string
		options     int
	}{
		"replaced by the default":       {backend.AgentPlan{Model: "claude-opus-5-6", Models: append(slices.Clone(newer), old)}, "Default (Opus 5.6)", "default", 2},
		"replaced by another":           {backend.AgentPlan{Model: "claude-sonnet-5-6", Models: sonnet}, "Opus 5.6", "opus", 2},
		"still the one in the settings": {backend.AgentPlan{Model: "claude-opus-5-5", Models: append(slices.Clone(newer), old)}, "Opus 5.5", "claude-opus-5-5", 3},
		"its kind is gone":              {backend.AgentPlan{Model: "claude-sonnet-5-6", Models: sonnet[:1]}, "Default (Sonnet 5.6)", "default", 1},
	} {
		t.Run(name, func(t *testing.T) {
			ui, agents, _ := sessionsPage(t)
			backend.FetchAgentPlan = func(string) (backend.AgentPlan, error) { return c.plan, nil }
			readLimitsAgain(t, ui)
			openChat(t, ui, "Fix the sales total")
			picker := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
				s, ok := o.(*shell.GoldSelect)
				return ok && s.PlaceHolder == "Model"
			}).(*shell.GoldSelect)
			if picker.Selected != c.shown || len(picker.Options) != c.options {
				t.Errorf("shows %q of %q", picker.Selected, picker.Options)
			}
			test.Type(messageBox(t, ui), "hi")
			pressButton(t, ui, "Send")
			if got := (*agents)[0].options.Model; got != c.told {
				t.Errorf("shows %q and started on %q", picker.Selected, got)
			}
		})
	}
}

// A chat resumed before the models were known is put on the one shown once they
// are, and only then.
func TestSavedChatIsToldItsModelLate(t *testing.T) {
	ui, agents, _ := sessionsPage(t)
	known, _ := backend.FetchAgentPlan(backend.AgentClaude)
	plan := backend.AgentPlan{}
	backend.FetchAgentPlan = func(string) (backend.AgentPlan, error) { return plan, nil }
	readLimitsAgain(t, ui)
	openChat(t, ui, "Fix the sales total")
	test.Type(messageBox(t, ui), "hi")
	pressButton(t, ui, "Send")
	agent := (*agents)[0]
	if agent.options.Model != "" || len(agent.models) != 0 {
		t.Fatalf("started on %q, then %q", agent.options.Model, agent.models)
	}
	plan = known
	readLimitsAgain(t, ui)
	readLimitsAgain(t, ui)
	if !slices.Equal(agent.models, []string{"default"}) {
		t.Errorf("told %q", agent.models)
	}
}

// How hard the agent thinks is picked under the model: the levels are the
// model's own, and the one shown is the user's setting until one is picked.
func TestChatEffortIsChanged(t *testing.T) {
	ui, agents, _ := sessionsPage(t)
	openChat(t, ui, "Fix the sales total")
	efforts := func() *shell.GoldSelect {
		s := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
			s, ok := o.(*shell.GoldSelect)
			return ok && s.PlaceHolder == "Effort"
		})
		if s == nil {
			t.Fatal("the chat has no effort picker")
		}
		return s.(*shell.GoldSelect)
	}
	models := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		s, ok := o.(*shell.GoldSelect)
		return ok && s.PlaceHolder == "Model"
	}).(*shell.GoldSelect)
	snapshot(t, ui, "chat-effort")
	if got := efforts(); !got.Visible() || got.Selected != "Extra high effort" || len(got.Options) != 5 {
		t.Fatalf("shows %q of %q", got.Selected, got.Options)
	}
	efforts().SetSelected("Max effort")
	test.Type(messageBox(t, ui), "hi")
	pressButton(t, ui, "Send")
	agent := (*agents)[0]
	if agent.options.Effort != "max" || len(agent.efforts) != 0 {
		t.Errorf("started at %q, then %q", agent.options.Effort, agent.efforts)
	}
	efforts().SetSelected("Low effort")
	if !slices.Equal(agent.efforts, []string{"low"}) {
		t.Errorf("switched to %q", agent.efforts)
	}
	// A model that can think at it keeps it; one that cannot goes back to the
	// user's setting, which Haiku does not offer either.
	models.SetSelected("Haiku")
	if got := efforts(); got.Selected != "Low effort" || !slices.Equal(got.Options, []string{"Low effort", "High effort"}) {
		t.Errorf("on Haiku: %q of %q", got.Selected, got.Options)
	}
	models.SetSelected("Default (Opus 5.5)")
	efforts().SetSelected("Max effort")
	models.SetSelected("Haiku")
	if got := efforts().Selected; got != "" {
		t.Errorf("Haiku shows %q, which it cannot do", got)
	}
	agent.say(backend.ChatEvent{Kind: backend.ChatEffort, Err: errors.New("not for this model")})
	if !shows(ui, "not for this model") {
		t.Error("a refused effort goes unsaid")
	}
}

func TestSessionsSettingsAndTempFiles(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	old := backend.TempFolder
	dir := tempDir(t)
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
	var left []os.DirEntry
	if !settles(func() bool {
		left, _ = os.ReadDir(dir)
		return len(left) == 1 && left[0].Name() == "today.log"
	}) {
		t.Errorf("left behind: %v", left)
	}
}

// settles waits for a folder to be as done says after a delete. Windows can
// list a deleted file for a moment longer while a virus scanner has it open.
func settles(done func() bool) bool {
	for deadline := time.Now().Add(3 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			return false
		}
	}
	return true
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
	// The + washes gold over the shared slow fade, as the menu's other controls
	// do, rather than snapping on.
	if fade := reflect.ValueOf(plus).Elem().FieldByName("worklogHoverFade").Int(); time.Duration(fade) != shell.SlowFade {
		t.Errorf("the + fades its hover over %v", time.Duration(fade))
	}
	// Its gold icon stays readable: the wash under the pointer is faint gold,
	// not the solid gold of other quiet buttons.
	plus.(*widget.Button).MouseIn(&desktop.MouseEvent{})
	wash := color.NRGBAModel.Convert(test.WidgetRenderer(plus.(*widget.Button)).Objects()[0].(*canvas.Rectangle).FillColor).(color.NRGBA)
	if wash.A == 0 || wash.A > 0x60 || !(wash.R > wash.G && wash.G > wash.B) {
		t.Errorf("the + should wash a faint gold under the pointer, got %v", wash)
	}
	plus.(*widget.Button).MouseOut()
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
	if !settles(func() bool {
		sessions.Open(ui) // reads what is left again
		entries, _ := os.ReadDir(tasks)
		return len(entries) == 0 && shows(ui, "None left by this chat.")
	}) {
		entries, _ := os.ReadDir(tasks)
		t.Errorf("left or still listed: %v", entries)
	}
}

// Close session ends the agent the app runs for the chat and the terminal
// running it, and asks first while the agent is at work.
func TestChatSessionCloses(t *testing.T) {
	ui, agents, _ := sessionsPage(t)
	oldOpen, oldClose := backend.OpenInTerminal, backend.CloseChatTerminals
	t.Cleanup(func() { backend.OpenInTerminal, backend.CloseChatTerminals = oldOpen, oldClose })
	var opened []string
	backend.OpenInTerminal = func(dir, line string) error { opened = append(opened, line); return nil }
	terminals := 1
	var asked []string
	backend.CloseChatTerminals = func(id string) (int, error) {
		asked = append(asked, id)
		n := terminals
		terminals = 0
		return n, nil
	}
	openChat(t, ui, "Fix the sales total")
	box := messageBox(t, ui)
	test.Type(box, "hi")
	pressButton(t, ui, "Send")
	agent := (*agents)[0]
	agent.answer("Hello.")
	pressButton(t, ui, "Close session")
	if !agent.closed || !slices.Equal(asked, []string{"11111111-aaaa"}) || !shows(ui, "Session closed, with the terminal running it") {
		t.Fatalf("closed %v, terminals asked for %q", agent.closed, asked)
	}
	if hasButton(ui, "Close session") {
		t.Error("Close session stays with nothing running")
	}
	pressButton(t, ui, "Open in terminal")
	if len(opened) != 1 || !hasButton(ui, "Close session") {
		t.Fatalf("opened %q, and Close session is not offered", opened)
	}
	// One at work is asked about.
	ui.Win.Canvas().Focus(box)
	test.Type(box, "and now?")
	pressButton(t, ui, "Send")
	busy := (*agents)[1]
	pressButton(t, ui, "Close session")
	if ui.Win.Canvas().Overlays().Top() == nil || busy.closed {
		t.Fatal("a working agent was closed without asking")
	}
	snapshot(t, ui, "chat-close-session")
	pressButton(t, ui, "Close anyway")
	if !busy.closed || !shows(ui, "Session closed. The next message") {
		t.Error("the working agent was not closed")
	}
}

// The limits say which version of each agent is installed and offer a newer
// one, which is installed once no chat with that agent works: those the app
// holds are closed first, and start again on their next message.
func TestAgentUpdatesFromTheLimits(t *testing.T) {
	ui, agents, _ := sessionsPage(t)
	openChat(t, ui, "Fix the sales total")
	box := messageBox(t, ui)
	test.Type(box, "hi")
	pressButton(t, ui, "Send")
	agent := (*agents)[0]
	snapshot(t, ui, "chat-agent-update")
	if !shows(ui, "2.1.355 is out.") || !hasButton(ui, "Update to 2.1.355") || !shows(ui, "0.179.0") {
		t.Fatal("the limits do not offer Claude's update")
	}
	if shows(ui, "0.179.0 is out.") {
		t.Error("Codex, which is current, is offered an update")
	}
	var updated []string
	backend.UpdateAgent = func(agent string, on backend.UpdateProgress) (string, error) {
		updated = append(updated, agent)
		if !hasButton(ui, "Updating…") || !shows(ui, "Downloading. This can take several minutes.") {
			t.Error("the update does not say it is under way")
		}
		on(150<<20, 300<<20)
		if want := "Downloaded " + backend.FormatBytes(150<<20) + " of about " + backend.FormatBytes(300<<20); !shows(ui, want) {
			t.Errorf("the update does not say %q", want)
		}
		snapshot(t, ui, "chat-agent-updating")
		on(310<<20, 300<<20)
		if want := "Downloaded " + backend.FormatBytes(310<<20); !shows(ui, want) {
			t.Errorf("the update does not say %q", want)
		}
		backend.FetchAgentVersions = func(string) backend.AgentVersions {
			return backend.AgentVersions{Installed: "2.1.355", Latest: "2.1.355"}
		}
		return "Successfully updated from 2.1.353 to version 2.1.355", nil
	}
	pressButton(t, ui, "Update to 2.1.355")
	if len(updated) != 0 || agent.closed || !shows(ui, "is working in a chat") {
		t.Fatalf("updated %q while the agent worked", updated)
	}
	agent.answer("Hello.")
	pressButton(t, ui, "Update to 2.1.355")
	if !slices.Equal(updated, []string{backend.AgentClaude}) || !agent.closed {
		t.Fatalf("updated %q, chat closed %v", updated, agent.closed)
	}
	if !shows(ui, "Successfully updated from 2.1.353 to version 2.1.355") || hasButton(ui, "Update to 2.1.355") {
		t.Error("the update does not say it is done")
	}
}
