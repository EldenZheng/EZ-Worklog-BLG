package sessions

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// otherAgent is the installed agent a chat with agent can go on with, "" for
// none.
func otherAgent(agent string) string {
	for _, a := range backend.InstalledAgents() {
		if a != agent {
			return a
		}
	}
	return ""
}

// drawCarry says how the chat goes on while the last message says its agent's
// usage ran out: by itself once the limit resets, or with the other agent.
func (c *chat) drawCarry() {
	if !c.spent {
		c.stopWaiting() // it went on already
	}
	var line, here, agent string
	press := c.continueHere
	if c.spent && !c.working && !c.s.Missing {
		agent = otherAgent(c.s.Agent)
		switch now := time.Now(); {
		case c.wait != nil && c.wait.at.IsZero():
			line, here, press = "Reading when the limit resets…", "Cancel", c.giveUpWaiting
		case c.wait != nil:
			line = fmt.Sprintf("Continues by itself at %s, when the limit resets. Keep EZ Worklog open.", clock(c.wait.at, now))
			here, press = "Cancel", c.giveUpWaiting
		case c.resets.After(now):
			here = "Continue at " + clock(c.resets, now)
		default:
			here = "Continue"
		}
	}
	says := strings.Join([]string{line, here, agent}, "\n")
	if says == c.carries {
		return
	}
	c.carries = says
	c.carry.RemoveAll()
	if line != "" {
		about := caption(line, true)
		about.Alignment = fyne.TextAlignCenter
		c.carry.Add(muted(about))
	}
	if here != "" {
		row := container.NewHBox(widget.NewButton(here, press))
		if agent != "" {
			row.Add(widget.NewButton("Continue with "+backend.AgentLabel(agent), func() { c.carryOn(agent) }))
		}
		c.carry.Add(container.NewCenter(row))
	}
	shell.ShowIf(c.carry, here != "")
	c.reflow(false)
}

// takesAlong is the chat the next message starts with, "" once one has.
func (c *chat) takesAlong() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.earlier
}

// carryOn opens the form for a new chat with agent that goes on with this one,
// in the same folder. What was said goes along with its first message.
func (c *chat) carryOn(agent string) {
	c.giveUpWaiting() // two agents would work in one folder
	session := c.s
	var earlier string
	c.p.ui.Async(func() (err error) {
		earlier, err = backend.EarlierChat(session)
		return err
	}, func() {
		if c.p.starting != nil {
			return // pressed twice
		}
		title := c.issueTitle
		if title == "" {
			title = c.p.issueTitle(c.s.IssueURL)
		}
		c.p.showForm(&starter{p: c.p, from: c, with: agent, earlier: earlier,
			issue: shell.SessionIssue{Title: title, URL: c.s.IssueURL}}, c.carryText())
		if f := c.p.starting; len(c.composer.images) > 0 {
			f.message.images = slices.Clone(c.composer.images)
			f.message.drawImages()
		}
	})
}

const carryStart = `Carry on with "`

// carryText is the first message of the chat that goes on with this one. It
// names this one, as its first line titles the new chat in the list, and ends
// with what was still to be sent.
func (c *chat) carryText() string {
	title := firstLine(c.s.Title)
	if rest, again := strings.CutPrefix(title, carryStart); again {
		title, _, _ = strings.Cut(rest, `"`)
	}
	text := fmt.Sprintf(`%s%s" where %s left off: its usage ran out.`, carryStart, title, backend.AgentLabel(c.s.Agent))
	if draft := strings.TrimSpace(c.composer.entry.Text); draft != "" {
		text += "\n\n" + draft
	}
	return text
}
