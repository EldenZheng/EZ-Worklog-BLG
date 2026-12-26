package backend

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// claudeChat is a Claude Code process taking messages as JSON lines and
// printing its events the same way.
type claudeChat struct {
	p  *agentProcess
	on func(ChatEvent)
	// stream words Claude Code's own events ("Opus 5.5 is thinking").
	stream *cliStream

	mu      sync.Mutex
	sent    map[string]bool // local messages waiting for their replay, by ID
	session string
	usage   chan []byte // where the limits go when they are asked for
	busy    bool        // a message was sent or an answer began, with no result yet

	// spent says the plan's usage ran out in this answer, and resets when that
	// limit starts over: Claude Code says so once, not again with each message
	// refused meanwhile. Only line, which runs one line at a time, uses them.
	spent  bool
	resets time.Time
}

// claudeChats are the chats running now, any of which can say the limits.
var claudeChats sync.Map // *claudeChat to true

// claudeAnswers is how long a running chat has to say the limits.
const claudeAnswers = 5 * time.Second

// claudeChatLimits asks a chat that is running for the limits.
func claudeChatLimits() (AgentPlan, error) {
	var c *claudeChat
	claudeChats.Range(func(one, _ any) bool {
		c = one.(*claudeChat)
		return false
	})
	if c == nil {
		return AgentPlan{}, ErrNotRunning
	}
	answer := make(chan []byte, 1)
	c.mu.Lock()
	c.usage = answer
	c.mu.Unlock()
	if err := c.control(claudeUsage, claudeAsks[claudeUsage]); err != nil {
		return AgentPlan{}, err
	}
	var plan AgentPlan
	select {
	case line := <-answer:
		_, err := plan.readClaude(line)
		return plan, err
	case <-c.p.gone:
		return plan, ErrNotRunning
	case <-time.After(claudeAnswers):
		return plan, errors.New("Claude took too long to say its limits")
	}
}

const (
	claudeRemoteOn  = "worklog-remote-on"
	claudeRemoteOff = "worklog-remote-off"
	claudeModel     = "worklog-model"
	claudeEffort    = "worklog-effort"
	// claudeDefaultModel is what Claude Code calls its own choice of model.
	claudeDefaultModel = "default"
)

func claudeChatArgs(o ChatOptions) []string {
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json",
		"--verbose", "--include-partial-messages", "--replay-user-messages", "--permission-prompt-tool", "stdio"}
	if o.Limited {
		// Only AskUserQuestion is handled. Anything requiring permission is refused.
		args = append(args, "--permission-mode", "acceptEdits")
	} else {
		args = append(args, "--dangerously-skip-permissions")
	}
	if o.Brief != "" {
		args = append(args, "--append-system-prompt", o.Brief)
	}
	if o.SessionID != "" {
		args = append(args, "--resume", o.SessionID)
	}
	// The default is said too: resumed without a model, Claude Code goes on with
	// the one the chat last had, even after a newer one took its place.
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	if o.Effort != "" {
		args = append(args, "--effort", o.Effort)
	}
	return args
}

func startClaudeChat(o ChatOptions, on func(ChatEvent)) (AgentChat, error) {
	c := &claudeChat{on: on, sent: map[string]bool{}}
	c.stream = &cliStream{label: "Claude", events: true, status: c.status}
	p, err := runAgent("Claude", AgentClaude, o.Dir, claudeChatArgs(o), c.line,
		func(err error) {
			claudeChats.Delete(c)
			on(ChatEvent{Kind: ChatClosed, Err: err})
		})
	if err != nil {
		return nil, err
	}
	c.p = p
	if err := c.control("worklog-start", map[string]any{"subtype": "initialize"}); err != nil {
		p.close()
		return nil, err
	}
	if o.Remote {
		_ = c.SetRemote(true)
	}
	claudeChats.Store(c, true)
	select {
	case <-p.gone: // before it was stored
		claudeChats.Delete(c)
	default:
	}
	return c, nil
}

// status says what Claude is doing. Its connections report on themselves between
// answers too, as when remote control reconnects. A chat that took that for
// work would never hear the end of it.
func (c *claudeChat) status(text string) {
	c.mu.Lock()
	busy := c.busy
	c.mu.Unlock()
	if busy {
		c.on(ChatEvent{Kind: ChatStatus, Text: text})
	}
}

func (c *claudeChat) setBusy(busy bool) {
	c.mu.Lock()
	c.busy = busy
	c.mu.Unlock()
}

func (c *claudeChat) control(id string, request map[string]any) error {
	return c.p.send(map[string]any{"type": "control_request", "request_id": id, "request": request})
}

func (c *claudeChat) Send(text string, images []string) error {
	var content []map[string]any
	for _, path := range images {
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("cannot read the image: %w", err)
		}
		content = append(content, map[string]any{"type": "image", "source": map[string]any{
			"type": "base64", "media_type": http.DetectContentType(raw), "data": base64.StdEncoding.EncodeToString(raw)}})
	}
	if text != "" {
		content = append(content, map[string]any{"type": "text", "text": text})
	}
	id := newUUID()
	c.mu.Lock()
	c.sent[id], c.busy = true, true
	c.mu.Unlock()
	err := c.p.send(map[string]any{"type": "user", "uuid": id, "message": map[string]any{"role": "user", "content": content}})
	if err != nil {
		c.mu.Lock()
		delete(c.sent, id)
		c.mu.Unlock()
	}
	return err
}

