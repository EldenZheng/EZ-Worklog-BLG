package backend

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// A chat runs the agent's own program with its input and output joined to the
// app: Claude Code one process a chat, Codex one process for all of them. Both
// save the conversation in their own files as they go, so a chat started here
// can be carried on in a terminal and the other way round.
//
// The agent runs on the account its program is signed in with. Unless Settings
// limits it, it runs any command without asking.

// ChatEventKind says what a ChatEvent reports.
type ChatEventKind int

const (
	// ChatStarted: the conversation has its ID, in Text.
	ChatStarted ChatEventKind = iota
	// ChatDelta: Text is more of the answer being written.
	ChatDelta
	// ChatEntry: Message is finished. It replaces the deltas before it.
	ChatEntry
	// ChatStatus: Text says what the agent is doing now.
	ChatStatus
	// ChatTurnEnd: the agent is waiting for the user. Err says why it failed,
	// and Limit that its plan's usage ran out, until Resets if it says so.
	ChatTurnEnd
	// ChatRemote: remote control changed. On says whether it is connected,
	// URL where to reach this chat, Err why it is off.
	ChatRemote
	// ChatModel: the model asked for was refused, and Err says why.
	ChatModel
	// ChatEffort: Text is how hard the agent thinks, as it says when a chat
	// starts; or, with Err, why the effort asked for was refused.
	ChatEffort
	// ChatClosed: the agent's program ended. Err is nil when it was asked to.
	ChatClosed
	// ChatAsk is a live request for input. ChatDismiss withdraws it by ID.
	ChatAsk
	ChatDismiss
)

// ChatEvent is something a chat reports, from another goroutine.
type ChatEvent struct {
	Kind    ChatEventKind
	Text    string
	Message ChatMessage
	Prompt  *ChatPrompt
	On      bool
	Limit   bool
	Resets  time.Time
	URL     string
	Err     error
}

// ChatOptions start a chat.
type ChatOptions struct {
	Agent string
	// SessionID carries on a saved conversation; blank starts a new one.
	SessionID string
	Dir       string
	// Limited keeps the agent to its folder and refuses what would need the
	// user's permission. Without it, it runs anything without asking.
	Limited bool
	// Model is the one that answers, as the agent's AgentModel names it; blank
	// for the agent's own choice.
	Model string
	// Effort is how hard it thinks, one of its model's Efforts; blank for the
	// user's own setting.
	Effort string
	// Remote lets the user reach the chat from their phone or a browser.
	Remote bool
	// Brief is told to the agent on top of the project's own rules: one line
	// without quotes, as it goes on a command line. Blank for none.
	Brief string
}

// AgentChat is a running chat. Its methods may be called from any goroutine.
type AgentChat interface {
	// Send gives the agent a message and the image files that go with it. One
	// sent while it works is read as soon as it can take it.
	Send(text string, images []string) error
	// Stop ends what the agent is doing and leaves the chat open.
	Stop() error
	// SetRemote turns remote control on or off.
	SetRemote(on bool) error
	// SetModel changes the model that answers from the next message on.
	SetModel(model string) error
	// SetEffort changes how hard it thinks from the next message on.
	SetEffort(effort string) error
	// Close ends the chat at once, and what it is running.
	Close()
}

// StartAgentChat starts a chat that reports to on. A variable so tests can
// stand in for it.
var StartAgentChat = startAgentChat

func startAgentChat(o ChatOptions, on func(ChatEvent)) (AgentChat, error) {
	if info, err := os.Stat(o.Dir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("the folder %s is not there any more", o.Dir)
	}
	switch o.Agent {
	case AgentClaude:
		return startClaudeChat(o, on)
	case AgentCodex:
		return startCodexChat(o, on)
	}
	return nil, fmt.Errorf("%s has no chat in the app", o.Agent)
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// agentProcess is an agent's program with its pipes, and all it starts.
type agentProcess struct {
	cmd   *exec.Cmd
	kill  func() // the program and everything it started
	mu    sync.Mutex
	stdin io.WriteCloser
	errs  lastOutput
	asked bool          // the app ended it
	gone  chan struct{} // closed once it has ended
}

// agentLeaves is how long an agent has to leave by itself once its input is
// closed: enough to sign off remote control and finish writing its file.
const agentLeaves = 3 * time.Second

// lastOutput keeps the end of what is written to it.
type lastOutput struct {
	mu  sync.Mutex
	buf []byte
}

func (o *lastOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.buf = append(o.buf, p...)
	if extra := len(o.buf) - 8<<10; extra > 0 {
		o.buf = append([]byte(nil), o.buf[extra:]...)
	}
	return len(p), nil
}

func (o *lastOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return strings.TrimSpace(string(o.buf))
}

// runAgent starts an agent's program. line is given each line it prints, and
// ended is called once it has gone.
func runAgent(label, command, dir string, args []string, line func([]byte), ended func(error)) (*agentProcess, error) {
	path, err := lookPath(command)
	if err != nil {
		return nil, fmt.Errorf("%s is not installed, or not on PATH", label)
	}
	p := &agentProcess{cmd: exec.Command(path, args...), gone: make(chan struct{})}
	p.cmd.Dir = dir
	p.cmd.Stderr = &p.errs
	// A child left holding the pipes must not keep the chat open.
	p.cmd.WaitDelay = 2 * time.Second
	stdin, err := p.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := p.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	p.stdin = stdin
	if p.kill, err = startWithChildren(p.cmd); err != nil {
		return nil, fmt.Errorf("cannot start %s: %w", label, err)
	}
	agentsRunning.Store(p, true)
	go func() {
		out := bufio.NewReaderSize(stdout, 64<<10)
		for {
			text, err := out.ReadBytes('\n')
			if len(bytes.TrimSpace(text)) > 0 {
				line(text)
			}
			if err != nil {
				break
			}
		}
		err := p.cmd.Wait()
		p.kill() // whatever it left running
		agentsRunning.Delete(p)
		close(p.gone)
		p.mu.Lock()
		asked := p.asked
		p.mu.Unlock()
		if asked {
			ended(nil)
			return
		}
		if msg := p.errs.String(); msg != "" {
			err = errors.New(lastLine(msg))
		} else if err == nil {
			err = errors.New("it closed on its own")
		}
		ended(fmt.Errorf("%s stopped: %w", label, err))
	}()
	return p, nil
}

func (p *agentProcess) send(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.asked {
		return errors.New("the chat is closed")
	}
	if _, err := p.stdin.Write(append(raw, '\n')); err != nil {
		return errors.New("the chat has closed; open it again to carry on")
	}
	return nil
}

// close ends the program. Both agents leave as soon as their input closes
// while idle; one still busy after a moment is ended with all it started.
func (p *agentProcess) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.asked {
		return
	}
	p.asked = true
	_ = p.stdin.Close()
	go func() {
		select {
		case <-p.gone:
		case <-time.After(agentLeaves):
			p.kill()
		}
	}()
}

// agentsRunning are the agents' programs now running.
var agentsRunning sync.Map // *agentProcess to true

// CloseAgents ends every agent when the app closes, giving them a moment to
// sign off. Any still there go with the app.
func CloseAgents() {
	var running []*agentProcess
	agentsRunning.Range(func(p, _ any) bool {
		running = append(running, p.(*agentProcess))
		return true
	})
	for _, p := range running {
		p.close()
	}
	limit := time.After(agentLeaves)
	for _, p := range running {
		select {
		case <-p.gone:
		case <-limit:
			return
		}
	}
}
