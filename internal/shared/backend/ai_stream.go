package backend

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// cliStream takes an assistant's stdout as it is printed. Claude Code prints
// what it is doing as it goes, a JSON event per line, which becomes status
// lines for the user; anything else printed is the answer itself.
type cliStream struct {
	label  string       // the assistant, until its model is known
	events bool         // whether the output is Claude Code's events
	status func(string) // told what is happening now

	partial  []byte // a line not yet ended
	plain    strings.Builder
	model    string
	trouble  string // why the request is being retried; "" once it is answered
	answer   string
	answered bool
	failed   bool // the answer is an error message
}

func (s *cliStream) Write(p []byte) (int, error) {
	s.partial = append(s.partial, p...)
	for {
		i := bytes.IndexByte(s.partial, '\n')
		if i < 0 {
			return len(p), nil
		}
		s.line(s.partial[:i+1])
		s.partial = s.partial[i+1:]
	}
}

// Answer is what the assistant answered, once it has exited, and whether that
// is an error message.
func (s *cliStream) Answer() (text string, failed bool) {
	if len(s.partial) > 0 {
		s.line(s.partial)
		s.partial = nil
	}
	if s.answered {
		return s.answer, s.failed
	}
	return s.plain.String(), false
}

func (s *cliStream) line(line []byte) {
	var kind struct{ Type, Subtype string }
	if !s.events || json.Unmarshal(line, &kind) != nil || kind.Type == "" {
		s.plain.Write(line)
		return
	}
	switch kind.Type {
	case "system":
		s.system(kind.Subtype, line)
	case "stream_event":
		s.streamed(line)
	case "result":
		var e struct {
			IsError bool `json:"is_error"`
			Result  string
			Errors  []string
		}
		if json.Unmarshal(line, &e) == nil {
			s.answer, s.failed, s.answered = e.Result, e.IsError, true
			if s.answer == "" {
				s.answer = strings.Join(e.Errors, "; ")
			}
		}
	}
}

func (s *cliStream) system(subtype string, line []byte) {
	switch subtype {
	case "init":
		var e struct{ Model string }
		if json.Unmarshal(line, &e) == nil {
			s.model = e.Model
			s.status("Waiting for " + s.name() + " to answer")
		}
	case "api_retry":
		var e struct {
			Attempt    int
			MaxRetries int `json:"max_retries"`
			Status     int `json:"error_status"` // null when nothing answered
			Error      string
		}
		if json.Unmarshal(line, &e) != nil {
			return
		}
		why := strings.ReplaceAll(e.Error, "_", " ")
		if why == "" || why == "unknown" {
			why = "request failed"
		}
		if e.Status > 0 {
			why += fmt.Sprintf(" (%d)", e.Status)
		}
		s.trouble = fmt.Sprintf("%s: %s, retry %d of %d", s.name(), why, e.Attempt, e.MaxRetries)
		s.status(s.trouble)
	case "model_fallback": // only with a fallback set up in Claude Code
		var e struct {
			Model   string `json:"fallback_model"`
			Content string
		}
		if json.Unmarshal(line, &e) == nil {
			s.model = e.Model
			s.status(OrDefault(e.Content, "Switched to "+s.name()))
		}
	}
}

// streamed reads the answer's own events: which model took it, and whether it
// is thinking or writing.
func (s *cliStream) streamed(line []byte) {
	var e struct {
		Event struct {
			Type    string
			Message struct{ Model string }
			Block   struct{ Type string } `json:"content_block"`
		}
	}
	if json.Unmarshal(line, &e) != nil {
		return
	}
	switch e.Event.Type {
	case "message_start":
		s.model = OrDefault(e.Event.Message.Model, s.model)
		s.trouble = ""
	case "content_block_start":
		switch e.Event.Block.Type {
		case "thinking":
			s.status(s.name() + " is thinking")
		case "text":
			s.status(s.name() + " is writing")
		}
	}
}

func (s *cliStream) name() string { return OrDefault(modelName(s.model), s.label) }

// modelName words a Claude model id: "claude-opus-5-5" is "Opus 5.5". An id it
// cannot read is given back as it is.
func modelName(id string) string {
	_, rest, ok := strings.Cut(id, "claude-")
	if !ok {
		return id
	}
	rest, _, _ = strings.Cut(rest, "[") // a context size, "[1m]"
	name, version := "", []string{}
	for _, part := range strings.Split(rest, "-") {
		switch {
		case part == "":
		case strings.Trim(part, "0123456789") == "":
			if len(part) < 8 { // not a release date
				version = append(version, part)
			}
		case name == "":
			name = strings.ToUpper(part[:1]) + part[1:]
		}
	}
	if name == "" {
		return id
	}
	return strings.TrimSpace(name + " " + strings.Join(version, "."))
}
