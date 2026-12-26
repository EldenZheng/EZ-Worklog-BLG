package sessions

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

func TestNarrowChatKeepsItsWidthAndStableControls(t *testing.T) {
	p, _ := testPage(t)
	p.ui.Cfg.SavedPaths = []backend.SavedPath{{Name: strings.Repeat("Saved folder ", 25), Path: t.TempDir()}}
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir(), Title: strings.Repeat("A long title ", 25)})
	c := p.open
	c.terminal = true
	c.s.IssueURL = "https://github.com/example/project/issues/42"
	c.drawHead()

	p.figures.plans[c.s.Agent] = &planState{AgentPlan: backend.AgentPlan{
		Models: []backend.AgentModel{{Name: strings.Repeat("Long model name ", 20), Default: true}},
	}}
	c.drawModels()
	p.ui.Win.Resize(fyne.NewSize(670, 550))
	test.Tap(c.composer.chipToggle)
	picture := backend.ChatPicture{Small: image.NewRGBA(image.Rect(0, 0, 720, 48))}
	c.change(func() {
		c.thread.add(backend.ChatMessage{Role: backend.RoleUser, Text: "These images show the problem.",
			Images: 4, Pictures: []backend.ChatPicture{picture, picture, picture, picture}}, nil)
	})
	footer := c.layout.footer.Layout.(*chatFooterLayout)
	right := func(o fyne.CanvasObject) float32 {
		return fyne.CurrentApp().Driver().AbsolutePositionForObject(o).X + o.Size().Width
	}
	if right(c.view) > p.ui.Win.Canvas().Size().Width {
		t.Fatal("the chat extends past the window")
	}
	if c.scroll.Content.Size().Width != c.scroll.Size().Width || right(footer.scroll) > right(c.foot) ||
		right(c.sendIt) > right(c.foot) || c.composer.entry.Size().Width < 100 {
		t.Fatal("the transcript or composer did not fit its pane")
	}
	head, figures := c.head.Objects[0], p.figures.box.Objects[0]
	c.drawHead()
	c.readFigures()
	if c.head.Objects[0] != head || p.figures.box.Objects[0] != figures {
		t.Error("refreshing unchanged data replaced the chat controls")
	}
}

// The pickers under Send come once the agent has said its models, and change
// with the model a chat turns out to be on. The message box is laid out beside
// them, so it grew, shrank and wrapped its hint anew each time.
func TestMessageBoxKeepsItsSizeAsThePickersCome(t *testing.T) {
	for _, width := range []float32{1000, 1920} {
		p, _ := testPage(t)
		p.ui.Win.Resize(fyne.NewSize(width, 850))
		p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
		c := p.open
		if c.models.Visible() || c.efforts.Visible() {
			t.Fatal("the pickers show before the models are known")
		}
		box, foot := c.composer.entry.Size(), c.foot.Size()
		check := func(when string, efforts bool) {
			t.Helper()
			if !c.models.Visible() || c.efforts.Visible() != efforts {
				t.Fatalf("%.0f wide, %s: models shown %v, efforts shown %v", width, when, c.models.Visible(), c.efforts.Visible())
			}
			if c.composer.entry.Size() != box || c.foot.Size() != foot {
				t.Errorf("%.0f wide, %s: the message box went from %v to %v", width, when, box, c.composer.entry.Size())
			}
		}
		p.figures.plans[c.s.Agent] = &planState{AgentPlan: backend.AgentPlan{Model: "claude-opus-5-6", Models: []backend.AgentModel{
			{ID: "opus", Model: "claude-opus-5-6", Name: "Opus 5.6", Default: true, Efforts: []string{"low", "xhigh"}},
			{ID: "sonnet", Model: "claude-sonnet-5-6", Name: "Sonnet 5.6", Efforts: []string{"low"}},
			{ID: "haiku", Model: "claude-haiku-5-5", Name: "Haiku 5.5"},
		}}}
		c.drawModels()
		check("the models came", true)
		c.use = backend.ChatUsage{Model: "claude-haiku-5-5"}
		c.drawModels()
		check("a model with no levels", false)
		c.use = backend.ChatUsage{Model: "claude-sonnet-5-6", Effort: "low"}
		c.drawModels()
		check("a model with short ones", true)
	}
}

