package sessions

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"

	"worklog/internal/shared/backend"
)

// limited is a chat menu whose clock the test moves, and what its agents say of
// their limits.
type limited struct {
	*watched
	started *[]*stub
	limits  []backend.AgentLimit
	asked   int
	err     error
}

func limitedPage(t *testing.T) *limited {
	t.Helper()
	p, started := testPage(t)
	l := &limited{watched: &watched{p: p}, started: started}
	old := afterTime
	t.Cleanup(func() { afterTime = old })
	afterTime = func(d time.Duration, f func()) interface{ Stop() bool } {
		one := &look{after: d, run: f, set: true}
		l.looks = append(l.looks, one)
		return one
	}
	backend.FetchAgentLimits = func(_ string, start bool) (backend.AgentPlan, error) {
		if !start {
			t.Error("a chat whose agent was closed meanwhile could not ask")
		}
		l.asked++
		return backend.AgentPlan{Limits: l.limits}, l.err
	}
	return l
}

// runsOut is a new chat with Claude whose limit runs out while it works, until
// at, with one message queued.
func (l *limited) runsOut(t *testing.T, at time.Time) (*chat, *stub) {
	t.Helper()
	c := newChat(l.p, backend.AgentSession{Agent: backend.AgentClaude, Dir: t.TempDir()})
	l.p.chats = append(l.p.chats, c)
	l.p.show(c)
	c.submit("make it black", nil)
	conn := (*l.started)[len(*l.started)-1]
	c.enqueue(outgoing{text: "and the bubbles"})
	conn.say(backend.ChatEvent{Kind: backend.ChatEntry, Message: backend.ChatMessage{Role: backend.RoleAgent, Text: "You've hit your 5-hour limit", Limit: true, Resets: at}})
	conn.say(backend.ChatEvent{Kind: backend.ChatTurnEnd, Err: errors.New("You've hit your 5-hour limit"), Limit: true, Resets: at})
	return c, conn
}

// due moves the clock past the reset c waits for and lets the look go off.
func (l *limited) due(t *testing.T, c *chat) {
	t.Helper()
	c.wait.at = time.Now().Add(-time.Hour)
	l.tick(t)
}

func TestAChatGoesOnOnceItsLimitResets(t *testing.T) {
	l := limitedPage(t)
	at := time.Now().Add(2 * time.Hour)
	c, conn := l.runsOut(t, at)
	if c.wait == nil || underLast(c, "Cancel") == nil || carryButton(c) == nil || !strings.HasPrefix(c.carries, "Continues by itself at "+clock(at, time.Now())) {
		t.Fatalf("not waiting: %q", c.carries)
	}
	if len(c.queued) != 1 || !c.composer.empty() || !c.idle() || Working(l.p.ui) != 0 {
		t.Errorf("%d queued, the box holds %q, idle %v", len(c.queued), c.composer.entry.Text, c.idle())
	}
	if n := len(c.thread.box.Objects); n != 2 {
		t.Errorf("the limit is said more than once: %d messages", n)
	}
	if after := l.next(t).after; after != resetLook {
		t.Errorf("the clock is looked at after %v", after) // a sleeping computer stops a long timer
	}
	l.tick(t)
	if l.asked != 0 || c.wait == nil {
		t.Fatal("asked, or went on, before the reset")
	}

	// The week's limit is used up as well.
	week := time.Now().Add(50 * time.Hour)
	l.limits = []backend.AgentLimit{{Name: "5 hours", Used: 1, Resets: at}, {Name: "Week", Used: 100, Resets: week}, {Name: "Week, Opus", Used: 100, Resets: week.Add(time.Hour)}}
	l.due(t, c)
	if c.wait == nil || !c.wait.at.Equal(week) || conn.text != "make it black" || !strings.Contains(c.carries, clock(week, time.Now())) {
		t.Fatalf("does not wait for the week: %q", c.carries)
	}
	// No answer, as before the network is back after a sleep.
	l.err = errors.New("offline")
	l.limits = nil
	l.due(t, c)
	if c.wait == nil || l.next(t).after != resetLook {
		t.Fatal("does not ask again")
	}
	l.err = nil
	l.tick(t)
	if c.wait != nil || !c.working || conn.text != resumeText || c.carry.Visible() || l.next(t) != nil {
		t.Fatalf("sent %q, working %v", conn.text, c.working)
	}
	conn.say(backend.ChatEvent{Kind: backend.ChatEntry, Message: backend.ChatMessage{Role: backend.RoleAgent, Text: "Done."}})
	conn.say(backend.ChatEvent{Kind: backend.ChatTurnEnd})
	if conn.text != "and the bubbles" || len(c.queued) != 0 {
		t.Errorf("the queued message did not follow: %q", conn.text)
	}
}

