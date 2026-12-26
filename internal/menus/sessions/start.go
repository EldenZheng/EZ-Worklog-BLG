package sessions

import (
	"context"
	"fmt"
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

// onGitHub is the last choice of repository: one that is not cloned yet.
const onGitHub = "Another repository on GitHub…"

// startNeeds is what starting a chat cannot do without. Elsewhere the repo
// folders are optional, and only skip a step.
var startNeeds = func() shell.Setting {
	s := shell.RepoFoldersSetting
	s.Optional = false
	s.Why = "An agent works in one of your clones. The app looks for them in these folders, and clones a new repository into one of them."
	return s
}()

// StartForIssue opens the form that starts a chat about a Kanban issue.
func StartForIssue(ui *shell.UI, issue shell.SessionIssue) {
	if len(pages[ui]) > 0 {
		p := pages[ui][0]
		issue.Title = backend.OrDefault(issue.Title, p.issueTitle(issue.URL))
		p.startForm(issue)
	}
}

// starter is the form that starts a chat: the agent, the repository, and the
// first message.
type starter struct {
	p       *page
	issue   shell.SessionIssue
	popup   *widget.PopUp
	agent   *shell.GoldSelect
	models  *shell.GoldSelect
	efforts *shell.GoldSelect
	model   string // as in chat: "" until one is picked
	effort  string
	answers *fyne.Container // the model and effort choices, for an agent that lists them
	thinks  fyne.CanvasObject
	repo    *shell.GoldSelect
	clones  []backend.LocalClone // and the chat folders
	branch  string
	plain   bool // the folder picked is no git repository
	about   *widget.Label
	github  *fyne.Container
	picked  func() string // the GitHub repository picked
	into    *shell.GoldSelect
	apart   *widget.Check
	apartIs *widget.Label
	ways    *fyne.Container // the worktree and branch choices, for a git repository
	linked  *widget.Check   // work in the issue's own branch
	linkRow *fyne.Container
	message *composer
	state   *widget.Label
	start   *widget.Button
	cancel  context.CancelFunc

	// from is the chat this one goes on with, nil for a chat of its own; with
	// is the agent to do it, and earlier what was said (see chat.carryOn).
	from          *chat
	with, earlier string
}

func (p *page) startForm(issue shell.SessionIssue) {
	if p.app != nil {
		p.showStart(issue, "")
		return
	}
	p.ui.NeedSettings("Starting a chat", "", []shell.Setting{startNeeds}, func() { p.showStart(issue, "") }, nil)
}

// wrapped is a line of explanation in the form.
func wrapped(text string) *widget.Label { return caption(text, true) }

func gold(l *widget.Label) fyne.CanvasObject {
	return container.NewThemeOverride(l, widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: widgets.LogoGold})
}

// showStart opens the form with text as the first message, else the prompt for
// issue.
func (p *page) showStart(issue shell.SessionIssue, text string) {
	p.showForm(&starter{p: p, issue: issue}, text)
}

