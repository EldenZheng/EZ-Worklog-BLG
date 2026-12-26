package sessions

import (
	"errors"
	"fmt"
	"image/color"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

const (
	figuresWidth = 208
	// chatLeast is the narrowest a chat is squeezed to for the figures; with
	// less they are left out.
	chatLeast = 480
	// planAge is how old an agent's limits may be before they are read again
	// when an answer ends or the menu is opened.
	planAge = time.Minute
	// versionAge is how old what is known of an agent's versions may be.
	versionAge = time.Hour
	// watchTime is how often the limits are read again while they are looked at,
	// and returnGap how old they are at least to be read as the user comes back.
	watchTime = 30 * time.Second
	returnGap = 10 * time.Second
	// From these shares of a limit on, its bar turns to the warning colour and
	// then to the error's, as in Claude's own meter.
	limitNear, limitLast = 75, 90
)

// barsIcon stands for the figures beside a chat.
var barsIcon = theme.NewThemedResource(fyne.NewStaticResource("figures.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path fill="#000000" d="M5 10h3.5v9H5zM10.25 5h3.5v14h-3.5zM15.5 13H19v6h-3.5z"/></svg>`)))

// figures is the column at the right of a chat: what is left of each agent's
// limits, and how much work the chat on screen holds.
type figures struct {
	p         *page
	shownChat *chat
	box       *fyne.Container
	view      fyne.CanvasObject
	cover     *shell.Cover
	plans     map[string]*planState
	// limits are the agents' limits in the column, and says what they say.
	limits map[string]*fyne.Container
	says   map[string]string
	// progress is the line under each agent that is updating.
	progress map[string]*widget.Label
}

// planState is an agent's limits as last read, and its program's versions.
type planState struct {
	backend.AgentPlan
	err    error
	at     time.Time
	asking bool
	// limitsAt is when the limits were last read, alone or with the rest, and
	// reading says they are being read alone.
	limitsAt time.Time
	reading  bool

	versions   backend.AgentVersions
	versionsAt time.Time
	updating   bool
	began      time.Time // when the update did
	progress   string    // how far it is
	updated    string    // what the last update said
}

func newFigures(p *page) *figures {
	f := &figures{p: p, box: container.NewVBox(), plans: map[string]*planState{}, limits: map[string]*fyne.Container{}, says: map[string]string{}, progress: map[string]*widget.Label{}}
	if first := pages[p.ui][0]; first != p {
		f.plans = first.figures.plans
	}
	scroll := shell.PanelScroll(f.box, true)
	scroll.SetMinSize(fyne.NewSize(figuresWidth, 0))
	inset := layout.NewCustomPaddedLayout(theme.InnerPadding(), theme.InnerPadding(), 0, 0)
	f.cover = shell.NewCover(shell.PanelColor())
	f.view = container.NewStack(container.NewBorder(nil, nil, container.New(inset, divider()), nil, shell.NoScrollShadow(scroll)), f.cover.Rect)
	return f
}

// paneLayout stands the figures beside the chat while there is room for both.
// The objects are the chat and the figures.
type paneLayout struct{ p *page }

func (l paneLayout) MinSize(objects []fyne.CanvasObject) fyne.Size { return objects[0].MinSize() }

func (l paneLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	side := objects[1].MinSize().Width
	show := !l.p.ui.Cfg.ChatFiguresOff && size.Width-side >= max(chatLeast, objects[0].MinSize().Width)
	if show {
		objects[1].Move(fyne.NewPos(size.Width-side, 0))
		objects[1].Resize(fyne.NewSize(side, size.Height))
	} else {
		side = 0
	}
	shell.ShowIf(objects[1], show)
	objects[0].Move(fyne.Position{})
	objects[0].Resize(fyne.NewSize(size.Width-side, size.Height))
}

// toggleFigures hides the figures, or brings them back, and remembers it. They
// fade, and the chat takes their room, or gives it, while they are out of sight.
func (p *page) toggleFigures() {
	p.ui.Cfg.ChatFiguresOff = !p.ui.Cfg.ChatFiguresOff
	if err := p.ui.Store.SaveConfig(p.ui.Cfg); err != nil {
		p.ui.Errf(err)
	}
	keepWatch(p.ui)
	lay := func() {
		shell.Reflow(false, p.right)
	}
	if p.ui.Cfg.ChatFiguresOff {
		p.figures.cover.Drop(motionTime, lay)
		return
	}
	lay()
	p.figures.cover.Lift(motionTime)
	p.figures.ask(false)
}

// ask reads the agents' limits and models: those older than planAge, or all
// when asked by hand. While the figures are hidden an agent is asked only once,
// for its models. Its versions are read with them, at most hourly unless asked
// by hand.
func (f *figures) ask(all bool) {
	hidden := f.p.ui.Cfg.ChatFiguresOff
	for _, agent := range backend.InstalledAgents() {
		s := f.plans[agent]
		if s == nil {
			s = &planState{}
			f.plans[agent] = s
		}
		if s.asking || s.reading || s.updating || (!all && time.Since(s.at) < planAge) || (hidden && !s.at.IsZero()) {
			continue
		}
		s.asking = true
		var plan backend.AgentPlan
		var err error
		var versions *backend.AgentVersions
		readVersions := all || time.Since(s.versionsAt) >= versionAge
		f.p.ui.Async(func() error {
			plan, err = backend.FetchAgentPlan(agent)
			if readVersions {
				v := backend.FetchAgentVersions(agent)
				versions = &v
			}
			return nil // said in the column, not in a popup
		}, func() {
			s.asking, s.at, s.err = false, time.Now(), err
			s.limitsAt = s.at
			if err == nil {
				s.AgentPlan = plan
			}
			if versions != nil {
				s.versions, s.versionsAt = *versions, time.Now()
			}
			f.draw()
			for _, c := range held(f.p.ui) {
				if c.s.Agent == agent {
					c.toldModels()
					c.drawModels()
				}
			}
			for _, p := range pages[f.p.ui] {
				if p.starting != nil && p.starting.agentID() == agent {
					p.starting.drawModels()
				}
			}
		})
	}
	if len(f.box.Objects) == 0 {
		f.draw()
	}
}

// watch keeps the limits up to date while they are looked at: they are read
// again when the user comes back to the app and every watchTime from then on.
// It rests while the app is behind another or another menu is open.
type watch struct {
	front bool
	timer interface{ Stop() bool } // the next look, nil while it rests
}

var watches = map[*shell.UI]*watch{}

// afterTime is time.AfterFunc, held in a variable so tests can stand in for it.
var afterTime = func(d time.Duration, f func()) interface{ Stop() bool } { return time.AfterFunc(d, f) }

// InFront says the app has come to the front, or gone behind another.
func InFront(ui *shell.UI, front bool) {
	w := watches[ui]
	if w == nil {
		w = &watch{}
		watches[ui] = w
	}
	w.front = front
	if p := inView(ui); front && p != nil {
		p.figures.readLimits(true)
	}
	keepWatch(ui)
}

// inView is the chat menu that is open, nil while another menu is.
func inView(ui *shell.UI) *page {
	for _, p := range pages[ui] {
		if ui.Tabs == nil || ui.Tabs.Selected() != nil && ui.Tabs.Selected().Text == p.tabName() {
			return p
		}
	}
	return nil
}

// keepWatch sets the one timer for the next look, or none when there is nobody
// to look.
func keepWatch(ui *shell.UI) {
	w := watches[ui]
	if w == nil {
		return
	}
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	if !w.front || ui.Cfg.ChatFiguresOff || inView(ui) == nil {
		return
	}
	var timer interface{ Stop() bool }
	timer = afterTime(watchTime, func() {
		post(func() {
			if w.timer != timer {
				return // stopped as it went off
			}
			if p := inView(ui); p != nil {
				p.figures.readLimits(false)
			}
			keepWatch(ui)
		})
	})
	w.timer = timer
}

// readLimits reads the limits alone again, unless the column is hidden. An
// agent no chat is running has to be started for it, which takes it a second of
// work: every other look, or as the user comes back.
func (f *figures) readLimits(back bool) {
	if f.p.ui.Cfg.ChatFiguresOff || !f.view.Visible() {
		return
	}
	for agent, s := range f.plans {
		age := time.Since(s.limitsAt)
		if s.asking || s.reading || s.updating || s.limitsAt.IsZero() || back && age < returnGap {
			continue
		}
		s.reading = true
		start := back || age > planAge-watchTime/2
		var plan backend.AgentPlan
		var err error
		f.p.ui.Poll(func() error {
			plan, err = backend.FetchAgentLimits(agent, start)
			return nil // said in the column, not in a popup
		}, func() {
			s.reading = false
			if errors.Is(err, backend.ErrNotRunning) {
				return
			}
			s.limitsAt, s.err = time.Now(), err
			if err == nil {
				s.Plan, s.Limits = plan.Plan, plan.Limits
			}
			for _, p := range pages[f.p.ui] {
				p.figures.showLimits(agent)
			}
		})
	}
}

// showLimits brings an agent's limits in the column up to date. Nothing is drawn
// while they say the same, and never more than their own lines: drawing the
// column anew would take the buttons from under the pointer.
func (f *figures) showLimits(agent string) {
	box, s, now := f.limits[agent], f.plans[agent], time.Now()
	if box == nil || f.says[agent] == s.says(now) {
		return
	}
	f.says[agent] = s.says(now)
	box.Objects = []fyne.CanvasObject{f.planView(agent, s, now)}
	box.Refresh()
}

// says is all that planView shows of the limits, in one text.
func (s *planState) says(now time.Time) string {
	text := fmt.Sprint(s.Plan, s.err)
	for _, l := range s.Limits {
		text += fmt.Sprintf("|%s %.0f %s", l.Name, l.Used, resets(l.Resets, now))
	}
	return text
}

// readFigures takes in what the chat's file says of the work in it.
func (c *chat) readFigures() {
	session, store, pasted := c.s, c.p.ui.Store, slices.Clone(c.pasted)
	var use backend.ChatUsage
	var temp []backend.ChatTempFile
	logged := 0
	c.p.ui.Async(func() error {
		if session.Path != "" {
			use, _ = backend.ReadChatUsage(session)
		}
		temp = backend.ChatTempFiles(session, pasted)
		if ref := backend.IssueURLRef(session.IssueURL); ref != "" {
			rows, _ := store.ReadRows()
			logged = backend.IssueMinutes(rows, ref)
		}
		return nil
	}, func() {
		c.p.whenStill(func() {
			f := c.p.figures
			if reflect.DeepEqual(c.use, use) && c.logged == logged && slices.Equal(c.temp, temp) &&
				(c.p.open != c || f.shownChat == c) {
				return
			}
			pickersChanged := c.use.Model != use.Model || c.use.Effort != use.Effort
			c.use, c.logged, c.temp = use, logged, temp
			if pickersChanged {
				c.toldModels()
				c.drawModels()
			}
			if c.p.open == c {
				f.draw()
			}
		})
	})
}

func (f *figures) draw() {
	f.shownChat = f.p.open
	again := shell.GoldIconButton(widget.NewButtonWithIcon("", theme.ViewRefreshIcon(), func() { f.ask(true) }))
	f.box.Objects = []fyne.CanvasObject{heading("Limits", again)}
	any := false
	for _, agent := range backend.Agents {
		if s := f.plans[agent]; s != nil {
			any = true
			now := time.Now()
			f.limits[agent], f.says[agent] = container.NewStack(f.planView(agent, s, now)), s.says(now)
			f.box.Add(f.limits[agent])
			if v := f.versionView(agent, s); v != nil {
				f.box.Add(v)
			}
		}
	}
	if !any {
		f.box.Add(muted(caption("Claude Code or Codex is not installed.", true)))
	}
	if c := f.p.open; c != nil {
		f.box.Add(heading("This chat", nil))
		f.box.Add(f.chatView(c, time.Now()))
		f.box.Add(heading("Temp files", nil))
		f.box.Add(f.tempView(c))
	}
	f.box.Refresh()
}

// heading is a gold heading with its line below.
func heading(text string, side fyne.CanvasObject) fyne.CanvasObject {
	name := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	return container.New(layout.NewCustomPaddedVBoxLayout(2), container.NewBorder(nil, nil, nil, side, gold(name)), divider())
}

// versionView says which version of the agent's program is installed and, when
// a newer one is out, offers to update to it. Nil while neither is known.
func (f *figures) versionView(agent string, s *planState) fyne.CanvasObject {
	v := s.versions
	if v.Installed == "" && s.updated == "" {
		return nil
	}
	box := tight()
	if v.Installed != "" {
		box.Add(figure("Version", v.Installed))
	}
	switch {
	case s.updating:
		busy := widget.NewButton("Updating…", nil)
		busy.Disable()
		box.Add(shell.ConfirmButton(busy))
		f.progress[agent] = caption(s.progress, true)
		box.Add(muted(f.progress[agent]))
	case v.Behind():
		box.Add(muted(caption(v.Latest+" is out.", true)))
		box.Add(shell.ConfirmButton(widget.NewButton("Update to "+v.Latest, func() { f.update(agent) })))
	}
	if s.updated != "" {
		box.Add(muted(caption(s.updated, true)))
	}
	return box
}

// update installs the newest version of an agent's program with its own update
// command, once none of its chats is working: the app's chats with it are
// closed first, as they hold the old one, and start again on their next
// message. The agent's own offer to update, when a chat starts in a terminal,
// is the same update.
func (f *figures) update(agent string) {
	s := f.plans[agent]
	if s == nil || s.updating {
		return
	}
	var live []*chat
	for _, c := range held(f.p.ui) {
		if c.s.Agent != agent {
			continue
		}
		if !c.idle() {
			s.updated = backend.AgentLabel(agent) + " is working in a chat. Update once it finishes."
			f.draw()
			return
		}
		if c.live {
			live = append(live, c)
		}
	}
	s.updating, s.updated, s.began = true, "", time.Now()
	s.progress = progressText(0, 0, 0)
	f.draw()
	var next func(i int)
	next = func(i int) {
		if i < len(live) {
			c := live[i]
			c.close(func() {
				c.drawHead()
				next(i + 1)
			})
			return
		}
		var said string
		var err error
		f.p.ui.Async(func() error {
			said, err = backend.UpdateAgent(agent, func(got, about int64) {
				post(func() { f.downloaded(agent, got, about) })
			})
			return nil // said in the column
		}, func() {
			s.updating = false
			if err != nil {
				s.updated = "Not updated: " + err.Error()
			} else {
				s.updated = backend.OrDefault(said, "Updated.") + " Its chats start again on their next message."
			}
			f.p.drawList()
			f.ask(true) // the version it has now, and its models
		})
	}
	next(0)
}

// downloaded says how much of an agent's update is here, wherever its limits
// show. Only the line changes: drawing the column anew each second would take
// the buttons from under the pointer.
func (f *figures) downloaded(agent string, got, about int64) {
	s := f.plans[agent]
	text := progressText(got, about, time.Since(s.began))
	if text == s.progress {
		return
	}
	s.progress = text
	for _, p := range pages[f.p.ui] {
		if l := p.figures.progress[agent]; l != nil {
			l.SetText(s.progress)
		}
	}
}

// progressText is how far an update is: what is downloaded or, where that cannot
// be seen, how long it has run, so a slow one does not look stuck.
func progressText(got, about int64, ran time.Duration) string {
	switch minutes := int(ran.Minutes()); {
	case got > 0 && got < about:
		return "Downloaded " + backend.FormatBytes(uint64(got)) + " of about " + backend.FormatBytes(uint64(about))
	case got > 0:
		return "Downloaded " + backend.FormatBytes(uint64(got))
	case minutes > 0:
		return fmt.Sprintf("Still updating, %d min so far. A slow connection can take over 10.", minutes)
	}
	return "Downloading. This can take several minutes."
}

func (f *figures) planView(agent string, s *planState, now time.Time) fyne.CanvasObject {
	name := backend.AgentLabel(agent)
	if s.Plan != "" {
		name += " " + s.Plan
	}
	title := caption(name, false)
	title.TextStyle.Bold = true
	box := tight(title)
	switch {
	case len(s.Limits) == 0 && s.asking:
		box.Add(muted(caption("Reading…", false)))
	case s.err != nil:
		box.Add(muted(caption("Not read: "+s.err.Error(), true)))
	case len(s.Limits) == 0:
		box.Add(muted(caption("This account has no plan limits.", true)))
	}
	for _, l := range s.Limits {
		box.Add(figure(l.Name, fmt.Sprintf("%.0f%% used", l.Used)))
		box.Add(f.bar(agent+"/"+l.Name, l.Used))
		if text := resets(l.Resets, now); text != "" {
			box.Add(muted(caption(text, false)))
		}
	}
	return box
}

// tight stacks captions closer than their own insets would.
func tight(objects ...fyne.CanvasObject) *fyne.Container {
	return container.New(layout.NewCustomPaddedVBoxLayout(-theme.Padding()), objects...)
}

// figure is a line of the column: what it is, and how much.
func figure(name, amount string) fyne.CanvasObject {
	value := caption(amount, false)
	value.Alignment = fyne.TextAlignTrailing
	value.Truncation = fyne.TextTruncateEllipsis
	what := caption(name, false)
	what.Truncation = fyne.TextTruncateOff
	return container.NewBorder(nil, nil, muted(what), nil, value)
}

// bar is a share, in percent, of something that runs out. The bar called name
// moves on from the share it showed.
func (f *figures) bar(name string, used float64) fyne.CanvasObject {
	var ink color.Color = widgets.LogoGold
	switch {
	case used >= limitLast:
		ink = theme.Color(theme.ColorNameError)
	case used >= limitNear:
		ink = theme.Color(theme.ColorNameWarning)
	}
	side := theme.InnerPadding()
	return container.New(layout.NewCustomPaddedLayout(theme.Padding(), theme.Padding(), side, side), f.p.ui.ShareBar("chat/"+f.p.tabName()+"/"+name, ink, float32(used/100), 6))
}

// resets is when a limit starts over, as short as the day allows.
func resets(at, now time.Time) string {
	if at.IsZero() || !at.After(now) {
		return ""
	}
	return "Resets " + clock(at, now)
}

// clock is a time to come, as short as the day allows.
func clock(at, now time.Time) string {
	at = at.Local()
	switch days := int(at.Sub(now).Hours() / 24); {
	case at.Format(time.DateOnly) == now.Local().Format(time.DateOnly):
		return at.Format("15:04")
	case days < 6:
		return at.Format("Mon 15:04")
	}
	return at.Format("2 Jan 15:04")
}

// chatView is how much work c holds.
func (f *figures) chatView(c *chat, now time.Time) fyne.CanvasObject {
	u := c.use
	if u.Messages == 0 && u.Context == 0 {
		return muted(caption("Shown after the first answer.", true))
	}
	box := tight()
	if u.Context > 0 {
		window := u.Window
		if plan := f.plans[c.s.Agent]; window == 0 && plan != nil && plan.Model == u.Model {
			window = plan.Window
		}
		amount := tokens(u.Context)
		if window >= u.Context {
			amount += " of " + tokens(window)
		}
		box.Add(tip(figure("Memory", amount), "How much of the chat the agent holds in mind, in tokens. Near full, it sums up older messages and forgets details, so start a new chat for new work. Long chats also use up the limits faster."))
		if window >= u.Context {
			box.Add(f.bar("memory", 100*float64(u.Context)/float64(window)))
		}
	}
	if all := u.Active(); all >= time.Minute {
		box.Add(tip(figure("Time worked", spent(all)), fmt.Sprintf("From the first message to the last, on every day of the chat. A pause of over %d minutes is left out.", int(backend.ChatPause.Minutes()))))
		if today := u.Days[now.Format(time.DateOnly)]; today >= time.Minute && today < all {
			box.Add(figure("Today", spent(today)))
		}
	}
	if ref := backend.IssueURLRef(c.s.IssueURL); ref != "" {
		box.Add(tip(figure("Logged", spent(time.Duration(c.logged)*time.Minute)), "Time in your saved worklogs for "+shortRef(ref)+"."))
	}
	box.Add(figure("Your messages", fmt.Sprint(u.Messages)))
	if n := len(u.Files); n > 0 {
		names := make([]string, 0, filesNamed+1)
		for _, path := range u.Files[:min(n, filesNamed)] {
			names = append(names, filepath.Base(filepath.FromSlash(path)))
		}
		if n > filesNamed {
			names = append(names, fmt.Sprintf("and %d more", n-filesNamed))
		}
		box.Add(tip(figure("Files changed", fmt.Sprint(n)), strings.Join(names, "\n")))
	}
	if u.Model != "" {
		box.Add(figure("Model", backend.ModelName(u.Model)))
	}
	return box
}

// filesNamed is how many changed files their tooltip names.
const filesNamed = 15

func tip(content fyne.CanvasObject, text string) fyne.CanvasObject {
	return shell.NewTipCaption(content, text, nil)
}

// tokens is a count of tokens to three figures or so.
func tokens(n int) string {
	switch {
	case n >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e6), ".0") + "M"
	case n >= 1000:
		return fmt.Sprintf("%dk", (n+500)/1000)
	}
	return fmt.Sprint(n)
}

func spent(d time.Duration) string {
	return backend.HoursMins(int(d.Round(time.Minute).Minutes()))
}
