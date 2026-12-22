package sessions

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"golang.design/x/clipboard"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

type stub struct {
	say    func(backend.ChatEvent)
	images []string
	closed bool
}

func (s *stub) Send(_ string, images []string) error { s.images = images; return nil }
func (s *stub) Stop() error                          { return nil }
func (s *stub) SetRemote(bool) error                 { return nil }
func (s *stub) SetModel(string) error                { return nil }
func (s *stub) Close()                               { s.closed = true }

func testPage(t *testing.T) (*page, *[]*stub) {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	start, inline, fetch := backend.StartAgentChat, shell.RunAsyncInline, backend.FetchIssueInfo
	plan, installed := backend.FetchAgentPlan, backend.InstalledAgents
	backend.InstalledAgents = func() []string { return backend.Agents }
	backend.FetchAgentPlan = func(agent string) (backend.AgentPlan, error) {
		if agent == backend.AgentCodex {
			return backend.AgentPlan{Plan: "Plus", Limits: []backend.AgentLimit{{Name: "5 hours", Used: 92, Resets: time.Now().Add(time.Hour)}, {Name: "Week", Used: 28, Resets: time.Now().Add(80 * time.Hour)}}}, nil
		}
		return backend.AgentPlan{Plan: "Pro", Model: "claude-opus-5-5", Window: 1000000,
			Limits: []backend.AgentLimit{{Name: "5 hours", Used: 78, Resets: time.Now().Add(time.Hour)}, {Name: "Week", Used: 50, Resets: time.Now().Add(80 * time.Hour)}}}, nil
	}
	backend.FetchIssueInfo = func(string) (backend.IssueInfo, error) { return backend.IssueInfo{}, nil }
	var started []*stub
	backend.StartAgentChat = func(_ backend.ChatOptions, on func(backend.ChatEvent)) (backend.AgentChat, error) {
		s := &stub{say: on}
		started = append(started, s)
		return s, nil
	}
	shell.RunAsyncInline = true
	a := test.NewApp()
	a.Settings().SetTheme(shell.GoldTheme{Theme: theme.DefaultTheme()})
	w := a.NewWindow("t")
	ui := &shell.UI{Store: backend.NewStore(t.TempDir()), Win: w}
	w.SetContent(BuildSessionsTab(ui))
	w.Resize(fyne.NewSize(1000, 700))
	t.Cleanup(func() {
		backend.StartAgentChat, shell.RunAsyncInline, backend.FetchIssueInfo = start, inline, fetch
		backend.FetchAgentPlan, backend.InstalledAgents = plan, installed
		delete(pages, ui)
		a.Quit()
	})
	return pages[ui][0], &started
}

// Ctrl+V with an image on the clipboard adds it to the message as a file, and
// one with text pastes the text.
func TestPasteImageIntoAMessage(t *testing.T) {
	p, started := testPage(t)
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
	c := p.open
	old := readClipboardImage
	defer func() { readClipboardImage = old }()
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewNRGBA(image.Rect(0, 0, 40, 20))); err != nil {
		t.Fatal(err)
	}
	paste := &fyne.ShortcutPaste{Clipboard: fyne.CurrentApp().Clipboard()}
	readClipboardImage = func() ([]byte, error) { return picture.Bytes(), nil }
	c.composer.entry.TypedShortcut(paste)
	readClipboardImage = func() ([]byte, error) { return nil, clipboard.ErrNoData }
	paste.Clipboard.SetContent("what is this?")
	c.composer.entry.TypedShortcut(paste)
	if len(c.composer.images) != 1 || !c.composer.thumbs.Visible() || c.composer.entry.Text != "what is this?" {
		t.Fatalf("images %v, text %q", c.composer.images, c.composer.entry.Text)
	}
	defer os.Remove(c.composer.images[0])
	c.send()
	if s := (*started)[0]; len(s.images) != 1 || !strings.HasSuffix(s.images[0], ".png") {
		t.Errorf("sent images %v", s.images)
	}
	if len(c.composer.images) != 0 || c.composer.thumbs.Visible() {
		t.Error("the image stayed in the box after sending")
	}
}

