package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Each agent keeps its own record of a conversation and cannot open the
// other's. To go on with another agent, the first message of a new chat takes
// along what was said, between tags the app leaves out when it shows it.

const (
	// earlierMost is how much of a chat goes along, about 20,000 tokens; the
	// latest of it.
	earlierMost     = 80_000
	earlierMessages = 400
	earlierFiles    = 60
)

var earlierChat = regexp.MustCompile(`(?s)<earlier_chat>\n?(.*?)\n?</earlier_chat>\s*`)

// takeEarlier parts a user's message from the chat it took along.
func takeEarlier(text string) (rest, earlier string) {
	m := earlierChat.FindStringSubmatchIndex(text)
	if m == nil {
		return text, ""
	}
	return text[:m[0]] + text[m[1]:], text[m[2]:m[3]]
}

// EarlierChat is what was said in s, for the first message of a chat with
// another agent to start with.
func EarlierChat(s AgentSession) (string, error) {
	if s.Path == "" {
		return "", errors.New("this chat is not saved yet. Try again in a moment")
	}
	messages, start, err := ReadTranscript(s, -1, earlierMessages)
	if err != nil {
		return "", err
	}
	agent := AgentLabel(s.Agent)
	var said strings.Builder
	for _, m := range messages {
		if m.Earlier != "" { // it went on from another chat itself
			said.WriteString("\n" + m.Earlier + "\n")
		}
		who, text := "User", m.Text
		switch {
		case m.Limit || m.Role != RoleUser && m.Role != RoleAgent:
			continue
		case m.Role == RoleAgent:
			who = agent
		case m.Images > 0:
			text = strings.TrimSpace(fmt.Sprintf("%s\n[%d image%s, not included]", text, m.Images, pluralS(m.Images)))
		}
		said.WriteString("\n## " + who + "\n\n" + text + "\n")
	}
	text := said.String()
	if text == "" {
		return "", errors.New("nothing was said in this chat yet")
	}
	left := start > 0
	if len(text) > earlierMost {
		text, left = text[len(text)-earlierMost:], true
		if i := strings.Index(text, "\n## "); i >= 0 {
			text = text[i:]
		}
		text = strings.ToValidUTF8(text, "")
	}
	var head strings.Builder
	fmt.Fprintf(&head, "This is my chat with %s up to now, the latest last. Its usage ran out, so you carry on with it in the same folder. What it ran is left out: check what is already done before you go on.\n", agent)
	if s.IssueURL != "" {
		head.WriteString("It is about " + s.IssueURL + "\n")
	}
	if use, err := ReadChatUsage(s); err == nil && len(use.Files) > 0 {
		files := use.Files[max(0, len(use.Files)-earlierFiles):]
		head.WriteString("Files it changed: " + strings.Join(files, ", ") + "\n")
	}
	if left {
		head.WriteString("Only the end of it is here. All of it is in " + s.Path + "\n")
	}
	body := strings.ReplaceAll(head.String()+text, "</earlier_chat>", "</earlier_chat >")
	return "<earlier_chat>\n" + strings.TrimSpace(body) + "\n</earlier_chat>\n\n", nil
}

// codexUsedUp says a Codex error is the plan's usage running out. Its files
// and its server spell the reason differently.
func codexUsedUp(info json.RawMessage) bool {
	return strings.Contains(strings.ToLower(strings.ReplaceAll(string(info), "_", "")), "usagelimitexceeded")
}
