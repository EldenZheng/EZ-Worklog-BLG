package backend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// TitleCLI is a command-line AI assistant the app can ask for a Worklog
// title. Each runs on the account it is signed in with: Claude Code on a
// Claude subscription uses that plan, not API credit, unless it was set up
// with an API key.
type TitleCLI struct {
	Command string // what Settings saves and what is run
	Label   string
	args    []string // the prompt itself goes in on stdin
}

// TitleCLIs are the assistants the app knows how to ask, in the order
// Settings lists them. The prompt goes in on stdin, never as an argument: an
// npm-installed CLI is a .cmd shim on Windows, and cmd.exe mangles arguments
// that span lines.
var TitleCLIs = []TitleCLI{
	// Not saved as a session: a suggestion is never resumed. A plain "-p"
	// starts every MCP server, plugin and hook the user has set up, which
	// took a long remarks summary past the timeout; this needs none of them,
	// no tools, and little effort (about a third of the time). No model is
	// named: it is the one the user has picked in Claude Code. The streamed
	// output says what it is doing meanwhile (cliStream).
	//
	// Hooks are turned off (claudeSettings), and that flag is kept even on
	// the plain retry: a plugin's start-up hook puts its own instructions in
	// front of the prompt, and the answer then follows them. One that offered
	// to set up a status line wrote that offer into a drafted email.
	{Command: "claude", Label: "Claude Code", args: []string{"-p", "--settings", claudeSettings, "--no-session-persistence",
		"--strict-mcp-config", "--tools", "", "--effort", "low",
		"--output-format", "stream-json", "--verbose", "--include-partial-messages"}},
	{Command: "codex", Label: "Codex", args: []string{"exec", "--skip-git-repo-check", "-"}},
	{Command: "gemini", Label: "Gemini CLI", args: nil},
}

// claudeSettings is what Claude Code is run with on top of the user's own
// settings: none of their hooks, or their plugins' hooks.
const claudeSettings = `{"disableAllHooks":true}`

// lookPath is exec.LookPath, held in a variable so tests can stand in for it.
var lookPath = exec.LookPath

// AvailableTitleCLIs lists the known assistants installed on this machine.
func AvailableTitleCLIs() []TitleCLI {
	var found []TitleCLI
	for _, c := range TitleCLIs {
		if _, err := lookPath(c.Command); err == nil {
			found = append(found, c)
		}
	}
	return found
}

// TitleCLIByCommand finds a known assistant by the command Settings saved.
func TitleCLIByCommand(command string) (TitleCLI, bool) {
	for _, c := range TitleCLIs {
		if strings.EqualFold(c.Command, strings.TrimSpace(command)) {
			return c, true
		}
	}
	return TitleCLI{}, false
}

// TitlePrompt asks for one short sentence naming the work in remarks. A code
// review is asked what was reviewed: the app puts "Name - Code Review:" in
// front itself.
func TitlePrompt(kind, issueTitle, remarks string) string {
	what := "the work done"
	if kind == KindCodeReview {
		what = "what was reviewed (the app adds \"Code Review:\" in front, so do not)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Write a GitHub issue title for a worklog. Summarise %s in one short sentence: "+
		"past tense where it fits, at most 80 characters, no trailing full stop, no quotes, no names. "+
		"Reply with the title only, on one line.\n\n", what)
	if t := strings.TrimSpace(issueTitle); t != "" {
		fmt.Fprintf(&b, "Parent issue: %s\n\n", t)
	}
	fmt.Fprintf(&b, "Worklog remarks:\n%s\n", strings.TrimSpace(remarks))
	return b.String()
}

// optionalCLIFlags are flags only there to make an answer quicker or tidier,
// each with how many values follow it. A version too old for one of them is
// asked again without any.
var optionalCLIFlags = map[string]int{
	"--no-session-persistence": 0, "--strict-mcp-config": 0, "--tools": 1, "--effort": 1,
	"--output-format": 1, "--verbose": 0, "--include-partial-messages": 0,
}

// runTitleCLI runs the assistant; a variable so tests can stand in for it.
// A version that refuses one of the optional flags is asked again without
// them. status is told what it is doing, from another goroutine.
var runTitleCLI = func(ctx context.Context, cli TitleCLI, prompt string, status func(string)) (string, error) {
	out, err := runCLIOnce(ctx, cli, cli.args, prompt, status)
	if err != nil && ctx.Err() == nil && strings.Contains(strings.ToLower(err.Error()), "option") {
		return runCLIOnce(ctx, cli, plainCLIArgs(cli.args), prompt, status)
	}
	return out, err
}

