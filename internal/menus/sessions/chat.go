package sessions

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

const (
	// messagesShown is about how many messages a chat opens with, and how many
	// each Load earlier adds.
	messagesShown = 40
	// streamPause is how often an answer being written is drawn.
	streamPause = 100 * time.Millisecond
	// idleClaudeChats is how many Claude chats stay open while they wait. Each
	// is a program of about 200 MB; one closed here starts again on the next
	// message. Codex runs all its chats in one program.
	idleClaudeChats = 4
)

// outgoing is a message the user sent that the agent has not been given yet.
type outgoing struct {
	text   string
	images []string
}

// chat is one conversation: what is on screen, and the agent running it, if
// any. Everything is used on the UI thread except what mu guards.
type chat struct {
	p    *page
	key  string // its row in the list
	s    backend.AgentSession
	used time.Time
	// issueTitle is the issue the chat was started about. The list knows a
	// saved chat's issue only by its link.
	issueTitle string

	mu      sync.Mutex
	conn    backend.AgentChat
	turn    int // counts connections, so a closed one's last words are ignored
	jobs    []func()
	running bool
	stream  strings.Builder
	drawing bool

	live      bool // an agent is running it
	working   bool // the agent is answering
	unread    bool // it answered while another chat was open
	waiting   []outgoing
	waitingAt time.Time
	queued    []outgoing // written while the agent works, sent one by one once it stops
	halted    bool       // the user pressed Stop
	status    string
	remoteOn  bool
	remoteURL string
	model     string // the one picked here, "" for the agent's own choice
	branch    string // the one its folder was put on from here

	view     *fyne.Container
	head     *fyne.Container
	foot     *fyne.Container
	scroll   *container.Scroll
	cover    *shell.Cover    // over the messages, for them to fade in
	gliding  *fyne.Animation // on its way to the end
	glideAt  float32
	inset    *shell.ColumnInset
	body     *fyne.Container
	padded   *fyne.Container
	earlier  *fyne.Container
	thread   *thread
	writing  *widget.Label            // the answer being written
	writer   *container.ThemeOverride // writing, shown while there is any
	words    *fyne.Container          // the messages and writing, which can be selected
	picked   *selection
	progress func(active bool, state backend.FetchProgress) bool
	composer *composer
	queue    *fyne.Container // the messages queued, over the box
	sendIt   *widget.Button
	models   *shell.GoldSelect
	wide     float32 // how wide the model picker is drawn: its longest name
	from     int64   // where in the file the first message shown starts

	done bool // in EZ Worklog Enhancement: the agent said it is done

	pasted []string // the pictures sent from here
	temp   []backend.ChatTempFile
	use    backend.ChatUsage // the work its file holds, as last read
	logged int               // minutes logged on its issue
}

func newChat(p *page, s backend.AgentSession) *chat {
	c := &chat{p: p, s: s, used: time.Now(), key: s.Agent + s.ID}
	if s.ID == "" {
		c.key = fmt.Sprintf("new %p", c)
	}
	c.earlier = container.NewVBox()
	c.thread = c.newThread()
	c.writing = widget.NewLabel("")
	c.writing.Wrapping = fyne.TextWrapWord
	c.writer = read(c.writing)
	c.writer.Hide()
	indicator := shell.NewLoadingIndicator()
	c.progress = indicator.ShowProgress
	c.words = container.NewVBox(c.thread.box, c.writer)
	c.picked = newSelection(c.words)
	c.picked.dragged = c.scrollWhileSelecting
	c.body = container.NewVBox(c.earlier, c.picked, indicator.View)
	c.inset = &shell.ColumnInset{}
	c.padded = container.NewPadded(c.body)
	c.scroll = container.NewVScroll(container.New(c.inset, c.padded))
	c.composer = newComposer(p.ui, "Message "+backend.AgentLabel(s.Agent)+". Enter sends, Shift+Enter starts a new line, Ctrl+V pastes an image.",
		2, 10, c.facts, c.send, func() { c.reflow(false) })
	c.composer.named = c.about
	c.composer.edited = c.drawSend
	c.composer.entry.escape = func() bool {
		if !c.working {
			return false
		}
		c.stop()
		return true
	}
	c.picked.box = c.composer.entry
	c.models = shell.NewGoldSelect(nil, nil)
	c.queue = container.NewVBox()
	c.queue.Hide()
	c.cover = shell.NewCover(shell.PanelColor())
	c.head, c.foot = container.NewStack(), container.NewStack()
	c.view = container.New(&chatLayout{inset: c.inset, gap: theme.InnerPadding() + 2}, container.NewStack(shell.NoScrollShadow(c.scroll), c.cover.Rect), c.head, c.foot)
	c.drawFoot()
	c.drawHead()
	return c
}

