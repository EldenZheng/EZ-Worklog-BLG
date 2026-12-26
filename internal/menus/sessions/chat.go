package sessions

import (
	"errors"
	"fmt"
	"image/color"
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
	earlier string // the chat it goes on from, until a message has taken it along
	turn    int    // counts connections, so a closed one's last words are ignored
	jobs    []func()
	running bool
	stream  strings.Builder
	drawing bool

	live       bool           // an agent is running it
	working    bool           // the agent is answering
	finishWork func()         // releases this turn's share of the taskbar indicator
	work       *shell.WorkBar // its row in the list, marked while working
	unread     bool           // it answered while another chat was open
	waiting    []outgoing
	waitingAt  time.Time
	queued     []*queuedMessage // sent one by one once the agent stops
	halted     bool             // the user pressed Stop
	status     string
	remoteOn   bool
	remoteURL  string
	model      string // the one picked here, "" for the agent's own choice
	unsaid     bool   // Claude resumed it before its models were known, so on whichever it last had
	effort     string // how hard it thinks, as picked here; "" for the user's setting
	saidEffort string // what the agent said it thinks at when it started
	branch     string // the one its folder was put on from here
	terminal   bool   // a terminal may be running it: opened from here, or the file changed lately

	view       *fyne.Container
	layout     *chatLayout
	head       *fyne.Container
	headState  chatHeadState
	foot       *fyne.Container
	scroll     *container.Scroll
	cover      *shell.Cover    // over the messages, for them to fade in
	gliding    *fyne.Animation // on its way to the end
	glideAt    float32
	inset      *chatTranscriptInset
	body       *fyne.Container
	padded     *fyne.Container
	older      *fyne.Container // the button that loads the messages before
	thread     *thread
	writing    *widget.Label            // the answer being written
	writer     *container.ThemeOverride // writing, shown while there is any
	words      *fyne.Container          // the messages and writing, which can be selected
	picked     *selection
	strip      loadingStrip // what the agent is doing, under the last message
	composer   *composer
	queue      *composerSection
	queueRows  *fyne.Container
	queueHover *shell.HoverTrack
	queueArea  *shell.Fold
	sendIt     *widget.Button
	sendWidth  float32
	models     *shell.GoldSelect
	efforts    *shell.GoldSelect
	wide       float32 // how wide Send and the pickers are drawn (see pickersWide)
	from       int64   // where in the file the first message shown starts
	loadedOnce bool
	questions  *fyne.Container // live questions, outside the selectable transcript
	prompts    []*backend.ChatPrompt
	side       sideExchange

	done  bool            // in EZ Worklog Enhancement: the agent said it is done
	spent bool            // its agent's usage ran out on the last message
	carry *fyne.Container // how it goes on then: by itself, or with the other agent
	// carries is what carry says, resets when the limit resets, zero while
	// unknown, and wait is set while the chat waits for that (limit_wait.go).
	carries string
	resets  time.Time
	wait    *limitWait

	pasted []string // the pictures sent from here
	temp   []backend.ChatTempFile
	use    backend.ChatUsage // the work its file holds, as last read
	logged int               // minutes logged on its issue
}

// loadingStrip is the app's loading strip (shell.NewLoadingIndicator).
type loadingStrip interface {
	ShowProgress(active bool, state backend.FetchProgress) bool
	Leave() bool
}

func newChat(p *page, s backend.AgentSession) *chat {
	c := &chat{p: p, s: s, used: time.Now(), key: s.Agent + s.ID, work: shell.NewWorkBar()}
	if s.ID == "" {
		c.key = fmt.Sprintf("new %p", c)
	}
	c.older, c.carry = container.NewVBox(), container.NewVBox()
	c.carry.Hide()
	c.thread = c.newThread()
	c.writing = widget.NewLabel("")
	c.writing.Wrapping = fyne.TextWrapWord
	c.writer = read(writingBubble(c.writing))
	c.writer.Hide()
	strip := shell.NewLoadingIndicator()
	strip.Follow(func(bool) { c.reflow(false) })
	c.strip = strip
	c.words = container.NewVBox(c.thread.box, c.writer)
	c.picked = newSelection(c.words)
	c.picked.dragged = c.scrollWhileSelecting
	c.questions = container.NewVBox()
	c.questions.Hide()
	c.body = container.NewVBox(c.older, c.picked, c.questions, c.carry, strip.View)
	c.inset = &chatTranscriptInset{}
	c.padded = container.NewPadded(c.body)
	c.scroll = container.NewVScroll(container.New(c.inset, c.padded))
	c.composer = newComposer(p.ui, "Message "+backend.AgentLabel(s.Agent)+". Enter sends, Shift+Enter starts a new line, Ctrl+V pastes an image. /btw asks a side question.",
		2, 10, c.facts, c.sendFromEntry, func() { c.reflowFooter(false) })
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
	c.efforts = shell.NewGoldSelect(nil, nil)
	c.queue = newComposerSection("Queued", func() { c.reflowFooter(false) })
	c.queueRows = container.New(layout.NewCustomPaddedVBoxLayout(0))
	c.queueHover = shell.NewHoverTrack()
	c.queue.body.Add(c.queueHover.Layer(c.queueRows))
	c.queueArea = shell.NewFold(c.queue.view, false)
	c.queueArea.Duration = motionTime
	c.cover = shell.NewCover(shell.PanelColor())
	c.head, c.foot = container.NewStack(), container.NewStack()
	c.layout = &chatLayout{chat: c, gap: theme.InnerPadding() + 2}
	c.view = container.New(c.layout, container.NewStack(shell.NoScrollShadow(c.scroll), c.cover.Rect), c.head, c.foot)
	c.drawFoot()
	c.drawHead()
	return c
}

