package backend

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Who a chat message is from.
const (
	RoleUser  = "user"
	RoleAgent = "agent"
	RoleTool  = "tool" // something the agent ran or changed
	RoleNote  = "note" // the app or the agent saying what happened
)

// ChatMessage is one entry in a chat, whichever agent it is with.
type ChatMessage struct {
	Role string
	Text string
	// Tool names what a RoleTool entry ran; Text is what it ran it on.
	Tool string
	// Images is how many images came with a user's message. Pictures holds
	// those of a saved message that can still be shown.
	Images   int
	Pictures []ChatPicture
	attached []attachment
	// Paths are the files and folders an answer names that are there, to be
	// kept as file buttons (see PathsNamed).
	Paths []string
	// Limit says the agent stopped here because its plan's usage ran out, and
	// Resets when that limit starts over, zero when it does not say.
	Limit  bool
	Resets time.Time
	// Earlier is the chat with another agent that a user's message took along
	// (see EarlierChat).
	Earlier string
}

// attachment is where a saved message keeps an image: in itself, as Claude
// Code does, or as the file it was read from, as Codex does.
type attachment struct{ data, path string }

// ---- Claude Code ----

type claudeRecord struct {
	Type      string
	Subtype   string
	UUID      string
	Cwd       string
	IsMeta    bool
	Sidechain bool                     `json:"isSidechain"`
	Compact   bool                     `json:"isCompactSummary"`
	Parent    string                   `json:"parent_tool_use_id"` // set on a sub-agent's own messages
	Error     any                      // why there is no answer: "rate_limit" once the plan's usage ran out
	Quota     struct{ ResetsAt int64 } `json:"quotaLimits"` // of the limit that ran out
	Message   struct {
		Model   string
		Content json.RawMessage
	}
}

type claudeBlock struct {
	Type  string
	Text  string
	Name  string
	Input json.RawMessage
	// Source is an image's own data.
	Source struct{ Type, Data string }
}

