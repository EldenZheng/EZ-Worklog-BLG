package sessions

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"golang.design/x/clipboard"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

type stub struct {
	options backend.ChatOptions
	say     func(backend.ChatEvent)
	text    string
	images  []string
	closed  bool
}

func (s *stub) Send(text string, images []string) error {
	s.text, s.images = text, images
	return nil
}

func (s *stub) Stop() error              { return nil }
func (s *stub) SetRemote(bool) error     { return nil }
func (s *stub) SetModel(m string) error  { s.options.Model = m; return nil }
func (s *stub) SetEffort(e string) error { s.options.Effort = e; return nil }
func (s *stub) Close()                   { s.closed = true }

func testPage(t *testing.T) (*page, *[]*stub) {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	start, inline, fetch := backend.StartAgentChat, shell.RunAsyncInline, backend.FetchIssueInfo
	plan, installed, versions := backend.FetchAgentPlan, backend.InstalledAgents, backend.FetchAgentVersions
	limits := backend.FetchAgentLimits
	backend.FetchAgentLimits = func(string, bool) (backend.AgentPlan, error) { return backend.AgentPlan{}, backend.ErrNotRunning }
	backend.InstalledAgents = func() []string { return backend.Agents }
	backend.FetchAgentVersions = func(string) backend.AgentVersions { return backend.AgentVersions{} }
	backend.FetchAgentPlan = func(agent string) (backend.AgentPlan, error) {
		if agent == backend.AgentCodex {
			return backend.AgentPlan{Plan: "Plus", Limits: []backend.AgentLimit{{Name: "5 hours", Used: 92, Resets: time.Now().Add(time.Hour)}, {Name: "Week", Used: 28, Resets: time.Now().Add(80 * time.Hour)}}}, nil
		}
		return backend.AgentPlan{Plan: "Pro", Model: "claude-opus-5-5", Window: 1000000,
			Limits: []backend.AgentLimit{{Name: "5 hours", Used: 78, Resets: time.Now().Add(time.Hour)}, {Name: "Week", Used: 50, Resets: time.Now().Add(80 * time.Hour)}}}, nil
	}
	backend.FetchIssueInfo = func(string) (backend.IssueInfo, error) { return backend.IssueInfo{}, nil }
	var started []*stub
	backend.StartAgentChat = func(o backend.ChatOptions, on func(backend.ChatEvent)) (backend.AgentChat, error) {
		s := &stub{options: o, say: on}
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
		backend.FetchAgentPlan, backend.InstalledAgents, backend.FetchAgentVersions = plan, installed, versions
		backend.FetchAgentLimits = limits
		delete(pages, ui)
		delete(watches, ui)
		a.Quit()
	})
	return pages[ui][0], &started
}

func codexChoicesForTest() backend.AgentPlan {
	return backend.AgentPlan{
		Model: "gpt-6.2-sol", Effort: "xhigh",
		Models: []backend.AgentModel{
			{ID: "gpt-6.3-astra", Model: "gpt-6.3-astra", Name: "Astra", Default: true, Efforts: []string{"low", "xhigh", "persistent"}},
			{ID: "gpt-6.2-sol", Model: "gpt-6.2-sol", Name: "Sol", Efforts: []string{"low", "xhigh"}},
		},
	}
}

