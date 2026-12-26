// Package sessions is EZ Chats: every Claude Code and Codex conversation held in
// the repo and chat folders set in Settings, and a chat with either agent on the
// right. EZ Worklog Enhancement is the same page for the app's own source.
package sessions

import (
	"fmt"
	"maps"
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
)

const (
	listWidth = 300
	// sessionsShown is how many chats a group lists before Show more.
	sessionsShown = 8
	// enhancementsShown is the same for the one group of the app's own chats.
	enhancementsShown = 25
	// The two ways the list is grouped.
	byRepo  = "Repos"
	byIssue = "Issues"
)

type page struct {
	ui *shell.UI
	// app is the app's own source in EZ Worklog Enhancement, nil in EZ Chats.
	app      *backend.AppSource
	due      bool // the source changed since the running app was built
	building bool
	built    func()            // swaps the new build in; set while it waits for chats to finish
	rebuild  *shell.BusyButton // beside the menu's tab, once there is a bar

	sessions []backend.AgentSession
	scanned  bool
	scanning bool
	search   *widget.Entry
	by       string
	folds    map[string]bool           // groups folded or unfolded by hand
	works    map[string]*shell.WorkBar // groups' headings, marked while folded over a working chat
	all      map[string]bool           // groups showing every chat
	titles   map[string]string         // issues' titles by owner/repo#123; "" was looked for in vain
	clones   []backend.LocalClone

	// left is when each chat's agent last ended here, by agent and ID.
	left map[string]time.Time

	chats []*chat // opened since the app started, and still held
	open  *chat

	starting *starter // the form that starts a chat, while it is open

	issues map[string]bool // those with a chat, by owner/repo#123 in lower case
	then   func()          // what waits for the first scan

	tabs    *shell.UnderlineTabs
	list    *fyne.Container
	picks   *shell.PickRows
	slide   *shell.Morph    // the chat on screen, sliding over to the next
	sliding bool            // a chat is sliding in
	still   []func()        // what waits for it to stop (see whenStill)
	right   *fyne.Container // the chat and the figures beside it
	figures *figures
}

// pages are EZ Chats and, where the app's source is, EZ Worklog Enhancement.
// Each chat is in one of them, so no conversation is run twice.
var pages = map[*shell.UI][]*page{}

// BuildSessionsTab lays out EZ Chats. Nothing is read until Open.
func BuildSessionsTab(ui *shell.UI) fyne.CanvasObject {
	pages[ui] = nil
	return build(ui, nil)
}

func build(ui *shell.UI, app *backend.AppSource) fyne.CanvasObject {
	p := &page{ui: ui, app: app, folds: map[string]bool{}, works: map[string]*shell.WorkBar{}, all: map[string]bool{}, titles: map[string]string{}, left: map[string]time.Time{},
		list: container.NewVBox(), picks: shell.NewPickRows()}
	pages[ui] = append(pages[ui], p)
	p.search = shell.NewSearchEntry("Search chats", "", func(string) { p.drawList() })
	p.by = byRepo
	p.tabs = shell.NewUnderlineTabs([]string{byRepo, byIssue}, func(name string) {
		p.by = name
		p.drawList()
	})
	p.tabs.Selected = p.by
	start := shell.GoldIconButton(widget.NewButtonWithIcon("", theme.ContentAddIcon(), func() { p.startForm(shell.SessionIssue{}) }))
	head := container.NewVBox(container.NewBorder(nil, nil, start, nil, p.search))
	hint := "Pick a chat on the left, or press + to start one."
	if app == nil {
		head.Add(p.tabs)
	} else {
		hint = "Press + to say what to change in the app. It stays open while the agent works.\nOnce no chat is working, Close and rebuild comes up beside this menu's name."
	}
	top := shell.PanelHead(head, true)
	scroll := shell.PanelScroll(p.list, true)
	scroll.SetMinSize(fyne.NewSize(listWidth, 0))
	side := container.NewPadded(shell.PanelFrame(container.NewBorder(top, nil, nil, nil, scroll)))
	p.slide = shell.NewMorph(container.NewCenter(widget.NewLabelWithStyle(hint, fyne.TextAlignCenter, fyne.TextStyle{})))
	p.slide.Steady = true
	p.slide.Duration = motionTime
	p.figures = newFigures(p)
	inset := layout.NewCustomPaddedLayout(theme.InnerPadding(), theme.InnerPadding(), theme.InnerPadding(), theme.InnerPadding())
	p.right = container.New(paneLayout{p}, container.New(inset, p.slide), p.figures.view)
	return container.NewBorder(nil, nil, side, nil, container.NewPadded(shell.PanelFrame(p.right)))
}

