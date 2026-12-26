package sessions

import (
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// The agent may ask from a background chat. Keep each form with the chat
// instead of opening a window over whatever the user is doing.
func (c *chat) ask(p *backend.ChatPrompt) {
	if p == nil || len(p.Questions) == 0 || slices.ContainsFunc(c.prompts, func(old *backend.ChatPrompt) bool { return old.ID == p.ID }) {
		return
	}
	c.prompts = append(c.prompts, p)
	if len(c.prompts) == 1 {
		c.drawQuestion()
	} else if p.Blocking {
		c.updateWork()
		c.drawStatus()
		c.p.drawList()
	}
}

func (c *chat) awaitingAnswer() bool {
	return slices.ContainsFunc(c.prompts, func(p *backend.ChatPrompt) bool { return p.Blocking })
}

// A paused turn still owns its queue, but has no active work to animate.
func (c *chat) updateWork() {
	active := c.working && !c.awaitingAnswer()
	if active && c.finishWork == nil {
		c.finishWork = c.p.ui.BeginWork()
	} else if !active && c.finishWork != nil {
		c.finishWork()
		c.finishWork = nil
	}
}

func (c *chat) removePrompts(drop func(*backend.ChatPrompt) bool) {
	if len(c.prompts) == 0 {
		return
	}
	current := c.prompts[0]
	n := len(c.prompts)
	c.prompts = slices.DeleteFunc(c.prompts, drop)
	if len(c.prompts) == 0 || current != c.prompts[0] {
		c.drawQuestion()
	} else if len(c.prompts) != n {
		c.updateWork()
		c.drawStatus()
		c.p.drawList()
	}
}

func (c *chat) drawQuestion() {
	c.change(func() {
		c.questions.RemoveAll()
		if len(c.prompts) == 0 {
			c.questions.Hide()
			return
		}
		p := c.prompts[0]
		form := newQuestionForm(p.Questions, func(answers [][]string) { c.reply(p, answers) })
		c.questions.Add(divider())
		c.questions.Add(form)
		c.questions.Show()
	})
	c.updateWork()
	c.drawStatus()
	c.p.drawList()
}

// An RPC reply must never go through Send or the ordinary message queue.
// A question on an async message is answered like Send now.
func (c *chat) reply(p *backend.ChatPrompt, answers [][]string) {
	if len(c.prompts) == 0 || c.prompts[0] != p {
		return
	}
	c.removePrompts(func(old *backend.ChatPrompt) bool { return old == p })
	var lines []string
	for i, values := range answers {
		if p.Questions[i].IsSecret {
			continue
		}
		lines = append(lines, p.Questions[i].Question+" "+strings.Join(values, ", "))
	}
	text := strings.Join(lines, "\n")
	if p.Reply == nil {
		if text != "" {
			c.submit(text, nil)
		}
		return
	}
	turn := c.currentTurn()
	c.serial(func() {
		if turn != c.currentTurn() {
			return
		}
		err := p.Reply(answers)
		post(func() {
			if turn != c.currentTurn() {
				return
			}
			if err != nil {
				c.note("Could not send the answer. " + err.Error())
				if c.working {
					c.ask(p)
				}
			} else if text != "" {
				c.note(text)
			}
		})
	})
}

func questionLabel(text string, bold bool) *widget.Label {
	l := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: bold})
	l.Wrapping = fyne.TextWrapWord
	return l
}

// No option is accepted by default. The send button needs a choice or typed
// answer for every question. Skip is an explicit empty reply.
func newQuestionForm(qs []backend.ChatQuestion, reply func([][]string)) *fyne.Container {
	form := container.NewVBox()
	send := widget.NewButton("Send answer", nil)
	var read []func() []string
	answers := func() [][]string {
		var all [][]string
		for _, one := range read {
			values := one()
			if len(values) == 0 {
				return nil
			}
			all = append(all, values)
		}
		return all
	}
	update := func() {
		if answers() == nil {
			send.Disable()
		} else {
			send.Enable()
		}
	}
	for i, q := range qs {
		if i > 0 {
			form.Add(divider())
		}
		if q.Header != "" {
			form.Add(muted(caption(q.Header, true)))
		}
		form.Add(questionLabel(q.Question, true))
		if q.MultiSelect {
			form.Add(muted(caption("Choose all that apply.", true)))
		}
		read = append(read, questionFields(form, q, update))
	}
	send.OnTapped = func() {
		if values := answers(); values != nil {
			reply(values)
		}
	}
	skip := widget.NewButton("Skip", func() { reply(nil) })
	form.Add(container.NewHBox(skip, send))
	update()
	return form
}

func questionFields(form *fyne.Container, q backend.ChatQuestion, update func()) func() []string {
	var options []*widget.Check
	var other *widget.Entry
	if q.IsOther || len(q.Options) == 0 || q.IsSecret {
		other = widget.NewEntry()
		if q.IsSecret {
			other = widget.NewPasswordEntry()
		}
		other.SetPlaceHolder("Type your answer")
		other.OnChanged = func(s string) {
			if strings.TrimSpace(s) != "" && !q.MultiSelect {
				for _, opt := range options {
					opt.SetChecked(false)
				}
			}
			update()
		}
	}
	for _, opt := range q.Options {
		check := widget.NewCheck("", nil)
		check.OnChanged = func(on bool) {
			if on && !q.MultiSelect {
				for _, o := range options {
					if o != check {
						o.SetChecked(false)
					}
				}
				if other != nil {
					other.SetText("")
				}
			}
			update()
		}
		options = append(options, check)
		labels := container.NewVBox(questionLabel(opt.Label, false))
		if opt.Description != "" {
			labels.Add(muted(caption(opt.Description, true)))
		}
		line := shell.NewTappable(labels, func() { check.SetChecked(!check.Checked) })
		form.Add(container.NewBorder(nil, nil, container.NewCenter(shell.GoldTickChoice(check)), nil, line))
	}
	if other != nil {
		form.Add(other)
	}
	return func() []string {
		var values []string
		for i, o := range options {
			if o.Checked {
				values = append(values, q.Options[i].Label)
			}
		}
		if other != nil && strings.TrimSpace(other.Text) != "" {
			values = append(values, strings.TrimSpace(other.Text))
		}
		return values
	}
}
