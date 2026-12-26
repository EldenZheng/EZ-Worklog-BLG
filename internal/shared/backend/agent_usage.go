package backend

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// ---- the plan's limits ----

// AgentLimit is one limit of the plan an agent is signed in with.
type AgentLimit struct {
	Name   string  // "5 hours", "Week"
	Used   float64 // percent
	Resets time.Time
}

// AgentPlan is what an agent's own program says of the account it runs on.
type AgentPlan struct {
	Plan   string
	Limits []AgentLimit
	// Model is the one a new chat gets, and Window how many tokens it holds.
	// Codex writes its window in each conversation.
	Model  string
	Window int
	// Models are those a chat can be switched to, as the agent lists them.
	Models []AgentModel
	// Effort is how hard a new chat thinks, as the user's settings have it.
	Effort string
}

// AgentModel is a model an agent offers.
type AgentModel struct {
	ID   string // what the agent is told
	Name string
	// Model is what an answer from it says it was written by.
	Model string
	// Default is the agent's own choice.
	Default bool
	// Old is one the agent still runs but keeps out of its own list.
	Old bool
	// Efforts are the levels of thinking it can be set to, least first.
	Efforts []string
}

// FetchAgentPlan asks an agent for its limits. It sends no message, so it uses
// nothing up. A variable so tests can stand in for it.
var FetchAgentPlan = fetchAgentPlan

// planTime is how long an agent has to say its limits.
const planTime = 25 * time.Second

func fetchAgentPlan(agent string) (AgentPlan, error) {
	switch agent {
	case AgentClaude:
		return claudePlan()
	case AgentCodex:
		return codexPlan()
	}
	return AgentPlan{}, fmt.Errorf("%s does not say its limits", agent)
}

// ErrNotRunning is what FetchAgentLimits says when it would have to start the
// agent's program, and may not.
var ErrNotRunning = errors.New("no chat has the agent running")

// FetchAgentLimits asks an agent for its plan and limits alone, to keep them up
// to date: the process of a chat when one is running, which costs next to
// nothing, else one started for it if start allows that. A variable so tests
// can stand in for it.
var FetchAgentLimits = fetchAgentLimits

func fetchAgentLimits(agent string, start bool) (AgentPlan, error) {
	switch agent {
	case AgentClaude:
		if plan, err := claudeChatLimits(); err == nil {
			return plan, nil
		}
		if !start {
			return AgentPlan{}, ErrNotRunning
		}
		return askClaude("start", claudeUsage)
	case AgentCodex:
		var plan AgentPlan
		err := withCodex(start, func(s *codexServer) (err error) {
			plan, err = s.limits()
			return err
		})
		return plan, err
	}
	return AgentPlan{}, fmt.Errorf("%s does not say its limits", agent)
}

// claudeUsage is the ID of the question for the limits.
const claudeUsage = "usage"

// claudeAsks are the app's questions about the account, by their IDs. Detached,
// the one for the limits holds up nothing sent to the chat after it.
var claudeAsks = map[string]map[string]any{
	"start":     {"subtype": "initialize"},
	claudeUsage: {"subtype": "get_usage", "skip_behaviors": true, "detached": true},
	"context":   {"subtype": "get_context_usage", "detail": "summary"},
	"settings":  {"subtype": "get_settings"},
}

func claudePlan() (AgentPlan, error) { return askClaude("start", claudeUsage, "context", "settings") }

// askClaude starts Claude Code for the second it takes to answer the asks.
func askClaude(asks ...string) (AgentPlan, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return AgentPlan{}, err
	}
	answers := make(chan []byte, 8)
	ended := make(chan error, 1)
	p, err := runAgent("Claude", AgentClaude, home, []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--settings", claudeSettings, "--strict-mcp-config", "--no-session-persistence"},
		func(line []byte) {
			if bytes.Contains(line, []byte(`"control_response"`)) {
				select {
				case answers <- line:
				default:
				}
			}
		}, func(err error) { ended <- err })
	if err != nil {
		return AgentPlan{}, err
	}
	defer p.close()
	for _, id := range asks {
		if err := p.send(map[string]any{"type": "control_request", "request_id": id, "request": claudeAsks[id]}); err != nil {
			return AgentPlan{}, err
		}
	}
	var plan AgentPlan
	limit := time.After(planTime)
	for range asks {
		select {
		case line := <-answers:
			if _, err := plan.readClaude(line); err != nil {
				return AgentPlan{}, err
			}
		case err := <-ended:
			return AgentPlan{}, err
		case <-limit:
			return AgentPlan{}, errors.New("Claude took too long to say its limits")
		}
	}
	return plan, nil
}