// Prepare lists the chats once as the app starts, so that issue cards know
// which issues have one.
func Prepare(ui *shell.UI) {
	for _, p := range pages[ui] {
		p.checkSource()
		p.scan()
	}
}

// about is the page with chats about the issue or pull request at link, nil
// when neither has one.
func about(ui *shell.UI, link string) *page {
	ref := strings.ToLower(backend.IssueURLRef(link))
	for _, p := range pages[ui] {
		if ref != "" && p.issues[ref] && p.shown() {
			return p
		}
	}
	return nil
}

// shown says the menu is on the bar.
func (p *page) shown() bool { return p.app == nil || p.ui.MenuShown(shell.EnhancementTabName) }

// ShowEnhancement puts EZ Worklog Enhancement on the bar, or leaves it off, as
// Settings says, with Close and rebuild beside it when it is due.
func ShowEnhancement(ui *shell.UI) {
	for _, p := range pages[ui] {
		if p.app != nil && ui.Tabs != nil {
			ui.Tabs.ShowTab(shell.EnhancementTabName, p.shown())
			p.showRebuild()
		}
	}
}

func (p *page) tabName() string {
	if p.app != nil {
		return shell.EnhancementTabName
	}
	return shell.SessionsTabName
}

// HasChat says a chat is held about the issue or pull request at link.
func HasChat(ui *shell.UI, link string) bool { return about(ui, link) != nil }

// OpenForIssue opens the latest chat about an issue, with its others beside it
// in the list, or the form that starts the first.
func OpenForIssue(ui *shell.UI, issue shell.SessionIssue) {
	for _, p := range pages[ui] {
		if !p.scanned {
			p.then = func() { OpenForIssue(ui, issue) }
			p.scan()
			return
		}
	}
	p := about(ui, issue.URL)
	if p == nil {
		StartForIssue(ui, issue)
		return
	}
	ref := strings.ToLower(backend.IssueURLRef(issue.URL))
	p.folds["#"+ref] = true
	if p.search.Text != "" {
		p.search.SetText("")
	}
	if p.app == nil {
		p.tabs.SetSelected(byIssue)
	}
	if ui.Tabs != nil {
		ui.Tabs.SelectName(p.tabName())
	}
	for _, g := range p.groups() {
		for _, s := range g.chats {
			if strings.ToLower(backend.IssueURLRef(s.IssueURL)) == ref {
				p.openListed(s)
				return
			}
		}
	}
}

// noteIssues keeps which issues have a chat, and tells the issue cards when
// that changed.
func (p *page) noteIssues() {
	issues := map[string]bool{}
	note := func(link string) {
		if ref := backend.IssueURLRef(link); ref != "" {
			issues[strings.ToLower(ref)] = true
		}
	}
	for _, s := range p.sessions {
		note(s.IssueURL)
	}
	for _, c := range p.chats {
		note(c.s.IssueURL)
	}
	if !maps.Equal(issues, p.issues) {
		p.issues = issues
		shell.RefreshChatIcons()
	}
}

// Open runs when the tab is selected: the chats are listed again, and the
// prompt and file buttons follow what Settings now holds.
func Open(ui *shell.UI) {
	if len(pages[ui]) > 0 {
		pages[ui][0].opened()
	}
}

func (p *page) opened() {
	for _, c := range p.chats {
		c.composer.drawChips()
	}
	p.ui.ReplayArrival(p.tabName())
	p.drawList()
	p.figures.ask(false)
	keepWatch(p.ui)
	p.checkSource()
	p.scan()
}

// held is every chat the app holds, in both menus.
func held(ui *shell.UI) []*chat {
	var all []*chat
	for _, p := range pages[ui] {
		all = append(all, p.chats...)
	}
	return all
}

