package tests

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// boxText is what the message box holds.
func boxText(t *testing.T, ui *shell.UI) string {
	t.Helper()
	box := messageBox(t, ui)
	box.(fyne.Shortcutable).TypedShortcut(&fyne.ShortcutSelectAll{})
	return box.(interface{ SelectedText() string }).SelectedText()
}

// A message written while the agent works is queued over the box and goes
// once the agent stops. One can go at once, into the answer being written, or
// come back to be edited; pressing Stop puts what is queued back in the box.
func TestChatQueuesMessagesWhileTheAgentWorks(t *testing.T) {
	ui, agents, _ := sessionsPage(t)
	openChat(t, ui, "Fix the sales total")
	send := func(text string) {
		test.Type(messageBox(t, ui), text)
		messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyEnter})
	}
	send("one")
	agent := (*agents)[0]
	send("two")
	send("three")
	if len(agent.sent) != 1 || !shows(ui, "two") || !shows(ui, "three") {
		t.Fatalf("the agent was sent %q while it worked", agent.sent)
	}
	snapshot(t, ui, "chat-queue")
	if findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		b, ok := o.(*widget.Button)
		return ok && b.Text == "Stop"
	}) == nil {
		t.Error("with the box emptied, the button beside it does not stop the agent")
	}

	agent.answer("Done.")
	if len(agent.sent) != 2 || agent.sent[1] != "two" {
		t.Fatalf("once it answered the agent was sent %q", agent.sent)
	}
	pressButton(t, ui, "Send now")
	if len(agent.sent) != 3 || agent.sent[2] != "three" || shows(ui, "Queued") {
		t.Fatalf("Send now sent %q", agent.sent)
	}

	send("four")
	pressButton(t, ui, "Edit")
	if got := boxText(t, ui); got != "four" || shows(ui, "Queued") {
		t.Fatalf("Edit put %q in the box", got)
	}
	messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyEnter})
	// Esc in the box stops the agent, as the button does once the box is empty.
	messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	if !agent.stopped {
		t.Fatal("Esc did not stop the agent")
	}
	agent.say(backend.ChatEvent{Kind: backend.ChatTurnEnd})
	if got := boxText(t, ui); got != "four" || len(agent.sent) != 3 || shows(ui, "Queued") {
		t.Fatalf("after Stop the box holds %q and the agent was sent %q", got, agent.sent)
	}
}

// Stop is the button beside the box, not in the chat's heading: while the
// agent works it stops it, until something is written, which it then queues.
func TestChatStopsFromTheSendButton(t *testing.T) {
	ui, agents, _ := sessionsPage(t)
	openChat(t, ui, "Fix the sales total")
	test.Type(messageBox(t, ui), "one")
	messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyEnter})
	button := func(label string) *widget.Button {
		b := findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
			b, ok := o.(*widget.Button)
			return ok && b.Text == label
		})
		if b == nil {
			return nil
		}
		return b.(*widget.Button)
	}
	stop := button("Stop")
	if stop == nil {
		t.Fatal("no Stop while the agent works")
	}
	box := fyne.CurrentApp().Driver().AbsolutePositionForObject(messageBox(t, ui).(fyne.CanvasObject))
	if y := fyne.CurrentApp().Driver().AbsolutePositionForObject(stop).Y; y < box.Y-1 {
		t.Errorf("Stop is at %.0f, above the message box at %.0f", y, box.Y)
	}
	test.Type(messageBox(t, ui), "two")
	if button("Stop") != nil || button("Queue") == nil {
		t.Error("with a message written the button does not queue it")
	}
	messageBox(t, ui).(fyne.Shortcutable).TypedShortcut(&fyne.ShortcutSelectAll{})
	messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyBackspace})
	test.Tap(button("Stop"))
	if !(*agents)[0].stopped {
		t.Error("Stop did not reach the agent")
	}
}

// The messages are set in the font Settings > EZ Chats picks, measured in it
// too, and in the app's own font when it picks that.
func TestChatMessagesUseTheChosenFont(t *testing.T) {
	fonts := backend.ChatFonts()
	if len(fonts) == 0 {
		t.Skip("no chat font installed here")
	}
	ui, _, _ := sessionsPage(t)
	openChat(t, ui, "Fix the sales total")
	answerText := func() *canvas.Text {
		var found *canvas.Text
		walkRendered(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) {
			if text, ok := o.(*canvas.Text); ok && strings.HasPrefix(text.Text, "I removed the second") {
				found = text
			}
		})
		if found == nil {
			t.Fatal("the answer is not drawn")
		}
		return found
	}
	text := answerText()
	if text.FontSource == nil {
		t.Fatalf("the answer is not set in %s", fonts[0].Name)
	}
	measured, _ := fyne.CurrentApp().Driver().RenderedTextSize(text.Text, text.TextSize, text.TextStyle, text.FontSource)
	if text.Size().Width < measured.Width-0.5 {
		t.Errorf("the answer is laid out %.1f wide, its text is %.1f", text.Size().Width, measured.Width)
	}

	ui.Cfg.ChatFont = backend.ChatFontApp
	shell.Hooks.AgentSettingsChanged(ui)
	if answerText().FontSource != nil {
		t.Error("the app's font was picked, the answer kept another")
	}
}
