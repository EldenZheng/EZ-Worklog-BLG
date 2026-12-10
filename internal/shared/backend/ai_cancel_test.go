package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeCLI is this test binary run again as the assistant, behaving as mode
// says (TestFakeCLI).
func fakeCLI(t *testing.T, mode string) TitleCLI {
	t.Helper()
	t.Setenv("WORKLOG_FAKE_CLI", mode)
	return TitleCLI{Command: os.Args[0], Label: "Claude Code", args: []string{"-test.run=^TestFakeCLI$"}}
}

// Lines as Claude Code 2.1 prints them, cut to the fields that are read.
const (
	initLine   = `{"type":"system","subtype":"init","model":"claude-opus-5-5","tools":[]}`
	retryLine  = `{"type":"system","subtype":"api_retry","attempt":2,"max_retries":10,"retry_delay_ms":1104,"error_status":529,"error":"overloaded"}`
	lostLine   = `{"type":"system","subtype":"api_retry","attempt":3,"max_retries":10,"error_status":null,"error":"unknown"}`
	startLine  = `{"type":"stream_event","event":{"type":"message_start","message":{"model":"claude-opus-5-5","content":[]}}}`
	thinkLine  = `{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}}`
	writeLine  = `{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}}`
	answerLine = `{"type":"result","subtype":"success","is_error":false,"result":"Fixed paging"}`
	failLine   = `{"type":"result","subtype":"success","is_error":true,"result":"API Error: Repeated 529 Overloaded errors."}`
)

func TestFakeCLI(t *testing.T) {
	switch os.Getenv("WORKLOG_FAKE_CLI") {
	case "overloaded":
		fmt.Println(initLine + "\n" + retryLine + "\n" + failLine)
		os.Exit(1)
	case "plain error":
		fmt.Println("API Error: not signed in")
		os.Exit(1)
	case "slow":
		fmt.Println(initLine + "\n" + retryLine)
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
}

// Claude Code prints an API error on stdout and nothing on stderr; the user
// is told that, not "exit status 1".
func TestCLIFailureOnStdoutIsReported(t *testing.T) {
	cli := fakeCLI(t, "plain error")
	_, err := runCLIOnce(context.Background(), cli, cli.args, "x", func(string) {})
	if err == nil || !strings.Contains(err.Error(), "not signed in") {
		t.Fatalf("err = %v, want the API error", err)
	}
	cli = fakeCLI(t, "overloaded")
	// After "--" the test binary reads no flags.
	_, err = runCLIOnce(context.Background(), cli, append(cli.args, "--", "stream-json"), "x", func(string) {})
	if err == nil || err.Error() != "Claude Code failed: API Error: Repeated 529 Overloaded errors." {
		t.Fatalf("err = %v, want the API error from the events", err)
	}
}

func TestCancelStopsTheCLI(t *testing.T) {
	cli := fakeCLI(t, "slow")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	_, err := runCLIOnce(ctx, cli, cli.args, "x", func(string) {})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("cancelling took %s", took)
	}
}

// A request that runs out of time says what was holding it up.
func TestTimedOutCLISaysWhy(t *testing.T) {
	cli := fakeCLI(t, "slow")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := runCLIOnce(ctx, cli, append(cli.args, "--", "stream-json"), "x", func(string) {})
	if err == nil || !strings.Contains(err.Error(), "took too long") || !strings.Contains(err.Error(), "overloaded (529)") {
		t.Fatalf("err = %v, want it to say it took too long and why", err)
	}
}

func TestClaudeEventsBecomeStatusLines(t *testing.T) {
	var said []string
	s := &cliStream{label: "Claude Code", events: true, status: func(l string) { said = append(said, l) }}
	all := strings.Join([]string{initLine, retryLine, lostLine, startLine, thinkLine, writeLine, answerLine}, "\n")
	// Output arrives in pieces that do not end where the lines do.
	for piece := range slices.Chunk([]byte(all), 37) {
		if _, err := s.Write(piece); err != nil {
			t.Fatal(err)
		}
	}
	if got, failed := s.Answer(); got != "Fixed paging" || failed {
		t.Fatalf("answer = %q, failed %v", got, failed)
	}
	want := []string{
		"Waiting for Opus 5.5 to answer",
		"Opus 5.5: overloaded (529), retry 2 of 10",
		"Opus 5.5: request failed, retry 3 of 10",
		"Opus 5.5 is thinking",
		"Opus 5.5 is writing",
	}
	if !slices.Equal(said, want) {
		t.Fatalf("said %q, want %q", said, want)
	}
	if s.trouble != "" {
		t.Fatalf("trouble %q is left after an answer", s.trouble)
	}
}

// Codex, Gemini and an older Claude Code print only the answer.
func TestPlainOutputIsTheAnswer(t *testing.T) {
	for _, events := range []bool{false, true} {
		s := &cliStream{label: "Codex", events: events, status: func(string) {}}
		fmt.Fprint(s, "- one\n- two")
		if got, failed := s.Answer(); got != "- one\n- two" || failed {
			t.Fatalf("events %v: answer = %q, failed %v", events, got, failed)
		}
	}
}

func TestModelName(t *testing.T) {
	for id, want := range map[string]string{
		"claude-opus-5-5":               "Opus 5.5",
		"claude-opus-5-5[1m]":           "Opus 5.5",
		"claude-sonnet-5":               "Sonnet 5",
		"claude-3-5-sonnet-20241022":    "Sonnet 3.5",
		"us.anthropic.claude-haiku-5-5": "Haiku 5.5",
		"my-gateway-model":              "my-gateway-model",
		"":                              "",
	} {
		if got := modelName(id); got != want {
			t.Errorf("modelName(%q) = %q, want %q", id, got, want)
		}
	}
}