// SettingsChanged brings open chats in line with the settings for them.
func SettingsChanged(ui *shell.UI) {
	ShowEnhancement(ui)
	shell.RefreshChatIcons()
	on := ui.Cfg.AgentRemote
	for _, c := range held(ui) {
		c.composer.drawChips()
		if c.live && c.remoteOn != on {
			c.setRemote(on)
		}
		if ui.Cfg.LimitWaitOff && c.wait != nil && !c.wait.byHand {
			c.giveUpWaiting()
		}
		c.drawHead()
	}
	for _, p := range pages[ui] {
		if p.open != nil {
			p.figures.draw() // saved paths can change without a new transcript
		}
	}
	pump(ui)
}

// Working is how many chats have an agent working, or a message waiting for one.
func Working(ui *shell.UI) int {
	n := 0
	for _, c := range held(ui) {
		if !c.idle() {
			n++
		}
	}
	return n
}

func (p *page) scan() {
	if p.scanning {
		return
	}
	p.scanning = true
	if !p.scanned {
		p.drawList()
	}
	cfg := p.ui.Cfg
	var elsewhere *backend.AppSource // its chats are the other menu's
	if p.app != nil {
		cfg.RepoFolders, cfg.ChatFolders = []string{p.app.Dir}, []string{}
	} else if all := pages[p.ui]; len(all) > 1 {
		elsewhere = all[1].app
	}
	var found []backend.AgentSession
	p.ui.Async(func() error {
		found = backend.AgentSessions(cfg)
		if elsewhere != nil {
			found = slices.DeleteFunc(found, func(s backend.AgentSession) bool { return elsewhere.Holds(s.Dir) })
		}
		return nil
	}, func() {
		listChanged := !p.scanned || !slices.Equal(p.sessions, found)
		p.scanning, p.scanned, p.sessions = false, true, found
		for _, c := range p.chats {
			if i := slices.IndexFunc(found, func(s backend.AgentSession) bool { return s.ID == c.s.ID && s.Agent == c.s.Agent }); i >= 0 {
				c.follow(found[i])
			}
		}
		if listChanged {
			p.drawList()
		}
		p.findTitles()
		if p.open != nil {
			p.open.readFigures()
		}
		if then := p.then; then != nil {
			p.then = nil
			then()
		}
	})
}

// issueTitle is the title of the issue or pull request at link, "" while it is
// not known.
func (p *page) issueTitle(link string) string {
	ref := backend.IssueURLRef(link)
	return backend.OrDefault(p.ui.IssueInfo[ref].Title, p.titles[ref])
}

// findTitles looks up the titles of the issues the chats are about: first in
// the saved worklogs, then on GitHub, once each.
func (p *page) findTitles() {
	var missing []string
	want := func(s backend.AgentSession) {
		ref := backend.IssueURLRef(s.IssueURL)
		if _, asked := p.titles[ref]; ref != "" && !asked && p.issueTitle(s.IssueURL) == "" {
			p.titles[ref] = ""
			missing = append(missing, ref)
		}
	}
	for _, s := range p.sessions {
		want(s)
	}
	for _, c := range p.chats {
		want(c.s)
	}
	if len(missing) == 0 {
		return
	}
	store := p.ui.Store
	found := map[string]string{}
	p.ui.Async(func() error {
		rows, _ := store.ReadRows()
		for _, r := range rows {
			if title := strings.TrimSpace(r["issue_title"]); title != "" {
				found[strings.ToLower(r["issue"])] = title
			}
		}
		infos, _ := backend.FetchIssueInfos(slices.DeleteFunc(slices.Clone(missing), func(ref string) bool { return found[strings.ToLower(ref)] != "" }))
		for ref, info := range infos {
			found[strings.ToLower(ref)] = strings.TrimSpace(info.Title)
		}
		return nil
	}, func() {
		for _, ref := range missing {
			p.titles[ref] = found[strings.ToLower(ref)]
		}
		p.drawList()
	})
}

// follow takes in what the list now says of the chat. One carried on somewhere
// else since it was opened is read again.
func (c *chat) follow(s backend.AgentSession) {
	moved := c.s.Path != "" && !c.live && !c.working && s.Updated.After(c.s.Updated)
	missing := s.Missing != c.s.Missing
	if s.IssueURL == "" {
		s.IssueURL = c.s.IssueURL
	}
	if c.branch != "" {
		s.Branch = c.branch // its file says so only from the next message on
	}
	redraw := s.Title != c.s.Title || s.Branch != c.s.Branch || s.IssueURL != c.s.IssueURL || missing
	c.s = s
	if redraw {
		c.drawHead()
	}
	if missing {
		c.drawFoot()
	}
	if moved {
		c.load()
	}
}

