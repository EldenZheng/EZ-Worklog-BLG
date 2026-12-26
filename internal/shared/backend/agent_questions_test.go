package backend

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestClaudeChatQuestions(t *testing.T) {
	for _, limited := range []bool{true, false} {
		args := strings.Join(claudeChatArgs(ChatOptions{Limited: limited}), " ")
		if !strings.Contains(args, "--permission-prompt-tool stdio") || strings.Contains(args, "--permission-prompts none") {
			t.Fatal(args)
		}
	}
	var last ChatEvent
	var sent string
	c := &claudeChat{p: &agentProcess{stdin: input(func(b []byte) { sent = string(b) })}, on: func(e ChatEvent) { last = e }}
	const req = `{"type":"control_request","request_id":"q1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"header":"Colours","question":"Which?","multiSelect":true,"options":[{"label":"Red","description":"A"},{"label":"Blue","description":"B"}]},{"question":"Where?"}],"metadata":{"source":"test"}}}}`
	c.line([]byte(req))
	if last.Kind != ChatAsk || !last.Prompt.Blocking || last.Prompt.ID != "q1" || !last.Prompt.Questions[0].MultiSelect || last.Prompt.Questions[0].Options[1].Description != "B" || sent != "" {
		t.Fatalf("unexpected prompt or reply %+v %q", last, sent)
	}
	if err := last.Prompt.Reply([][]string{{"Red", "Blue"}, {"Here"}}); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"behavior":"allow"`, `"request_id":"q1"`, `"Which?":"Red, Blue"`, `"Where?":"Here"`, `"source":"test"`, `"questions":[`} {
		if !strings.Contains(sent, part) {
			t.Fatalf("missing %s in %s", part, sent)
		}
	}
	c.line([]byte(req))
	if err := last.Prompt.Reply(nil); err != nil || !strings.Contains(sent, `"behavior":"deny"`) {
		t.Fatalf("skip %v %s", err, sent)
	}
	c.line([]byte(`{"type":"control_cancel_request","request_id":"q1"}`))
	if last.Kind != ChatDismiss || last.Text != "q1" {
		t.Fatal(last)
	}
	for _, name := range []string{"Bash", "Edit", "ExitPlanMode", "mcp__server__AskUserQuestion"} {
		sent = ""
		c.line([]byte(strings.Replace(req, "AskUserQuestion", name, 1)))
		if last.Kind != ChatDismiss || !strings.Contains(sent, `"subtype":"error"`) || strings.Contains(sent, "allow") {
			t.Fatalf("unexpected permission %s", sent)
		}
	}
}

func TestCodexChatQuestions(t *testing.T) {
	var events []ChatEvent
	var sent string
	c := &codexChat{thread: "first", turn: "now", on: func(e ChatEvent) { events = append(events, e) }}
	s := &codexServer{p: &agentProcess{stdin: input(func(b []byte) { sent = string(b) })}, chats: map[string]*codexChat{"first": c, "other": {on: func(ChatEvent) { t.Fatal("answer requested in wrong chat") }}}}
	const ask = `{"id":0,"method":"item/tool/requestUserInput","params":{"turnId":"now","threadId":"first","isBlocking":false,"questions":[{"id":"colour","question":"Which?","isOther":true,"options":[{"label":"Red","description":"A"}]},{"id":"why","question":"Reason?","isSecret":true,"options":null}]}}`
	s.line([]byte(ask))
	if len(events) != 1 || events[0].Kind != ChatAsk || events[0].Prompt.Blocking || !events[0].Prompt.Questions[1].IsSecret || sent != "" {
		t.Fatalf("%v %s", events, sent)
	}
	if err := events[0].Prompt.Reply([][]string{{"Green"}, {"summer"}}); err != nil {
		t.Fatal(err)
	}
	var got, want obj
	if json.Unmarshal([]byte(sent), &got) != nil || json.Unmarshal([]byte(`{"id":0,"result":{"answers":{"colour":{"answers":["Green"]},"why":{"answers":["summer"]}}}}`), &want) != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(sent)
	}
	s.line([]byte(`{"method":"serverRequest/resolved","params":{"threadId":"first","requestId":0}}`))
	if len(events) != 2 || events[1].Kind != ChatDismiss || events[1].Text != "0" {
		t.Fatal(events)
	}
	s.line([]byte(strings.Replace(ask, `"id":0`, `"id":"abc"`, 1)))
	if err := events[2].Prompt.Reply(nil); err != nil || !strings.Contains(sent, `"id":"abc"`) || !strings.Contains(sent, `"answers":{}`) {
		t.Fatal(err, sent)
	}
	for _, bad := range []string{strings.Replace(ask, "first", "gone", 1), strings.Replace(ask, "now", "old", 1), strings.Replace(ask, "why", "colour", 1), strings.Replace(ask, "tool/requestUserInput", "permissions/requestApproval", 1)} {
		sent = ""
		s.line([]byte(bad))
		if len(events) != 3 || !strings.Contains(sent, `"error"`) {
			t.Fatal(sent)
		}
	}
	s.line([]byte(`{"method":"item/completed","params":{"threadId":"first","turnId":"now","item":{"type":"agentMessage","delivery":"async","id":"ask","text":"Pick one","questions":[{"title":"Which?","options":["One","Two"]}]}}}`))
	if len(events) != 4 || events[3].Kind != ChatAsk || events[3].Prompt.Reply != nil || events[3].Prompt.Questions[0].Options[1].Label != "Two" {
		t.Fatal(events)
	}
}

// A second thread can be closed or interrupted without affecting the open chat.
func TestCodexSideQuestion(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		old := &codexChat{thread: "main", turn: "task"}
		s := &codexServer{p: &agentProcess{}, chats: map[string]*codexChat{"main": old}, calls: map[int]chan codexReply{}}
		closed := make(chan bool, 1)
		stopped := false
		s.p.stdin = input(func(line []byte) {
			var req struct {
				ID     int
				Method string
				Params obj
			}
			if err := json.Unmarshal(line, &req); err != nil {
				t.Error(err)
				return
			}
			if req.Method != "thread/start" && req.Params["threadId"] != "side" {
				t.Error("touched another chat", req)
			}
			o := obj{}
			switch req.Method {
			case "thread/start":
				if req.Params["ephemeral"] != true || req.Params["isolatedDynamicTools"] != true || req.Params["sandbox"] != "read-only" || req.Params["model"] != "test" || req.Params["approvalPolicy"] != "never" {
					t.Error(req)
				}
				o = obj{"thread": obj{"id": "side"}}
			case "turn/start":
				s.line([]byte(`{"method":"turn/started","params":{"threadId":"side","turn":{"id":"work"}}}`))
				if cancelled {
					cancel()
				} else {
					s.line([]byte(`{"method":"item/completed","params":{"threadId":"side","item":{"type":"agentMessage","text":"answer"}}}`))
					s.line([]byte(`{"method":"turn/completed","params":{"threadId":"side","turn":{"id":"work","status":"completed"}}}`))
				}
			case "turn/interrupt":
				stopped = true
				if req.Params["turnId"] != "work" {
					t.Error(req)
				}
			case "thread/unsubscribe":
				closed <- stopped
			default:
				t.Error(req)
			}
			out, _ := json.Marshal(obj{"id": req.ID, "result": o})
			s.line(out)
		})
		answer, err := s.sideAnswer(ctx, "test", "Question")
		cancel()
		if cancelled && !errors.Is(err, context.Canceled) || !cancelled && (err != nil || answer != "answer") {
			t.Fatal(answer, err)
		}
		select {
		case interrupted := <-closed:
			if interrupted != cancelled || len(s.chats) != 1 || s.chats["main"] != old || old.turn != "task" {
				t.Fatal("side cleanup affected main thread")
			}
		case <-time.After(time.Second * 3):
			t.Fatal("side chat stayed subscribed")
		}
	}
}
