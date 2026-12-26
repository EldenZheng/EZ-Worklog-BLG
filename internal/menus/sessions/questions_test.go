package sessions

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
)

func questionButton(t *testing.T, obj fyne.CanvasObject, name string) *widget.Button {
	t.Helper()
	var found *widget.Button
	walk(obj, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == name {
			found = b
		}
	})
	if found == nil {
		t.Fatalf("no %s button", name)
	}
	return found
}

func TestChatQuestionForm(t *testing.T) {
	p, started := testPage(t)
	c := newChat(p, backend.AgentSession{Agent: backend.AgentClaude, Dir: t.TempDir()})
	p.chats = append(p.chats, c)
	p.show(c)
	c.submit("do this", nil)
	a := (*started)[0]
	c.enqueue(outgoing{text: "later"})
	c.composer.entry.SetText("draft")
	var sent [][]string
	calls := 0
	opts := []backend.ChatChoice{{Label: "Blue", Description: "Cool"}, {Label: "Red"}}
	prompt := &backend.ChatPrompt{ID: "first", Blocking: true, Questions: []backend.ChatQuestion{
		{Question: "Colour?", IsOther: true, Options: opts},
		{Question: "Which ones?", Options: opts, MultiSelect: true, IsOther: true},
		{Question: "Private?", IsSecret: true},
	}, Reply: func(answers [][]string) error { sent = answers; calls++; return nil }}
	a.say(backend.ChatEvent{Kind: backend.ChatAsk, Prompt: prompt})
	a.say(backend.ChatEvent{Kind: backend.ChatAsk, Prompt: prompt})
	if !c.working || c.finishWork != nil || !c.questions.Visible() || len(c.prompts) != 1 {
		t.Fatal("waiting did not pause the bar or deduplicate the request")
	}
	var fields []*widget.Entry
	var ticks []*widget.Check
	walk(c.questions, func(o fyne.CanvasObject) {
		switch v := o.(type) {
		case *widget.Entry:
			fields = append(fields, v)
		case *widget.Check:
			ticks = append(ticks, v)
		}
	})
	button := questionButton(t, c.questions, "Send answer")
	if !button.Disabled() || len(fields) != 3 || !fields[2].Password || len(ticks) != 4 {
		t.Fatalf("default answer or missing form controls: %d entries and %d ticks", len(fields), len(ticks))
	}
	ticks[0].SetChecked(true)
	ticks[1].SetChecked(true)
	if ticks[0].Checked || !ticks[1].Checked {
		t.Fatal("single choice allowed two")
	}
	fields[0].SetText("Other")
	if ticks[1].Checked {
		t.Fatal("custom answer left an option selected")
	}
	ticks[2].SetChecked(true)
	ticks[3].SetChecked(true)
	fields[1].SetText("Green")
	if !button.Disabled() {
		t.Fatal("incomplete form can be sent")
	}
	fields[2].SetText("private answer")
	if button.Disabled() {
		t.Fatal("complete form still disabled")
	}
	test.Tap(button)
	button.OnTapped()
	if calls != 1 || !reflect.DeepEqual(sent, [][]string{{"Other"}, {"Blue", "Red", "Green"}, {"private answer"}}) {
		t.Fatalf("answered %d times, %q", calls, sent)
	}
	if c.questions.Visible() || !c.working || c.finishWork == nil || len(c.queued) != 1 || a.text != "do this" || c.composer.entry.Text != "draft" || findLabel(c.thread.box, "Private?") {
		t.Fatal("question disturbed the main conversation")
	}
	a.say(backend.ChatEvent{Kind: backend.ChatTurnEnd})
	if a.text != "later" {
		t.Fatal("queue never resumed")
	}
}

func TestWithdrawAndSkipQuestions(t *testing.T) {
	p, started := testPage(t)
	c := newChat(p, backend.AgentSession{Agent: backend.AgentCodex, Dir: t.TempDir()})
	p.chats = append(p.chats, c)
	p.show(c)
	c.submit("continue", nil)
	a := (*started)[0]
	var skipped int
	for _, id := range []string{"one", "two"} {
		a.say(backend.ChatEvent{Kind: backend.ChatAsk, Prompt: &backend.ChatPrompt{ID: id, Questions: []backend.ChatQuestion{{Question: id}}, Reply: func(values [][]string) error {
			if values != nil || id != "two" {
				t.Fatal("answered the wrong request")
			}
			skipped++
			return nil
		}}})
	}
	first := questionButton(t, c.questions, "Skip")
	a.say(backend.ChatEvent{Kind: backend.ChatDismiss, Text: "one"})
	first.OnTapped()
	if skipped != 0 || !findLabel(c.questions, "two") {
		t.Fatal("withdrawn prompt still active")
	}
	test.Tap(questionButton(t, c.questions, "Skip"))
	if skipped != 1 || c.questions.Visible() {
		t.Fatal("skip did not dismiss")
	}
	a.say(backend.ChatEvent{Kind: backend.ChatAsk, Prompt: &backend.ChatPrompt{ID: "three", Questions: []backend.ChatQuestion{{Question: "third?"}}, Reply: func([][]string) error { t.Fatal("answered after stop"); return nil }}})
	old := questionButton(t, c.questions, "Skip")
	a.say(backend.ChatEvent{Kind: backend.ChatTurnEnd})
	old.OnTapped()
	if c.questions.Visible() {
		t.Fatal("turn end left a stale prompt")
	}
	// A Codex async question can outlive the turn. Answering it uses an ordinary message.
	q := &backend.ChatPrompt{ID: "four", Questions: []backend.ChatQuestion{{Question: "Colour?"}}}
	a.say(backend.ChatEvent{Kind: backend.ChatAsk, Prompt: q})
	a.say(backend.ChatEvent{Kind: backend.ChatTurnEnd})
	c.reply(q, [][]string{{"Blue"}})
	if a.text != "Colour? Blue" || c.questions.Visible() {
		t.Fatal("async reply was lost")
	}
}

