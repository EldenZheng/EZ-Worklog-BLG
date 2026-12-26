package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// codexServer is the one Codex process behind every Codex chat, spoken to in
// JSON-RPC lines. Remote control belongs to it, not to a chat: while it is on,
// a paired phone reaches this computer's Codex for as long as the app has the
// process open. Nothing is saved, so it ends with the app.
type codexServer struct {
	p *agentProcess

	mu      sync.Mutex
	next    int
	calls   map[int]chan codexReply
	chats   map[string]*codexChat // by thread
	remote  bool                  // connected
	wanted  bool                  // remote control asked for
	stopped bool
}

type codexReply struct {
	result json.RawMessage
	err    error
}

var codexShared struct {
	sync.Mutex
	server *codexServer
}

// codexCallTime is how long Codex has to answer a request. Starting a
// conversation waits for the MCP servers it needs.
const codexCallTime = 90 * time.Second

func runningCodex() (*codexServer, error) {
	codexShared.Lock()
	defer codexShared.Unlock()
	if s := codexShared.server; s != nil && !s.over() {
		return s, nil
	}
	s, err := newCodexServer()
	if err == nil {
		codexShared.server = s
	}
	return s, err
}

// over says the process has ended.
func (s *codexServer) over() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

func newCodexServer() (*codexServer, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	s := &codexServer{calls: map[int]chan codexReply{}, chats: map[string]*codexChat{}}
	if s.p, err = runAgent("Codex", AgentCodex, home, []string{"app-server"}, s.line, s.ended); err != nil {
		return nil, err
	}
	err = s.call("initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "ez_worklog", "title": "EZ Worklog", "version": Version},
		"capabilities": map[string]any{"experimentalApi": true},
	}, nil)
	if err == nil {
		err = s.p.send(map[string]any{"method": "initialized"})
	}
	if err != nil {
		s.p.close()
		return nil, fmt.Errorf("cannot start Codex: %w", err)
	}
	return s, nil
}

func (s *codexServer) ended(err error) {
	s.mu.Lock()
	s.stopped = true
	chats, calls := s.chats, s.calls
	s.chats, s.calls = map[string]*codexChat{}, map[int]chan codexReply{}
	s.mu.Unlock()
	reason := err
	if reason == nil {
		reason = errors.New("Codex was closed")
	}
	for _, c := range calls {
		c <- codexReply{err: reason}
	}
	for _, c := range chats {
		c.on(ChatEvent{Kind: ChatClosed, Err: err})
	}
}

// call asks Codex for something and waits for the answer, read into out.
func (s *codexServer) call(method string, params, out any) error {
	reply := make(chan codexReply, 1)
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return errors.New("Codex has closed")
	}
	s.next++
	id := s.next
	s.calls[id] = reply
	s.mu.Unlock()
	if err := s.p.send(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		s.mu.Lock()
		delete(s.calls, id)
		s.mu.Unlock()
		return err
	}
	select {
	case r := <-reply:
		if r.err != nil || out == nil {
			return r.err
		}
		if !readLoose(r.result, out) {
			return fmt.Errorf("Codex gave an answer to %s the app cannot read", method)
		}
		return nil
	case <-time.After(codexCallTime):
		s.mu.Lock()
		delete(s.calls, id)
		s.mu.Unlock()
		return errors.New("Codex took too long to answer")
	}
}

func (s *codexServer) line(line []byte) {
	var rec struct {
		ID     json.RawMessage
		Method string
		Result json.RawMessage
		Error  *struct{ Message string }
		Params json.RawMessage
	}
	if !readLoose(line, &rec) {
		return
	}
	hasID := len(rec.ID) > 0 && string(rec.ID) != "null"
	switch {
	case hasID && rec.Method != "":
		if rec.Method == "item/tool/requestUserInput" && s.question(rec.ID, rec.Params) {
			return
		}
		// Codex asking the app something it has no way to answer. Left
		// unanswered it would wait for ever.
		_ = s.p.send(map[string]any{"id": rec.ID, "error": map[string]any{"code": -32601, "message": "EZ Worklog cannot answer this"}})
	case hasID:
		var id int
		if json.Unmarshal(rec.ID, &id) != nil {
			return
		}
		s.mu.Lock()
		reply := s.calls[id]
		delete(s.calls, id)
		s.mu.Unlock()
		if reply == nil {
			return
		}
		if rec.Error != nil {
			reply <- codexReply{err: errors.New(OrDefault(rec.Error.Message, "Codex refused the request"))}
			return
		}
		reply <- codexReply{result: rec.Result}
	case rec.Method == "remoteControl/status/changed":
		var p struct{ Status string }
		if readLoose(rec.Params, &p) {
			s.remoteChanged(p.Status)
		}
	default:
		var p struct{ ThreadID string }
		if !readLoose(rec.Params, &p) || p.ThreadID == "" {
			return
		}
		s.mu.Lock()
		chat := s.chats[p.ThreadID]
		s.mu.Unlock()
		if chat != nil {
			chat.event(rec.Method, rec.Params)
		}
	}
}