// injectedText matches what Claude Code itself puts in a user's message.
var injectedText = regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>`)
var pastedTags = regexp.MustCompile(`</?pasted_content[^>]*>`)

// userText is a user's message without what the agent's own program added. ""
// when nothing of the user's is left, as for a command's output.
func userText(text string) string {
	text = pastedTags.ReplaceAllString(injectedText.ReplaceAllString(text, ""), "")
	text = strings.TrimSpace(text)
	for _, tag := range []string{"<local-command", "<command-", "<task-notification", "<environment_context", "<user_instructions", "# AGENTS.md instructions", "<bash-"} {
		if strings.HasPrefix(text, tag) {
			return ""
		}
	}
	return text
}

// messages is what a line of a conversation shows in the chat.
func (r claudeRecord) messages() []ChatMessage {
	if r.IsMeta || r.Sidechain || r.Parent != "" || (r.Type != "user" && r.Type != "assistant") {
		return nil
	}
	if r.Message.Model == "<synthetic>" && bytes.Contains(r.Message.Content, []byte(`"No response requested."`)) {
		return nil // Claude Code's own filler after an answer was stopped
	}
	if r.Compact {
		return []ChatMessage{{Role: RoleNote, Text: "Earlier messages were summarised to save room."}}
	}
	var blocks []claudeBlock
	var plain string
	if json.Unmarshal(r.Message.Content, &plain) == nil {
		blocks = []claudeBlock{{Type: "text", Text: plain}}
	} else if json.Unmarshal(r.Message.Content, &blocks) != nil {
		return nil
	}
	if r.Type == "user" {
		m := ChatMessage{Role: RoleUser}
		var parts []string
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if strings.HasPrefix(b.Text, "[Request interrupted") {
					return []ChatMessage{{Role: RoleNote, Text: "Stopped."}}
				}
				text, earlier := takeEarlier(b.Text)
				m.Earlier = OrDefault(m.Earlier, earlier)
				if t := userText(text); t != "" {
					parts = append(parts, t)
				}
			case "image":
				m.Images++
				if b.Source.Data != "" {
					m.attached = append(m.attached, attachment{data: b.Source.Data})
				}
			}
		}
		m.Text = strings.Join(parts, "\n\n")
		if m.Text == "" && m.Images == 0 {
			return nil
		}
		return []ChatMessage{m}
	}
	var out []ChatMessage
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if t := strings.TrimSpace(b.Text); t != "" {
				m := ChatMessage{Role: RoleAgent, Text: t, Limit: r.Error == "rate_limit"}
				if m.Limit {
					m.Resets = unixTime(r.Quota.ResetsAt)
				}
				out = append(out, m)
			}
		case "tool_use":
			out = append(out, ChatMessage{Role: RoleTool, Tool: b.Name, Text: toolDetail(b.Input)})
		}
	}
	return out
}

// unixTime is zero for no time.
func unixTime(seconds int64) time.Time {
	if seconds <= 0 {
		return time.Time{}
	}
	return time.Unix(seconds, 0)
}

// toolDetail picks the part of a tool's input that says what it is doing.
func toolDetail(input json.RawMessage) string {
	var fields map[string]any
	if json.Unmarshal(input, &fields) != nil {
		return ""
	}
	for _, key := range []string{"command", "file_path", "notebook_path", "pattern", "url", "query", "description", "path", "skill", "prompt"} {
		if v, ok := fields[key].(string); ok && strings.TrimSpace(v) != "" {
			return toolLine(v)
		}
	}
	return ""
}

func toolLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

// ---- Codex ----

// codexItem is a step in a Codex conversation. Its saved file and its live
// events describe it alike, apart from the case of the names and the shape of
// a command and of a change.
type codexItem struct {
	Questions []struct {
		Title   string
		Options []string
	}
	Type     string
	ID       string
	ClientID string `json:"clientId"`
	Text     string
	Content  []struct{ Type, Text, Path, URL string }
	Command  json.RawMessage
	Changes  json.RawMessage
	Server   string
	Tool     string
	Query    string
	Path     string
}

func (it codexItem) message() (ChatMessage, bool) {
	kind := it.Type
	if kind != "" {
		kind = strings.ToLower(kind[:1]) + kind[1:]
	}
	switch kind {
	case "userMessage":
		m := ChatMessage{Role: RoleUser}
		var parts []string
		for _, c := range it.Content {
			if strings.EqualFold(c.Type, "text") {
				text, earlier := takeEarlier(c.Text)
				m.Earlier = OrDefault(m.Earlier, earlier)
				if t := userText(text); t != "" {
					parts = append(parts, t)
				}
			} else if strings.Contains(strings.ToLower(c.Type), "image") {
				m.Images++
				if c.Path != "" {
					m.attached = append(m.attached, attachment{path: c.Path})
				} else if data := imageData(c.URL); data != "" {
					m.attached = append(m.attached, attachment{data: data})
				}
			}
		}
		m.Text = strings.Join(parts, "\n\n")
		return m, m.Text != "" || m.Images > 0
	case "agentMessage":
		text := it.Text
		for _, c := range it.Content {
			text += c.Text
		}
		if strings.TrimSpace(text) == "" {
			for _, q := range it.Questions {
				text += q.Title + "\n"
			}
		}
		text = strings.TrimSpace(text)
		return ChatMessage{Role: RoleAgent, Text: text}, text != ""
	case "commandExecution":
		return ChatMessage{Role: RoleTool, Tool: "Shell", Text: codexCommand(it.Command)}, true
	case "fileChange":
		return ChatMessage{Role: RoleTool, Tool: "Edit", Text: codexChanges(it.Changes)}, true
	case "mcpToolCall":
		return ChatMessage{Role: RoleTool, Tool: OrDefault(it.Tool, "Tool"), Text: it.Server}, true
	case "webSearch", "extension":
		return ChatMessage{Role: RoleTool, Tool: "Web", Text: toolLine(it.Query)}, true
	case "imageView":
		return ChatMessage{Role: RoleTool, Tool: "View image", Text: it.Path}, true
	}
	return ChatMessage{}, false
}

var shellWrapper = regexp.MustCompile(`(?is)^"?[^"]*?(?:powershell|pwsh|bash|zsh|sh|cmd)(?:\.exe)?"?\s+(?:-NoProfile\s+)?(?:-Command|-lc|-c|/c)\s+(.*)$`)

// codexCommand is the command itself, without the shell it was run through.
func codexCommand(raw json.RawMessage) string {
	var parts []string
	if json.Unmarshal(raw, &parts) == nil && len(parts) > 0 {
		return toolLine(parts[len(parts)-1])
	}
	var line string
	_ = json.Unmarshal(raw, &line)
	if m := shellWrapper.FindStringSubmatch(line); m != nil {
		line = strings.Trim(strings.TrimSpace(m[1]), `'"`)
	}
	return toolLine(line)
}

func codexChanges(raw json.RawMessage) string {
	var names []string
	var byPath map[string]json.RawMessage
	var list []struct{ Path string }
	if json.Unmarshal(raw, &byPath) == nil {
		for path := range byPath {
			names = append(names, filepath.Base(filepath.FromSlash(path)))
		}
	} else if json.Unmarshal(raw, &list) == nil {
		for _, c := range list {
			names = append(names, filepath.Base(filepath.FromSlash(c.Path)))
		}
	}
	slices.Sort(names)
	return toolLine(strings.Join(names, ", "))
}

