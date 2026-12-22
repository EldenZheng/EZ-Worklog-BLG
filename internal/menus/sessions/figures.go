package sessions

import (
	"fmt"
	"image/color"
	"path/filepath"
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
	// From these shares of a limit on, its bar turns to the warning colour and
	// then to the error's, as in Claude's own meter.
	limitNear, limitLast = 75, 90
)

// barsIcon stands for the figures beside a chat.
var barsIcon = theme.NewThemedResource(fyne.NewStaticResource("figures.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path fill="#000000" d="M5 10h3.5v9H5zM10.25 5h3.5v14h-3.5zM15.5 13H19v6h-3.5z"/></svg>`)))

// figures is the column at the right of a chat: what is left of each agent's
// limits, and how much work the chat on screen holds.
type figures struct {
	p     *page
	box   *fyne.Container
	view  fyne.CanvasObject
	cover *shell.Cover
	plans map[string]*planState
}

// planState is an agent's limits as last read.
type planState struct {
	backend.AgentPlan
	err    error
	at     time.Time
	asking bool
}

func newFigures(p *page) *figures {
	f := &figures{p: p, box: container.NewVBox(), plans: map[string]*planState{}}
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
	lay := func() {
		shell.Reflow(false, p.right)
		if p.open != nil {
			p.open.settle()
		}
	}
	if p.ui.Cfg.ChatFiguresOff {
		p.figures.cover.Drop(motionTime/2, lay)
		return
	}
	lay()
	p.figures.cover.Lift(motionTime)
	p.figures.ask(false)
}

// ask reads the agents' limits and models: those older than planAge, or all
// when asked by hand. While the figures are hidden an agent is asked only once,
// for its models.
func (f *figures) ask(all bool) {
	hidden := f.p.ui.Cfg.ChatFiguresOff
	for _, agent := range backend.InstalledAgents() {
		s := f.plans[agent]
		if s == nil {
			s = &planState{}
			f.plans[agent] = s
		}
		if s.asking || (!all && time.Since(s.at) < planAge) || (hidden && !s.at.IsZero()) {
			continue
		}
		s.asking = true
		var plan backend.AgentPlan
		var err error
		f.p.ui.Async(func() error {
			plan, err = backend.FetchAgentPlan(agent)
			return nil // said in the column, not in a popup
		}, func() {
			s.asking, s.at, s.err = false, time.Now(), err
			if err == nil {
				s.AgentPlan = plan
			}
			f.draw()
			for _, c := range held(f.p.ui) {
				if c.s.Agent == agent {
					c.drawModels()
				}
			}
		})
	}
	f.draw()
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
			c.use, c.logged, c.temp = use, logged, temp
			c.drawModels()
			if c.p.open == c {
				c.p.figures.draw()
			}
		})
	})
}

func (f *figures) draw() {
	again := container.NewThemeOverride(shell.QuietButton(widget.NewButtonWithIcon("", theme.ViewRefreshIcon(), func() { f.ask(true) })),
		widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: widgets.LogoGold})
	f.box.Objects = []fyne.CanvasObject{heading("Limits", again)}
	any := false
	for _, agent := range backend.Agents {
		if s := f.plans[agent]; s != nil {
			any = true
			f.box.Add(planView(agent, s, time.Now()))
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

func planView(agent string, s *planState, now time.Time) fyne.CanvasObject {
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
		box.Add(bar(l.Used))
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

// bar is a share, in percent, of something that runs out.
func bar(used float64) fyne.CanvasObject {
	var ink color.Color = widgets.LogoGold
	switch {
	case used >= limitLast:
		ink = theme.Color(theme.ColorNameError)
	case used >= limitNear:
		ink = theme.Color(theme.ColorNameWarning)
	}
	side := theme.InnerPadding()
	return container.New(layout.NewCustomPaddedLayout(theme.Padding(), theme.Padding(), side, side), shell.ShareBar(ink, int(used*10), 1000, 6))
}

// resets is when a limit starts over, as short as the day allows.
func resets(at, now time.Time) string {
	if at.IsZero() || !at.After(now) {
		return ""
	}
	at = at.Local()
	switch days := int(at.Sub(now).Hours() / 24); {
	case at.Format(time.DateOnly) == now.Local().Format(time.DateOnly):
		return "Resets " + at.Format("15:04")
	case days < 6:
		return "Resets " + at.Format("Mon 15:04")
	}
	return "Resets " + at.Format("2 Jan 15:04")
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
			box.Add(bar(100 * float64(u.Context) / float64(window)))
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
