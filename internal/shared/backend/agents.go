package backend

import (
	"strings"
)

// The coding agents the EZ Chats menu chats with. Any other agent is a
// command of the user's own (AgentCommand), opened in a terminal.
const (
	AgentClaude = "claude"
	AgentCodex  = "codex"
)

// Agents are the agents with a chat in the app, in the order they are offered.
var Agents = []string{AgentClaude, AgentCodex}

// AgentLabel names an agent for the user.
func AgentLabel(agent string) string {
	switch agent {
	case AgentClaude:
		return "Claude"
	case AgentCodex:
		return "Codex"
	}
	return agent
}

// InstalledAgents is the agents found on this machine. A variable so tests can
// stand in for it.
var InstalledAgents = installedAgents

func installedAgents() []string {
	var found []string
	for _, a := range Agents {
		if _, err := lookPath(a); err == nil {
			found = append(found, a)
		}
	}
	return found
}

// AgentCommand is another agent's command line, such as "gemini --yolo". It
// has no chat in the app: it opens in a terminal in the repository's folder.
type AgentCommand struct {
	Name    string `json:"name"`
	Command string `json:"command"`
}

// PromptTemplate is a message a button in the chat writes. Repo limits it to
// one repository's folder name; blank shows it in every chat. The text can
// hold the placeholders FillPrompt fills in.
type PromptTemplate struct {
	Name string `json:"name"`
	Text string `json:"text"`
	Repo string `json:"repo,omitempty"`
}

// SavedPath is a file or folder a button in the chat points the agent at.
type SavedPath struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Repo string `json:"repo,omitempty"`
}

// DefaultPromptTemplates are the buttons shown until the user changes them.
var DefaultPromptTemplates = []PromptTemplate{
	{Name: "Fix this issue", Text: "Fix this issue: {issue_title}\n{issue_url}\n\nRead the issue and its comments first, then find the cause in this repository. " +
		"Make the smallest change that fixes it, run the tests that cover it, and tell me what you changed. Do not commit or push."},
	{Name: "Plan this issue", Text: "Read this issue and its comments: {issue_title}\n{issue_url}\n\nTell me the cause, the files to change and any risk. Do not change anything yet."},
	{Name: "Review my changes", Text: "Review the uncommitted changes in this repository. List real bugs first, each with its file and line. Do not change anything."},
}

// PromptTemplates is the user's templates, or the defaults while none have
// ever been saved. A list the user emptied stays empty.
func PromptTemplates(cfg Config) []PromptTemplate {
	if cfg.PromptTemplates == nil {
		return DefaultPromptTemplates
	}
	return cfg.PromptTemplates
}

// ForRepo says a template or saved file limited to limit belongs in a chat in
// the repository folder repo.
func ForRepo(limit, repo string) bool {
	limit = strings.TrimSpace(limit)
	if i := strings.LastIndexAny(limit, `/\`); i >= 0 {
		limit = limit[i+1:]
	}
	return limit == "" || strings.EqualFold(limit, repo)
}

// PromptFacts is what a chat knows, for a template's placeholders.
type PromptFacts struct{ IssueTitle, IssueURL, Repo, Branch, Folder string }

// FillPrompt writes the facts into a template. A fact the chat does not have
// keeps its placeholder, so it is seen and filled in by hand rather than
// leaving a sentence with a hole in it. An issue known by only its title or
// its link is named by that alone.
func FillPrompt(text string, f PromptFacts) string {
	switch {
	case f.IssueTitle == "" && f.IssueURL != "":
		text = strings.ReplaceAll(strings.ReplaceAll(text, " {issue_title}", ""), "{issue_title}", "")
	case f.IssueTitle != "" && f.IssueURL == "":
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\n{issue_url}", ""), "{issue_url}", "")
	}
	for _, p := range []struct{ name, value string }{
		{"{issue_title}", f.IssueTitle}, {"{issue_url}", f.IssueURL},
		{"{repo}", f.Repo}, {"{branch}", f.Branch}, {"{folder}", f.Folder},
	} {
		if p.value != "" {
			text = strings.ReplaceAll(text, p.name, p.value)
		}
	}
	return text
}

// DefaultAgentsAtOnce is how many chats work at the same time unless Settings
// says otherwise: several builds at once slow the whole machine.
const DefaultAgentsAtOnce = 3

// MaxAgentsAtOnce is the most Settings takes.
const MaxAgentsAtOnce = 10

// AgentsAtOnce is how many chats may work at the same time.
func AgentsAtOnce(cfg Config) int {
	if cfg.AgentsAtOnce < 1 {
		return DefaultAgentsAtOnce
	}
	return min(cfg.AgentsAtOnce, MaxAgentsAtOnce)
}