func TestCodexResumesWithTheLastTurnEvenBeforeFiguresArrive(t *testing.T) {
	p, started := testPage(t)
	path := filepath.Join(t.TempDir(), "chat.jsonl")
	lines := `{"type":"turn_context","payload":{"model":"gpt-6.2-sol","effort":"low"}}
{"type":"turn_context","payload":{"model":"gpt-6.3-astra","effort":"persistent"}}
`
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newChat(p, backend.AgentSession{Agent: backend.AgentCodex, ID: "saved", Path: path})
	check := func(model, effort string) {
		t.Helper()
		got := c.starting().resolved()
		if got.Model != model || got.Effort != effort {
			t.Fatalf("would send %q at %q, want %q at %q", got.Model, got.Effort, model, effort)
		}
	}
	check("gpt-6.3-astra", "persistent") // before either the models or the figures arrive
	plan := &planState{AgentPlan: codexChoicesForTest()}
	p.figures.plans[backend.AgentCodex] = plan
	check("gpt-6.3-astra", "persistent")
	p.openSession(c.s)
	c = p.open
	c.composer.entry.SetText("continue")
	c.composer.entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if len(*started) != 1 {
		t.Fatalf("Enter started %d agents", len(*started))
	}
	conn := (*started)[0]
	if got := conn.options; got.Model != "gpt-6.3-astra" || got.Effort != "persistent" || got.SessionID != "saved" {
		t.Fatalf("resumed with %+v", got)
	}
	conn.say(backend.ChatEvent{Kind: backend.ChatEffort, Text: "low"})
	if c.models.Selected != "Astra" || c.efforts.Selected != "Persistent effort" {
		t.Fatalf("shows %q at %q after resume", c.models.Selected, c.efforts.Selected)
	}
	check("gpt-6.3-astra", "persistent")
	plan.Models[0].Efforts = []string{"low"}
	check("gpt-6.3-astra", "")
	plan.Models = plan.Models[1:]
	check("", "") // the model is no longer offered
	plan.AgentPlan = codexChoicesForTest()
	c.models.SetSelected("Sol")
	check("gpt-6.2-sol", "xhigh") // Sol gets the configured effort because it lacks Persistent
	if conn.options.Model != "gpt-6.2-sol" || conn.options.Effort != "xhigh" {
		t.Errorf("live chat kept incompatible settings: %+v", conn.options)
	}
	c.efforts.SetSelected("Low effort")
	check("gpt-6.2-sol", "low")
}