// readClaude takes in one of Claude Code's answers and says which it was. Only
// the limits are needed: without the window, a chat's size goes unmeasured.
func (p *AgentPlan) readClaude(line []byte) (string, error) {
	type window struct {
		Used float64 `json:"utilization"`
		At   string  `json:"resets_at"`
	}
	var rec struct {
		Response struct {
			Subtype   string
			RequestID string `json:"request_id"`
			Error     string
			Response  struct {
				Plan      string `json:"subscription_type"`
				Available bool   `json:"rate_limits_available"`
				Limits    struct {
					FiveHour *window `json:"five_hour"`
					Week     *window `json:"seven_day"`
					Opus     *window `json:"seven_day_opus"`
					Sonnet   *window `json:"seven_day_sonnet"`
				} `json:"rate_limits"`
				Model  string
				Window int `json:"maxTokens"`
				Models []struct {
					Value       string
					DisplayName string
					Resolved    string   `json:"resolvedModel"`
					Overflow    bool     // an older one, kept out of Claude Code's own list
					Efforts     []string `json:"supportedEffortLevels"`
				}
				Applied struct{ Effort string } // what the settings come to
			}
		}
	}
	if !readLoose(line, &rec) {
		return "", errors.New("Claude gave limits the app cannot read")
	}
	id, answer := rec.Response.RequestID, rec.Response.Response
	switch id {
	case "start":
		for _, m := range answer.Models {
			if m.Value == "" {
				continue
			}
			model := AgentModel{ID: m.Value, Name: OrDefault(m.DisplayName, m.Value), Model: m.Resolved, Default: m.Value == claudeDefaultModel, Old: m.Overflow, Efforts: m.Efforts}
			if model.Default && m.Resolved != "" {
				model.Name = "Default (" + ModelName(m.Resolved) + ")"
			}
			p.Models = append(p.Models, model)
		}
	case "context":
		p.Model, p.Window = answer.Model, answer.Window
	case "settings":
		p.Effort = answer.Applied.Effort
	case claudeUsage:
		if rec.Response.Subtype == "error" {
			return id, errors.New(OrDefault(rec.Response.Error, "Claude did not say its limits"))
		}
		p.Plan = planName(answer.Plan)
		for _, l := range []struct {
			name string
			w    *window
		}{{"5 hours", answer.Limits.FiveHour}, {"Week", answer.Limits.Week}, {"Week, Opus", answer.Limits.Opus}, {"Week, Sonnet", answer.Limits.Sonnet}} {
			if l.w != nil {
				at, _ := time.Parse(time.RFC3339, l.w.At)
				p.Limits = append(p.Limits, AgentLimit{Name: l.name, Used: l.w.Used, Resets: at})
			}
		}
	}
	return id, nil
}

// withCodex gives use the Codex process the chats share or, when no chat has
// started it and start allows it, one of its own.
func withCodex(start bool, use func(*codexServer) error) error {
	codexShared.Lock()
	s := codexShared.server
	codexShared.Unlock()
	if s == nil || s.over() {
		if !start {
			return ErrNotRunning
		}
		own, err := newCodexServer()
		if err != nil {
			return err
		}
		defer own.p.close()
		s = own
	}
	return use(s)
}

func codexPlan() (AgentPlan, error) {
	var plan AgentPlan
	err := withCodex(true, func(s *codexServer) (err error) {
		if plan, err = s.limits(); err != nil {
			return err
		}
		var models codexModels
		if s.call("model/list", map[string]any{}, &models) == nil { // an older Codex has no list
			plan.Models = models.list()
		}
		// isDefault in model/list is the recommendation. The user's own
		// settings can name a different model and reasoning effort.
		var settings struct {
			Config struct {
				Model  string
				Effort string `json:"model_reasoning_effort"`
			}
		}
		if s.call("config/read", map[string]any{"includeLayers": false, "excludeOrigins": true}, &settings) == nil {
			plan.Model, plan.Effort = settings.Config.Model, settings.Config.Effort
		}
		return nil
	})
	return plan, err
}

func (s *codexServer) limits() (AgentPlan, error) {
	var out codexLimits
	if err := s.call("account/rateLimits/read", map[string]any{}, &out); err != nil {
		return AgentPlan{}, err
	}
	return out.plan(), nil
}

type codexModels struct {
	Data []struct {
		ID, Model, DisplayName string
		IsDefault, Hidden      bool
		Efforts                []struct{ ReasoningEffort string } `json:"supportedReasoningEfforts"`
	}
}