// readLoose reads JSON whose fields may have changed type in a newer version of
// an agent: the fields it still knows are read, the others left empty.
func readLoose(raw []byte, into any) bool {
	err := json.Unmarshal(raw, into)
	var mismatch *json.UnmarshalTypeError
	return err == nil || errors.As(err, &mismatch)
}

// codexMessages is what a line of a saved Codex conversation shows.
func codexMessages(line []byte) []ChatMessage {
	// Skip model records without decoding them. The type may follow a long
	// payload, such as a message that contains several image paths.
	if !bytes.Contains(line, []byte(`"event_msg"`)) {
		return nil
	}
	var rec struct {
		Type    string
		Payload struct {
			Type  string
			Item  codexItem
			Error struct {
				Message string
				Info    json.RawMessage `json:"codex_error_info"`
			}
		}
	}
	if !readLoose(line, &rec) || rec.Type != "event_msg" {
		return nil
	}
	switch rec.Payload.Type {
	case "item_completed":
		if m, ok := rec.Payload.Item.message(); ok {
			return []ChatMessage{m}
		}
	case "task_complete":
		if e := rec.Payload.Error; codexUsedUp(e.Info) {
			return []ChatMessage{{Role: RoleNote, Text: e.Message, Limit: true}}
		}
	case "turn_aborted":
		return []ChatMessage{{Role: RoleNote, Text: "Stopped."}}
	}
	return nil
}

// ---- reading a conversation back ----

const (
	transcriptChunk = 512 << 10
	// transcriptMost caps one read. A page holding only pasted images can be
	// this big without a message to show; the next read carries on from there.
	transcriptMost = 48 << 20
)

// ReadTranscript reads want or more messages that end at offset end of s's
// file, or at its end when end is negative. start is where they begin: pass it
// as end for the messages before them. It is 0 once the first is read.
//
// The file is read backwards, so opening a very long conversation costs no
// more than opening a short one.
func ReadTranscript(s AgentSession, end int64, want int) (messages []ChatMessage, start int64, err error) {
	f, err := os.Open(s.Path)
	if err != nil {
		return nil, 0, fmt.Errorf("cannot read this conversation: %w", err)
	}
	defer f.Close()
	if end < 0 {
		info, err := f.Stat()
		if err != nil {
			return nil, 0, err
		}
		end = info.Size()
	}
	start = end
	chunk, read := int64(transcriptChunk), int64(0)
	shown := 0
	var pages [][]ChatMessage // each line's, the latest first
	// Codex may have embedded a missing local picture one record earlier.
	// Peek across a chunk or page boundary without consuming the next page.
	var missing []*attachment
	more := func() bool { return shown < want || len(missing) > 0 }
	for start > 0 && more() && read < transcriptMost {
		from := max(0, start-chunk)
		raw := make([]byte, start-from)
		n, _ := f.ReadAt(raw, from)
		raw = raw[:n]
		read += int64(n)
		if from > 0 {
			cut := bytes.IndexByte(raw, '\n')
			if cut < 0 || cut == len(raw)-1 {
				chunk *= 4 // inside one very long line: a pasted image
				continue
			}
			raw = raw[cut+1:]
			from += int64(cut) + 1
		}
		// The latest line first, stopping at enough: a chunk of short messages
		// holds hundreds.
		for stop := len(raw); stop > 0 && more(); {
			line := bytes.TrimSuffix(raw[:stop], []byte("\n"))
			stop = bytes.LastIndexByte(line, '\n') + 1
			if len(missing) > 0 {
				recoverCodexImages(line[stop:], missing)
				missing = nil
				if shown >= want {
					break
				}
			}
			start = from + int64(stop)
			if line = line[stop:]; len(line) == 0 {
				continue
			}
			page := transcriptLine(s.Agent, line)
			if s.Agent == AgentCodex && len(page) == 1 {
				missing = missingPictures(page[0].attached)
			}
			pages = append(pages, page)
			for _, m := range page {
				if m.Role != RoleTool {
					shown++
				}
			}
		}
	}
	slices.Reverse(pages)
	for _, page := range pages {
		for _, m := range page {
			m.loadPictures(true)
			messages = append(messages, m)
		}
	}
	return messages, start, nil
}

func transcriptLine(agent string, line []byte) []ChatMessage {
	if agent == AgentCodex {
		return codexMessages(line)
	}
	if !bytes.Contains(line, []byte(`"message"`)) {
		return nil
	}
	var rec claudeRecord
	if json.Unmarshal(line, &rec) != nil {
		return nil
	}
	return rec.messages()
}