func (p *page) showForm(f *starter, text string) {
	ui, issue := p.ui, f.issue

	var agents []string
	for _, a := range backend.InstalledAgents() {
		agents = append(agents, backend.AgentLabel(a))
	}
	// One in a terminal could not say when it is done, or be sent a whole chat.
	if p.app == nil && f.from == nil {
		for _, c := range ui.Cfg.AgentCommands {
			agents = append(agents, c.Name)
		}
	}
	f.agent = shell.NewGoldSelect(agents, func(string) {
		f.model, f.effort = "", ""
		f.drawModels()
		f.describe()
	})
	f.agent.PlaceHolder = "Pick an agent"
	if len(agents) == 0 {
		f.agent.PlaceHolder = "Install Claude Code or Codex first"
		f.agent.Disable()
	}
	f.models, f.efforts = shell.NewGoldSelect(nil, nil), shell.NewGoldSelect(nil, nil)
	f.thinks = container.New(layout.NewCustomPaddedLayout(0, 0, theme.Padding(), 0), shell.Labeled("Effort", f.efforts))
	f.answers = container.NewGridWithColumns(2, shell.Labeled("Model", f.models), f.thinks)
	f.answers.Hide()

	f.about = wrapped("")
	f.repo = shell.NewGoldSelect(nil, func(string) { f.repoPicked() })
	f.repo.Searchable = true
	f.repo.PlaceHolder = "Looking in your repo folders…"
	picker := ui.NewRepoPicker()
	f.picked = picker.Value
	f.into = shell.NewGoldSelect(ui.Cfg.RepoFolders, nil)
	if len(ui.Cfg.RepoFolders) > 0 {
		f.into.SetSelected(ui.Cfg.RepoFolders[0])
	}
	f.github = container.NewVBox(picker.Widget(), shell.Labeled("Clone it into", f.into))
	f.github.Hide()

	f.apart = widget.NewCheck("Work in a separate copy (a git worktree)", func(bool) { f.describe() })
	f.apart.Checked = f.from == nil && issue != (shell.SessionIssue{})
	f.apartIs = wrapped("")
	f.linked = widget.NewCheck("Create the issue's branch on GitHub, linked to it", func(bool) { f.describe() })
	f.linked.Checked = true
	f.linkRow = container.NewVBox(shell.GoldTickChoice(f.linked))
	shell.ShowIf(f.linkRow, backend.IssueBranch(issue.URL) != "")

	ask := "What should it do? Ctrl+V pastes an image."
	if p.app != nil {
		ask = "What should change in the app? Ctrl+V pastes an image."
	}
	f.message = newComposer(ui, ask, 6, 16, f.facts, f.run, func() { f.relayout() })
	f.message.named = f.named
	if text != "" {
		f.message.entry.SetText(text)
	} else if issue != (shell.SessionIssue{}) {
		f.message.entry.SetText(issuePrompt(ui.Cfg, f.facts()))
	}
	f.state = wrapped("")
	f.state.Hide()

	body := container.NewVBox(shell.Labeled("Agent", f.agent), f.answers)
	f.ways = container.NewVBox(shell.GoldTickChoice(f.apart), f.linkRow)
	if f.from != nil {
		body.Add(wrapped(fmt.Sprintf("It works in the same folder, %s. What was said with %s so far goes along with the first message.",
			f.from.s.Dir, backend.AgentLabel(f.from.s.Agent))))
	} else if p.app == nil {
		body.Add(shell.Labeled("Repository", container.NewVBox(f.repo, muted(f.about), f.github)))
		body.Add(container.NewVBox(f.ways, muted(f.apartIs)))
	}
	body.Add(shell.LabeledHint("First message", "Enter starts the chat. Shift+Enter adds a line.", f.message.view()))
	switch {
	case p.app != nil:
		body.Add(wrapped("It works in the app's own source, " + p.app.Code + ", while the app stays open. When it is done, Close and rebuild comes up beside the menu's name."))
		if !ui.Cfg.AgentLimited {
			body.Add(wrapped("It runs commands and changes files without asking you first. Settings > EZ Chats changes that."))
		}
	case !ui.Cfg.AgentLimited:
		body.Add(wrapped("It runs commands and changes files without asking you first, and reads the issue's comments, which others can write. Settings > EZ Chats changes that."))
	}
	body.Add(gold(f.state))

	cancel := widget.NewButton("Cancel", f.close)
	f.start = widget.NewButton("Start chat", f.run)
	title := "New chat"
	if p.app != nil {
		title = "New enhancement"
	}
	switch {
	case f.from != nil:
		title = "Continue in a new chat"
	case issue.Title != "":
		title = "Start a chat: " + issue.Title
	}
	f.popup = ui.ShowLongNotice(title, body, shell.DialogButtons(cancel, shell.ConfirmButton(f.start)))
	p.starting = f
	if with := backend.AgentLabel(f.with); slices.Contains(agents, with) {
		f.agent.SetSelected(with)
	} else if len(agents) > 0 {
		f.agent.SetSelected(agents[0])
	}
	p.figures.ask(false) // from Kanban, the menu may not have been opened yet
	if p.app != nil || f.from != nil {
		return
	}
	f.setClones(p.clones)
	cfg := ui.Cfg
	clones := []backend.LocalClone{}
	ui.Async(func() error {
		clones = append(clones, backend.LocalClones(cfg)...)
		return nil
	}, func() {
		p.clones = clones // not nil, even when there are none: they were looked for
		f.setClones(clones)
	})
}