// pump gives waiting messages to their agents, oldest first, while fewer
// chats are working than Settings allows.
func pump(ui *shell.UI) {
	busy := 0
	var waiting []*chat
	for _, c := range held(ui) {
		if c.working {
			busy++
		}
		if len(c.waiting) > 0 {
			waiting = append(waiting, c)
		}
	}
	slices.SortStableFunc(waiting, func(a, b *chat) int { return a.waitingAt.Compare(b.waitingAt) })
	limit := backend.AgentsAtOnce(ui.Cfg)
	started := map[*page]bool{}
	for _, c := range waiting {
		if !c.working {
			if busy >= limit {
				c.setStatus(fmt.Sprintf("Waiting: %d chat%s working. Starts when one is done", busy, shell.Plural(busy)))
				continue
			}
			busy++
			started[c.p] = true
		}
		c.deliver()
	}
	for p := range started {
		p.drawList() // which may be the other menu's
	}
}

// changed follows a chat that finished, failed or closed.
func (p *page) changed() {
	pump(p.ui)
	p.trim()
	p.figures.ask(false)
	p.checkSource()
	p.scan()
	p.drawList()
}

// trim ends the Claude chats idle longest, past the few kept ready, and lets
// go of those only read, once off the screen.
func (p *page) trim() {
	var idle []*chat
	live := 0
	for _, c := range held(p.ui) {
		if c.live && c.s.Agent == backend.AgentClaude {
			live++
			if c != c.p.open && c.idle() {
				idle = append(idle, c)
			}
		}
	}
	slices.SortFunc(idle, func(a, b *chat) int { return a.used.Compare(b.used) })
	for _, c := range idle[:min(len(idle), max(live-idleClaudeChats, 0))] {
		c.close(c.p.drawList)
	}
	p.chats = slices.DeleteFunc(p.chats, func(c *chat) bool {
		return c != p.open && !c.live && c.idle() && c.wait == nil && len(c.prompts) == 0 && !c.unread && c.status == "" &&
			c.s.ID != "" && c.composer.entry.Text == "" && len(c.composer.images) == 0
	})
}

func (p *page) openSession(s backend.AgentSession) {
	c := newChat(p, s)
	p.chats = append(p.chats, c)
	p.show(c)
	c.load()
}

func (p *page) show(c *chat) {
	last := p.open
	p.open = c
	c.unread = false
	if last != nil && last != c {
		last.stopGlide()
		last.drawStatus()
	}
	if last != c {
		p.sliding = true
		p.slide.Swap(c.view, p.side(last, c), func(final bool) {
			if final {
				p.slid()
			}
		})
	}
	shell.Reflow(false, p.right) // a chat may leave the figures more room, or less
	c.lay()
	c.drawStatus()
	c.drawStream(c.currentTurn())
	if !c.s.Missing {
		c.composer.focus()
	}
	p.trim()
	p.drawList()
	c.readFigures()
}

// whenStill runs f once no chat is sliding in. Building a chat's messages or
// figures takes a tenth of a second or more; done in the middle of the slide,
// it held the frames up and the slide stuttered. Done after, it lands between
// the slide and the fade that shows what it built.
func (p *page) whenStill(f func()) {
	if p.sliding {
		p.still = append(p.still, f)
		return
	}
	f()
}

// slid runs what waited for the slide.
func (p *page) slid() {
	p.sliding = false
	waiting := p.still
	p.still = nil
	for _, f := range waiting {
		f()
	}
}

// side is where c comes in from: the right when it is further down the list
// than the chat it takes the place of, else the left.
func (p *page) side(last, c *chat) int {
	for _, g := range p.groups() {
		for _, s := range g.chats {
			switch {
			case s.chat == c && last != nil:
				return -1
			case s.chat == last && last != nil:
				return 1
			}
		}
	}
	return 1
}

// ---- the list ----

// listed is a line of the list: a saved chat, one held by the app, or both.
type listed struct {
	backend.AgentSession
	chat *chat
}

// group is a heading of the list and the chats under it.
type group struct {
	key   string // what its fold is remembered by
	name  string
	about string // a line under the name
	chats []listed
}

