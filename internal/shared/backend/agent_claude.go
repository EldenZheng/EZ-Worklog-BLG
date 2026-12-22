package backend

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
)

// claudeChat is a Claude Code process taking messages as JSON lines and
// printing its events the same way.
type claudeChat struct {
	p  *agentProcess
	on func(ChatEvent)
	// stream words Claude Code's own events ("Opus 5.5 is thinking").
	stream *cliStream

	mu      sync.Mutex
	sent    map[string]bool // messages sent from here, by ID
	session string
}

const (
	claudeRemoteOn  = "worklog-remote-on"
	claudeRemoteOff = "worklog-remote-off"
	claudeModel     = "worklog-model"
	// claudeDefaultModel is what Claude Code calls its own choice of model.
	claudeDefaultModel = "default"
)

func claudeChatArgs(o ChatOptions) []string {
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json",
		"--verbose", "--include-partial-messages", "--replay-user-messages"}
	if o.Limited {
		// Nobody answers a permission prompt here, so what would ask is refused.
		args = append(args, "--permission-mode", "acceptEdits", "--permission-prompts", "none")
	} else {
		args = append(args, "--dangerously-skip-permissions")
	}
	if o.Brief != "" {
		args = append(args, "--append-system-prompt", o.Brief)
	}
	if o.SessionID != "" {
		args = append(args, "--resume", o.SessionID)
	}
	if o.Model != "" && o.Model != claudeDefaultModel {
		args = append(args, "--model", o.Model)
	}
	return args
}

func startClaudeChat(o ChatOptions, on func(ChatEvent)) (AgentChat, error) {
	c := &claudeChat{on: on, sent: map[string]bool{}}
	c.stream = &cliStream{label: "Claude", events: true, status: func(s string) { on(ChatEvent{Kind: ChatStatus, Text: s}) }}
	p, err := runAgent("Claude", AgentClaude, o.Dir, claudeChatArgs(o), c.line,
		func(err error) { on(ChatEvent{Kind: ChatClosed, Err: err}) })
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
	return c, nil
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
	c.sent[id] = true
	c.mu.Unlock()
	return c.p.send(map[string]any{"type": "user", "uuid": id, "message": map[string]any{"role": "user", "content": content}})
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
	}
	if !readLoose(line, &rec) {
		return
	}
	if rec.Type == "system" && rec.Subtype == "init" && rec.SessionID != "" {
		c.mu.Lock()
		first := c.session != rec.SessionID
		c.session = rec.SessionID
		c.mu.Unlock()
		if first {
			c.on(ChatEvent{Kind: ChatStarted, Text: rec.SessionID})
		}
	}
	switch rec.Type {
	case "system":
		if rec.Subtype == "bridge_state" && rec.State != "ready" && rec.State != "connected" {
			c.on(ChatEvent{Kind: ChatStatus, Text: "Remote control: " + rec.State})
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
	case "assistant":
		for _, m := range rec.messages() {
			c.on(ChatEvent{Kind: ChatEntry, Message: m})
			if m.Role == RoleTool {
				c.on(ChatEvent{Kind: ChatStatus, Text: strings.TrimSpace("Running " + m.Tool + " " + m.Text)})
			}
		}
	case "user":
		c.mu.Lock()
		mine := c.sent[rec.UUID]
		c.mu.Unlock()
		if mine {
			return
		}
		// Typed on another device through remote control.
		for _, m := range rec.messages() {
			c.on(ChatEvent{Kind: ChatEntry, Message: m})
		}
	case "result":
		end := ChatEvent{Kind: ChatTurnEnd}
		if rec.IsError && !strings.HasPrefix(rec.Reason, "aborted") {
			end.Err = errors.New(OrDefault(strings.TrimSpace(rec.Result), OrDefault(strings.Join(rec.Errors, "; "), "Claude could not answer")))
		}
		c.on(end)
	case "control_response":
		switch rec.Response.RequestID {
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
		}
	case "control_request":
		// Claude Code asking the app something it has no way to answer. Left
		// unanswered it would wait for ever.
		_ = c.p.send(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "error", "request_id": rec.RequestID, "error": "EZ Worklog cannot answer this"}})
	}
}
