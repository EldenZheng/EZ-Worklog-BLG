package shell

import (
	"fmt"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
)

// hasChatIcon is the filled bubble of an issue that has a chat, startChatIcon the
// outlined one with a plus of an issue that has none. Both in the app's gold.
var (
	hasChatIcon   = fyne.NewStaticResource("chat.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path fill="#cda236" d="M20 2H4c-1.1 0-2 .9-2 2v18l4-4h14c1.1 0 2-.9 2-2V4c0-1.1-.9-2-2-2z"/></svg>`))
	startChatIcon = fyne.NewStaticResource("chat-start.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path fill="#cda236" d="M20 2H4c-1.1 0-2 .9-2 2v18l4-4h14c1.1 0 2-.9 2-2V4c0-1.1-.9-2-2-2zm0 14H5.17L4 17.17V4h16v12z"/><path fill="#cda236" d="M13 5.5h-2V9H7.5v2H11v3.5h2V11h3.5V9H13V5.5z"/></svg>`))
)

// ChatIcon stands on an issue's card: it opens the chat held about the issue,
// or starts one. It keeps the card it is on lit, and says which it does in a
// tooltip.
type ChatIcon struct {
	widget.BaseWidget
	ui     *UI
	issue  SessionIssue
	icon   *widget.Icon
	parent func(on bool)
	state  tipState
	// Leaving, if set, runs first when it is pressed: a popup it is in closes.
	Leaving func()
}

// ChatIcon is the chat button for issue, a link or an owner/repo#number. It is
// nil when that names no issue.
func (ui *UI) ChatIcon(title, issue string) fyne.CanvasObject {
	if Hooks.OpenChat == nil || Hooks.HasChat == nil {
		return nil
	}
	link := issue
	if backend.IssueURLRef(link) == "" {
		owner, repo, num, err := backend.SplitIssue(issue)
		if err != nil {
			return nil
		}
		link = fmt.Sprintf("https://github.com/%s/%s/issues/%d", owner, repo, num)
	}
	c := &ChatIcon{ui: ui, issue: SessionIssue{Title: title, URL: link}, icon: widget.NewIcon(startChatIcon)}
	c.ExtendBaseWidget(c)
	return c
}

// WithChatIcon is content with the chat button for issue at its right.
func (ui *UI) WithChatIcon(content fyne.CanvasObject, title, issue string) fyne.CanvasObject {
	icon := ui.ChatIcon(title, issue)
	if icon == nil {
		return content
	}
	return container.NewBorder(nil, nil, nil, container.NewCenter(icon), content)
}

// Has says there is a chat about the issue.
func (c *ChatIcon) Has() bool { return Hooks.HasChat(c.ui, c.issue.URL) }

// draw shows whether there is a chat.
func (c *ChatIcon) draw() {
	want := startChatIcon
	if c.Has() {
		want = hasChatIcon
	}
	if c.icon.Resource != want {
		c.icon.SetResource(want)
	}
}

// chatIcons are the chat buttons with something drawn.
var chatIcons sync.Map // *ChatIcon to true

// RefreshChatIcons redraws the chat buttons once the chats there are changed.
func RefreshChatIcons() {
	chatIcons.Range(func(c, _ any) bool {
		c.(*ChatIcon).draw()
		return true
	})
}

func (c *ChatIcon) CreateRenderer() fyne.WidgetRenderer {
	c.draw()
	chatIcons.Store(c, true)
	return &chatIconRenderer{WidgetRenderer: widget.NewSimpleRenderer(container.NewGridWrap(fyne.NewSquareSize(18), c.icon)), c: c}
}

type chatIconRenderer struct {
	fyne.WidgetRenderer
	c *ChatIcon
}

func (r *chatIconRenderer) Destroy() {
	chatIcons.Delete(r.c)
	r.WidgetRenderer.Destroy()
}

// SetHoverParent says what to keep lit while the pointer is on the button.
func (c *ChatIcon) SetHoverParent(f func(on bool)) { c.parent = f }

func (*ChatIcon) Cursor() desktop.Cursor { return desktop.PointerCursor }

func (c *ChatIcon) MouseIn(*desktop.MouseEvent) {
	if c.parent != nil {
		c.parent(true)
	}
	text := "Start a chat"
	if c.Has() {
		text = "Open the chat"
	}
	c.state.show(c, text)
}

func (*ChatIcon) MouseMoved(*desktop.MouseEvent) {}

// MouseOut also comes as the tooltip rises and takes the pointer; the button
// is let go when that closes instead.
func (c *ChatIcon) MouseOut() {
	if c.state.tip == nil && c.parent != nil {
		c.parent(false)
	}
}

func (c *ChatIcon) hideTitle() {
	if c.state.hide(c) && c.parent != nil {
		c.parent(false)
	}
}

func (c *ChatIcon) Tapped(*fyne.PointEvent) {
	c.hideTitle()
	if c.Leaving != nil {
		c.Leaving()
	}
	Hooks.OpenChat(c.ui, c.issue)
}