func (s *codexServer) remoteChanged(status string) {
	s.mu.Lock()
	s.remote = status == "connected"
	var err error
	if status == "errored" && s.wanted {
		err = errors.New("Codex could not connect remote control")
	}
	e := ChatEvent{Kind: ChatRemote, On: s.remote, Err: err}
	chats := make([]*codexChat, 0, len(s.chats))
	for _, c := range s.chats {
		chats = append(chats, c)
	}
	s.mu.Unlock()
	if status == "connecting" {
		return
	}
	for _, c := range chats {
		c.on(e)
	}
}

// setRemote turns remote control on or off for this process only: ephemeral
// leaves Codex's own setting for the computer as it is.
func (s *codexServer) setRemote(on bool) error {
	s.mu.Lock()
	same := s.wanted == on
	s.wanted = on
	s.mu.Unlock()
	if same {
		return nil
	}
	method := "remoteControl/disable"
	if on {
		method = "remoteControl/enable"
	}
	err := s.call(method, map[string]any{"ephemeral": true}, nil)
	if err != nil {
		s.mu.Lock()
		s.wanted = !on
		s.mu.Unlock()
	}
	return err
}

// CodexPairingCode is a short-lived code that pairs a phone with this
// computer's Codex, and when it runs out.
func CodexPairingCode() (code string, until time.Time, err error) {
	s, err := runningCodex()
	if err != nil {
		return "", time.Time{}, err
	}
	if err := s.setRemote(true); err != nil {
		return "", time.Time{}, err
	}
	var out struct {
		Manual    string `json:"manualPairingCode"`
		ExpiresAt int64  `json:"expiresAt"`
	}
	if err := s.call("remoteControl/pairing/start", map[string]any{"manualCode": true}, &out); err != nil {
		return "", time.Time{}, err
	}
	if out.Manual == "" {
		return "", time.Time{}, errors.New("Codex gave no pairing code")
	}
	return out.Manual, time.Unix(out.ExpiresAt, 0), nil
}

// ---- one conversation ----

type codexChat struct {
	s      *codexServer
	on     func(ChatEvent)
	thread string

	mu     sync.Mutex
	turn   string          // the turn running now
	over   string          // the one that ended last
	model  string          // the one picked here; blank leaves it to Codex
	effort string          // as model
	sent   map[string]bool // local messages still waiting for their echo
}

func startCodexChat(o ChatOptions, on func(ChatEvent)) (AgentChat, error) {
	s, err := runningCodex()
	if err != nil {
		return nil, err
	}
	sandbox := "danger-full-access"
	if o.Limited {
		sandbox = "workspace-write"
	}
	params := map[string]any{"cwd": o.Dir, "approvalPolicy": "never", "sandbox": sandbox}
	// Open on the same model and effort as the first turn. Otherwise a
	// resumed thread reports the server defaults before the message arrives.
	if o.Model != "" {
		params["model"] = o.Model
	}
	config := map[string]any{"features.default_mode_request_user_input": true}
	if o.Effort != "" {
		config["model_reasoning_effort"] = o.Effort
	}
	params["config"] = config
	temp := codexTempFolder(o.SessionID)
	if temp == "" {
		temp, _ = newCodexTempFolder() // without one it puts them where it likes
	}
	if text := codexInstructions(o.Brief, temp); text != "" {
		params["developerInstructions"] = text
	}
	method := "thread/start"
	if o.SessionID != "" {
		method = "thread/resume"
		params["threadId"], params["excludeTurns"] = o.SessionID, true
	}
	var out struct {
		Thread struct{ ID string }
		Effort string `json:"reasoningEffort"`
	}
	if err := s.call(method, params, &out); err != nil {
		return nil, fmt.Errorf("Codex could not open the chat: %w", err)
	}
	c := &codexChat{s: s, on: on, thread: OrDefault(out.Thread.ID, o.SessionID), model: o.Model, effort: o.Effort, sent: map[string]bool{}}
	if temp != "" {
		_ = os.WriteFile(filepath.Join(temp, chatMark), []byte(c.thread), 0o600)
	}
	s.mu.Lock()
	s.chats[c.thread] = c
	remote := s.remote
	s.mu.Unlock()
	on(ChatEvent{Kind: ChatStarted, Text: c.thread})
	if effort := OrDefault(o.Effort, out.Effort); effort != "" {
		on(ChatEvent{Kind: ChatEffort, Text: effort})
	}
	if remote {
		on(ChatEvent{Kind: ChatRemote, On: true})
	}
	go func() {
		if err := s.setRemote(o.Remote); err != nil {
			on(ChatEvent{Kind: ChatRemote, Err: err})
		}
	}()
	return c, nil
}