func (c *claudeChat) Stop() error {
	return c.control("worklog-stop-"+newUUID(), map[string]any{"subtype": "interrupt"})
}

func (c *claudeChat) SetRemote(on bool) error {
	id := claudeRemoteOff
	if on {
		id = claudeRemoteOn
	}
	return c.control(id, map[string]any{"subtype": "remote_control", "enabled": on})
}

func (c *claudeChat) SetModel(model string) error {
	return c.control(claudeModel, map[string]any{"subtype": "set_model", "model": model})
}

// SetEffort sets it as --effort would, for this chat alone: the user's own
// settings are left as they are.
func (c *claudeChat) SetEffort(effort string) error {
	return c.control(claudeEffort, map[string]any{"subtype": "apply_flag_settings", "settings": map[string]any{"effortLevel": effort}})
}

// Close stops an answer still being written first, so the conversation's file
// ends where the user saw it end.
func (c *claudeChat) Close() {
	_ = c.Stop()
	c.p.close()
}

func (c *claudeChat) line(line []byte) {
	var rec struct {
		claudeRecord
		SessionID string `json:"session_id"`
		RequestID string `json:"request_id"`
		State     string
		Reason    string `json:"terminal_reason"`
		IsError   bool   `json:"is_error"`
		Result    string
		Errors    []string
		Response  struct {
			Subtype   string
			RequestID string `json:"request_id"`
			Error     string
			Response  struct {
				URL string `json:"session_url"`
			}
		}
		Event struct {
			Type  string
			Delta struct{ Type, Text string }
		}
		Limit struct {
			Status   string
			ResetsAt int64
		} `json:"rate_limit_info"`
	}
	if !readLoose(line, &rec) {
		return
	}
	if rec.Type == "system" && rec.Subtype == "init" { // each answer begins with one
		c.mu.Lock()
		first := rec.SessionID != "" && c.session != rec.SessionID
		if first {
			c.session = rec.SessionID
		}
		c.busy = true
		c.mu.Unlock()
		if first {
			c.on(ChatEvent{Kind: ChatStarted, Text: rec.SessionID})
		}
	}
	switch rec.Type {
	case "system":
		if rec.Subtype == "bridge_state" && rec.State != "ready" && rec.State != "connected" {
			c.status("Remote control: " + rec.State)
		}
		c.stream.line(line)
	case "stream_event":
		if rec.Parent != "" {
			return // a sub-agent's own answer
		}
		c.stream.line(line)
		if rec.Event.Type == "content_block_delta" && rec.Event.Delta.Type == "text_delta" {
			c.on(ChatEvent{Kind: ChatDelta, Text: rec.Event.Delta.Text})
		}
	case "rate_limit_event":
		if rec.Limit.Status == "rejected" {
			c.resets = unixTime(rec.Limit.ResetsAt)
		}
	case "assistant":
		for _, m := range rec.messages() {
			if m.Limit {
				if m.Resets.IsZero() {
					m.Resets = c.resets
				}
				c.spent, c.resets = true, m.Resets
			}
			c.on(ChatEvent{Kind: ChatEntry, Message: m})
			if m.Role == RoleTool {
				c.status(strings.TrimSpace("Running " + m.Tool + " " + m.Text))
			}
		}
	case "user":
		c.mu.Lock()
		mine := c.sent[rec.UUID]
		delete(c.sent, rec.UUID)
		c.mu.Unlock()
		if mine {
			return
		}
		// Typed on another device through remote control.
		for _, m := range rec.messages() {
			m.loadPictures(false)
			c.on(ChatEvent{Kind: ChatEntry, Message: m})
		}
	case "result":
		end := ChatEvent{Kind: ChatTurnEnd, Limit: c.spent}
		if c.spent {
			end.Resets = c.resets
		}
		c.spent = false
		c.setBusy(false)
		if rec.IsError && !strings.HasPrefix(rec.Reason, "aborted") {
			end.Err = errors.New(OrDefault(strings.TrimSpace(rec.Result), OrDefault(strings.Join(rec.Errors, "; "), "Claude could not answer")))
		}
		c.on(end)
	case "control_response":
		switch rec.Response.RequestID {
		case claudeUsage:
			c.mu.Lock()
			answer := c.usage
			c.usage = nil
			c.mu.Unlock()
			if answer != nil {
				answer <- line
			}
		case claudeRemoteOn:
			if rec.Response.Subtype == "error" {
				c.on(ChatEvent{Kind: ChatRemote, Err: errors.New(OrDefault(rec.Response.Error, "remote control is not available"))})
				return
			}
			c.on(ChatEvent{Kind: ChatRemote, On: true, URL: rec.Response.Response.URL})
		case claudeRemoteOff:
			c.on(ChatEvent{Kind: ChatRemote})
		case claudeModel:
			if rec.Response.Subtype == "error" {
				c.on(ChatEvent{Kind: ChatModel, Err: errors.New(OrDefault(rec.Response.Error, "Claude refused it"))})
			}
		case claudeEffort:
			if rec.Response.Subtype == "error" {
				c.on(ChatEvent{Kind: ChatEffort, Err: errors.New(OrDefault(rec.Response.Error, "Claude refused it"))})
			}
		}
	case "control_request":
		if c.question(rec.RequestID, line) {
			return
		}
		_ = c.p.send(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "error", "request_id": rec.RequestID, "error": "EZ Worklog cannot answer this"}})
	case "control_cancel_request":
		c.on(ChatEvent{Kind: ChatDismiss, Text: rec.RequestID})
	}
}