// newThread is an empty run of messages. An answer offers a worklog only in EZ
// Chats: work on the app itself is not logged.
func (c *chat) newThread() *thread {
	if c.p.app != nil {
		return newThread(c.reflow, nil)
	}
	return newThread(c.reflow, c.worklogOf)
}

// about takes link as the issue the chat is about, unless it has one.
func (c *chat) about(link string) {
	if c.s.IssueURL == "" && link != "" {
		c.s.IssueURL = link
		c.drawHead()
		c.p.findTitles()
	}
}

func (c *chat) facts() backend.PromptFacts {
	return backend.PromptFacts{IssueTitle: backend.OrDefault(c.issueTitle, c.p.issueTitle(c.s.IssueURL)), IssueURL: c.s.IssueURL, Repo: c.s.Repo, Branch: c.s.Branch, Folder: c.s.Dir}
}

// chatLayout floats a chat's heading and its message box over the messages,
// which pass behind both, as a Kanban column's cards pass behind its heading.
type chatLayout struct {
	inset *shell.ColumnInset
	gap   float32
}

func (l *chatLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	head, foot := objects[1].MinSize(), objects[2].MinSize()
	return fyne.NewSize(max(head.Width, foot.Width), head.Height+foot.Height+100)
}

func (l *chatLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	height := func(o fyne.CanvasObject) float32 {
		// Wrapped text knows its height only once it has its width.
		o.Resize(fyne.NewSize(size.Width, o.MinSize().Height))
		h := o.MinSize().Height
		o.Resize(fyne.NewSize(size.Width, h))
		return h
	}
	list, head, foot := objects[0], objects[1], objects[2]
	top, bottom := height(head), height(foot)
	head.Move(fyne.Position{})
	foot.Move(fyne.NewPos(0, max(size.Height-bottom, 0)))
	if t, b := top/2+l.gap, bottom/2+l.gap; t != l.inset.Top || b != l.inset.Bottom {
		l.inset.Top, l.inset.Bottom = t, b
		list.Refresh()
	}
	list.Move(fyne.NewPos(0, top/2))
	list.Resize(fyne.NewSize(size.Width, max(size.Height-top/2-bottom/2, 0)))
}

// divider is a line in these menus: the grey of Kanban's edges, not the app's
// gold, which with a line under every heading and row took over the page.
func divider() fyne.CanvasObject {
	line := canvas.NewRectangle(theme.Color(theme.ColorNameInputBorder))
	line.SetMinSize(fyne.NewSquareSize(1))
	return line
}

// surface is a floating capsule: its own colour, and it takes the clicks that
// would otherwise reach what scrolls behind it.
type surface struct {
	widget.BaseWidget
	content fyne.CanvasObject
}

func capsule(content fyne.CanvasObject) fyne.CanvasObject {
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameOverlayBackground))
	bg.CornerRadius = shell.CellCornerRadius
	bg.StrokeColor, bg.StrokeWidth = theme.Color(theme.ColorNameInputBorder), 1
	s := &surface{content: container.NewStack(bg, container.New(layout.NewCustomPaddedLayout(theme.Padding(), theme.Padding(), theme.InnerPadding(), theme.InnerPadding()), content))}
	s.ExtendBaseWidget(s)
	return s
}

func (s *surface) CreateRenderer() fyne.WidgetRenderer { return widget.NewSimpleRenderer(s.content) }
func (s *surface) Tapped(*fyne.PointEvent)             {}
func (s *surface) Cursor() desktop.Cursor              { return desktop.DefaultCursor }

// atEnd says the last message is in view, so new ones should stay in view.
func (c *chat) atEnd() bool { return c.gliding != nil || c.scroll.Offset.Y >= c.end()-40 }

// end is how far down the messages scroll.
func (c *chat) end() float32 {
	return max(c.scroll.Content.MinSize().Height-c.scroll.Size().Height, 0)
}

// reflow lays the chat out again after something in it changed height, and
// keeps the last message in view if it was.
func (c *chat) reflow(final bool, chain ...fyne.CanvasObject) {
	if c.view == nil {
		return // still being built
	}
	end := c.atEnd()
	c.lay(final, chain...)
	if end && len(chain) == 0 && c.gliding == nil {
		c.scroll.ScrollToBottom()
	}
}

// lay lays the chat out again without moving the messages.
func (c *chat) lay(final bool, chain ...fyne.CanvasObject) {
	all := []fyne.CanvasObject{c.view, c.scroll}
	if outer, ok := c.scroll.Content.(*fyne.Container); ok {
		all = append(all, outer, c.padded, c.body, c.words, c.thread.box)
	}
	shell.Reflow(final, append(all, chain...)...)
	c.picked.changed()
}