// An agent that never says its limits is not asked for ever.
func TestAChatGoesOnWithoutKnowingTheLimits(t *testing.T) {
	l := limitedPage(t)
	c, conn := l.runsOut(t, time.Now().Add(time.Hour))
	l.err = errors.New("no")
	l.due(t, c)
	for range resetTries {
		l.tick(t)
	}
	if conn.text != resumeText || l.asked != resetTries+1 {
		t.Errorf("sent %q after asking %d times", conn.text, l.asked)
	}
}

// Codex does not say when with its refusal: its limits do.
func TestAChatAsksWhenItsLimitResets(t *testing.T) {
	l := limitedPage(t)
	at := time.Now().Add(3 * time.Hour)
	l.limits = []backend.AgentLimit{{Name: "5 hours", Used: 100, Resets: at}}
	c, _ := l.runsOut(t, time.Time{})
	if c.wait == nil || !c.wait.at.Equal(at) || len(c.queued) != 1 {
		t.Fatalf("waits as %+v", c.wait)
	}
	c.giveUpWaiting()
	l.limits = nil // nothing says when, so it is left to the user
	c, conn := l.runsOut(t, time.Now().Add(-time.Minute))
	if c.wait != nil || c.composer.entry.Text != "and the bubbles" || l.next(t) != nil {
		t.Fatalf("waits as %+v, the box holds %q", c.wait, c.composer.entry.Text)
	}
	test.Tap(underLast(c, "Continue"))
	if conn.text != resumeText {
		t.Errorf("Continue sent %q", conn.text)
	}
}

func TestWaitingForALimitCanBeCalledOff(t *testing.T) {
	l := limitedPage(t)
	at := time.Now().Add(time.Hour)
	stopped := func(c *chat, what string) {
		t.Helper()
		if c.wait != nil || l.next(t) != nil {
			t.Errorf("%s: still waiting", what)
		}
	}
	c, _ := l.runsOut(t, at)
	if title, what := lostByClosing(l.p.ui); title != "Chats waiting for a limit" || !strings.HasPrefix(what, "1 chat(s) will continue") {
		t.Errorf("closing the app says %q, %q", title, what)
	}
	test.Tap(underLast(c, "Cancel"))
	stopped(c, "Cancel")
	if c.composer.entry.Text != "and the bubbles" || underLast(c, "Continue at "+clock(at, time.Now())) == nil {
		t.Errorf("Cancel left %q, and %q in the box", c.carries, c.composer.entry.Text)
	}
	test.Tap(underLast(c, "Continue at "))
	if c.wait == nil || !c.wait.byHand {
		t.Error("Continue at does not wait")
	}
	l.p.ui.Cfg.LimitWaitOff = true
	SettingsChanged(l.p.ui)
	if c.wait == nil {
		t.Error("Settings called off what the user asked for in the chat")
	}
	c.submit("never mind", nil)
	stopped(c, "a message")

	c, _ = l.runsOut(t, at)
	stopped(c, "unticked in Settings")
	if c.composer.entry.Text != "and the bubbles" {
		t.Errorf("the queue went to %q", c.composer.entry.Text)
	}

	l.p.ui.Cfg.LimitWaitOff = false
	c, _ = l.runsOut(t, at)
	l.p.ui.Cfg.LimitWaitOff = true
	SettingsChanged(l.p.ui)
	stopped(c, "unticked while waiting")
	l.p.ui.Cfg.LimitWaitOff = false

	c, _ = l.runsOut(t, at)
	c.endSession()
	stopped(c, "Close session")

	c, _ = l.runsOut(t, at)
	c.s.Path = savedChat(t, `{"type":"user","message":{"content":"make it black"}}`)
	test.Tap(carryButton(c))
	stopped(c, "the other agent")
	if f := l.p.starting; f == nil || !strings.HasSuffix(f.message.entry.Text, "and the bubbles") {
		t.Error("what was queued did not go along")
	}

	// Stopped by the user as the limit ran out.
	c = newChat(l.p, backend.AgentSession{Agent: backend.AgentClaude, Dir: t.TempDir()})
	l.p.chats = append(l.p.chats, c)
	c.submit("go", nil)
	c.stop()
	(*l.started)[len(*l.started)-1].say(backend.ChatEvent{Kind: backend.ChatTurnEnd, Limit: true, Resets: at})
	stopped(c, "Stop")
}