func TestChatFooterFitsAndKeepsTheReadingPosition(t *testing.T) {
	p, _ := testPage(t)
	for i := range 20 {
		name := fmt.Sprintf("Shortcut %d with a long label", i)
		p.ui.Cfg.SavedPaths = append(p.ui.Cfg.SavedPaths, backend.SavedPath{Name: name, Path: t.TempDir()})
		p.ui.Cfg.PromptTemplates = append(p.ui.Cfg.PromptTemplates, backend.PromptTemplate{Name: name, Text: "Review the draft"})
	}
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
	p.ui.Win.Resize(fyne.NewSize(900, 420))
	c := p.open
	c.change(func() {
		for range 60 {
			c.thread.add(backend.ChatMessage{Role: backend.RoleAgent, Text: "A line of an answer."}, nil)
		}
	})
	c.settle()
	at := fyne.NewPos(0, c.end()/2)
	c.scroll.ScrollToOffset(at)
	f := c.layout.footer.Layout.(*chatFooterLayout)
	if c.composer.chips.Visible() || !c.composer.chipToggle.Visible() || f.scroll.Size().Height != 0 {
		t.Fatal("the shortcuts reserve footer height before the arrow is clicked")
	}
	test.Tap(c.composer.chipToggle)
	if !c.composer.chips.Visible() || len(c.composer.chipRows.Objects) != 2 {
		t.Fatal("the arrow did not open both rows")
	}
	for i := range 20 {
		c.enqueue(outgoing{text: fmt.Sprintf("Message %d", i)})
	}
	c.composer.entry.SetText(strings.Repeat("Draft line\n", 15))
	if pos := c.scroll.Offset; pos != at {
		t.Fatalf("opening the queue and growing the draft moved the transcript from %v to %v", at, pos)
	}
	if f.scroll.Content.MinSize().Height <= f.scroll.Size().Height {
		t.Fatal("the overflow did not go into the footer scroll")
	}
	bottom := func(o fyne.CanvasObject) float32 {
		return fyne.CurrentApp().Driver().AbsolutePositionForObject(o).Y + o.Size().Height
	}
	for _, o := range []fyne.CanvasObject{c.composer.entry, c.sendIt} {
		if bottom(o) > bottom(c.view) || bottom(o) > p.ui.Win.Canvas().Size().Height {
			t.Errorf("%T extends below the chat or the window", o)
		}
	}
	test.Tap(c.composer.chipToggle)
	if !c.queue.fold.Open() {
		t.Error("closing the shortcuts collapsed the queue")
	}
	c.composer.drawChips()
	if c.composer.chips.Visible() || c.scroll.Offset != at {
		t.Error("refreshing the shortcuts opened them or moved the transcript")
	}
	if len(c.queued) != 20 || c.composer.entry.Text == "" {
		t.Error("minimizing a section changed the queue or the draft")
	}
}

// Prompts and Files start open where the chat has room for them and folded on a
// 1366 x 768 screen. The arrow is there at any size, and what it is asked for
// lasts until the chat's size changes sides.
func TestPromptsAndFilesFollowTheSizeOfTheChat(t *testing.T) {
	p, _ := testPage(t)
	p.ui.Cfg.SavedPaths = []backend.SavedPath{{Name: "Backend", Path: t.TempDir()}, {Name: "Inventory Docs", Path: t.TempDir()}}
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
	c := p.open
	check := func(when string, open bool) {
		t.Helper()
		if c.composer.chips.Visible() != open || c.composer.arrow.Up() != open {
			t.Errorf("%s: open %v, arrow up %v, want %v", when, c.composer.chips.Visible(), c.composer.arrow.Up(), open)
		}
		if !c.composer.chipToggle.Visible() {
			t.Errorf("%s: the arrow is gone", when)
		}
		if open && c.composer.chips.Size().Height < c.composer.chipRows.MinSize().Height {
			t.Errorf("%s: the buttons are cut off", when)
		}
	}
	// What a maximised window leaves this menu on each screen, under the menu bar.
	big, middle, small := fyne.NewSize(2560, 1295), fyne.NewSize(1920, 935), fyne.NewSize(1366, 623)
	for range 2 {
		p.ui.Win.Resize(big)
		check("2560 x 1440", true)
		p.ui.Win.Resize(small)
		check("1366 x 768", false)
		p.ui.Win.Resize(middle)
		check("1920 x 1080", true)
		p.ui.Win.Resize(small)
	}
	test.Tap(c.composer.chipToggle)
	check("small, opened by hand", true)
	c.drawHead()
	c.composer.drawChips()
	p.ui.Win.Resize(small.AddWidthHeight(-40, -40))
	check("small, still open by hand", true)
	p.ui.Win.Resize(big)
	check("big after opening by hand", true)
	test.Tap(c.composer.chipToggle)
	check("big, folded by hand", false)
	c.composer.drawChips()
	p.ui.Win.Resize(middle)
	check("big, still folded by hand", false)
	p.ui.Win.Resize(small)
	check("small after folding by hand", false)

	// More buttons than a big chat has room for start folded too.
	p.ui.Win.Resize(big)
	for i := range 90 {
		p.ui.Cfg.SavedPaths = append(p.ui.Cfg.SavedPaths, backend.SavedPath{Name: fmt.Sprintf("Shortcut %d with a long label", i), Path: t.TempDir()})
	}
	c.composer.drawChips()
	check("too many", false)
}