// scrollWhileSelecting moves the messages when text is dragged over past their
// top or bottom, by more the further past it the pointer is.
func (c *chat) scrollWhileSelecting(at fyne.Position) {
	y := at.Y - fyne.CurrentApp().Driver().AbsolutePositionForObject(c.scroll).Y
	past := min(y-c.inset.Top, 0) + max(y-(c.scroll.Size().Height-c.inset.Bottom), 0)
	if past != 0 {
		c.scroll.ScrollToOffset(fyne.NewPos(0, c.scroll.Offset.Y+past/2))
	}
}

// settle shows the end of the conversation. Wrapped messages know their
// height only once laid out, so it is laid out twice.
func (c *chat) settle() {
	c.stopGlide()
	c.lay(false)
	c.lay(false)
	c.scroll.ScrollToBottom()
}

// motionTime is how long every motion in the chat menus takes: the messages
// moving up for a new one, that one showing, a chat sliding in for another, a
// row turning gold, the figures fading in or out, the list arriving.
const motionTime = 600 * time.Millisecond

// glide is settle for a chat being read: it moves to the end instead of
// jumping, and gives way when the user scrolls up. It follows the end as it
// moves: an answer being written grows it every tenth of a second, and a glide
// started again each time began fast again each time, so the thread lurched.
// Each frame instead closes the same share of what is left, by the time since
// the last, so the motion eases out wherever the end goes.
func (c *chat) glide() {
	c.lay(false)
	c.lay(false)
	if c.p.open != c || !fyne.CurrentApp().Settings().ShowAnimations() {
		c.stopGlide()
		c.scroll.ScrollToBottom()
		return
	}
	if c.gliding != nil {
		return // it reads the end on every frame
	}
	c.glideAt = c.scroll.Offset.Y
	last := time.Now()
	var move *fyne.Animation
	move = fyne.NewAnimation(4*motionTime, func(p float32) {
		if c.gliding != move {
			return
		}
		end := c.end()
		if at := c.scroll.Offset.Y; at < min(c.glideAt, end)-1 {
			c.stopGlide() // scrolled up
			return
		}
		now := time.Now()
		gap := min(now.Sub(last), glideStall)
		last = now
		c.glideAt += (end - c.glideAt) * float32(1-math.Exp(-float64(gap)/float64(glidePace)))
		if end-c.glideAt < 0.5 || p >= 1 {
			c.glideAt = end
			c.gliding = nil
			move.Stop()
		}
		c.scroll.ScrollToOffset(fyne.NewPos(0, c.glideAt))
	})
	move.Curve = fyne.AnimationLinear
	c.gliding = move
	move.Start()
}

// glidePace is how quickly glide closes on the end: each glidePace it covers
// all but a third of what is left, so it is there in about motionTime.
// glideStall caps one frame's step, so a frame held up does not jump.
const (
	glidePace  = motionTime / 5
	glideStall = 50 * time.Millisecond
)

func (c *chat) stopGlide() {
	if c.gliding != nil {
		c.gliding.Stop()
		c.gliding = nil
	}
}

// change runs f, which adds to the messages, and follows the end if it showed.
func (c *chat) change(f func()) {
	end := c.atEnd()
	f()
	// Laid out, not refreshed: refreshing redrew every message on screen, a
	// fifth of a frame's time for a long chat, each time an answer grew.
	c.lay(false)
	if end {
		c.glide()
	}
}

// add shows a new message, which fades in, unless now says it takes the place
// of one already on screen.
func (c *chat) add(m backend.ChatMessage, images []string, now bool) {
	had := len(c.thread.box.Objects)
	c.thread.add(m, images)
	if now || c.p.open != c {
		return
	}
	for i := had; i < len(c.thread.box.Objects); i++ {
		c.thread.box.Objects[i] = shell.FadeIn(c.thread.box.Objects[i], shell.PanelColor(), motionTime)
	}
}