// newThread is an empty run of messages. An answer offers a worklog only in EZ
// Chats: work on the app itself is not logged.
func (c *chat) newThread() *thread {
	t := newThread(c.reflow)
	t.ui = c.p.ui
	t.keep = c.keepPaths
	if c.p.app == nil {
		t.log = c.worklogOf
	}
	return t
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
// Their scroll bar runs between the two.
type chatLayout struct {
	chat   *chat
	footer *fyne.Container
	gap    float32
	end    float32 // the end of the last fully laid-out transcript
}

const minTranscriptHeight = 100

func (l *chatLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	head, foot := objects[1].MinSize(), objects[2].MinSize()
	return fyne.NewSize(max(head.Width, foot.Width), head.Height+foot.Height+minTranscriptHeight)
}

func (l *chatLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if size.Width <= 0 || size.Height <= 0 {
		return
	}
	c := l.chat
	at, wasEnd, oldView := c.scroll.Offset.Y, l.end, c.scroll.Size()
	height := func(o fyne.CanvasObject) float32 {
		// Wrapped text knows its height only once it has its width.
		o.Resize(fyne.NewSize(size.Width, o.MinSize().Height))
		h := o.MinSize().Height
		o.Resize(fyne.NewSize(size.Width, h))
		return h
	}
	list, head, foot := objects[0], objects[1], objects[2]
	top := height(head)
	var bottom float32
	if l.footer != nil {
		footer := l.footer.Layout.(*chatFooterLayout)
		padding := 2 * theme.Padding()
		width := max(size.Width-2*theme.InnerPadding(), 0)
		c.composer.fitChips(width, size.Height)
		available := size.Height - top
		room := max(foot.MinSize().Height, min(available/2, available-minTranscriptHeight))
		bottom = footer.fit(width, room-padding) + padding
		foot.Resize(fyne.NewSize(size.Width, bottom))
		// When the footer stays the same size, its editor and scroll can still
		// trade room as the queue folds or the draft changes.
		l.footer.Layout.Layout(l.footer.Objects, l.footer.Size())
	} else {
		bottom = height(foot)
	}
	head.Move(fyne.Position{})
	foot.Move(fyne.NewPos(0, max(size.Height-bottom, 0)))
	t, b := top/2+l.gap, bottom/2+l.gap
	insetChanged := t != c.inset.Top || b != c.inset.Bottom
	c.inset.Top, c.inset.Bottom = t, b
	list.Move(fyne.NewPos(0, top/2))
	list.Resize(fyne.NewSize(size.Width, max(size.Height-top/2-bottom/2, 0)))
	// Measure at the new width, then settle the wrapped height. The scroll can
	// clamp its offset mid-layout, so restore it only after both are known.
	shell.Reflow(false, c.scroll, c.scroll.Content, c.padded, c.body, c.words, c.thread.box)
	shell.Reflow(false, c.scroll)
	l.end = c.end()
	if oldView.Height > 0 && (insetChanged || oldView != c.scroll.Size()) && at >= wasEnd-1 {
		at = l.end
	}
	if insetChanged {
		shell.InsetScrollBar(c.scroll, t, b)
	}
	c.scroll.ScrollToOffset(fyne.NewPos(0, min(at, l.end)))
	if l.end != wasEnd {
		shell.Reflow(true, c.scroll)
	}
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
func (c *chat) atEnd() bool {
	if c.gliding != nil {
		if c.scroll.Offset.Y >= min(c.glideAt, c.layout.end)-1 {
			return true
		}
		c.stopGlide()
	}
	return c.scroll.Offset.Y >= c.layout.end-1
}

// end is how far down the messages scroll.
func (c *chat) end() float32 {
	return max(c.scroll.Content.MinSize().Height-c.scroll.Size().Height, 0)
}

// reflow lays the chat out again after something in it changed height, and
// keeps the last message in view if it was.
func (c *chat) reflow(_ bool, chain ...fyne.CanvasObject) {
	if c.view == nil {
		return // still being built
	}
	end := c.atEnd()
	c.lay(chain...)
	if end && c.gliding == nil {
		c.scroll.ScrollToBottom()
	}
}

// A footer change needs geometry only. Unlike a message update, it does not
// change the pieces of a text selection.
func (c *chat) reflowFooter(_ bool) {
	if c.view != nil {
		shell.Reflow(false, c.view)
	}
}

func (c *chat) lay(chain ...fyne.CanvasObject) {
	shell.Reflow(false, chain...)
	c.reflowFooter(false)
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

// settle shows the end of a freshly loaded conversation.
func (c *chat) settle() {
	c.stopGlide()
	c.lay()
	c.scroll.ScrollToBottom()
}

// motionTime is how long every motion in the chat menus takes: the messages
// moving up for a new one, that one showing, a chat sliding in for another, a
// row turning gold, the figures fading in or out, the list arriving.
const motionTime = shell.ChatTime

// glide is settle for a chat being read: it moves to the end instead of
// jumping, and gives way when the user scrolls up. It follows the end as it
// moves: an answer being written grows it every tenth of a second, and a glide
// started again each time began fast again each time, so the thread lurched.
// Each frame instead closes the same share of what is left, by the time since
// the last, so the motion eases out wherever the end goes.
func (c *chat) glide() {
	if c.p.open != c || !fyne.CurrentApp().Settings().ShowAnimations() {
		c.stopGlide()
		c.scroll.ScrollToBottom()
		return
	}
	if c.gliding != nil {
		return // it reads the end on every frame
	}
	c.glideAt = c.scroll.Offset.Y
	if math.Abs(float64(c.layout.end-c.glideAt)) < 0.5 {
		return
	}
	last := time.Now()
	var move *fyne.Animation
	move = fyne.NewAnimation(motionTime, func(p float32) {
		if c.gliding != move {
			return
		}
		end := c.layout.end
		if at := c.scroll.Offset.Y; at < min(c.glideAt, end)-1 {
			c.stopGlide() // scrolled up
			return
		}
		now := time.Now()
		gap := min(now.Sub(last), glideStall)
		last = now
		at := c.scroll.Offset.Y
		c.glideAt = at + (end-at)*float32(1-math.Exp(-float64(gap)/float64(glidePace)))
		if math.Abs(float64(end-c.glideAt)) < 0.5 || p >= 1 {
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
	c.lay()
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

type chatHeadState struct {
	title, about, issue                                    string
	remote, goRemote, terminal, closeSession, branch, idle bool
}

func (c *chat) drawHead() {
	c.drawSend()
	about := []string{backend.AgentLabel(c.s.Agent)}
	for _, part := range []string{c.s.Repo, c.s.Branch} {
		if part != "" && part != "HEAD" {
			about = append(about, part)
		}
	}
	terminal := c.s.ID != "" && !c.s.Missing
	state := chatHeadState{
		title: c.title(), about: strings.Join(about, "  ·  "), issue: c.s.IssueURL,
		remote:   !c.s.Missing && c.remoteOn,
		goRemote: !c.s.Missing && !c.live && !c.remoteOn && c.p.ui.Cfg.AgentRemote,
		terminal: terminal, closeSession: terminal && (c.live || c.terminal),
		branch: c.wantsBranch(), idle: c.idle(),
	}
	if state == c.headState {
		return
	}
	c.headState = state
	title := widget.NewLabelWithStyle(state.title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	title.Truncation = fyne.TextTruncateEllipsis
	tools := container.NewHBox()
	switch {
	case state.remote:
		tools.Add(container.NewCenter(shell.NewTipCaption(shell.OutlineTag("Remote on", widgets.LogoGold),
			"Carry this chat on from your phone or a browser", c.openRemote)))
	case state.goRemote:
		tools.Add(widget.NewButton("Go remote", c.goRemote))
	}
	if state.terminal {
		open := widget.NewButton("Open in terminal", c.openTerminal)
		if !state.idle {
			open.Disable()
		}
		tools.Add(open)
		if state.closeSession {
			tools.Add(widget.NewButton("Close session", c.closeSession))
		}
	}
	if state.branch {
		branch := widget.NewButton("Create branch", c.askBranch)
		if !state.idle {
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
	identity := container.New(layout.NewCustomPaddedVBoxLayout(-theme.InnerPadding()), title, muted(caption(state.about, false)))
	head := container.New(&chatHeadingLayout{tools: tools}, identity, shell.NoScrollShadow(container.NewHScroll(tools)))
	c.head.Objects = []fyne.CanvasObject{capsule(head)}
	c.head.Refresh()
	c.lay() // the messages start below it, whatever its height
	if c.p.open == c {
		c.p.figures.draw()
	}
}

func (c *chat) title() string {
	return backend.OrDefault(c.s.Title, "New chat")
}

func (c *chat) drawFoot() {
	if c.s.Missing {
		c.layout.footer = nil
		gone := widget.NewLabel("The folder this chat ran in is gone, so it can be read but not carried on: " + c.s.Dir)
		gone.Wrapping = fyne.TextWrapWord
		c.foot.Objects = []fyne.CanvasObject{capsule(gone)}
	} else {
		c.sendIt = widget.NewButton(c.sendLabel(), c.sendOrStop)
		c.sendWidth = widget.NewButton("Queue", nil).MinSize().Width + c.composer.chipToggle.MinSize().Width + theme.Padding()
		send := container.NewBorder(nil, nil, nil, c.composer.chipToggle, c.sendIt)
		// The pickers come once the agent has said its models, and a model may
		// have no levels. The message box is as high as this column, so their
		// room is kept: it would grow and shrink on screen as they come and go.
		room := canvas.NewRectangle(color.Transparent)
		room.SetMinSize(fyne.NewSize(0, send.MinSize().Height+2*(theme.Padding()+c.models.MinSize().Height)))
		controls := container.NewStack(room, container.NewVBox(send, c.models, c.efforts))
		c.layout.footer = newChatFooter(c.composer, c.queueArea, controls, &c.wide)
		c.foot.Objects = []fyne.CanvasObject{capsule(c.layout.footer)}
	}
	c.foot.Refresh()
	c.drawModels()
	c.reflowFooter(false)
}

// offered is the models the chat's agent offers and which one the chat is on.
func (c *chat) offered() ([]backend.AgentModel, int) {
	return c.p.figures.offered(c.s.Agent, c.model, c.use.Model)
}

// offered is the models agent offers, once it has said them, and which one a
// chat is on: the one picked, else the one it last had or the newest of its kind,
// else the one in the user's settings. -1 when none is known.
func (f *figures) offered(agent, picked, last string) ([]backend.AgentModel, int) {
	if plan := f.plans[agent]; plan != nil {
		return offeredBy(plan.AgentPlan, picked, last)
	}
	return nil, -1
}

func offeredBy(plan backend.AgentPlan, picked, last string) ([]backend.AgentModel, int) {
	// An older model is listed only for a user whose settings name it.
	models := slices.DeleteFunc(slices.Clone(plan.Models), func(m backend.AgentModel) bool { return m.Old && m.Model != plan.Model })
	if i := slices.IndexFunc(models, func(m backend.AgentModel) bool { return m.ID == picked }); i >= 0 {
		return models, i
	}
	kind := func(id string) string {
		name, _, _ := strings.Cut(backend.ModelName(id), " ")
		return name
	}
	for _, had := range []string{last, plan.Model} {
		if had == "" {
			continue
		}
		for _, same := range []func(string) string{backend.ModelName, kind} {
			if i := slices.IndexFunc(models, func(m backend.AgentModel) bool { return same(m.Model) == same(had) }); i >= 0 {
				return models, i
			}
		}
	}
	return models, slices.IndexFunc(models, func(m backend.AgentModel) bool { return m.Default })
}

// runsOn is the model to start the agent on, "" to leave it to the agent. Claude
// resumes a chat on the model it last had, so it is told the one the picker shows,
// once the chat's file has said which it had.
func (c *chat) runsOn() string {
	if c.model == "" && c.s.Agent == backend.AgentClaude && c.s.ID != "" && (c.use.Model != "" || c.s.Path == "") {
		if models, i := c.offered(); i >= 0 {
			return models[i].ID
		}
	}
	return c.model
}

// toldModels gives an agent resumed before the models were known the one the
// picker now shows.
func (c *chat) toldModels() {
	if !c.unsaid {
		return
	}
	if model := c.runsOn(); model != "" {
		c.unsaid = false
		c.setModel(model)
	}
}

// drawModels lists the models the agent offers, once it has said them, with the
// one that answers picked, and below them how hard that one can think.
func (c *chat) drawModels() {
	plan := c.p.figures.plans[c.s.Agent]
	models, picked := c.offered()
	configured := ""
	if plan != nil {
		configured = plan.Effort
	}
	c.models.OnChanged = func(name string) {
		if i := slices.Index(c.models.Options, name); i >= 0 && i < len(models) {
			c.setModel(models[i].ID)
			if c.s.Agent == backend.AgentCodex {
				// A live connection may hold the saved effort even when
				// no effort has been picked since the chat was reopened.
				c.setEffort(supportedEffort(models[i], c.effort, c.use.Effort, configured))
			} else if !slices.Contains(models[i].Efforts, c.effort) {
				c.effort = ""
			}
			c.drawModels()
		}
	}
	effort := ""
	if picked >= 0 {
		last := c.use.Effort
		if c.s.Agent == backend.AgentCodex && c.use.Model != models[picked].ID {
			last = ""
		}
		effort = supportedEffort(models[picked], c.effort, last, c.saidEffort, configured)
	}
	levels, changed := drawChoices(c.models, c.efforts, models, picked, effort)
	c.efforts.OnChanged = func(name string) {
		if i := slices.Index(c.efforts.Options, name); i >= 0 && i < len(levels) {
			if c.s.Agent == backend.AgentCodex && c.model == "" {
				c.setModel(models[picked].ID)
			}
			c.setEffort(levels[i])
		}
	}
	if !changed {
		return
	}
	c.wide = max(pickersWide(models), c.sendWidth)
	c.reflowFooter(false)
}

// pickersWide is how wide the pickers under Send are drawn: enough for every
// model and every level any of them has, not only those of the one picked, and
// for the longest usual level before the models are known. The message box has
// what is left, so another width would wrap what it shows anew.
func pickersWide(models []backend.AgentModel) float32 {
	names := []string{effortName("xhigh")}
	for _, m := range models {
		names = append(names, m.Name)
		for _, level := range m.Efforts {
			names = append(names, effortName(level))
		}
	}
	var wide float32
	for _, name := range names {
		wide = max(wide, fyne.MeasureText(name, theme.TextSize(), fyne.TextStyle{}).Width)
	}
	// The words, their padding and the arrow.
	return min(wide+3*theme.InnerPadding()+theme.IconInlineSize()+3*theme.Padding(), 300)
}

// supportedEffort prefers a choice made here, then the saved or configured
// level, skipping any that the model does not offer.
func supportedEffort(model backend.AgentModel, choices ...string) string {
	for _, level := range choices {
		if level != "" && slices.Contains(model.Efforts, level) {
			return level
		}
	}
	return ""
}

// drawChoices puts the models in one picker, with the picked one shown, and the
// levels that one can think at in the other, with effort shown. It returns those
// levels, and whether either picker changed.
func drawChoices(byModel, byEffort *shell.GoldSelect, models []backend.AgentModel, picked int, effort string) (levels []string, changed bool) {
	var names, effortNames []string
	for _, m := range models {
		names = append(names, m.Name)
	}
	model, thinks := "", ""
	if picked >= 0 {
		model, levels = models[picked].Name, models[picked].Efforts
	}
	for _, level := range levels {
		effortNames = append(effortNames, effortName(level))
	}
	if i := slices.Index(levels, effort); i >= 0 {
		thinks = effortNames[i]
	}
	modelChanged := updateChatPicker(byModel, "Model", names, model)
	effortChanged := updateChatPicker(byEffort, "Effort", effortNames, thinks)
	return levels, modelChanged || effortChanged
}

func updateChatPicker(picker *shell.GoldSelect, placeholder string, options []string, selected string) bool {
	show := len(options) > 0
	if picker.PlaceHolder == placeholder && picker.Selected == selected &&
		picker.Visible() == show && slices.Equal(picker.Options, options) {
		return false
	}
	picker.PlaceHolder, picker.Options, picker.Selected = placeholder, options, selected
	shell.ShowIf(picker, show)
	picker.Refresh()
	return true
}

// effortName is how an effort level reads in the picker: "xhigh" is "Extra
// high effort".
func effortName(level string) string {
	name := strings.ReplaceAll(level, "xhigh", "extra high")
	if name == "" {
		return ""
	}
	return strings.ToUpper(name[:1]) + name[1:] + " effort"
}

// setEffort changes how hard the agent thinks. A chat no agent is running takes
// it when one starts.
func (c *chat) setEffort(effort string) {
	c.effort = effort
	c.serial(func() {
		if conn := c.connection(); conn != nil {
			if err := conn.SetEffort(effort); err != nil {
				post(func() { c.note("The effort did not change: " + err.Error()) })
			}
		}
	})
}

// setModel changes the model that answers. A chat no agent is running takes it
// when one starts.
func (c *chat) setModel(model string) {
	c.model, c.unsaid = model, false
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
	if c.p.open != c || c.awaitingAnswer() {
		c.strip.Leave() // the bar moves only in the chat on screen
	} else {
		c.strip.ShowProgress(c.status != "", backend.FetchProgress{Stage: c.status})
	}
	c.reflow(false)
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
		findPaths(messages, session.Dir)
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
	at, follow := c.scroll.Offset, !c.loadedOnce || c.atEnd()
	c.loadedOnce = true
	c.stopGlide()
	c.thread.box.Objects, c.thread.run = nil, nil
	c.thread.recent = nil
	c.picked.clear()
	for _, m := range messages {
		c.thread.add(m, nil)
		c.heard(m)
	}
	c.drawCarry()
	c.from = from
	// The app's own writing, up to when its agent left, is no warning.
	elsewhere := c.s.Updated.After(c.p.left[c.s.Agent+c.s.ID].Add(5 * time.Second))
	elsewhere = elsewhere && time.Since(c.s.Updated) < 5*time.Minute && !c.s.Missing
	c.terminal = c.terminal || elsewhere
	c.drawHead()
	if elsewhere {
		c.thread.add(backend.ChatMessage{Role: backend.RoleNote,
			Text: "This chat changed a moment ago. If it is still open somewhere else, such as a terminal, close it there or press Close session before writing here."}, nil)
	}
	c.drawEarlier()
	c.body.Refresh()
	if follow {
		c.settle()
	} else {
		c.lay()
		c.scroll.ScrollToOffset(at)
	}
	if c.p.open == c {
		c.cover.Lift(motionTime)
	}
}

func (c *chat) drawEarlier() {
	c.older.Objects = nil
	if c.from > 0 {
		c.older.Add(container.NewCenter(widget.NewButton("Load earlier", c.loadEarlier)))
	}
	c.older.Refresh()
}

// loadEarlier adds the messages before the first one shown, leaving what is on
// screen where it is.
func (c *chat) loadEarlier() {
	var messages []backend.ChatMessage
	var from int64
	session, end := c.s, c.from
	c.p.ui.Async(func() (err error) {
		messages, from, err = backend.ReadTranscript(session, end, messagesShown)
		findPaths(messages, session.Dir)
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
		before, at := c.scroll.Content.MinSize().Height, c.scroll.Offset.Y
		c.stopGlide()
		c.thread.box.Objects = append(append([]fyne.CanvasObject(nil), older.box.Objects...), c.thread.box.Objects...)
		c.from = from
		c.drawEarlier()
		c.body.Refresh()
		c.lay()
		c.scroll.ScrollToOffset(fyne.NewPos(0, at+c.scroll.Content.MinSize().Height-before))
	})
}

// ---- talking to the agent ----

// send gives the agent the message in the box, or, while it is working on
// another, queues it for when it stops.
func (c *chat) send() {
	if question, ok := sideCommand(c.composer.entry.Text); ok {
		if len(c.composer.images) > 0 {
			c.note("Side questions take text only. Remove the attachment first or send it in a regular message.")
			return
		}
		c.composer.entry.SetText("")
		c.askSide(question)
		return
	}
	text, images, ok := c.composer.take()
	if !ok {
		return
	}
	if c.busy() {
		c.enqueue(outgoing{text, images})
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
	if _, ok := sideCommand(c.composer.entry.Text); ok {
		return "Ask"
	}
	switch {
	case c.working && c.composer.empty():
		return "Stop"
	case c.busy():
		return "Queue"
	}
	return "Send"
}

func (c *chat) sendOrStop() {
	switch c.sendLabel() {
	case "Stop":
		c.stop()
		return
	case "Ask":
		c.send()
		return // the side question owns keyboard focus
	}
	c.send()
	c.composer.focus()
}

// Enter plays the same button press as a click. An empty Enter leaves the
// agent running, even when the button itself offers Stop.
func (c *chat) sendFromEntry() {
	if c.sendIt != nil && !c.s.Missing && !c.composer.empty() {
		c.sendIt.Tapped(nil)
	}
}

// drawSend names the button for what it does now.
func (c *chat) drawSend() {
	if c.sendIt != nil && c.sendIt.Text != c.sendLabel() {
		c.sendIt.SetText(c.sendLabel())
	}
}

// sendNext gives the agent the first queued message, once it has stopped.
func (c *chat) sendNext() {
	m := c.queued[0]
	c.dequeue(m)
	c.submit(m.text, m.images)
}

// returnQueue puts the queued messages back in the box when the agent stopped
// short of them: pressed Stop, failed or closed.
func (c *chat) returnQueue() {
	if len(c.queued) == 0 {
		return
	}
	text, images := joinMessages(c.takeQueue())
	c.composer.restore(text, images)
}

// submit shows the message and gives it to the agent, or keeps it until fewer
// chats are working.
func (c *chat) submit(text string, images []string) {
	c.change(func() {
		c.add(backend.ChatMessage{Role: backend.RoleUser, Text: text, Images: len(images), Earlier: c.takesAlong()}, images, false)
	})
	c.about(backend.FirstIssueURL(text))
	if c.s.Title == "" {
		c.s.Title = firstLine(text)
	}
	if len(c.waiting) == 0 {
		c.waitingAt = time.Now()
	}
	c.waiting = append(c.waiting, outgoing{text, images})
	c.pasted = append(c.pasted, images...)
	c.done, c.spent, c.resets = false, false, time.Time{}
	c.drawCarry()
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
	if c.beginTurn() {
		if c.live {
			c.setStatus("Sending")
		} else {
			c.setStatus("Starting " + backend.AgentLabel(c.s.Agent))
		}
	}
	options := c.starting()
	c.serial(func() {
		for i, m := range messages {
			conn, turn, err := c.connect(options)
			if err == nil {
				earlier := c.takesAlong()
				if err = conn.Send(earlier+m.text, m.images); err == nil && earlier != "" {
					c.mu.Lock()
					c.earlier = ""
					c.mu.Unlock()
				}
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
					all := append(slices.Clone(left), c.takeQueue()...)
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

// chatStart captures the choices on the UI thread. A saved chat may receive a
// message while its figures are still loading or sliding into view.
type chatStart struct {
	backend.ChatOptions
	saved backend.AgentSession
	plan  backend.AgentPlan // what its agent offers, empty until it has said
}

func (c *chat) options() chatStart {
	o := chatStart{ChatOptions: backend.ChatOptions{Agent: c.s.Agent, SessionID: c.s.ID, Dir: c.s.Dir,
		Model: c.runsOn(), Effort: c.effort, Limited: c.p.ui.Cfg.AgentLimited, Remote: c.p.ui.Cfg.AgentRemote}}
	if plan := c.p.figures.plans[o.Agent]; plan != nil {
		o.plan = plan.AgentPlan
	}
	if o.SessionID != "" && (o.Model == "" || o.Agent == backend.AgentClaude && o.Effort == "") {
		if c.use.Model != "" {
			o.restore(c.use)
		} else {
			o.saved = c.s
		}
	}
	if c.p.app != nil {
		o.Brief = backend.EnhancementBrief
	}
	return o
}

// restore keeps the last turn's model and effort together. A missing list
// means the agent has not answered yet. A known list can rule out a retired
// model or an effort it no longer supports. Claude keeps its effort when its
// model changes, and goes on by itself with a model not known here.
func (o *chatStart) restore(use backend.ChatUsage) {
	if o.Agent == backend.AgentClaude {
		if models, i := offeredBy(o.plan, o.Model, use.Model); i >= 0 {
			o.Model, use.Effort = models[i].ID, supportedEffort(models[i], use.Effort)
		}
		o.Effort = backend.OrDefault(o.Effort, use.Effort)
		return
	}
	if use.Model == "" {
		return
	}
	if len(o.plan.Models) > 0 {
		i := slices.IndexFunc(o.plan.Models, func(m backend.AgentModel) bool { return m.ID == use.Model })
		if i < 0 {
			return
		}
		use.Effort = supportedEffort(o.plan.Models[i], use.Effort)
	}
	o.Model, o.Effort = use.Model, backend.OrDefault(o.Effort, use.Effort)
}

// resolved runs off the UI thread. ReadChatUsage shares its incremental
// scan with the figures, so even an immediate Send uses the last turn.
func (o chatStart) resolved() backend.ChatOptions {
	if o.saved.Path != "" {
		if use, err := backend.ReadChatUsage(o.saved); err == nil {
			o.restore(use)
		}
	}
	return o.ChatOptions
}

// starting is the options for an agent about to be started, if none runs yet.
func (c *chat) starting() chatStart {
	o := c.options()
	if !c.live {
		c.unsaid = o.Agent == backend.AgentClaude && o.SessionID != "" && o.Model == "" && len(o.plan.Models) == 0
	}
	return o
}

// heard notes whether m, the latest message, says the app's enhancement is done
// or the agent's usage ran out.
func (c *chat) heard(m backend.ChatMessage) {
	switch m.Role {
	case backend.RoleAgent:
		c.done = c.p.app != nil && backend.SaysEnhancementDone(m.Text)
	case backend.RoleUser:
		c.done = false
	}
	c.spent = outOfUsage(c.spent, m)
	if m.Limit {
		c.resets = m.Resets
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
				c.jobs = nil
				c.running = false
				c.mu.Unlock()
				return
			}
			next := c.jobs[0]
			c.jobs[0] = nil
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
func (c *chat) connect(start chatStart) (backend.AgentChat, int, error) {
	c.mu.Lock()
	if c.conn != nil {
		defer c.mu.Unlock()
		return c.conn, c.turn, nil
	}
	c.turn++
	turn := c.turn
	c.mu.Unlock()
	o := start.resolved()
	conn, err := backend.StartAgentChat(o, func(e backend.ChatEvent) {
		if e.Kind == backend.ChatEntry && e.Message.Role == backend.RoleAgent {
			e.Message.Paths = backend.PathsNamed(e.Message.Text, o.Dir)
		}
		c.hear(turn, e)
	})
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

// beginTurn counts the whole turn once, including any messages sent while
// the agent is already working.
func (c *chat) beginTurn() bool {
	if c.working {
		return false
	}
	c.working = true
	c.updateWork()
	return true
}

// startedAlone marks a chat working that was not asked from here: a message
// from the user's phone, or an agent carrying on by itself.
func (c *chat) startedAlone() {
	if c.beginTurn() {
		c.drawHead()
		c.p.drawList()
	}
}

func (c *chat) handle(e backend.ChatEvent) {
	switch e.Kind {
	case backend.ChatAsk:
		c.ask(e.Prompt)
	case backend.ChatDismiss:
		c.removePrompts(func(p *backend.ChatPrompt) bool { return p.ID == e.Text })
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
		// A command left running can end after the answer did, and is no work of
		// the agent's. Work of its own says what it is before its first message.
		if e.Message.Role == backend.RoleUser {
			c.startedAlone()
		}
		c.change(func() {
			written := e.Message.Role == backend.RoleAgent && c.writer.Visible()
			c.writer.Hide()
			c.writing.SetText("")
			c.add(e.Message, nil, written)
		})
		c.heard(e.Message)
		c.drawCarry()
	case backend.ChatTurnEnd:
		halted := c.halted
		c.stopped()
		if e.Err != nil && !(e.Limit && c.spent) { // its last message said so
			c.note(e.Err.Error())
		}
		c.spent = c.spent || e.Limit
		if !e.Resets.IsZero() {
			c.resets = e.Resets
		}
		if c.spent && !halted && !c.terminal && !c.p.ui.Cfg.LimitWaitOff {
			c.waitForReset(false)
		}
		c.drawCarry()
		c.unread = c.p.open != c
		if len(c.queued) > 0 && c.wait == nil {
			if halted || e.Err != nil || c.spent {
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
	case backend.ChatEffort:
		if e.Err != nil {
			c.effort = ""
			c.note("The effort did not change: " + e.Err.Error())
		} else {
			c.saidEffort = e.Text
		}
		c.drawModels()
	case backend.ChatClosed:
		c.ended()
		if e.Err != nil {
			c.note(e.Err.Error())
		}
		if c.wait == nil {
			c.returnQueue()
		}
		c.p.changed()
	}
}

// stopped settles the chat once the agent is waiting for the user.
func (c *chat) stopped() {
	c.working = false
	c.removePrompts(func(p *backend.ChatPrompt) bool { return p.Reply != nil || c.halted })
	c.updateWork()
	c.halted = false
	c.used = time.Now()
	c.writer.Hide()
	c.writing.SetText("")
	c.setStatus("")
	c.drawHead()
}

// ended settles the chat once no agent is running it.
func (c *chat) ended() {
	c.halted = true // discard even unanswered async prompts on disconnect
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
	c.giveUpWaiting()
	options := c.options()
	c.close(func() {
		c.p.ui.Async(func() error {
			return backend.OpenChatInTerminal(options.resolved())
		}, func() {
			c.terminal = true
			c.note("Carried on in a terminal. Close it there, or press Close session, before writing here again.")
			c.drawHead()
		})
	})
}

// closeSession ends the agent the app runs for this chat and any terminal
// still running the conversation, which is kept to carry on later. One at
// work is asked about first.
func (c *chat) closeSession() {
	if c.idle() {
		c.endSession()
		return
	}
	var popup *widget.PopUp
	body := widget.NewLabel("The agent is still working. Closing ends what it is doing; the conversation so far is kept, and the next message starts it again.")
	body.Wrapping = fyne.TextWrapWord
	popup = c.p.ui.ShowConfirmation("Close this session?", body, shell.RemovalButtons(
		widget.NewButton("Cancel", func() { shell.ClosePopUp(popup) }),
		widget.NewButton("Close anyway", func() {
			shell.ClosePopUp(popup)
			c.endSession()
		})))
}

func (c *chat) endSession() {
	id, here := c.s.ID, c.live
	c.giveUpWaiting()
	c.close(func() {
		ended := 0
		var err error
		c.p.ui.Async(func() error {
			ended, err = backend.CloseChatTerminals(id)
			return nil // said in the chat
		}, func() {
			c.terminal = false
			switch {
			case err != nil:
				c.note("A terminal running this chat could not be closed: " + err.Error())
			case ended > 0:
				c.note("Session closed, with the terminal running it. The next message starts it again.")
			case here:
				c.note("Session closed. The next message starts it again.")
			default:
				c.note("Nothing was running this chat.")
			}
			c.drawHead()
			c.p.drawList()
		})
	})
}

// goRemote starts the agent without a message, so the chat can be reached.
func (c *chat) goRemote() {
	options := c.starting()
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