// Only a few idle Claude chats stay open; the one on screen always does.
func TestIdleChatsAreClosed(t *testing.T) {
	p, started := testPage(t)
	for i := range idleClaudeChats + 2 {
		p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: fmt.Sprint(i), Dir: t.TempDir()})
		p.open.composer.entry.SetText("hi")
		p.open.send()
		p.open.used = time.Now().Add(time.Duration(i-100) * time.Minute)
		(*started)[i].say(backend.ChatEvent{Kind: backend.ChatTurnEnd})
	}
	live := 0
	for i, s := range *started {
		if !s.closed {
			live++
		} else if i >= 2 {
			t.Errorf("chat %d was closed before an older one", i)
		}
	}
	if live != idleClaudeChats {
		t.Errorf("%d chats stay open, want %d", live, idleClaudeChats)
	}
	// Its last words arrive after it was let go, and must not bring it back.
	(*started)[0].say(backend.ChatEvent{Kind: backend.ChatStatus, Text: "Thinking"})
	for _, c := range p.chats {
		if c.working {
			t.Error("a closed chat went back to work")
		}
	}
}

// Load earlier puts older messages above and leaves the view where it was.
func TestLoadEarlierKeepsThePlace(t *testing.T) {
	p, _ := testPage(t)
	path := filepath.Join(t.TempDir(), "s.jsonl")
	var lines []string
	for i := range 200 {
		lines = append(lines, fmt.Sprintf(`{"type":"user","message":{"content":"message %d %s"}}`, i, strings.Repeat("long ", 400)))
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Path: path, Dir: t.TempDir(), Updated: time.Now().Add(-time.Hour)})
	c := p.open
	if !c.atEnd() || c.scroll.Offset.Y == 0 {
		t.Errorf("opened at %.0f of %.0f", c.scroll.Offset.Y, c.scroll.Content.MinSize().Height)
	}
	had := len(c.thread.box.Objects)
	if had < messagesShown || had > 2*messagesShown || c.from == 0 {
		t.Fatalf("opened with %d messages from %d", had, c.from)
	}
	c.scroll.ScrollToTop()
	first := c.thread.box.Objects[0]
	place := func() float32 { return fyne.CurrentApp().Driver().AbsolutePositionForObject(first).Y }
	before := place()
	c.loadEarlier()
	if len(c.thread.box.Objects) <= had || c.thread.box.Objects[len(c.thread.box.Objects)-had] != first {
		t.Fatal("the older messages are not above the first one shown")
	}
	if after := place(); after < before-60 || after > before+60 {
		t.Errorf("the message in view moved from %.0f to %.0f", before, after)
	}
}

// A worklog is read out of an answer without what the agent says around it.
func TestReadWorklog(t *testing.T) {
	for _, c := range []struct {
		name, answer  string
		minutes       int
		table, points string
	}{
		{"talk around it", "**I'd log 1h 5m.** Add time spent elsewhere.\n\n**Worklog: tracker #75**\n\n- Reviewed the issue.\n  - and its screenshot\n- Ran 3 queries.\n\n| Task | Time |\n|---|---|\n| Review | 35m |\n| **Total** | **1h 5m** |\n\nThe split is a guess.",
			65, "| Task | Time |\n|---|---|\n| Review | 35m |\n| **Total** | **1h 5m** |", "- Reviewed the issue.\n  - and its screenshot\n- Ran 3 queries."},
		{"in a block", "I'd log **45 minutes** on top of the 150.\n\n| Task | Minutes |\n|---|---|\n| Fix | 20 |\n| Test | 25 |\n\n**Worklog (1,005 characters):**\n\n```\n- Fixed it.\n- Tested it.\n\nNext steps:\n- Push.\n```\n\n**Commit:** not done.\n\n```bash\ngit add .\n```\n- Do not merge yet.",
			45, "| Task | Minutes |\n|---|---|\n| Fix | 20 |\n| Test | 25 |", "- Fixed it.\n- Tested it.\n\nNext steps:\n- Push."},
		{"hours, findings and a query", "## Worklog\n- Found it.\n- Queried it.\n\n```sql\nselect 1\n```\n\n### Pending\n| Reply | Action |\n|---|---|\n| Yes | Fix |\n\n## Time\n| Task | Hours |\n|---|---|\n| All | 1.5 |\n| Total | 1.5 |",
			90, "| Task | Hours |\n|---|---|\n| All | 1.5 |\n| Total | 1.5 |", "- Found it.\n- Queried it.\n\n```sql\nselect 1\n```\n\n### Pending\n| Reply | Action |\n|---|---|\n| Yes | Fix |"},
		{"no time", "- Reviewed PR #10.\n- Waited 20 minutes for the build.", 0, "", "- Reviewed PR #10.\n- Waited 20 minutes for the build."},
	} {
		if d := readWorklog(c.answer); d.Minutes != c.minutes || d.Table != c.table || d.Points != c.points {
			t.Errorf("%s: %d minutes\n%s\n---\n%s", c.name, d.Minutes, d.Table, d.Points)
		}
	}
	if looksLikeWorklog("Done. Shall I write the worklog now?") {
		t.Error("talk about a worklog counts as one")
	}
}