func (c *chat) drawHead() {
	title := widget.NewLabelWithStyle(c.title(), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	title.Truncation = fyne.TextTruncateEllipsis
	about := []string{backend.AgentLabel(c.s.Agent)}
	for _, part := range []string{c.s.Repo, c.s.Branch} {
		if part != "" && part != "HEAD" {
			about = append(about, part)
		}
	}
	c.drawSend()
	tools := container.NewHBox()
	switch {
	case c.s.Missing:
	case c.remoteOn:
		tools.Add(container.NewCenter(shell.NewTipCaption(shell.OutlineTag("Remote on", widgets.LogoGold),
			"Carry this chat on from your phone or a browser", c.openRemote)))
	case !c.live && !c.p.ui.Cfg.AgentRemoteOff:
		tools.Add(widget.NewButton("Go remote", c.goRemote))
	}
	if c.s.ID != "" && !c.s.Missing {
		open := widget.NewButton("Open in terminal", c.openTerminal)
		if !c.idle() {
			open.Disable()
		}
		tools.Add(open)
	}
	if c.wantsBranch() {
		branch := widget.NewButton("Create branch", c.askBranch)
		if !c.idle() {
			branch.Disable()
		}
		tools.Add(shell.GitHubButton(branch))
	}
	if c.s.IssueURL != "" {
		tools.Add(widget.NewButton("Open issue", func() { shell.OpenLink(c.s.IssueURL) }))
	}
	bars := container.NewThemeOverride(widget.NewIcon(barsIcon), widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: widgets.LogoGold})
	tools.Add(container.NewCenter(shell.NewTipCaption(container.NewGridWrap(fyne.NewSquareSize(22), bars),
		"Show or hide the limits and this chat's figures", c.p.toggleFigures)))
	head := container.NewBorder(nil, nil, nil, container.NewCenter(tools),
		container.New(layout.NewCustomPaddedVBoxLayout(-theme.InnerPadding()), title, muted(caption(strings.Join(about, "  ·  "), false))))
	c.head.Objects = []fyne.CanvasObject{capsule(head)}
	c.head.Refresh()
	c.lay(false) // the messages start below it, whatever its height
	if c.p.open == c {
		c.p.figures.draw()
	}
}

func (c *chat) title() string {
	return backend.OrDefault(c.s.Title, "New chat")
}

func (c *chat) drawFoot() {
	if c.s.Missing {
		gone := widget.NewLabel("The folder this chat ran in is gone, so it can be read but not carried on: " + c.s.Dir)
		gone.Wrapping = fyne.TextWrapWord
		c.foot.Objects = []fyne.CanvasObject{capsule(gone)}
	} else {
		c.sendIt = widget.NewButton(c.sendLabel(), c.sendOrStop)
		c.foot.Objects = []fyne.CanvasObject{capsule(container.NewVBox(c.queue,
			c.composer.view(container.New(atLeast{&c.wide}, container.NewVBox(c.sendIt, c.models)))))}
	}
	c.drawModels()
}

// drawModels lists the models the agent offers, once it has said them, with the
// one that answers picked.
func (c *chat) drawModels() {
	var models []backend.AgentModel
	if plan := c.p.figures.plans[c.s.Agent]; plan != nil {
		models = plan.Models
	}
	picked := slices.IndexFunc(models, func(m backend.AgentModel) bool { return m.ID == c.model })
	if picked < 0 && c.s.Agent == backend.AgentCodex { // it goes on with the one the chat had
		picked = slices.IndexFunc(models, func(m backend.AgentModel) bool { return c.use.Model != "" && m.Model == c.use.Model })
	}
	if picked < 0 {
		picked = slices.IndexFunc(models, func(m backend.AgentModel) bool { return m.Default })
	}
	c.models.OnChanged = nil
	c.models.Options = nil
	for _, m := range models {
		c.models.Options = append(c.models.Options, m.Name)
	}
	c.models.PlaceHolder = "Model"
	c.models.Selected = ""
	if picked >= 0 {
		c.models.Selected = models[picked].Name
	}
	c.models.OnChanged = func(name string) {
		if i := slices.Index(c.models.Options, name); i >= 0 && i < len(models) {
			c.setModel(models[i].ID)
		}
	}
	c.wide = 0
	for _, name := range c.models.Options {
		c.wide = max(c.wide, fyne.MeasureText(name, theme.TextSize(), fyne.TextStyle{}).Width)
	}
	if c.wide > 0 { // the words, their padding and the arrow
		c.wide = min(c.wide+3*theme.InnerPadding()+theme.IconInlineSize()+3*theme.Padding(), 300)
	}
	c.models.Refresh()
	shell.ShowIf(c.models, len(models) > 0)
	c.foot.Refresh()
}

// setModel changes the model that answers. A chat no agent is running takes it
// when one starts.
func (c *chat) setModel(model string) {
	c.model = model
	c.serial(func() {
		if conn := c.connection(); conn != nil {
			if err := conn.SetModel(model); err != nil {
				post(func() { c.note("The model did not change: " + err.Error()) })
			}
		}
	})
}

