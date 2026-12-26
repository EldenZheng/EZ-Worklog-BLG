package sessions

import (
	"strings"
	"time"

	"worklog/internal/shared/backend"
)

// A chat whose agent runs out of its plan's usage here goes on by itself once
// the limit has reset, while the app is open. It says so under its last
// message, with a way out. A saved chat that stopped this way starts nothing by
// being opened: it has a button for it.

const (
	resumeText = "My usage limit has reset. Carry on from where you stopped."
	// resetSlack is how long after its reset a limit is asked about.
	resetSlack = 20 * time.Second
	// resetLook is the longest between two looks at the clock. One long timer
	// would stand still while the computer sleeps.
	resetLook = time.Minute
	// resetTries is how often an agent that does not say its limits is asked
	// again, a look apart, before the chat goes on without knowing them.
	resetTries = 5
	// usedUp is the share of a limit, in percent, that leaves nothing to use.
	usedUp = 99
)

// limitWait is a chat waiting for a limit to reset.
type limitWait struct {
	at     time.Time // when it resets, zero until that is known
	timer  interface{ Stop() bool }
	tries  int
	byHand bool // the user pressed Continue at
}

// waitForReset has the chat go on by itself once the limit it ran into resets.
func (c *chat) waitForReset(byHand bool) {
	c.stopWaiting()
	w := &limitWait{byHand: byHand}
	c.wait = w
	if c.resets.After(time.Now()) {
		w.at = c.resets
		c.look(w, time.Until(w.at)+resetSlack)
	} else {
		c.askLimits(w)
	}
	c.drawCarry()
}

func (c *chat) stopWaiting() {
	if c.wait != nil && c.wait.timer != nil {
		c.wait.timer.Stop()
	}
	c.wait = nil
}

// giveUpWaiting leaves the chat, and what was queued in it, to the user.
func (c *chat) giveUpWaiting() {
	c.stopWaiting()
	c.returnQueue()
	c.drawCarry()
}

// look looks at the clock after a while, or sooner.
func (c *chat) look(w *limitWait, after time.Duration) {
	w.timer = afterTime(min(after, resetLook), func() {
		post(func() {
			if c.wait != w {
				return // stopped as it went off
			}
			if left := time.Until(w.at) + resetSlack; left > 0 {
				c.look(w, left)
				return
			}
			c.askLimits(w)
		})
	})
}

// askLimits asks the agent what is left of its limits. One that is used up is
// waited for. With none, a chat that waited for its reset goes on; one that
// only just ran out is left to the user, as nothing says when it could.
func (c *chat) askLimits(w *limitWait) {
	session, waited := c.s, !w.at.IsZero()
	var plan backend.AgentPlan
	var err error
	var moved bool
	c.p.ui.Async(func() error {
		if moved = waited && wentOn(session); !moved {
			plan, err = backend.FetchAgentLimits(session.Agent, true)
		}
		return nil // nobody is there to read a popup
	}, func() {
		if c.wait != w {
			return
		}
		until := c.usedUpUntil(plan, time.Now())
		switch {
		case moved:
			c.spent = false
			c.giveUpWaiting()
			c.note("Not continued: this chat went on somewhere else meanwhile.")
		case c.s.Missing || c.terminal:
			c.giveUpWaiting()
		case !until.IsZero():
			w.at, w.tries, c.resets = until, 0, until
			c.look(w, time.Until(until)+resetSlack)
			c.drawCarry()
		case !waited:
			c.giveUpWaiting()
		case err != nil && w.tries < resetTries: // the network may not be back yet
			w.tries++
			c.look(w, resetLook)
		default:
			c.goOn()
		}
	})
}

// goOn tells the agent to carry on. What is queued follows its answer.
func (c *chat) goOn() { c.submit(resumeText, nil) }

// continueHere is the button of a chat that ran out of usage and is not waiting.
func (c *chat) continueHere() {
	if c.resets.After(time.Now()) {
		c.waitForReset(true)
		return
	}
	c.goOn()
}

// usedUpUntil is when the last of the limits that stop this chat resets, zero
// when none does.
func (c *chat) usedUpUntil(plan backend.AgentPlan, now time.Time) time.Time {
	var until time.Time
	for _, l := range plan.Limits {
		// "Week, Opus" counts only for a chat on that model.
		if _, model, one := strings.Cut(l.Name, ", "); one && !strings.Contains(strings.ToLower(c.use.Model), strings.ToLower(model)) {
			continue
		}
		if l.Used >= usedUp && l.Resets.After(now) && l.Resets.After(until) {
			until = l.Resets
		}
	}
	return until
}

// outOfUsage says whether the agent's usage ran out on m, the latest message,
// or, for a message that does not say, before it.
func outOfUsage(before bool, m backend.ChatMessage) bool {
	switch m.Role {
	case backend.RoleAgent, backend.RoleUser:
		return m.Limit
	}
	return before || m.Limit
}

// wentOn says a chat that ran out of usage was carried on by another program,
// such as a terminal: two writing one conversation would split it.
func wentOn(s backend.AgentSession) bool {
	if s.Path == "" {
		return false // too new to have been listed
	}
	messages, _, err := backend.ReadTranscript(s, -1, messagesShown)
	if err != nil || len(messages) == 0 {
		return false
	}
	spent := false
	for _, m := range messages {
		spent = outOfUsage(spent, m)
	}
	return !spent
}