// groups is what the list shows: chats matching the search, by repository or
// by issue, the latest used first. One started here comes in before it is saved.
func (p *page) groups() []group {
	var all []listed
	held := map[string]*chat{}
	for _, c := range p.chats {
		if c.s.ID != "" {
			held[c.s.Agent+c.s.ID] = c
		}
	}
	for _, s := range p.sessions {
		key := s.Agent + s.ID
		all = append(all, listed{s, held[key]})
		delete(held, key)
	}
	for _, c := range p.chats {
		if c.s.ID == "" || held[c.s.Agent+c.s.ID] != nil {
			s := c.s
			s.Updated = c.used
			all = append(all, listed{s, c})
		}
	}
	slices.SortStableFunc(all, func(a, b listed) int { return b.Updated.Compare(a.Updated) })
	words := strings.Fields(strings.ToLower(p.search.Text))
	var out []group
	at := map[string]int{}
	for _, s := range all {
		ref, title := backend.IssueURLRef(s.IssueURL), p.issueTitle(s.IssueURL)
		text := strings.ToLower(strings.Join([]string{s.Title, s.Repo, s.Branch, s.IssueURL, ref, title, backend.AgentLabel(s.Agent)}, " "))
		if slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) }) {
			continue
		}
		g := group{key: s.Repo, name: backend.OrDefault(s.Repo, "Other folders")}
		if p.app != nil {
			g = group{key: "app", name: "Enhancements"}
		} else if p.by == byIssue {
			g = group{key: "#" + strings.ToLower(ref), name: backend.OrDefault(title, shortRef(ref))}
			if ref == "" {
				g.name = "No issue named"
			} else if title != "" {
				g.about = shortRef(ref)
			}
		}
		i, ok := at[g.key]
		if !ok {
			i = len(out)
			at[g.key] = i
			out = append(out, g)
		}
		out[i].chats = append(out[i].chats, s)
	}
	if i, ok := at["#"]; ok { // the chats about no issue go last
		out = append(slices.Delete(slices.Clone(out), i, i+1), out[i])
	}
	return out
}

// shortRef is owner/repo#123 without its owner.
func shortRef(ref string) string { return ref[strings.IndexByte(ref, '/')+1:] }

// emptyReason is what an empty list says.
func (p *page) emptyReason() string {
	switch {
	case p.app == nil && len(p.ui.Cfg.RepoFolders) == 0:
		return "Add your repo folders in Settings to list the chats held in them."
	case !p.scanned:
		return "Looking for chats…"
	case p.search.Text != "":
		return "No chat matches."
	case p.app != nil:
		return "No chats about the app yet. Press + to start one."
	}
	return "No Claude or Codex chats in your folders yet."
}