// setStatus shows what the agent is doing under the last message; blank hides it.
func (c *chat) setStatus(text string) {
	c.status = text
	c.drawStatus()
}

func (c *chat) drawStatus() {
	// The bar moves only in the chat on screen.
	c.change(func() { c.progress(c.status != "" && c.p.open == c, backend.FetchProgress{Stage: c.status}) })
}

func (c *chat) note(text string) {
	c.change(func() { c.add(backend.ChatMessage{Role: backend.RoleNote, Text: text}, nil, false) })
}

// load reads the end of a saved conversation.
func (c *chat) load() {
	if c.s.Path == "" {
		return
	}
	var messages []backend.ChatMessage
	var from int64
	session := c.s
	c.p.ui.Async(func() (err error) {
		messages, from, err = backend.ReadTranscript(session, -1, messagesShown)
		return err
	}, func() {
		c.p.whenStill(func() { c.loaded(messages, from) })
	})
}

// loaded shows the messages load read.
func (c *chat) loaded(messages []backend.ChatMessage, from int64) {
	if c.live || c.working || len(c.waiting) > 0 {
		return // it moved on meanwhile
	}
	c.thread.box.Objects, c.thread.run = nil, nil
	c.picked.clear()
	for _, m := range messages {
		c.thread.add(m, nil)
		c.heard(m)
	}
	c.from = from
	c.drawHead()
	// The app's own writing, up to when its agent left, is no warning.
	elsewhere := c.s.Updated.After(c.p.left[c.s.Agent+c.s.ID].Add(5 * time.Second))
	if elsewhere && time.Since(c.s.Updated) < 5*time.Minute && !c.s.Missing {
		c.thread.add(backend.ChatMessage{Role: backend.RoleNote,
			Text: "This chat changed a moment ago. If it is still open in a terminal, close it there before writing here."}, nil)
	}
	c.drawEarlier()
	c.body.Refresh()
	c.settle()
	if c.p.open == c {
		c.cover.Lift(motionTime)
	}
}

func (c *chat) drawEarlier() {
	c.earlier.Objects = nil
	if c.from > 0 {
		c.earlier.Add(container.NewCenter(widget.NewButton("Load earlier", c.loadEarlier)))
	}
	c.earlier.Refresh()
}

// loadEarlier adds the messages before the first one shown, leaving what is on
// screen where it is.
func (c *chat) loadEarlier() {
	var messages []backend.ChatMessage
	var from int64
	session, end := c.s, c.from
	c.p.ui.Async(func() (err error) {
		messages, from, err = backend.ReadTranscript(session, end, messagesShown)
		return err
	}, func() {
		if c.from != end {
			return // pressed twice
		}
		c.picked.clear()
		older := c.newThread()
		for _, m := range messages {
			older.add(m, nil)
		}
		before := c.scroll.Content.MinSize().Height
		c.thread.box.Objects = append(append([]fyne.CanvasObject(nil), older.box.Objects...), c.thread.box.Objects...)
		c.from = from
		c.drawEarlier()
		c.body.Refresh()
		c.reflow(false)
		c.reflow(false)
		c.scroll.ScrollToOffset(fyne.NewPos(0, c.scroll.Offset.Y+c.scroll.Content.MinSize().Height-before))
	})
}

// ---- talking to the agent ----

// send gives the agent the message in the box, or, while it is working on
// another, queues it for when it stops.
func (c *chat) send() {
	text, images, ok := c.composer.take()
	if !ok {
		return
	}
	if c.busy() {
		c.queued = append(c.queued, outgoing{text, images})
		c.drawQueue()
		c.drawHead()
		return
	}
	c.submit(text, images)
}

// busy says the agent is working, or about to: a message sent now would land
// in the middle of an answer.
func (c *chat) busy() bool { return c.working || len(c.waiting) > 0 }

// sendLabel is what the button beside the box does: send, queue the message
// while the agent works, or, with nothing written, stop the agent.
func (c *chat) sendLabel() string {
	switch {
	case c.working && c.composer.empty():
		return "Stop"
	case c.busy():
		return "Queue"
	}
	return "Send"
}

func (c *chat) sendOrStop() {
	if c.sendLabel() == "Stop" {
		c.stop()
		return
	}
	c.send()
}

// drawSend names the button for what it does now.
func (c *chat) drawSend() {
	if c.sendIt != nil && c.sendIt.Text != c.sendLabel() {
		c.sendIt.SetText(c.sendLabel())
	}
}

