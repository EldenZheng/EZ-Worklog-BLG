package backend

import (
	"encoding/json"
	"errors"
	"strings"
)

// ChatPrompt belongs to one live request. Reply sends a result to that request
// (nil skips it). A nil Reply means Codex asked in an ordinary async message.
type ChatPrompt struct {
	ID        string
	Questions []ChatQuestion
	Reply     func([][]string) error
	Blocking  bool // the agent has paused for this answer
}

type ChatQuestion struct {
	ID, Header, Question           string
	MultiSelect, IsOther, IsSecret bool
	Options                        []ChatChoice
}

type ChatChoice struct{ Label, Description string }

// Validate the entire set before offering a form. A partial answer or a
// duplicate key could otherwise send one question's answer for another.
func validQuestions(questions []ChatQuestion) bool {
	if len(questions) == 0 {
		return false
	}
	seen := make(map[string]bool)
	for _, q := range questions {
		if strings.TrimSpace(q.Question) == "" || q.ID == "" || seen[q.ID] {
			return false
		}
		seen[q.ID] = true
		for _, choice := range q.Options {
			if strings.TrimSpace(choice.Label) == "" {
				return false
			}
		}
	}
	return true
}

func (c *claudeChat) question(id string, line []byte) bool {
	var rec struct {
		Request struct {
			Subtype string
			Tool    string `json:"tool_name"`
			Input   map[string]json.RawMessage
		}
	}
	if id == "" || json.Unmarshal(line, &rec) != nil || rec.Request.Subtype != "can_use_tool" || rec.Request.Tool != "AskUserQuestion" {
		return false
	}
	input := rec.Request.Input
	var qs []ChatQuestion
	if json.Unmarshal(input["questions"], &qs) != nil {
		return false
	}
	for i := range qs {
		qs[i].ID, qs[i].IsOther = qs[i].Question, true
	}
	if !validQuestions(qs) {
		return false
	}
	p := &ChatPrompt{ID: id, Questions: qs, Blocking: true}
	p.Reply = func(answers [][]string) error {
		result := map[string]any{"behavior": "deny", "message": "The user skipped these questions."}
		if answers != nil {
			if len(answers) != len(qs) {
				return errors.New("answer every question first")
			}
			byText := make(map[string]string)
			for i, q := range qs {
				byText[q.Question] = strings.Join(answers[i], ", ")
			}
			input["answers"], _ = json.Marshal(byText)
			result = map[string]any{"behavior": "allow", "updatedInput": input}
		}
		return c.p.send(map[string]any{"type": "control_response", "response": map[string]any{
			"request_id": id, "subtype": "success", "response": result}})
	}
	c.on(ChatEvent{Kind: ChatAsk, Prompt: p})
	return true
}

func (s *codexServer) question(id, params json.RawMessage) bool {
	var req struct {
		ThreadID, TurnID string
		Questions        []ChatQuestion
		IsBlocking       *bool
	}
	if json.Unmarshal(params, &req) != nil || !validQuestions(req.Questions) {
		return false
	}
	s.mu.Lock()
	c := s.chats[req.ThreadID]
	s.mu.Unlock()
	if c == nil {
		return false
	}
	c.mu.Lock()
	stale := req.TurnID != "" && (req.TurnID == c.over || c.turn != "" && req.TurnID != c.turn)
	c.mu.Unlock()
	if stale {
		return false
	}
	p := &ChatPrompt{ID: string(id), Questions: req.Questions, Blocking: req.IsBlocking == nil || *req.IsBlocking}
	p.Reply = func(answers [][]string) error {
		byID := make(map[string]any)
		if answers != nil {
			if len(answers) != len(req.Questions) {
				return errors.New("answer every question first")
			}
			for i, q := range req.Questions {
				byID[q.ID] = map[string]any{"answers": answers[i]}
			}
		}
		// JSON-RPC request IDs may be strings or numbers. Echo the original.
		return s.p.send(map[string]any{"id": id, "result": map[string]any{"answers": byID}})
	}
	c.on(ChatEvent{Kind: ChatAsk, Prompt: p})
	return true
}

// Newer Codex versions can also put questions on an agent message while
// continuing the turn. These take a normal user message, not an RPC result.
func (c *codexChat) asyncQuestions(item codexItem) bool {
	p := &ChatPrompt{ID: "message/" + item.ID}
	for _, q := range item.Questions {
		question := ChatQuestion{ID: q.Title, Question: q.Title, IsOther: true}
		for _, label := range q.Options {
			question.Options = append(question.Options, ChatChoice{Label: label})
		}
		p.Questions = append(p.Questions, question)
	}
	if validQuestions(p.Questions) {
		c.on(ChatEvent{Kind: ChatAsk, Prompt: p})
		return true
	}
	return false
}