func (l codexModels) list() []AgentModel {
	var out []AgentModel
	for _, m := range l.Data {
		if id := OrDefault(m.Model, m.ID); id != "" && !m.Hidden {
			model := AgentModel{ID: id, Name: OrDefault(m.DisplayName, id), Model: id, Default: m.IsDefault}
			for _, e := range m.Efforts {
				if e.ReasoningEffort != "" {
					model.Efforts = append(model.Efforts, e.ReasoningEffort)
				}
			}
			out = append(out, model)
		}
	}
	return out
}

type codexLimits struct {
	RateLimits struct {
		Primary, Secondary *struct {
			UsedPercent        float64
			WindowDurationMins int
			ResetsAt           int64
		}
		PlanType string
	}
}

func (l codexLimits) plan() AgentPlan {
	plan := AgentPlan{Plan: planName(l.RateLimits.PlanType)}
	for _, w := range []*struct {
		UsedPercent        float64
		WindowDurationMins int
		ResetsAt           int64
	}{l.RateLimits.Primary, l.RateLimits.Secondary} {
		if w == nil {
			continue
		}
		plan.Limits = append(plan.Limits, AgentLimit{Name: windowName(w.WindowDurationMins), Used: w.UsedPercent, Resets: unixTime(w.ResetsAt)})
	}
	return plan
}

// windowName is how long a limit runs, in the largest unit that fits it.
func windowName(minutes int) string {
	switch {
	case minutes <= 0:
		return "Limit"
	case minutes == 7*24*60:
		return "Week"
	case minutes%(24*60) == 0:
		days := minutes / (24 * 60)
		return fmt.Sprintf("%d day%s", days, pluralS(days))
	case minutes%60 == 0:
		return fmt.Sprintf("%d hour%s", minutes/60, pluralS(minutes/60))
	}
	return fmt.Sprintf("%d min", minutes)
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func planName(plan string) string {
	if plan == "" {
		return ""
	}
	return strings.ToUpper(plan[:1]) + strings.ReplaceAll(plan[1:], "_", " ")
}

// ---- one conversation ----

// ChatUsage is what a conversation's file says of the work in it.
type ChatUsage struct {
	Model string
	// Effort is how hard it was last set to think; "" when the file does not
	// say, as those of older versions of Claude Code do not.
	Effort string
	// Context is how many tokens the agent read for its last answer, and
	// Window how many it can hold; 0 when the file does not say.
	Context, Window int
	// Messages is how many the user sent.
	Messages int
	// Files are those the agent wrote to, in the order it first did.
	Files []string
	// Days is the time worked in it by date. A pause longer than ChatPause
	// counts for nothing.
	Days map[string]time.Duration
}

// ChatPause is the longest silence in a chat still counted as work on it.
const ChatPause = 15 * time.Minute

// Active is the time worked in the chat on every day together.
func (u ChatUsage) Active() time.Duration {
	var all time.Duration
	for _, d := range u.Days {
		all += d
	}
	return all
}

// chatScan is how far a conversation's file has been read, and what it said.
// The files only grow, so each part is read once.
type chatScan struct {
	mu   sync.Mutex
	upTo int64
	last time.Time
	u    ChatUsage
}

var chatScans sync.Map // path to *chatScan

// ReadChatUsage reads what s's file says of the work in it.
func ReadChatUsage(s AgentSession) (ChatUsage, error) {
	found, _ := chatScans.LoadOrStore(s.Path, &chatScan{})
	scan := found.(*chatScan)
	scan.mu.Lock()
	defer scan.mu.Unlock()
	f, err := os.Open(s.Path)
	if err != nil {
		return ChatUsage{}, fmt.Errorf("cannot read this conversation: %w", err)
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return ChatUsage{}, err
	} else if info.Size() < scan.upTo {
		scan.upTo, scan.last, scan.u = 0, time.Time{}, ChatUsage{} // written anew
	}
	if _, err := f.Seek(scan.upTo, io.SeekStart); err != nil {
		return ChatUsage{}, err
	}
	in := bufio.NewReaderSize(f, 256<<10)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			break // the end, or a line still being written
		}
		scan.upTo += int64(len(line))
		if s.Agent == AgentCodex {
			scan.codex(line)
		} else {
			scan.claude(line)
		}
	}
	u := scan.u
	u.Files = slices.Clone(u.Files)
	u.Days = map[string]time.Duration{}
	for day, d := range scan.u.Days {
		u.Days[day] = d
	}
	return u, nil
}