// drawQueue lists the queued messages over the box: each can be sent at once,
// into the answer being written, taken back to edit, or dropped.
func (c *chat) drawQueue() {
	c.queue.Objects = nil
	for i, m := range c.queued {
		text := firstLine(m.text)
		if n := len(m.images); n > 0 {
			text = strings.TrimSpace(fmt.Sprintf("%s  (%d image%s)", text, n, shell.Plural(n)))
		}
		line := widget.NewLabel(text)
		line.Truncation = fyne.TextTruncateEllipsis
		now := widget.NewButton("Send now", func() {
			c.dequeue(i)
			c.submit(m.text, m.images)
			c.composer.focus()
		})
		edit := widget.NewButton("Edit", func() {
			c.dequeue(i)
			c.composer.restore(m.text, m.images)
		})
		drop := shell.FadeDeleteIcon(func() {
			c.dequeue(i)
			c.composer.focus()
		})
		queued := caption("Queued", false)
		queued.Truncation = fyne.TextTruncateOff
		c.queue.Add(container.NewBorder(nil, nil, container.NewCenter(muted(queued)),
			container.NewHBox(now, edit, container.NewCenter(drop)), line))
	}
	shell.ShowIf(c.queue, len(c.queued) > 0)
	c.queue.Refresh()
	c.foot.Refresh()
	c.reflow(false)
}

func (c *chat) dequeue(i int) {
	if i < len(c.queued) {
		c.queued = slices.Delete(c.queued, i, i+1)
	}
	c.drawQueue()
	c.drawHead()
}

// sendNext gives the agent the first queued message, once it has stopped.
func (c *chat) sendNext() {
	m := c.queued[0]
	c.dequeue(0)
	c.submit(m.text, m.images)
}

// returnQueue puts the queued messages back in the box when the agent stopped
// short of them: pressed Stop, failed or closed.
func (c *chat) returnQueue() {
	if len(c.queued) == 0 {
		return
	}
	text, images := joinMessages(c.queued)
	c.queued = nil
	c.drawQueue()
	c.composer.restore(text, images)
}

// submit shows the message and gives it to the agent, or keeps it until fewer
// chats are working.
func (c *chat) submit(text string, images []string) {
	c.add(backend.ChatMessage{Role: backend.RoleUser, Text: text, Images: len(images)}, images, false)
	c.body.Refresh()
	c.glide()
	c.about(backend.FirstIssueURL(text))
	if c.s.Title == "" {
		c.s.Title = firstLine(text)
	}
	if len(c.waiting) == 0 {
		c.waitingAt = time.Now()
	}
	c.waiting = append(c.waiting, outgoing{text, images})
	c.pasted = append(c.pasted, images...)
	c.done = false
	pump(c.p.ui)
	c.drawHead()
	c.p.drawList()
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if r := []rune(line); len(r) > 80 {
		line = string(r[:80]) + "…"
	}
	return line
}

// deliver gives the agent every message waiting, starting it first if needed.
func (c *chat) deliver() {
	messages := c.waiting
	c.waiting = nil
	c.used = time.Now()
	if !c.working {
		c.working = true
		if c.live {
			c.setStatus("Sending")
		} else {
			c.setStatus("Starting " + backend.AgentLabel(c.s.Agent))
		}
	}
	options := c.options()
	c.serial(func() {
		for i, m := range messages {
			conn, turn, err := c.connect(options)
			if err == nil {
				err = conn.Send(m.text, m.images)
			}
			if err != nil {
				left := messages[i:]
				post(func() {
					if turn == c.currentTurn() {
						c.stopped()
					}
					c.note("Not sent: " + err.Error())
					// What was queued after goes back with it, ahead of anything
					// written since.
					all := append(slices.Clone(left), c.queued...)
					c.queued = nil
					c.drawQueue()
					c.composer.restore(joinMessages(all))
					c.p.changed()
				})
				return
			}
		}
	})
}

// joinMessages is several unsent messages as one, to put back in the box.
func joinMessages(messages []outgoing) (string, []string) {
	var texts, images []string
	for _, m := range messages {
		if m.text != "" {
			texts = append(texts, m.text)
		}
		images = append(images, m.images...)
	}
	return strings.Join(texts, "\n\n"), images
}

func (c *chat) options() backend.ChatOptions {
	o := backend.ChatOptions{Agent: c.s.Agent, SessionID: c.s.ID, Dir: c.s.Dir,
		Model: c.model, Limited: c.p.ui.Cfg.AgentLimited, Remote: !c.p.ui.Cfg.AgentRemoteOff}
	if c.p.app != nil {
		o.Brief = backend.EnhancementBrief
	}
	return o
}

// heard notes whether m, the latest message, says the app's enhancement is done.
func (c *chat) heard(m backend.ChatMessage) {
	switch m.Role {
	case backend.RoleAgent:
		c.done = c.p.app != nil && backend.SaysEnhancementDone(m.Text)
	case backend.RoleUser:
		c.done = false
	}
}