// Text is selected across messages, wrapped lines and tables, and copied as it
// was written.
func TestSelectAndCopy(t *testing.T) {
	p, _ := testPage(t)
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
	c := p.open
	long := strings.TrimSpace(strings.Repeat("wrapped words ", 40))
	c.change(func() {
		c.thread.add(backend.ChatMessage{Role: backend.RoleUser, Text: "First line\nsecond line"}, nil)
		c.thread.add(backend.ChatMessage{Role: backend.RoleAgent, Text: "It is **bold** and `code` and [a link](https://example.com).\n\n" + long + "\n\n| Task | Time |\n|---|---|\n| Fix | 20m |\n\n```\nif x {\n    y()\n}\n```"}, nil)
	})
	c.settle()
	s := c.picked
	s.TypedShortcut(&fyne.ShortcutSelectAll{})
	want := "First line\nsecond line\nIt is bold and code and a link.\n" + long + "\nTask\tTime\nFix\t20m\nif x {\n    y()\n}"
	if got := s.text(); got != want {
		t.Errorf("copied %q\nwant   %q", got, want)
	}
	// Dragging from the middle of one message to the middle of another.
	at := func(text string, part float32) fyne.Position {
		for _, q := range s.pieces {
			if q.text.Text == text {
				return fyne.NewPos(q.at.X+q.size.Width*part, q.at.Y+q.size.Height/2)
			}
		}
		t.Fatalf("no text %q", text)
		return fyne.Position{}
	}
	from, to := at("second line", 0), at("bold", 1)
	s.MouseDown(&desktop.MouseEvent{Button: desktop.MouseButtonPrimary})
	if s.text() != "" {
		t.Error("a click left the text selected")
	}
	s.Dragged(&fyne.DragEvent{PointEvent: fyne.PointEvent{Position: to}, Dragged: fyne.NewDelta(to.X-from.X, to.Y-from.Y)})
	s.DragEnd()
	if got := s.text(); got != "second line\nIt is bold" {
		t.Errorf("dragging selected %q", got)
	}
	if len(s.marks.Objects) != 3 {
		t.Errorf("%d marks drawn", len(s.marks.Objects))
	}
	if p.ui.Win.Canvas().Focused() != fyne.Focusable(s) {
		t.Fatal("Ctrl+C would not reach the selection")
	}
	s.TypedShortcut(&fyne.ShortcutCopy{})
	if got := fyne.CurrentApp().Clipboard().Content(); got != "second line\nIt is bold" {
		t.Errorf("clipboard holds %q", got)
	}
	// More arriving below leaves it selected; typing goes to the message box.
	c.change(func() { c.thread.add(backend.ChatMessage{Role: backend.RoleAgent, Text: "More."}, nil) })
	if got := s.text(); got != "second line\nIt is bold" {
		t.Errorf("after another message it holds %q", got)
	}
	s.DoubleTapped(&fyne.PointEvent{Position: at("a link", 0.9)})
	if got := s.text(); got != "link" {
		t.Errorf("a double click selected %q", got)
	}
	s.TypedRune('x')
	if c.composer.entry.Text != "x" {
		t.Errorf("the message box holds %q", c.composer.entry.Text)
	}
}