// issuePrompt is the message the form starts with: the first template about an
// issue, or the issue alone.
func issuePrompt(cfg backend.Config, facts backend.PromptFacts) string {
	for _, t := range backend.PromptTemplates(cfg) {
		if t.Repo == "" && strings.Contains(t.Text, "{issue_url}") {
			return backend.FillPrompt(t.Text, facts)
		}
	}
	return strings.TrimSpace(facts.IssueTitle + "\n" + facts.IssueURL)
}

func (f *starter) relayout() {
	if f.popup != nil {
		f.message.fitChips(f.message.form.Size().Width, f.popup.Size().Height)
		f.popup.Content.Refresh()
	}
}

func (f *starter) say(text string) {
	f.state.SetText(text)
	shell.ShowIf(f.state, text != "")
	f.relayout()
}

// setClones fills the repository list: those the issue looks to be about
// first, then the rest, then the chat folders, then GitHub.
func (f *starter) setClones(clones []backend.LocalClone) {
	if f.p.clones == nil {
		return // still looking
	}
	clones = withChatFolders(f.p.ui.Cfg, clones)
	f.clones = clones
	likely := backend.SuggestClones(clones, f.issue.Title, f.issue.URL)
	var names []string
	for _, c := range append(slices.Clone(likely), clones...) {
		if !slices.Contains(names, c.Name) {
			names = append(names, c.Name)
		}
	}
	f.repo.Options = append(names, onGitHub)
	f.repo.PlaceHolder = "Pick a repository"
	f.repo.Refresh()
	if f.repo.Selected == "" && len(likely) > 0 {
		f.repo.SetSelected(likely[0].Name)
		f.about.SetText("A guess from the issue. Check it before you start.")
		f.relayout()
	}
}

// withChatFolders is clones and, after them, the chat folders that are not among
// them. One called what another is goes by its whole path.
func withChatFolders(cfg backend.Config, clones []backend.LocalClone) []backend.LocalClone {
	out := slices.Clone(clones)
	for _, dir := range backend.ChatFolders(cfg) {
		dir = filepath.Clean(dir)
		if slices.ContainsFunc(out, func(c backend.LocalClone) bool { return strings.EqualFold(c.Dir, dir) }) {
			continue
		}
		name := backend.ProjectName(dir)
		if slices.ContainsFunc(out, func(c backend.LocalClone) bool { return strings.EqualFold(c.Name, name) }) {
			name = dir
		}
		out = append(out, backend.LocalClone{Name: name, Dir: dir})
	}
	return out
}

// named takes link as what the chat is about, and guesses the repository from it.
func (f *starter) named(link string) {
	if f.issue.URL == "" {
		f.issue.URL = link
		if f.p.app != nil || f.from != nil {
			return
		}
		f.setClones(f.clones)
		shell.ShowIf(f.linkRow, backend.IssueBranch(link) != "")
		f.describe()
	}
}

// issueBranch is the branch to make for the issue, "" for none.
func (f *starter) issueBranch() string {
	if f.p.app != nil || f.from != nil || f.plain || !f.linked.Checked {
		return ""
	}
	return backend.IssueBranch(f.issue.URL)
}

func (f *starter) clone() (backend.LocalClone, bool) {
	if f.from != nil {
		return backend.LocalClone{Name: f.from.s.Repo, Dir: f.from.s.Dir}, true
	}
	if app := f.p.app; app != nil {
		return backend.LocalClone{Name: filepath.Base(app.Dir), Dir: app.Dir}, true
	}
	i := slices.IndexFunc(f.clones, func(c backend.LocalClone) bool { return c.Name == f.repo.Selected })
	if i < 0 {
		return backend.LocalClone{}, false
	}
	return f.clones[i], true
}