// serial runs jobs one after another off the UI thread: starting an agent and
// writing to it can both take a moment.
func (c *chat) serial(job func()) {
	if shell.RunAsyncInline {
		job()
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.jobs = append(c.jobs, job)
	if c.running {
		return
	}
	c.running = true
	go func() {
		for {
			c.mu.Lock()
			if len(c.jobs) == 0 {
				c.running = false
				c.mu.Unlock()
				return
			}
			next := c.jobs[0]
			c.jobs = c.jobs[1:]
			c.mu.Unlock()
			next()
		}
	}()
}

// post runs f on the UI thread.
func post(f func()) {
	defer func() { _ = recover() }() // the app may be closing
	fyne.Do(f)
}

func (c *chat) currentTurn() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turn
}

func (c *chat) connection() backend.AgentChat {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn
}

// connect is the running agent, started if there is none. Off the UI thread.
func (c *chat) connect(o backend.ChatOptions) (backend.AgentChat, int, error) {
	c.mu.Lock()
	if c.conn != nil {
		defer c.mu.Unlock()
		return c.conn, c.turn, nil
	}
	c.turn++
	turn := c.turn
	c.mu.Unlock()
	conn, err := backend.StartAgentChat(o, func(e backend.ChatEvent) { c.hear(turn, e) })
	if err != nil {
		return nil, turn, err
	}
	c.mu.Lock()
	c.conn = conn
	c.mu.Unlock()
	post(func() {
		if turn == c.currentTurn() && c.connection() != nil {
			c.live = true
			c.drawHead()
		}
	})
	return conn, turn, nil
}

// hear takes what the agent reports, on the agent's goroutine.
func (c *chat) hear(turn int, e backend.ChatEvent) {
	c.mu.Lock()
	if turn != c.turn {
		c.mu.Unlock()
		return
	}
	switch e.Kind {
	case backend.ChatDelta:
		c.stream.WriteString(e.Text)
		if c.drawing {
			c.mu.Unlock()
			return
		}
		c.drawing = true
		c.mu.Unlock()
		draw := func() { post(func() { c.drawStream(turn) }) }
		if shell.RunAsyncInline {
			draw()
		} else {
			time.AfterFunc(streamPause, draw)
		}
		return
	case backend.ChatEntry, backend.ChatTurnEnd:
		c.stream.Reset() // what was being written is now in the finished message
	case backend.ChatClosed:
		c.stream.Reset()
		c.conn = nil
	}
	c.mu.Unlock()
	post(func() {
		if turn == c.currentTurn() {
			c.handle(e)
		}
	})
}

func (c *chat) drawStream(turn int) {
	c.mu.Lock()
	c.drawing = false
	text := c.stream.String()
	stale := turn != c.turn
	c.mu.Unlock()
	if stale || text == "" {
		return
	}
	c.startedAlone()
	if c.p.open != c {
		return // drawn when it is opened, or finished by then
	}
	c.change(func() {
		c.writer.Show()
		c.writing.SetText(text)
	})
}

// startedAlone marks a chat working that was not asked from here: a message
// from the user's phone, or an agent carrying on by itself.
func (c *chat) startedAlone() {
	if !c.working {
		c.working = true
		c.drawHead()
		c.p.drawList()
	}
}

func (c *chat) handle(e backend.ChatEvent) {
	switch e.Kind {
	case backend.ChatStarted:
		if e.Text != "" && c.s.ID != e.Text {
			c.s.ID = e.Text
			c.drawHead()
			c.p.drawList()
		}
	case backend.ChatStatus:
		c.startedAlone()
		c.setStatus(e.Text)
	case backend.ChatEntry:
		if e.Message.Role != backend.RoleNote {
			c.startedAlone()
		}
		c.change(func() {
			written := e.Message.Role == backend.RoleAgent && c.writer.Visible()
			c.writer.Hide()
			c.writing.SetText("")
			c.add(e.Message, nil, written)
		})
		c.heard(e.Message)
	case backend.ChatTurnEnd:
		halted := c.halted
		c.stopped()
		if e.Err != nil {
			c.note(e.Err.Error())
		}
		c.unread = c.p.open != c
		if len(c.queued) > 0 {
			if halted || e.Err != nil {
				c.returnQueue()
			} else {
				c.sendNext() // before anything hears the chat stopped
			}
		}
		c.p.changed()
	case backend.ChatRemote:
		if !c.working {
			c.setStatus("")
		}
		c.remoteOn, c.remoteURL = e.On, e.URL
		if e.Err != nil {
			c.note("Remote control is off: " + e.Err.Error())
		}
		c.drawHead()
	case backend.ChatModel:
		c.model = ""
		c.drawModels()
		c.note("The model did not change: " + e.Err.Error())
	case backend.ChatClosed:
		c.ended()
		if e.Err != nil {
			c.note(e.Err.Error())
		}
		c.returnQueue()
		c.p.changed()
	}
}

