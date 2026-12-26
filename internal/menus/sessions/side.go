package sessions

import (
	"context"
	"strings"
	"time"
	"unicode"

	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

type sideExchange struct{ question, answer string }

var askAside = backend.SideAnswer

func sideCommand(text string) (string, bool) {
	text = strings.TrimSpace(text)
	command, rest := text, ""
	if i := strings.IndexFunc(text, unicode.IsSpace); i >= 0 {
		command, rest = text[:i], strings.TrimSpace(text[i:])
	}
	if command == "/btw" || command == "/side" {
		return rest, true
	}
	return "", false
}

// Keep only recent finished messages. In particular, the answer being streamed,
// tool calls, queue and unsent images never enter the side question's context.
const sideLimit = 64 << 10

func (t *thread) remember(m backend.ChatMessage) {
	if m.Role != backend.RoleUser && m.Role != backend.RoleAgent || m.Text == "" || m.Limit {
		return
	}
	text := m.Text
	if len(text) > sideLimit {
		text = strings.ToValidUTF8(text[len(text)-sideLimit:], "")
	}
	t.recent = append(t.recent, m.Role+": "+text)
	total := 0
	for i := len(t.recent) - 1; i >= 0; i-- {
		total += len(t.recent[i])
		if i < len(t.recent)-1 && (total > sideLimit || len(t.recent)-i > 120) {
			clear(t.recent[:i+1])
			t.recent = t.recent[i+1:]
			break
		}
	}
}

// A side question stays in its own popup. A bare command opens the last
// exchange while this chat is in memory. Close cancels only this request.
func (c *chat) askSide(question string) {
	ui := c.p.ui
	input := widget.NewEntry()
	input.SetPlaceHolder("Ask about this conversation")
	result := container.NewVBox()
	body := container.NewVBox(muted(caption("Uses recent messages and your agent allowance. The main chat keeps going.", true)), input, result)
	ask := shell.NewBusyConfirmButton("Ask")
	closeButton := widget.NewButton("Close", nil)
	var popup *widget.PopUp
	var cancel context.CancelFunc
	closed := false
	closeButton.OnTapped = func() {
		closed = true
		if cancel != nil {
			cancel()
		}
		shell.ClosePopUp(popup)
		c.composer.focus()
	}
	show := func(exchange sideExchange) {
		result.RemoveAll()
		result.Add(questionLabel(exchange.question, true))
		result.Add(read(answer(exchange.answer)))
	}
	send := func() {
		q := strings.TrimSpace(input.Text)
		if q == "" || closed || cancel != nil {
			return
		}
		start := c.options()
		history := strings.Join(c.thread.recent, "\n\n")
		if c.side.answer != "" {
			history += "\n\nPrevious side question: " + c.side.question + "\nAnswer: " + c.side.answer
		}
		if len(history) > sideLimit {
			history = strings.ToValidUTF8(history[len(history)-sideLimit:], "")
		}
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		cancel = stop
		finish := ui.BeginWork()
		result.RemoveAll()
		result.Add(questionLabel(q, true))
		input.Disable()
		ask.Busy(true, "Asking…")
		closeButton.SetText("Cancel")
		run := func() {
			defer stop()
			o := start.resolved()
			reply, err := askAside(ctx, o.Agent, o.Model, history, q)
			post(func() {
				finish()
				cancel = nil
				ask.Busy(false, "")
				if closed {
					return
				}
				input.Enable()
				closeButton.SetText("Close")
				if err != nil {
					result.Add(questionLabel(err.Error(), false))
				} else {
					c.side = sideExchange{q, reply}
					input.SetText("")
					show(c.side)
				}
				ui.Win.Canvas().Focus(input)
			})
		}
		if shell.RunAsyncInline {
			run()
		} else {
			go run()
		}
	}
	ask.OnTapped = send
	input.OnSubmitted = func(string) { send() }
	input.OnChanged = func(text string) {
		if strings.TrimSpace(text) == "" {
			ask.Disable()
		} else if cancel == nil {
			ask.Enable()
		}
	}
	ask.Disable()
	input.SetText(question)
	if question == "" && c.side.answer != "" {
		show(c.side)
	}
	popup = ui.ShowLongNotice("Side question · "+backend.AgentLabel(c.s.Agent), body, shell.DialogButtons(closeButton, ask.View))
	if question != "" {
		send()
	} else {
		ui.Win.Canvas().Focus(input)
	}
}