func (p *page) drawList() {
	p.noteIssues()
	p.showRebuild()
	defer p.list.Refresh()
	defer p.picks.Drawn()
	groups := p.groups()
	if len(groups) == 0 {
		why := widget.NewLabel(p.emptyReason())
		why.Wrapping = fyne.TextWrapWord
		p.list.Objects = []fyne.CanvasObject{why}
		return
	}
	var rows []*shell.Tappable
	var coming []*fyne.Container // what holds the lines on screen, each to come in by itself
	body := container.NewVBox()
	searching := p.search.Text != ""
	for i, g := range groups {
		open, chosen := p.folds[g.key]
		if !chosen {
			open = i == 0
		}
		shown, most := g.chats, sessionsShown
		if p.app != nil {
			most = enhancementsShown
		}
		if !searching && !p.all[g.key] && len(shown) > most {
			shown = slices.Clone(shown[:most])
			for _, s := range g.chats[most:] {
				if s.working() {
					shown = append(shown, s) // never behind Show more
				}
			}
		}
		lines := container.New(layout.NewCustomPaddedVBoxLayout(2))
		for _, s := range shown {
			row := p.row(s)
			rows = append(rows, row)
			if len(lines.Objects) > 0 {
				lines.Add(divider())
			}
			lines.Add(row)
		}
		if left := len(g.chats) - len(shown); left > 0 {
			more := shell.NewCardTappable(muted(caption(fmt.Sprintf("Show %d more", left), false)), func() {
				p.all[g.key] = true
				p.drawList()
			})
			rows = append(rows, more)
			lines.Add(divider())
			lines.Add(more)
		}
		name := widget.NewLabelWithStyle(fmt.Sprintf("%s (%d)", g.name, len(g.chats)), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		name.Truncation = fyne.TextTruncateEllipsis
		heading := gold(name)
		if g.about != "" {
			heading = container.New(layout.NewCustomPaddedVBoxLayout(-theme.InnerPadding()), heading, muted(caption(g.about, false)))
		}
		section := container.New(layout.NewCustomPaddedVBoxLayout(2))
		work := p.works[g.key]
		if work == nil {
			work = shell.NewWorkBar()
			p.works[g.key] = work
		}
		busy := slices.ContainsFunc(g.chats, listed.working)
		work.Set(busy && !open && !searching)
		head, area := shell.CollapseLine(heading, nil, lines, open || searching, 0, func(open bool) {
			work.Set(busy && !open)
			if !searching {
				p.folds[g.key] = open
			}
		}, func(final bool) { shell.Reflow(final, p.list, body, section) })
		section.Objects = []fyne.CanvasObject{head, work.Along(divider(), 0, -1), area}
		body.Add(section)
		coming = append(coming, section)
		if open || searching {
			coming = append(coming, lines)
		}
	}
	p.arrive(coming)
	p.list.Objects = []fyne.CanvasObject{shell.HoverRows(body, rows)}
}

// arrive uncovers the list's lines one after another when the menu is opened
// or grouped another way, as the app's other lists arrive.
func (p *page) arrive(boxes []*fyne.Container) {
	if !p.scanned {
		return
	}
	a := p.ui.Arrival(p.tabName(), p.by)
	if a == nil {
		return
	}
	type place struct {
		box *fyne.Container
		at  int
	}
	var places []place
	var pieces []fyne.CanvasObject
	for _, box := range boxes {
		for i, o := range box.Objects {
			if _, fold := o.(*shell.Fold); !fold {
				places, pieces = append(places, place{box, i}), append(pieces, o)
			}
		}
	}
	for i, o := range a.RevealFor(motionTime, pieces, shell.ArriveDelays(len(pieces)), nil) {
		places[i].box.Objects[places[i].at] = o
	}
}

func (p *page) row(s listed) *shell.Tappable {
	c := s.chat
	title := widget.NewLabel(backend.OrDefault(s.Title, "New chat"))
	title.Truncation = fyne.TextTruncateEllipsis
	about := []string{when(s.Updated, time.Now())}
	state := ""
	switch {
	case c != nil && len(c.prompts) > 0:
		state = "Needs input"
	case c != nil && c.working:
		state = "Working"
	case c != nil && len(c.waiting) > 0:
		state = "Waiting"
	case c != nil && c.unread && c.done:
		state = "Complete"
	case c != nil && c.unread:
		state = "New answer"
	case s.Missing:
		about = append(about, "folder gone")
	}
	if state != "" {
		about = append([]string{state}, about...)
		title.TextStyle.Bold = true
	}
	// The other half of where it belongs: the heading has the first.
	if ref := backend.IssueURLRef(s.IssueURL); p.by == byIssue {
		about = append(about, backend.OrDefault(s.Repo, "Other folders"))
	} else if name := p.issueTitle(s.IssueURL); name != "" {
		about = append(about, ref[strings.IndexByte(ref, '#'):]+" "+name)
	} else if ref != "" {
		about = append(about, shortRef(ref))
	}
	key := s.Agent + s.ID
	var work *shell.WorkBar
	if c != nil {
		key, work = c.key, c.work
		work.Set(s.working())
	}
	below := muted(caption(strings.Join(about, "  ·  "), false))
	lines := container.New(layout.NewCustomPaddedVBoxLayout(-theme.InnerPadding()), title, below)
	return p.picks.Row(key, c != nil && c == p.open, lines, work, func() { p.openListed(s) }, below)
}

// working says the chat's agent is at work.
func (s listed) working() bool { return s.chat != nil && s.chat.working && !s.chat.awaitingAnswer() }

func (p *page) openListed(s listed) {
	if s.chat != nil {
		p.show(s.chat)
		return
	}
	p.openSession(s.AgentSession)
}

// when is how long ago a chat was last used, short enough for a row.
func when(t, now time.Time) string {
	switch d := now.Sub(t); {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%d d", int(d.Hours()/24))
	case t.Year() == now.Year():
		return t.Format("2 Jan")
	}
	return t.Format("2 Jan 2006")
}