// stopped settles the chat once the agent is waiting for the user.
func (c *chat) stopped() {
	c.working = false
	c.halted = false
	c.used = time.Now()
	c.writer.Hide()
	c.writing.SetText("")
	c.setStatus("")
	c.drawHead()
}

// ended settles the chat once no agent is running it.
func (c *chat) ended() {
	if c.live {
		c.p.left[c.s.Agent+c.s.ID] = time.Now()
	}
	c.live, c.remoteOn, c.remoteURL = false, false, ""
	c.stopped()
}

func (c *chat) stop() {
	c.halted = true
	c.setStatus("Stopping")
	c.serial(func() {
		if conn := c.connection(); conn != nil {
			if err := conn.Stop(); err != nil {
				post(func() { c.p.ui.Errf(err) })
			}
		}
	})
}

// setRemote turns remote control on or off in a chat an agent is running.
func (c *chat) setRemote(on bool) {
	c.serial(func() {
		if conn := c.connection(); conn != nil {
			if err := conn.SetRemote(on); err != nil {
				post(func() { c.note("Remote control did not change: " + err.Error()) })
			}
		}
	})
}

// close ends the agent and keeps the conversation. then runs on the UI thread.
func (c *chat) close(then func()) {
	c.serial(func() {
		c.mu.Lock()
		conn := c.conn
		c.conn = nil
		c.turn++
		c.stream.Reset()
		c.mu.Unlock()
		if conn != nil {
			conn.Close()
		}
		post(func() {
			c.ended()
			if then != nil {
				then()
			}
		})
	})
}

// openTerminal hands the conversation to a terminal. The app lets go of it
// first: two programs writing one conversation would split it.
func (c *chat) openTerminal() {
	options := c.options()
	c.close(func() {
		if err := backend.OpenChatInTerminal(options); err != nil {
			c.p.ui.Errf(err)
			return
		}
		c.note("Carried on in a terminal. Close it there before writing here again.")
	})
}

// goRemote starts the agent without a message, so the chat can be reached.
func (c *chat) goRemote() {
	options := c.options()
	options.Remote = true
	c.setStatus("Connecting remote control")
	c.serial(func() {
		if _, _, err := c.connect(options); err != nil {
			post(func() {
				c.setStatus("")
				c.note("Not connected: " + err.Error())
			})
		}
	})
}

// openRemote opens the chat's page, or for Codex, which has none, the code
// that pairs a phone.
func (c *chat) openRemote() {
	if c.remoteURL != "" {
		shell.OpenLink(c.remoteURL)
		return
	}
	ui := c.p.ui
	var code string
	var until time.Time
	ui.Async(func() (err error) {
		code, until, err = backend.CodexPairingCode()
		if err == nil && code == "" {
			err = errors.New("Codex gave no pairing code")
		}
		return err
	}, func() {
		big := widget.NewLabelWithStyle(code, fyne.TextAlignCenter, fyne.TextStyle{Bold: true, Monospace: true})
		big.SizeName = theme.SizeNameHeadingText
		big.Selectable = true
		about := widget.NewLabel("Enter this code in the ChatGPT app to pair a new phone. One already paired shows this computer without it. Give it to nobody: whoever has it can run commands here.")
		about.Wrapping = fyne.TextWrapWord
		body := container.NewVBox(about, big)
		if !until.IsZero() {
			body.Add(widget.NewLabelWithStyle(fmt.Sprintf("Works until %s", until.Local().Format("15:04")), fyne.TextAlignCenter, fyne.TextStyle{}))
		}
		var popup *widget.PopUp
		popup = ui.ShowConfirmation("Pair a phone with Codex", body,
			shell.DialogButtons(widget.NewButton("Close", func() { shell.ClosePopUp(popup) })))
	})
}

// atLeast stacks its objects, no narrower than *width: the Send column is as
// wide as the model picker needs to show its longest name.
type atLeast struct{ width *float32 }

func (a atLeast) MinSize(objects []fyne.CanvasObject) fyne.Size {
	size := layout.NewStackLayout().MinSize(objects)
	return fyne.NewSize(max(size.Width, *a.width), size.Height)
}

func (a atLeast) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	layout.NewStackLayout().Layout(objects, size)
}