// The form that starts a chat follows the same rule.
func TestNewChatFormFoldsItsButtonsOnASmallScreen(t *testing.T) {
	p, _ := testPage(t)
	for _, screen := range []struct {
		size fyne.Size
		open bool
	}{{fyne.NewSize(2560, 1369), true}, {fyne.NewSize(1366, 697), false}} {
		p.ui.Win.Resize(screen.size)
		p.showStart(shell.SessionIssue{}, "")
		m := p.starting.message
		if m.chips.Visible() != screen.open || m.arrow.Up() != screen.open || !m.chipToggle.Visible() {
			t.Errorf("%v: open %v, arrow up %v, arrow shown %v", screen.size, m.chips.Visible(), m.arrow.Up(), m.chipToggle.Visible())
		}
		test.Tap(m.chipToggle)
		if m.chips.Open() == screen.open {
			t.Errorf("%v: the arrow did nothing", screen.size)
		}
		p.starting.close()
	}
}

func TestChatQueueAnimatesAndKeepsActionsWithTheirRows(t *testing.T) {
	p, _ := testPage(t)
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
	c := p.open
	d := holdMotion(t)
	play := func(fold fyne.CanvasObject, opening bool) {
		t.Helper()
		var motion *fyne.Animation
		for _, a := range d.anims {
			if a.Duration == motionTime {
				motion = a
			}
		}
		if motion == nil {
			t.Fatalf("no queue motion over %v", motionTime)
		}
		d.anims = nil
		from := fold.MinSize().Height
		motion.Tick(0.5)
		middle := fold.MinSize().Height
		motion.Tick(1)
		to := fold.MinSize().Height
		if opening && !(from < middle && middle < to) || !opening && !(from > middle && middle > to) {
			t.Errorf("queue fold heights were %.0f, %.0f, %.0f", from, middle, to)
		}
	}
	c.enqueue(outgoing{text: "first"})
	play(c.queueArea, true)
	c.enqueue(outgoing{text: "second"})
	first, second := c.queued[0], c.queued[1]
	play(second.row, true)
	c.dequeue(first)
	play(first.row, false)
	if c.dequeue(first) || len(c.queued) != 1 || c.queued[0] != second {
		t.Fatal("the action on a removed row affected the next message")
	}
	// The row remains the same object as its neighbours arrive and leave.
	if rows := c.queueRows.Objects; len(rows) != 1 || rows[0] != second.row {
		t.Fatalf("the remaining queue row was replaced")
	}
	c.returnQueue()
	play(c.queueArea, false)
	if c.composer.entry.Text != "second" || c.queueArea.Visible() {
		t.Error("returning the queue did not restore the draft and close the section")
	}
}

func TestTranscriptGlideGivesWayToScrolling(t *testing.T) {
	p, _ := testPage(t)
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "a", Dir: t.TempDir()})
	c := p.open
	c.change(func() {
		for range 60 {
			c.thread.add(backend.ChatMessage{Role: backend.RoleAgent, Text: "A line of an answer."}, nil)
		}
	})
	c.settle()
	holdMotion(t)
	c.note("New activity")
	glide := c.gliding
	if glide == nil {
		t.Fatal("a new message did not start following the end")
	}
	at := fyne.NewPos(0, c.scroll.Offset.Y-25)
	c.scroll.ScrollToOffset(at)
	c.note("Another update")
	glide.Tick(1)
	if c.scroll.Offset != at || c.gliding != nil {
		t.Errorf("the update moved a reader from %v to %v", at, c.scroll.Offset)
	}
}
