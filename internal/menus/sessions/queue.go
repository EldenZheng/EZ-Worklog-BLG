package sessions

import (
	"fmt"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/shell"
)

type queuedMessage struct {
	outgoing
	row     *shell.Fold
	options []fyne.CanvasObject // what the queue's gold hover runs between
}

func (c *chat) enqueue(message outgoing) {
	m := &queuedMessage{outgoing: message}
	text := firstLine(m.text)
	if n := len(m.images); n > 0 {
		text = strings.TrimSpace(fmt.Sprintf("%s  (%d image%s)", text, n, shell.Plural(n)))
	}
	line := widget.NewLabel(text)
	line.Truncation = fyne.TextTruncateEllipsis
	now := widget.NewButton("Send now", func() {
		if c.dequeue(m) {
			c.submit(m.text, m.images)
			c.composer.focus()
		}
	})
	edit := widget.NewButton("Edit", func() {
		if c.dequeue(m) {
			c.composer.restore(m.text, m.images)
		}
	})
	drop := shell.FadeDeleteIcon(func() {
		if c.dequeue(m) {
			c.composer.focus()
		}
	})
	m.options = []fyne.CanvasObject{c.queueHover.Button(now, nil), c.queueHover.Button(edit, nil), c.queueHover.Icon(drop)}
	row := container.NewBorder(nil, nil, nil, container.NewHBox(m.options[0], m.options[1], container.NewCenter(drop)), line)
	first := len(c.queued) == 0
	showRow := !first && c.queue.fold.Open()
	m.row = shell.NewFold(row, !showRow)
	m.row.Duration = motionTime
	c.queued = append(c.queued, m)
	c.labelQueue()
	if first {
		// A new queue can arrive while the previous one is still folding away.
		c.queueRows.Objects = []fyne.CanvasObject{m.row}
		c.queueArea.Slide(true, c.reflowFooter)
	} else {
		c.queueRows.Add(m.row)
		if showRow {
			m.row.Slide(true, c.reflowFooter)
		} else {
			c.reflowFooter(false)
		}
	}
	c.drawSend()
}

func (c *chat) labelQueue() {
	c.queue.title.SetText(fmt.Sprintf("Queued (%d)", len(c.queued)))
}

func (c *chat) dequeue(m *queuedMessage) bool {
	i := slices.Index(c.queued, m)
	if i < 0 {
		return false // a row can still be visible as it folds away
	}
	c.queued = slices.Delete(c.queued, i, i+1)
	c.queueHover.Drop(m.options...)
	if len(c.queued) == 0 {
		c.closeQueue()
	} else {
		c.labelQueue()
		if c.queue.fold.Open() {
			m.row.Slide(false, func(final bool) {
				if final {
					c.queueRows.Remove(m.row)
				}
				c.reflowFooter(final)
			})
		} else {
			c.queueRows.Remove(m.row)
			c.reflowFooter(false)
		}
	}
	return true
}

func (c *chat) closeQueue() {
	c.queueArea.Slide(false, func(final bool) {
		if final {
			c.queueRows.RemoveAll()
		}
		c.reflowFooter(final)
	})
}

func (c *chat) takeQueue() []outgoing {
	if len(c.queued) == 0 {
		return nil
	}
	messages := make([]outgoing, 0, len(c.queued))
	for _, m := range c.queued {
		messages = append(messages, m.outgoing)
		c.queueHover.Drop(m.options...)
	}
	c.queued = nil
	c.closeQueue()
	return messages
}