func (c *codexChat) Send(text string, images []string) error {
	var input []map[string]any
	if text != "" {
		input = append(input, map[string]any{"type": "text", "text": text})
	}
	for _, path := range images {
		input = append(input, map[string]any{"type": "localImage", "path": path})
	}
	id := newUUID()
	c.mu.Lock()
	c.sent[id] = true
	params := map[string]any{"threadId": c.thread, "clientUserMessageId": id, "input": input}
	if c.model != "" {
		params["model"] = c.model
	}
	if c.effort != "" {
		params["effort"] = c.effort
	}
	c.mu.Unlock()
	var out struct{ Turn struct{ ID string } }
	if err := c.s.call("turn/start", params, &out); err != nil {
		c.mu.Lock()
		delete(c.sent, id)
		c.mu.Unlock()
		return fmt.Errorf("Codex did not take the message: %w", err)
	}
	return nil
}

func (c *codexChat) Stop() error {
	c.mu.Lock()
	turn := c.turn
	c.mu.Unlock()
	if turn == "" {
		return nil
	}
	return c.s.call("turn/interrupt", map[string]any{"threadId": c.thread, "turnId": turn}, nil)
}

// SetModel goes with the next message: Codex takes it there, for that one and
// those after it.
func (c *codexChat) SetModel(model string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.model = model
	return nil
}

// SetEffort goes with the next message, as SetModel does.
func (c *codexChat) SetEffort(effort string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.effort = effort
	return nil
}

func (c *codexChat) SetRemote(on bool) error { return c.s.setRemote(on) }

// Close stops this conversation. The Codex process stays for the others.
func (c *codexChat) Close() {
	c.s.mu.Lock()
	_, open := c.s.chats[c.thread]
	delete(c.s.chats, c.thread)
	c.s.mu.Unlock()
	if !open {
		return
	}
	go func() {
		_ = c.Stop()
		_ = c.s.call("thread/unsubscribe", map[string]any{"threadId": c.thread}, nil)
	}()
	c.on(ChatEvent{Kind: ChatClosed})
}

func (c *codexChat) event(method string, raw json.RawMessage) {
	var p struct {
		RequestID json.RawMessage
		Delta     string
		Item      codexItem
		Turn      struct {
			ID, Status string
			Error      *struct {
				Message string
				Info    json.RawMessage `json:"codexErrorInfo"`
			}
		}
		TurnID string
		Error  struct{ Message string }
		Retry  bool `json:"willRetry"`
	}
	if !readLoose(raw, &p) {
		return
	}
	c.mu.Lock()
	over := p.TurnID != "" && p.TurnID == c.over
	c.mu.Unlock()
	if over && method != "item/completed" {
		return // a command left running reports on itself after its turn's end
	}
	switch method {
	case "serverRequest/resolved":
		c.on(ChatEvent{Kind: ChatDismiss, Text: string(p.RequestID)})
	case "turn/started":
		c.mu.Lock()
		c.turn = p.Turn.ID
		c.mu.Unlock()
		c.on(ChatEvent{Kind: ChatStatus, Text: "Codex is thinking"})
	case "item/agentMessage/delta":
		c.on(ChatEvent{Kind: ChatDelta, Text: p.Delta})
	case "item/started":
		if strings.EqualFold(p.Item.Type, "reasoning") {
			c.on(ChatEvent{Kind: ChatStatus, Text: "Codex is thinking"})
		} else if m, ok := p.Item.message(); ok && m.Role == RoleTool {
			c.on(ChatEvent{Kind: ChatStatus, Text: strings.TrimSpace("Running " + m.Tool + " " + m.Text)})
		} else if strings.EqualFold(p.Item.Type, "agentMessage") {
			c.on(ChatEvent{Kind: ChatStatus, Text: "Codex is writing"})
		}
	case "item/completed":
		if !over && strings.EqualFold(p.Item.Type, "agentMessage") && len(p.Item.Questions) > 0 && c.asyncQuestions(p.Item) {
			return // the text repeats the entire form, including each option
		}
		if p.Item.ClientID != "" && strings.EqualFold(p.Item.Type, "userMessage") {
			c.mu.Lock()
			mine := c.sent[p.Item.ClientID]
			delete(c.sent, p.Item.ClientID)
			c.mu.Unlock()
			if mine {
				return
			}
		}
		if m, ok := p.Item.message(); ok {
			m.loadPictures(false)
			c.on(ChatEvent{Kind: ChatEntry, Message: m})
		}
	case "error":
		if p.Retry {
			c.on(ChatEvent{Kind: ChatStatus, Text: "Codex is retrying: " + toolLine(p.Error.Message)})
		}
	case "turn/completed":
		c.mu.Lock()
		c.turn, c.over = "", p.Turn.ID
		c.mu.Unlock()
		end := ChatEvent{Kind: ChatTurnEnd}
		if p.Turn.Status == "failed" {
			end.Err = errors.New("Codex could not answer")
			if e := p.Turn.Error; e != nil && e.Message != "" {
				end.Err, end.Limit = errors.New(e.Message), codexUsedUp(e.Info)
			}
		}
		if p.Turn.Status == "interrupted" {
			c.on(ChatEvent{Kind: ChatEntry, Message: ChatMessage{Role: RoleNote, Text: "Stopped."}})
		}
		c.on(end)
	}
}
