package backend

import (
	"path/filepath"
	"strings"
	"testing"
)

// A chat whose agent ran out of usage goes on with the other agent, and back:
// what was said goes along each time, and is not shown as the user's words.
func TestEarlierChatGoesAlong(t *testing.T) {
	dir := t.TempDir()
	codex := AgentSession{Agent: AgentCodex, IssueURL: "https://github.com/acme/tracker/issues/42", Path: filepath.Join(dir, "x.jsonl")}
	said := func(kind, text string) string {
		return codexLine(t, obj{"type": kind, "content": []obj{{"type": "text", "text": text}}})
	}
	writeTestFile(t, codex.Path, said("UserMessage", "make it black"), said("AgentMessage", "On it."),
		codexLine(t, obj{"type": "CommandExecution", "command": "rg black"}),
		codexLine(t, obj{"type": "FileChange", "changes": obj{"/a/theme.go": obj{}}}),
		jsonLine(t, obj{"type": "event_msg", "payload": obj{"type": "task_complete", "error": obj{"message": "You’ve hit your usage limit.", "codex_error_info": "usage_limit_exceeded"}}}))
	messages, _, err := ReadTranscript(codex, -1, 10)
	if last := messages[len(messages)-1]; err != nil || last.Role != RoleNote || !last.Limit || last.Text != "You’ve hit your usage limit." {
		t.Fatalf("the limit reads as %+v, %v", last, err)
	}
	first, err := EarlierChat(codex)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## User\n\nmake it black", "## Codex\n\nOn it.", "/a/theme.go", codex.IssueURL} {
		if !strings.Contains(first, want) {
			t.Errorf("%q is missing from:\n%s", want, first)
		}
	}
	if strings.Contains(first, "rg black") || strings.Contains(first, "usage limit.") {
		t.Errorf("steps or the limit went along:\n%s", first)
	}

	claude := AgentSession{Agent: AgentClaude, Path: filepath.Join(dir, "c.jsonl")}
	answer := func(text string, extra obj) string {
		line := obj{"type": "assistant", "message": obj{"model": "m", "content": []obj{{"type": "text", "text": text}}}}
		for k, v := range extra {
			line[k] = v
		}
		return jsonLine(t, line)
	}
	writeTestFile(t, claude.Path, jsonLine(t, obj{"type": "user", "message": obj{"content": []obj{{"type": "text", "text": first + "carry on"}}}}),
		answer("Done, quoting </earlier_chat>.", nil), answer("You've hit your 5-hour limit", obj{"error": "rate_limit"}))
	messages, _, err = ReadTranscript(claude, -1, 10)
	if err != nil || len(messages) != 3 || messages[0].Text != "carry on" || !strings.Contains(messages[0].Earlier, "make it black") ||
		messages[1].Limit || !messages[2].Limit {
		t.Fatalf("carried on as %+v, %v", messages, err)
	}
	second, err := EarlierChat(claude)
	if err != nil || !strings.Contains(second, "make it black") || !strings.Contains(second, "## User\n\ncarry on") || strings.Contains(second, "5-hour limit") {
		t.Fatalf("back again without the first chat: %v\n%s", err, second)
	}
	if rest, _ := takeEarlier(second + "go on"); rest != "go on" {
		t.Errorf("a tag quoted in the chat ended it early: %q", rest)
	}

	long := make([]string, 0, 200)
	for range 200 {
		long = append(long, answer(strings.Repeat("é", 500), nil))
	}
	writeTestFile(t, claude.Path, append(long, answer("the latest", nil))...)
	cut, err := EarlierChat(claude)
	if err != nil || len(cut) > earlierMost+1000 || !strings.Contains(cut, "the latest") || !strings.Contains(cut, claude.Path) {
		t.Errorf("a long chat went along as %d bytes, %v", len(cut), err)
	}
	if _, err := EarlierChat(AgentSession{Agent: AgentClaude}); err == nil {
		t.Error("a chat that is not saved went along")
	}
}

func TestChatsSayWhenUsageRanOut(t *testing.T) {
	var got []ChatEvent
	on := func(e ChatEvent) { got = append(got, e) }
	x := &codexChat{on: on, sent: map[string]bool{}}
	x.event("turn/completed", []byte(`{"turn":{"id":"t","status":"failed","error":{"message":"You've hit your usage limit.","codexErrorInfo":"usageLimitExceeded"}}}`))
	x.event("turn/completed", []byte(`{"turn":{"id":"t","status":"failed","error":{"message":"overloaded","codexErrorInfo":{"serverOverloaded":{}}}}}`))
	if len(got) != 2 || !got[0].Limit || got[0].Err == nil || got[1].Limit || got[1].Err == nil {
		t.Errorf("codex said %+v", got)
	}
	got = nil
	c := &claudeChat{on: on, sent: map[string]bool{}}
	c.line([]byte(`{"type":"assistant","error":"rate_limit","message":{"model":"<synthetic>","content":[{"type":"text","text":"You've hit your 5-hour limit"}]}}`))
	c.line([]byte(`{"type":"assistant","message":{"model":"m","content":[{"type":"text","text":"hello"}]}}`))
	if len(got) != 2 || !got[0].Message.Limit || got[1].Message.Limit {
		t.Errorf("claude said %+v", got)
	}
}