// at counts the time since the line before, unless it was a pause.
func (c *chatScan) at(stamp string) {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return
	}
	if gap := t.Sub(c.last); !c.last.IsZero() && gap > 0 && gap <= ChatPause {
		if c.u.Days == nil {
			c.u.Days = map[string]time.Duration{}
		}
		c.u.Days[t.Local().Format("2006-01-02")] += gap
	}
	if t.After(c.last) {
		c.last = t
	}
}

func (c *chatScan) wrote(path string) {
	if path != "" && !slices.Contains(c.u.Files, path) {
		c.u.Files = append(c.u.Files, path)
	}
}

func (c *chatScan) claude(line []byte) {
	if !bytes.Contains(line, []byte(`"message"`)) {
		return // Claude Code's own notes, some written while nobody is there
	}
	var rec struct {
		claudeRecord
		Timestamp string
	}
	if !readLoose(line, &rec) || (rec.Type != "user" && rec.Type != "assistant") {
		return
	}
	c.at(rec.Timestamp)
	if rec.Sidechain || rec.Parent != "" {
		return
	}
	for _, m := range rec.messages() {
		if m.Role == RoleUser {
			c.u.Messages++
		}
	}
	if rec.Type != "assistant" {
		return
	}
	var answer struct {
		Effort  string
		Message struct {
			Model string
			Usage struct {
				In      int `json:"input_tokens"`
				Written int `json:"cache_creation_input_tokens"`
				Read    int `json:"cache_read_input_tokens"`
				Out     int `json:"output_tokens"`
			}
			Content []struct {
				Type, Name string
				Input      struct {
					File     string `json:"file_path"`
					Notebook string `json:"notebook_path"`
				}
			}
		}
	}
	if !readLoose(line, &answer) || strings.HasPrefix(answer.Message.Model, "<") {
		return
	}
	m := answer.Message
	c.u.Model, c.u.Effort = OrDefault(m.Model, c.u.Model), OrDefault(answer.Effort, c.u.Effort)
	if size := m.Usage.In + m.Usage.Written + m.Usage.Read + m.Usage.Out; size > 0 {
		c.u.Context = size
	}
	for _, b := range m.Content {
		switch b.Name {
		case "Edit", "MultiEdit", "Write", "NotebookEdit":
			c.wrote(OrDefault(b.Input.File, b.Input.Notebook))
		}
	}
}

func (c *chatScan) codex(line []byte) {
	head := line[:min(len(line), 400)]
	event, turn := bytes.Contains(head, []byte(`"event_msg"`)), bytes.Contains(head, []byte(`"turn_context"`))
	if !event && !turn {
		// The model's own records: only when they were written counts.
		if _, rest, ok := bytes.Cut(head, []byte(`"timestamp":"`)); ok {
			if stamp, _, ok := bytes.Cut(rest, []byte(`"`)); ok {
				c.at(string(stamp))
			}
		}
		return
	}
	var rec struct {
		Timestamp, Type string
		Payload         struct {
			Type, Model, Effort string
			Item                codexItem
			Info                struct {
				Last struct {
					Total int `json:"total_tokens"`
				} `json:"last_token_usage"`
				Window int `json:"model_context_window"`
			}
		}
	}
	if !readLoose(line, &rec) {
		return
	}
	c.at(rec.Timestamp)
	p := rec.Payload
	switch {
	case rec.Type == "turn_context":
		// An effort missing on a new model must not come from an older one.
		if p.Model != "" {
			c.u.Model, c.u.Effort = p.Model, p.Effort
		} else if p.Effort != "" {
			c.u.Effort = p.Effort
		}
	case p.Type == "token_count":
		if p.Info.Last.Total > 0 {
			c.u.Context = p.Info.Last.Total
		}
		if p.Info.Window > 0 {
			c.u.Window = p.Info.Window
		}
	case p.Type == "item_completed":
		if m, ok := p.Item.message(); ok && m.Role == RoleUser {
			c.u.Messages++
		}
		if strings.EqualFold(p.Item.Type, "fileChange") {
			var byPath map[string]json.RawMessage
			if json.Unmarshal(p.Item.Changes, &byPath) == nil {
				var paths []string
				for path := range byPath {
					paths = append(paths, path)
				}
				slices.Sort(paths)
				for _, path := range paths {
					c.wrote(path)
				}
			}
		}
	}
}

// IssueMinutes is the time logged in rows on the issue or pull request ref
// (owner/repo#123).
func IssueMinutes(rows []Row, ref string) int {
	total := 0
	for _, r := range rows {
		if ref != "" && (strings.EqualFold(r["issue"], ref) || strings.EqualFold(IssueURLRef(r["issue_url"]), ref)) {
			total += r.Minutes()
		}
	}
	return total
}