func TestCodexEffortPicksTheDisplayedModel(t *testing.T) {
	p, _ := testPage(t)
	plan := codexChoicesForTest()
	backend.FetchAgentPlan = func(string) (backend.AgentPlan, error) { return plan, nil }
	p.showStart(shell.SessionIssue{}, "")
	f := p.starting
	defer f.close()
	f.agent.SetSelected(backend.AgentLabel(backend.AgentCodex))
	if f.models.Selected != "Sol" || f.efforts.Selected != "Extra high effort" {
		t.Fatalf("the configured defaults were replaced by %q at %q", f.models.Selected, f.efforts.Selected)
	}
	// If the agent gives no configured model, the suggested model is
	// visible. Picking its effort alone must also send that model.
	p.figures.plans[backend.AgentCodex].Model = ""
	f.drawModels()
	f.efforts.SetSelected("Persistent effort")
	if f.model != "gpt-6.3-astra" || f.effort != "persistent" {
		t.Fatalf("chose %q at %q", f.model, f.effort)
	}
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
	checkImage := func(box fyne.CanvasObject) {
		t.Helper()
		var photo *shell.Tappable
		walk(box, func(o fyne.CanvasObject) {
			if tap, ok := o.(*shell.Tappable); ok {
				walk(tap.Content, func(child fyne.CanvasObject) {
					if img, ok := child.(*canvas.Image); ok && img.File != "" {
						photo = tap
					}
				})
			}
		})
		if photo == nil {
			t.Fatal("a pasted image has no preview action")
		}
		test.Tap(photo)
		win := p.ui.Win.Canvas()
		if win.Overlays().Top() == nil || win.Focused() == nil {
			t.Fatal("the preview did not open")
		}
		win.Focused().TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	}
	checkImage(c.composer.thumbs)
	c.send()
	checkImage(c.thread.box)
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

// The messages pass behind the heading and the message box, but their scroll
// bar runs between the two, also once the box has grown.
func TestScrollBarRunsClearOfTheMessageBox(t *testing.T) {
	p, _ := testPage(t)
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
	c := p.open
	c.change(func() {
		for range 60 {
			c.thread.add(backend.ChatMessage{Role: backend.RoleAgent, Text: "A line of an answer."}, nil)
		}
	})
	place := func(o fyne.CanvasObject) (top, bottom float32) {
		top = fyne.CurrentApp().Driver().AbsolutePositionForObject(o).Y
		return top, top + o.Size().Height
	}
	check := func(when string) {
		t.Helper()
		_, above := place(c.head)
		below, _ := place(c.foot)
		for name, scroll := range map[string]func(){"start": c.scroll.ScrollToTop, "end": c.scroll.ScrollToBottom} {
			scroll()
			var bar fyne.CanvasObject
			for _, o := range test.WidgetRenderer(c.scroll).Objects() {
				if _, ok := o.(fyne.Tappable); ok && o.Visible() && o.Size().Height > 0 {
					bar = test.WidgetRenderer(o.(fyne.Widget)).Objects()[1]
				}
			}
			if bar == nil {
				t.Fatal("the messages have no scroll bar")
			}
			top, bottom := place(bar)
			if top < above || bottom > below || bottom-top < 10 {
				t.Errorf("%s, at the %s: the bar is at %.0f to %.0f, between a heading that ends at %.0f and a box from %.0f", when, name, top, bottom, above, below)
			}
			if name == "end" && below-bottom > 2*theme.InnerPadding() || name == "start" && top-above > 2*theme.InnerPadding() {
				t.Errorf("%s, at the %s: the bar stops short, at %.0f to %.0f of %.0f to %.0f", when, name, top, bottom, above, below)
			}
		}
	}
	check("empty box")
	c.composer.entry.SetText(strings.Repeat("more\n", 8))
	check("grown box")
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

// An update whose download cannot be seen, such as Codex's, says how long it has
// run instead.
func TestProgressText(t *testing.T) {
	for _, c := range []struct {
		got, about int64
		ran        time.Duration
		want       string
	}{
		{0, 0, 30 * time.Second, "Downloading. This can take several minutes."},
		{0, 0, 12*time.Minute + 5*time.Second, "Still updating, 12 min so far. A slow connection can take over 10."},
		{150 << 20, 300 << 20, 12 * time.Minute, "Downloaded " + backend.FormatBytes(150<<20) + " of about " + backend.FormatBytes(300<<20)},
		{310 << 20, 300 << 20, 0, "Downloaded " + backend.FormatBytes(310<<20)},
	} {
		if got := progressText(c.got, c.about, c.ran); got != c.want {
			t.Errorf("%d of %d after %v: %q", c.got, c.about, c.ran, got)
		}
	}
}

// What the agent writes stands in a black bubble, the same one while it is being
// written, so its words stay put once it is done; steps and notes have none.
func TestAnswersStandInABlackBubble(t *testing.T) {
	p, started := testPage(t)
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
	c := p.open
	c.composer.entry.SetText("Why?")
	c.send()
	say := (*started)[0].say
	black := func(o fyne.CanvasObject) *canvas.Rectangle {
		var found *canvas.Rectangle
		var walk func(o fyne.CanvasObject)
		walk = func(o fyne.CanvasObject) {
			switch x := o.(type) {
			case *canvas.Rectangle:
				if x.FillColor == color.Black && found == nil {
					found = x
				}
			case *fyne.Container:
				for _, child := range x.Objects {
					walk(child)
				}
			case fyne.Widget:
				for _, child := range test.WidgetRenderer(x).Objects() {
					walk(child)
				}
			}
		}
		walk(o)
		return found
	}
	const text = "Because the discount is taken twice, once in each total."
	c.change(func() {
		c.writer.Show()
		c.writing.SetText(text)
	})
	writing := black(c.writer)
	if writing == nil {
		t.Fatal("the answer being written has no bubble")
	}
	size := writing.Size()
	say(backend.ChatEvent{Kind: backend.ChatEntry, Message: backend.ChatMessage{Role: backend.RoleTool, Tool: "Bash", Text: "npm test"}})
	if black(c.thread.box) != nil {
		t.Error("the steps have a bubble")
	}
	say(backend.ChatEvent{Kind: backend.ChatEntry, Message: backend.ChatMessage{Role: backend.RoleAgent, Text: text}})
	written := black(c.thread.box)
	if written == nil {
		t.Fatal("the answer has no bubble")
	}
	if written.Size().Width != size.Width || math.Abs(float64(written.Size().Height-size.Height)) > 1 {
		t.Errorf("written it is %v, while being written %v", written.Size(), size)
	}
}

// A chat at work is marked in the list, on its group's heading while the group
// is folded, and never left behind Show more.
func TestListMarksTheChatsAtWork(t *testing.T) {
	p, started := testPage(t)
	dir := t.TempDir()
	for i := range sessionsShown + 3 {
		p.sessions = append(p.sessions, backend.AgentSession{Agent: backend.AgentClaude, ID: fmt.Sprint(i), Title: fmt.Sprintf("Chat %d", i),
			Repo: "shop", Dir: dir, Updated: time.Now().Add(-time.Duration(i) * time.Hour)})
	}
	p.scanned = true
	oldest := p.sessions[len(p.sessions)-1]
	p.openSession(oldest)
	c := p.open
	p.drawList()
	listed := func(text string) bool { return findLabel(p.list, text) }
	if c.work.On() || listed(oldest.Title) {
		t.Fatalf("at rest: marked %v, listed %v", c.work.On(), listed(oldest.Title))
	}
	c.composer.entry.SetText("go on")
	c.send()
	if !c.work.On() || !listed(oldest.Title) || !listed("Show 2 more") {
		t.Fatalf("at work: marked %v, listed %v", c.work.On(), listed(oldest.Title))
	}
	heading := p.works["shop"]
	if heading.On() {
		t.Error("the heading of an open group is marked too")
	}
	p.folds["shop"] = false
	p.drawList()
	if !heading.On() || p.works["shop"] != heading {
		t.Error("a folded group does not show that a chat in it is at work")
	}
	(*started)[0].say(backend.ChatEvent{Kind: backend.ChatTurnEnd})
	if c.work.On() || heading.On() {
		t.Errorf("done, but still marked: chat %v, group %v", c.work.On(), heading.On())
	}
}

// Folding a group by hand moves the mark between its chat and its heading.
func TestFoldingAGroupMarksItsHeading(t *testing.T) {
	p, _ := testPage(t)
	p.sessions, p.scanned = []backend.AgentSession{{Agent: backend.AgentClaude, ID: "a", Title: "Chat", Repo: "shop", Dir: t.TempDir(), Updated: time.Now()}}, true
	p.openSession(p.sessions[0])
	p.open.composer.entry.SetText("go on")
	p.open.send()
	section := p.list.Objects[0]
	var head *shell.Tappable
	walk(section, func(o fyne.CanvasObject) {
		if tap, ok := o.(*shell.Tappable); ok && head == nil && findLabel(tap, "shop (1)") {
			head = tap
		}
	})
	if head == nil {
		t.Fatal("no heading")
	}
	for _, folded := range []bool{true, false} {
		test.Tap(head)
		if p.works["shop"].On() != folded {
			t.Errorf("folded %v: the heading is marked %v", folded, p.works["shop"].On())
		}
	}
}

// A message that waited for its turn is marked at work in its own menu once a
// chat of the other menu makes way for it.
func TestWaitingChatIsMarkedInTheOtherMenu(t *testing.T) {
	p, started := testPage(t)
	p.ui.Cfg.AgentsAtOnce = 1
	build(p.ui, &backend.AppSource{Dir: t.TempDir()})
	other := pages[p.ui][1]
	for i, q := range []*page{p, other} {
		q.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: fmt.Sprint(i), Dir: t.TempDir()})
		q.open.composer.entry.SetText("go on")
		q.open.send()
	}
	if !p.open.work.On() || other.open.work.On() || !findLabel(other.list, "Waiting") {
		t.Fatalf("marked: first %v, waiting %v", p.open.work.On(), other.open.work.On())
	}
	(*started)[0].say(backend.ChatEvent{Kind: backend.ChatTurnEnd})
	if p.open.work.On() || !other.open.work.On() || !findLabel(other.list, "Working") {
		t.Errorf("marked: done %v, started %v", p.open.work.On(), other.open.work.On())
	}
}

// walk visits o and all in it, whether or not it is shown.
func walk(o fyne.CanvasObject, visit func(fyne.CanvasObject)) {
	visit(o)
	switch x := o.(type) {
	case *fyne.Container:
		for _, in := range x.Objects {
			walk(in, visit)
		}
	case fyne.Widget:
		for _, in := range test.WidgetRenderer(x).Objects() {
			walk(in, visit)
		}
	}
}

// findLabel says a label in o starts with text.
func findLabel(o fyne.CanvasObject, text string) bool {
	found := false
	walk(o, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok && strings.HasPrefix(l.Text, text) {
			found = true
		}
	})
	return found
}
