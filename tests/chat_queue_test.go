package tests

import (
	"fmt"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// middleOf is the middle of o, on the canvas.
func middleOf(o fyne.CanvasObject) fyne.Position {
	return fyne.CurrentApp().Driver().AbsolutePositionForObject(o).Add(fyne.NewPos(o.Size().Width/2, o.Size().Height/2))
}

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
	// Its actions are words, not filled buttons: gold ones took over the page.
	// One gold hover runs along them, the delete icon too, and down the queue.
	root := ui.Win.Canvas().Content()
	var options []fyne.CanvasObject
	walkRendered(root, func(o fyne.CanvasObject) {
		switch o := o.(type) {
		case *widget.Button:
			if o.Text == "Send now" || o.Text == "Edit" {
				options = append(options, o)
			}
		case *shell.FadeIconButton: // the queue's own stand in line with its words
			if n := len(options); n > 0 && max(middleOf(o).Y-middleOf(options[n-1]).Y, middleOf(options[n-1]).Y-middleOf(o).Y) < 2 {
				options = append(options, o)
			}
		}
	})
	if len(options) != 6 {
		t.Fatalf("two queued messages have %d options, want 6", len(options))
	}
	for i, o := range options {
		test.MoveMouse(ui.Win.Canvas(), middleOf(o))
		if !goldHoverOn(root, o) {
			t.Errorf("option %d does not have the gold hover under the pointer", i)
		}
		fill := test.WidgetRenderer(o.(fyne.Widget)).Objects()[0].(*canvas.Rectangle).FillColor
		if _, _, _, a := fill.RGBA(); a != 0 {
			t.Errorf("option %d lights by itself too", i)
		}
		snapshot(t, ui, fmt.Sprintf("chat-queue-hover-%d", i))
	}
	between := middleOf(options[0]).Add(fyne.NewPos(options[0].Size().Width/2+theme.Padding()/2, 0))
	test.MoveMouse(ui.Win.Canvas(), middleOf(options[0]))
	test.MoveMouse(ui.Win.Canvas(), between)
	if !goldHoverOn(root, options[0]) {
		t.Error("the gold hover goes out between two options")
	}
	test.MoveMouse(ui.Win.Canvas(), fyne.NewPos(1, 1))
	if goldHoverOn(root, options[0]) {
		t.Error("the gold hover stays after the pointer left")
	}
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
	// Clicked where it stands: the hover over it lets the click through.
	test.TapCanvas(ui.Win.Canvas(), middleOf(findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
		b, ok := o.(*widget.Button)
		return ok && b.Text == "Send now"
	})))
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

// The messages are set in a terminal's font, and measured in it too.
func TestChatMessagesUseATerminalsFont(t *testing.T) {
	font, ok := backend.TerminalFont()
	if !ok {
		t.Skip("no terminal font installed here")
	}
	ui, _, _ := sessionsPage(t)
	openChat(t, ui, "Fix the sales total")
	var text *canvas.Text
	walkRendered(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) {
		if drawn, ok := o.(*canvas.Text); ok && strings.HasPrefix(drawn.Text, "I removed the second") {
			text = drawn
		}
	})
	if text == nil {
		t.Fatal("the answer is not drawn")
	}
	if text.FontSource == nil {
		t.Fatalf("the answer is not set in %s", font.Name)
	}
	measured, _ := fyne.CurrentApp().Driver().RenderedTextSize(text.Text, text.TextSize, text.TextStyle, text.FontSource)
	if text.Size().Width < measured.Width-0.5 {
		t.Errorf("the answer is laid out %.1f wide, its text is %.1f", text.Size().Width, measured.Width)
	}
}

// The chats' font and cursor are not settings: a terminal's are the only ones.
func TestSettingsOffersNoChatFontOrCursor(t *testing.T) {
	ui, _, _ := sessionsPage(t)
	ui.Tabs.SelectName(shell.SettingsTabName)
	ui.Win.Resize(fyne.NewSize(1500, 4000))
	snapshot(t, ui, "settings-chats")
	if !hasText(ui, "Permissions") || !hasText(ui, "Chats working at once") {
		t.Fatal("Settings does not show the chats' section")
	}
	for _, gone := range []string{"Message font", "Cursor", "Block cursor"} {
		if hasText(ui, gone) {
			t.Errorf("Settings still offers %q", gone)
		}
	}

	ui.Win.Resize(fyne.NewSize(1300, 800))
	ui.Tabs.SelectName(shell.SessionsTabName)
	openChat(t, ui, "Fix the sales total")
	snapshot(t, ui, "chat-terminal-empty")
	test.Type(messageBox(t, ui), "Why is the total wrong? Look at lineTotal first, then at the discount, and tell me which of the two is the one to keep")
	for range 9 {
		messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyLeft})
	}
	snapshot(t, ui, "chat-terminal")
}