// Opening a chat that stopped at its limit starts nothing. Its button waits, or
// goes on at once when the limit has reset since.
func TestASavedChatAtItsLimitWaitsOnlyWhenAsked(t *testing.T) {
	l := limitedPage(t)
	open := func(id string, at time.Time) *chat {
		path := savedChat(t, fmt.Sprintf(`{"type":"assistant","error":"rate_limit","quotaLimits":{"status":"rejected","resetsAt":%d},"message":{"model":"<synthetic>","content":[{"type":"text","text":"You've hit your 5-hour limit"}]}}`, at.Unix()))
		l.p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: id, Path: path, Dir: t.TempDir()})
		return l.p.open
	}
	at := time.Now().Add(2 * time.Hour)
	c := open("ahead", at)
	b := underLast(c, "Continue at "+clock(at, time.Now()))
	if b == nil || c.wait != nil || l.next(t) != nil {
		t.Fatalf("opened as %q", c.carries)
	}
	test.Tap(b)
	// Kept while it waits, though another chat is open and no agent runs it.
	past := open("past", time.Now().Add(-time.Hour))
	l.p.trim()
	if len(l.p.chats) != 2 || c.wait == nil || len(*l.started) != 0 {
		t.Fatalf("%d chats held, %d agents started", len(l.p.chats), len(*l.started))
	}
	l.due(t, c)
	if len(*l.started) != 1 || (*l.started)[0].text != resumeText || (*l.started)[0].options.SessionID != "ahead" {
		t.Fatalf("%d agents started", len(*l.started))
	}
	test.Tap(underLast(past, "Continue"))
	if len(*l.started) != 2 || past.wait != nil {
		t.Errorf("a limit that has reset is waited for")
	}
}

// A chat carried on in a terminal meanwhile is left alone.
func TestAChatCarriedOnElsewhereIsNotContinued(t *testing.T) {
	l := limitedPage(t)
	limit := fmt.Sprintf(`{"type":"assistant","error":"rate_limit","quotaLimits":{"resetsAt":%d},"message":{"model":"<synthetic>","content":[{"type":"text","text":"You've hit your 5-hour limit"}]}}`, time.Now().Add(time.Hour).Unix())
	path := savedChat(t, limit)
	l.p.openSession(backend.AgentSession{Agent: backend.AgentClaude, ID: "saved", Path: path, Dir: t.TempDir()})
	c := l.p.open
	c.continueHere()
	more := limit + "\n" + `{"type":"user","message":{"content":"go on"}}` + "\n" + `{"type":"assistant","message":{"model":"claude-opus-5-6","content":[{"type":"text","text":"ok"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(more), 0o600); err != nil {
		t.Fatal(err)
	}
	l.due(t, c)
	if len(*l.started) != 0 || c.wait != nil || c.carry.Visible() || l.asked != 0 {
		t.Errorf("%d agents started, %q", len(*l.started), c.carries)
	}
}

// The chat's row lets go of its loading bar when the limit is reached, and a
// command that was left running does not bring it back.
func TestTheBarStopsAtTheLimit(t *testing.T) {
	l := limitedPage(t)
	c, agent := l.runsOut(t, time.Now().Add(time.Hour))
	if c.working || c.work.On() || c.finishWork != nil {
		t.Errorf("after the limit: working %v, bar %v", c.working, c.work.On())
	}
	agent.say(backend.ChatEvent{Kind: backend.ChatEntry, Message: backend.ChatMessage{Role: backend.RoleTool, Tool: "Bash", Text: "npm start"}})
	l.p.drawList()
	if c.working || c.work.On() {
		t.Errorf("after a command ended: working %v, bar %v", c.working, c.work.On())
	}
	agent.say(backend.ChatEvent{Kind: backend.ChatEntry, Message: backend.ChatMessage{Role: backend.RoleUser, Text: "from my phone"}})
	if !c.working || !c.work.On() || c.finishWork == nil {
		t.Error("a message from the phone does not show the chat working")
	}
	agent.say(backend.ChatEvent{Kind: backend.ChatClosed})
	if c.finishWork != nil {
		t.Error("closing a remote turn left the taskbar busy")
	}
}