func (f *starter) repoPicked() {
	f.about.SetText("")
	f.branch, f.plain = "", false
	shell.ShowIf(f.github, f.repo.Selected == onGitHub)
	if c, ok := f.clone(); ok {
		f.about.SetText(c.Dir)
		f.plain = !backend.IsClone(c.Dir)
		var branch string
		f.p.ui.Async(func() error {
			branch = backend.CloneBranch(c.Dir)
			return nil
		}, func() {
			if now, ok := f.clone(); ok && now.Dir == c.Dir {
				f.branch = branch
				f.describe()
			}
		})
	}
	shell.ShowIf(f.ways, !f.plain)
	f.message.drawChips()
	f.describe()
}

// describe says where the agent will work.
func (f *starter) describe() {
	if f.apartIs == nil || f.message == nil {
		return // still being built
	}
	from := "the branch your clone is on"
	if f.branch != "" {
		from = f.branch
	}
	own := f.issueBranch()
	switch {
	case f.plain:
		f.apartIs.SetText("It works in the folder itself, which is no git repository.")
	case f.apart.Checked:
		f.apartIs.SetText(fmt.Sprintf("Its own folder on a new branch, %s, from %s. Your clone and unsaved work stay as they are.",
			backend.OrDefault(own, backend.WorktreeName(f.issue.Title, f.issue.URL, time.Now())), from))
	case own != "":
		f.apartIs.SetText(fmt.Sprintf("Your clone itself moves to a new branch, %s, from %s, with its unsaved work.", own, from))
	default:
		f.apartIs.SetText("It works in your clone itself, on " + from + ".")
	}
	if _, ok := f.command(); ok {
		f.apartIs.SetText(f.apartIs.Text + " " + f.agent.Selected + " opens in a terminal, with the message on the clipboard to paste.")
	}
	f.relayout()
}

// drawModels lists the models the picked agent offers and how hard the picked one
// can think, as a chat does under Send.
func (f *starter) drawModels() {
	agent := f.agentID()
	plan := f.p.figures.plans[agent]
	models, picked := f.p.figures.offered(agent, f.model, "")
	f.models.OnChanged = func(name string) {
		if i := slices.Index(f.models.Options, name); i >= 0 && i < len(models) {
			f.model = models[i].ID
			if agent == backend.AgentCodex {
				f.effort = supportedEffort(models[i], f.effort, plan.Effort)
			} else {
				f.effort = supportedEffort(models[i], f.effort)
			}
			f.drawModels()
		}
	}
	effort := f.effort
	if effort == "" && plan != nil {
		effort = plan.Effort
	}
	levels, _ := drawChoices(f.models, f.efforts, models, picked, effort)
	f.efforts.OnChanged = func(name string) {
		if i := slices.Index(f.efforts.Options, name); i >= 0 && i < len(levels) {
			// An effort belongs to the model shown, even if the user
			// accepted that model without opening its picker.
			if agent == backend.AgentCodex {
				f.model = models[picked].ID
			}
			f.effort = levels[i]
		}
	}
	shell.ShowIf(f.thinks, len(levels) > 0)
	shell.ShowIf(f.answers, len(models) > 0)
	f.relayout()
}

// agentID is the picked agent, "" when it is one of the user's own or none.
func (f *starter) agentID() string {
	i := slices.IndexFunc(backend.Agents, func(a string) bool { return backend.AgentLabel(a) == f.agent.Selected })
	if i < 0 {
		return ""
	}
	return backend.Agents[i]
}

// command is the picked agent's command line, when it is one of the user's own.
func (f *starter) command() (string, bool) {
	if f.agentID() != "" {
		return "", false
	}
	for _, c := range f.p.ui.Cfg.AgentCommands {
		if c.Name == f.agent.Selected {
			return c.Command, true
		}
	}
	return "", false
}

func (f *starter) facts() backend.PromptFacts {
	if f.from != nil {
		return f.from.facts()
	}
	facts := backend.PromptFacts{IssueTitle: f.issue.Title, IssueURL: f.issue.URL, Branch: f.branch}
	if c, ok := f.clone(); ok {
		facts.Repo, facts.Folder = filepath.Base(c.Dir), c.Dir
	}
	return facts
}

func (f *starter) close() {
	if f.cancel != nil {
		f.cancel()
	}
	f.leave()
}

// leave closes the form.
func (f *starter) leave() {
	if f.p.starting == f {
		f.p.starting = nil
	}
	shell.ClosePopUp(f.popup)
}