// plainCLIArgs is args without optionalCLIFlags and their values.
func plainCLIArgs(args []string) []string {
	var plain []string
	for i := 0; i < len(args); i++ {
		if n, ok := optionalCLIFlags[args[i]]; ok {
			i += n
			continue
		}
		plain = append(plain, args[i])
	}
	return plain
}

// runCLIOnce runs the assistant with args, the prompt on stdin. Nothing is
// written by the app: the prompt goes in on stdin and the answer comes back
// on stdout. A cancelled ctx stops it and returns context.Canceled.
func runCLIOnce(ctx context.Context, cli TitleCLI, args []string, prompt string, status func(string)) (string, error) {
	cmd := exec.CommandContext(ctx, cli.Command, args...)
	// Out of any project, so no repository instructions steer the answer.
	cmd.Dir = os.TempDir()
	cmd.Stdin = strings.NewReader(prompt)
	out := &cliStream{label: cli.Label, events: slices.Contains(args, "stream-json"), status: status}
	var errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = out, &errOut
	if out.events {
		status("Starting " + cli.Label)
	} else {
		status("Waiting for " + cli.Label + " to answer")
	}
	hideConsole(cmd)
	// Killing an npm shim leaves its child holding the pipes; without this
	// Run would wait for that child to finish.
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	answer, failed := out.Answer()
	if (err == nil || errors.Is(err, exec.ErrWaitDelay)) && !failed {
		return answer, nil
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return "", context.Canceled
	}
	if ctx.Err() != nil {
		if out.trouble != "" {
			return "", fmt.Errorf("%s took too long to answer. %s", cli.Label, out.trouble)
		}
		return "", fmt.Errorf("%s took too long to answer", cli.Label)
	}
	// Claude Code gives an API error as its answer, with nothing on stderr.
	msg := strings.TrimSpace(answer)
	if !failed {
		msg = OrDefault(strings.TrimSpace(errOut.String()), msg)
	}
	if msg == "" && err != nil {
		msg = err.Error()
	}
	return "", fmt.Errorf("%s failed: %s", cli.Label, lastLine(msg))
}

// SuggestWorklogTitle asks the assistant Settings names for a title. status
// is told what is happening meanwhile, from another goroutine.
func SuggestWorklogTitle(ctx context.Context, command, kind, issueTitle, remarks string, status func(string)) (string, error) {
	if strings.TrimSpace(remarks) == "" {
		return "", fmt.Errorf("write the remarks first; the title is made from them")
	}
	out, label, err := askCLI(ctx, command, TitlePrompt(kind, issueTitle, remarks), status)
	if err != nil {
		return "", err
	}
	title := CleanSuggestedTitle(out)
	if title == "" {
		return "", fmt.Errorf("%s gave no title", label)
	}
	return title, nil
}

// aiTimeout is long enough for Claude Code to get through an overload on its
// own retries; the user sees them and can cancel sooner.
const aiTimeout = 5 * time.Minute

// askCLI puts prompt to the assistant Settings names and returns its answer
// and its name.
func askCLI(ctx context.Context, command, prompt string, status func(string)) (string, string, error) {
	cli, ok := TitleCLIByCommand(command)
	if !ok {
		return "", "", fmt.Errorf("pick an AI CLI in Settings first (AI for titles)")
	}
	ctx, cancel := context.WithTimeout(ctx, aiTimeout)
	defer cancel()
	out, err := runTitleCLI(ctx, cli, prompt, status)
	return out, cli.Label, err
}

// CleanSuggestedTitle keeps the answer's last non-empty line (Codex prints
// its working before it) without quotes, a "Title:" label or a full stop.
func CleanSuggestedTitle(out string) string {
	var line string
	for _, l := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			line = l
		}
	}
	if rest, ok := cutPrefixFold(line, "title:"); ok {
		line = strings.TrimSpace(rest)
	}
	line = strings.Trim(line, "\"'`*“”")
	line = strings.TrimSpace(strings.TrimSuffix(line, "."))
	if r := []rune(line); len(r) > 120 {
		line = strings.TrimSpace(string(r[:120]))
	}
	return line
}

// RowNeedsWorklogTitle reports whether an entry still waiting to push should
// get a Worklog title first. Entries that create their own issue already have
// a title for it.
func RowNeedsWorklogTitle(r Row) bool {
	return r["pushed_at"] == "" && SOPApplies(r["date"]) && strings.TrimSpace(r["worklog_title"]) == "" &&
		!RowCreatesOwnIssue(r)
}
