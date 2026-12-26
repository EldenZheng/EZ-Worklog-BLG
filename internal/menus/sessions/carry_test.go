package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
)

func savedChat(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "chat.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func claudeChoicesForTest() backend.AgentPlan {
	return backend.AgentPlan{
		Model: "claude-opus-5-6", Effort: "high",
		Models: []backend.AgentModel{
			{ID: "default", Model: "claude-opus-5-6", Name: "Default (Opus 5.6)", Default: true, Efforts: []string{"low", "high", "xhigh", "max"}},
			{ID: "sonnet", Model: "claude-sonnet-5-6", Name: "Sonnet 5.6", Efforts: []string{"low", "high", "max"}},
			{ID: "haiku", Model: "claude-haiku-5-5", Name: "Haiku 5.5"},
		},
	}
}

func TestClaudeResumesWithTheLastTurnEvenBeforeFiguresArrive(t *testing.T) {
	p, _ := testPage(t)
	path := savedChat(t,
		`{"type":"assistant","effort":"xhigh","message":{"model":"claude-opus-5-6","content":[{"type":"text","text":"a"}]}}`,
		`{"type":"assistant","effort":"max","message":{"model":"claude-sonnet-5-6","content":[{"type":"text","text":"b"}]}}`)
	c := newChat(p, backend.AgentSession{Agent: backend.AgentClaude, ID: "saved", Path: path, Dir: t.TempDir()})
	check := func(model, effort string) {
		t.Helper()
		got := c.starting().resolved()
		if got.Model != model || got.Effort != effort {
			t.Fatalf("would send %q at %q, want %q at %q", got.Model, got.Effort, model, effort)
		}
	}
	delete(p.figures.plans, backend.AgentClaude)
	check("", "max") // Claude keeps the model itself until the models are known
	if !c.unsaid {
		t.Error("the chat will not be told its model")
	}
	p.figures.plans[backend.AgentClaude] = &planState{AgentPlan: claudeChoicesForTest()}
	check("sonnet", "max")
	c.readFigures()
	check("sonnet", "max")
	if c.models.Selected != "Sonnet 5.6" || c.efforts.Selected != "Max effort" {
		t.Errorf("shows %q at %q", c.models.Selected, c.efforts.Selected)
	}
	c.efforts.SetSelected("Low effort")
	check("sonnet", "low")
	c.effort = ""
	c.models.SetSelected("Haiku 5.5")
	check("haiku", "") // it has no levels
}

// carryButton is the button under the last message that goes on with the other
// agent, nil while there is none.
func carryButton(c *chat) *widget.Button { return underLast(c, "Continue with ") }

// underLast is the button under the last message whose name starts with start.
func underLast(c *chat, start string) *widget.Button {
	if !c.carry.Visible() {
		return nil
	}
	row := c.carry.Objects[len(c.carry.Objects)-1].(*fyne.Container).Objects[0].(*fyne.Container)
	for _, o := range row.Objects {
		if b := o.(*widget.Button); strings.HasPrefix(b.Text, start) {
			return b
		}
	}
	return nil
}

func TestAChatOutOfUsageGoesOnWithTheOtherAgent(t *testing.T) {
	p, started := testPage(t)
	backend.FetchAgentPlan = func(agent string) (backend.AgentPlan, error) {
		if agent == backend.AgentClaude {
			return claudeChoicesForTest(), nil
		}
		return codexChoicesForTest(), nil
	}
	p.figures.ask(true)
	dir := t.TempDir()
	path := savedChat(t,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"make it black"}]}}}`,
		`{"type":"event_msg","payload":{"type":"task_complete","error":{"message":"You've hit your usage limit.","codex_error_info":"usage_limit_exceeded"}}}`)
	p.openSession(backend.AgentSession{Agent: backend.AgentCodex, ID: "saved", Path: path, Dir: dir, Repo: "app", Title: "Black theme"})
	old := p.open
	if b := carryButton(old); b == nil || b.Text != "Continue with Claude" {
		t.Fatalf("a saved chat out of usage offers %+v", b)
	}
	old.submit("try again", nil)
	if carryButton(old) != nil {
		t.Error("still offered once another message was sent")
	}
	conn := (*started)[0]
	old.enqueue(outgoing{text: "and the bubbles"})
	conn.say(backend.ChatEvent{Kind: backend.ChatTurnEnd, Err: os.ErrDeadlineExceeded})
	if carryButton(old) != nil {
		t.Error("offered after another kind of failure")
	}
	conn.say(backend.ChatEvent{Kind: backend.ChatTurnEnd, Err: os.ErrDeadlineExceeded, Limit: true})
	if carryButton(old) == nil {
		t.Fatal("not offered as the usage ran out")
	}

	test.Tap(carryButton(old))
	f := p.starting
	if f == nil || f.agent.Selected != "Claude" || f.models.Selected != "Default (Opus 5.6)" || f.apart.Checked || f.issueBranch() != "" {
		t.Fatalf("the form opened as %+v", f)
	}
	if want := "Carry on with \"Black theme\" where Codex left off: its usage ran out.\n\nand the bubbles"; f.message.entry.Text != want {
		t.Errorf("the message starts as %q", f.message.entry.Text)
	}
	f.models.SetSelected("Sonnet 5.6")
	f.efforts.SetSelected("Max effort")
	f.run()
	c := p.open
	if c == old || len(*started) != 2 || !old.composer.empty() {
		t.Fatalf("started %d chats, the old box holds %q", len(*started), old.composer.entry.Text)
	}
	conn = (*started)[1]
	if o := conn.options; o.Agent != backend.AgentClaude || o.Dir != dir || o.SessionID != "" || o.Model != "sonnet" || o.Effort != "max" {
		t.Errorf("started with %+v", o)
	}
	if !strings.HasPrefix(conn.text, "<earlier_chat>") || !strings.Contains(conn.text, "make it black") || !strings.HasSuffix(conn.text, "and the bubbles") {
		t.Errorf("sent %q", conn.text)
	}
	if c.s.Title != "Black theme" || c.s.Repo != "app" {
		t.Errorf("the new chat is %+v", c.s)
	}
	conn.say(backend.ChatEvent{Kind: backend.ChatTurnEnd})
	c.submit("next", nil)
	if conn.text != "next" {
		t.Errorf("the earlier chat went along twice: %q", conn.text)
	}
	backend.InstalledAgents = func() []string { return []string{backend.AgentClaude} }
	conn.say(backend.ChatEvent{Kind: backend.ChatTurnEnd, Limit: true})
	if carryButton(c) != nil {
		t.Error("offered an agent that is not installed")
	}
}