// run gets the folder ready, then starts the chat in it.
func (f *starter) run() {
	if f.start.Disabled() {
		return
	}
	if f.agent.Selected == "" {
		f.say("Pick an agent.")
		return
	}
	clone, local := f.clone()
	wanted := ""
	if f.repo.Selected == onGitHub {
		wanted = f.picked()
		// One already cloned is used as it is.
		if i := slices.IndexFunc(f.clones, func(c backend.LocalClone) bool { return strings.EqualFold(c.Repo, wanted) }); wanted != "" && i >= 0 {
			clone, local, wanted = f.clones[i], true, ""
		}
	}
	if !local && wanted == "" {
		f.say("Pick a repository.")
		return
	}
	if wanted != "" {
		f.say("Cloning " + wanted + ". A large one takes a few minutes.")
	} else {
		f.say("Getting the folder ready.")
	}
	f.start.Disable()
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	apart, into, name := f.apart.Checked && !f.plain, f.into.Selected, backend.WorktreeName(f.issue.Title, f.issue.URL, time.Now())
	own, link := f.issueBranch(), f.issue.URL
	dir, note, branch := clone.Dir, "", ""
	repo := backend.ProjectName(dir)
	if wanted != "" {
		repo = wanted[strings.IndexByte(wanted, '/')+1:]
	}
	made := false
	var failed error
	f.p.ui.Async(func() error {
		if wanted != "" {
			if dir, failed = backend.CloneRepo(ctx, wanted, into); failed != nil {
				return nil
			}
		}
		if apart && ctx.Err() == nil {
			if dir, note, failed = backend.NewWorktree(dir, name, own); failed != nil {
				return nil
			}
			made = true
		} else if own != "" && ctx.Err() == nil {
			if failed = backend.SwitchToIssueBranch(dir, own); failed != nil {
				return nil
			}
		}
		if backend.IsClone(dir) {
			branch = backend.CloneBranch(dir)
		}
		if own != "" && ctx.Err() == nil {
			said, err := backend.LinkIssueBranch(dir, branch, link)
			note = strings.TrimSpace(note + "\n" + branchNote(branch, said, err))
		}
		return nil
	}, func() {
		cancelled := ctx.Err() != nil
		cancel()
		f.cancel = nil
		switch {
		case cancelled && made:
			shell.ShowInformation("Not started", "The chat was cancelled, but its worktree was already made:\n"+dir, f.p.ui.Win)
		case cancelled:
		case failed != nil:
			f.start.Enable()
			f.say(failed.Error())
		default:
			f.open(repo, dir, branch, note)
		}
	})
}

func (f *starter) open(repo, dir, branch, note string) {
	ui := f.p.ui
	text, images, _ := f.message.take()
	// The branch and folder are the ones it runs in, known only now.
	text = backend.FillPrompt(text, backend.PromptFacts{IssueTitle: f.issue.Title, IssueURL: f.issue.URL, Repo: repo, Branch: branch, Folder: dir})
	if line, ok := f.command(); ok {
		for _, path := range images {
			text += "\n" + `Image: "` + path + `"`
		}
		if err := backend.OpenInTerminal(dir, line); err != nil {
			f.message.giveBack(text, nil)
			f.start.Enable()
			f.say(err.Error())
			return
		}
		fyne.CurrentApp().Clipboard().SetContent(text)
		f.leave()
		return
	}
	f.leave()
	if ui.Tabs != nil {
		ui.Tabs.SelectName(f.p.tabName())
	}
	s := backend.AgentSession{Agent: f.agentID(), Dir: dir, Repo: repo, Branch: branch, Title: f.issue.Title, IssueURL: f.issue.URL, Updated: time.Now()}
	if f.from != nil {
		s.Repo, s.Title = f.from.s.Repo, f.from.s.Title
		f.from.composer.take() // it came along in the form
	}
	c := newChat(f.p, s)
	c.earlier = f.earlier
	c.issueTitle = f.issue.Title
	c.model, c.effort = f.model, f.effort
	c.drawModels()
	f.p.chats = append(f.p.chats, c)
	f.p.show(c)
	if note != "" {
		c.note(note)
	}
	if text != "" || len(images) > 0 {
		c.submit(text, images)
	}
}