func TestLongQuestionAboveComposer(t *testing.T) {
	p, _ := testPage(t)
	p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "test", Dir: t.TempDir()})
	p.ui.Win.Resize(fyne.NewSize(740, 510))
	c := p.open
	q := backend.ChatQuestion{Question: strings.Repeat("What would you prefer? ", 12), IsOther: true}
	for range 4 {
		q.Options = append(q.Options, backend.ChatChoice{Label: strings.Repeat("A long option ", 8), Description: strings.Repeat("Its explanation ", 12)})
	}
	c.ask(&backend.ChatPrompt{ID: "long", Questions: []backend.ChatQuestion{q}})
	c.settle()
	answer := questionButton(t, c.questions, "Send answer")
	position := fyne.CurrentApp().Driver().AbsolutePositionForObject
	if c.scroll.Offset.Y <= 0 || position(answer).Y+answer.Size().Height > position(c.foot).Y || position(answer).X+answer.Size().Width > position(c.view).X+c.view.Size().Width {
		t.Fatalf("question controls obscured: send %v %v, footer %v, chat %v, scroll %v", position(answer), answer.Size(), position(c.foot), c.view.Size(), c.scroll.Offset)
	}
}

func TestSideQuestionBypassesQueue(t *testing.T) {
	for _, agent := range []string{backend.AgentClaude, backend.AgentCodex} {
		t.Run(agent, func(t *testing.T) {
			p, started := testPage(t)
			c := newChat(p, backend.AgentSession{Agent: agent, Dir: t.TempDir()})
			p.chats = append(p.chats, c)
			p.show(c)
			c.submit("main request", nil)
			a := (*started)[0]
			a.say(backend.ChatEvent{Kind: backend.ChatEntry, Message: backend.ChatMessage{Role: backend.RoleAgent, Text: "relevant context"}})
			c.enqueue(outgoing{text: "still queued"})
			had := len(c.thread.box.Objects)
			old := askAside
			t.Cleanup(func() { askAside = old })
			calls := 0
			askAside = func(ctx context.Context, kind, model, history, question string) (string, error) {
				calls++
				if kind != agent || question != "why?" || !strings.Contains(history, "relevant context") || strings.Contains(history, "still queued") {
					t.Fatal(kind, history, question)
				}
				return "side reply", nil
			}
			c.composer.entry.SetText("/btw why?")
			if c.sendLabel() != "Ask" {
				t.Fatal(c.sendLabel())
			}
			c.composer.entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
			top := p.ui.Win.Canvas().Overlays().Top()
			if top == nil || calls != 1 || c.side.answer != "side reply" || a.text != "main request" || len(c.queued) != 1 || len(c.thread.box.Objects) != had || !c.working {
				t.Fatal("side question changed the main chat")
			}
			test.Tap(questionButton(t, top, "Close"))
			c.composer.entry.SetText("/side")
			c.sendOrStop()
			top = p.ui.Win.Canvas().Overlays().Top()
			if top == nil || !findLabel(top, "why?") || calls != 1 {
				t.Fatal("bare /side started another request or lost the answer")
			}
			test.Tap(questionButton(t, top, "Close"))
			c.composer.entry.SetText("/side why?")
			c.sendOrStop()
			if calls != 2 {
				t.Fatal("/side did not send")
			}
			test.Tap(questionButton(t, p.ui.Win.Canvas().Overlays().Top(), "Close"))
			c.composer.entry.SetText("/btw image")
			c.composer.images = []string{"kept.png"}
			c.send()
			if calls != 2 || c.composer.entry.Text != "/btw image" || len(c.composer.images) != 1 {
				t.Fatal("lost an attachment")
			}
		})
	}
}

func TestSideQuestionContext(t *testing.T) {
	for _, input := range []string{"/btwx", "how /btw", "/sideways", "/side?"} {
		if _, ok := sideCommand(input); ok {
			t.Error(input)
		}
	}
	th := &thread{}
	for i := range 300 {
		th.remember(backend.ChatMessage{Role: backend.RoleAgent, Text: strings.Repeat("é", 1000) + string(rune('a'+i%26))})
	}
	th.remember(backend.ChatMessage{Role: backend.RoleTool, Text: "shell command"})
	th.remember(backend.ChatMessage{Role: backend.RoleUser, Text: "last message"})
	body := strings.Join(th.recent, "\n")
	if len(body) > sideLimit+120 || !utf8.ValidString(body) || !strings.HasSuffix(body, "last message") || strings.Contains(body, "shell command") {
		t.Fatal("unbounded or incorrect context")
	}
}
