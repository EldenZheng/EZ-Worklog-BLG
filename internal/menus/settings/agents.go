package settings

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// PickSavedPath opens the platform's file or folder picker; tests replace it.
var PickSavedPath = pickSavedPath

const everyRepo = "Every repository"

// agentSection is Settings for the EZ Chats menu. Each change is saved as it
// is made, as an org's colour is, and reaches the chats already open.
func agentSection(ui *shell.UI, toast *shell.Toast) fyne.CanvasObject {
	save := func(change func(*backend.Config)) bool {
		cfg := ui.Cfg
		change(&cfg)
		if err := ui.Store.SaveConfig(cfg); err != nil {
			ui.Errf(err)
			return false
		}
		ui.Cfg = cfg
		toast.Show("Settings saved")
		if shell.Hooks.AgentSettingsChanged != nil {
			shell.Hooks.AgentSettingsChanged(ui)
		}
		return true
	}

	skip := widget.NewCheck("Skip permission prompts", nil)
	skip.Checked = !ui.Cfg.AgentLimited
	skip.OnChanged = func(on bool) { save(func(c *backend.Config) { c.AgentLimited = !on }) }
	remote := widget.NewCheck("Remote control", nil)
	remote.Checked = !ui.Cfg.AgentRemoteOff
	remote.OnChanged = func(on bool) { save(func(c *backend.Config) { c.AgentRemoteOff = !on }) }
	var counts []string
	for n := 1; n <= backend.MaxAgentsAtOnce; n++ {
		counts = append(counts, strconv.Itoa(n))
	}
	atOnce := shell.NewGoldSelect(counts, nil)
	atOnce.SetSelected(strconv.Itoa(backend.AgentsAtOnce(ui.Cfg)))
	atOnce.OnChanged = func(v string) {
		if n, err := strconv.Atoi(v); err == nil {
			save(func(c *backend.Config) { c.AgentsAtOnce = n })
		}
	}

	var fonts []string
	for _, f := range backend.ChatFonts() {
		fonts = append(fonts, f.Name)
	}
	fonts = append(fonts, backend.ChatFontApp)
	font := shell.NewGoldSelect(fonts, nil)
	if f, ok := backend.ChatFontNamed(ui.Cfg.ChatFont); ok {
		font.SetSelected(f.Name)
	} else {
		font.SetSelected(backend.ChatFontApp)
	}
	font.OnChanged = func(name string) { save(func(c *backend.Config) { c.ChatFont = name }) }

	prompts := &agentList{ui: ui, add: "Add prompt",
		names: func() (out [][2]string) {
			for _, t := range backend.PromptTemplates(ui.Cfg) {
				out = append(out, [2]string{t.Name, repoNote(t.Repo) + firstWords(t.Text)})
			}
			return out
		},
		edit: func(i int, done func()) {
			list := slices.Clone(backend.PromptTemplates(ui.Cfg))
			var t backend.PromptTemplate
			if i >= 0 {
				t = list[i]
			}
			editPrompt(ui, t, func(t backend.PromptTemplate) bool {
				if i >= 0 {
					list[i] = t
				} else {
					list = append(list, t)
				}
				ok := save(func(c *backend.Config) { c.PromptTemplates = list })
				done()
				return ok
			})
		},
		remove: func(i int) {
			// Never nil: an emptied list stays empty rather than the defaults
			// coming back.
			list := slices.Delete(append([]backend.PromptTemplate{}, backend.PromptTemplates(ui.Cfg)...), i, i+1)
			save(func(c *backend.Config) { c.PromptTemplates = list })
		}}
	files := &agentList{ui: ui, add: "Add file or folder",
		names: func() (out [][2]string) {
			for _, f := range ui.Cfg.SavedPaths {
				out = append(out, [2]string{f.Name, repoNote(f.Repo) + f.Path})
			}
			return out
		},
		edit: func(i int, done func()) {
			list := slices.Clone(ui.Cfg.SavedPaths)
			var f backend.SavedPath
			if i >= 0 {
				f = list[i]
			}
			editSavedPath(ui, f, func(f backend.SavedPath) bool {
				if i >= 0 {
					list[i] = f
				} else {
					list = append(list, f)
				}
				ok := save(func(c *backend.Config) { c.SavedPaths = list })
				done()
				return ok
			})
		},
		remove: func(i int) {
			list := slices.Delete(slices.Clone(ui.Cfg.SavedPaths), i, i+1)
			save(func(c *backend.Config) { c.SavedPaths = list })
		}}
	others := &agentList{ui: ui, add: "Add agent",
		names: func() (out [][2]string) {
			for _, a := range ui.Cfg.AgentCommands {
				out = append(out, [2]string{a.Name, a.Command})
			}
			return out
		},
		edit: func(i int, done func()) {
			list := slices.Clone(ui.Cfg.AgentCommands)
			var a backend.AgentCommand
			if i >= 0 {
				a = list[i]
			}
			editAgent(ui, a, func(a backend.AgentCommand) bool {
				if i >= 0 {
					list[i] = a
				} else {
					list = append(list, a)
				}
				ok := save(func(c *backend.Config) { c.AgentCommands = list })
				done()
				return ok
			})
		},
		remove: func(i int) {
			list := slices.Delete(slices.Clone(ui.Cfg.AgentCommands), i, i+1)
			save(func(c *backend.Config) { c.AgentCommands = list })
		}}

	section := container.NewVBox(settingsTitle("EZ Chats"))
	fields := []fyne.CanvasObject{
		shell.LabeledHint("Permissions", "Claude and Codex run any command and change any file without asking. Unticked, they work inside the chat's folder and refuse the rest. Applies from a chat's next start.", shell.GoldTickChoice(skip)),
		shell.LabeledHint("Remote", "Chats opened here can be carried on from the Claude or ChatGPT app on your phone, while EZ Worklog is open. Whoever is signed in to those accounts can then run commands on this computer.", shell.GoldTickChoice(remote)),
		shell.LabeledHint("Chats working at once", "More wait their turn. Each takes about 200 MB, plus whatever it runs.", atOnce),
		shell.LabeledHint("Message font", "The font the messages in a chat are set in, from those this computer has.", font),
		shell.LabeledHint("Prompt buttons", "Each writes its text in the message box. {issue_title}, {issue_url}, {repo}, {branch} and {folder} are filled in.", prompts.view()),
		shell.LabeledHint("File buttons", "Each tells the agent to check that file or folder.", files.view()),
		shell.LabeledHint("Other agents", "AI coding tools besides Claude and Codex, such as Gemini CLI. Each is offered beside them when a chat starts, and opens in a terminal in the repository's folder with the message on the clipboard; its chat is not shown here. Write the whole command, with its own flag for skipping prompts, such as gemini --yolo.", others.view()),
	}
	for _, row := range pairRows(fields) {
		section.Add(row)
	}
	return section
}

func repoNote(repo string) string {
	if repo == "" {
		return ""
	}
	return repo + " only · "
}

func firstWords(text string) string { return strings.Join(strings.Fields(text), " ") }

// agentList is a short list the user adds to, edits and removes from.
type agentList struct {
	ui     *shell.UI
	add    string
	names  func() [][2]string // each line's name and what it is
	edit   func(i int, done func())
	remove func(i int)
	box    *fyne.Container
}

func (l *agentList) view() fyne.CanvasObject {
	l.box = container.NewVBox()
	l.draw()
	return container.NewVBox(l.box, container.NewHBox(settingsButton(l.add, func() { l.edit(-1, l.draw) })))
}

func (l *agentList) draw() {
	rows := newStorageRows()
	for i, line := range l.names() {
		name := widget.NewLabelWithStyle(line[0], fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		name.Truncation = fyne.TextTruncateEllipsis
		about := widget.NewLabel(line[1])
		about.Truncation = fyne.TextTruncateEllipsis
		about.SizeName = theme.SizeNameCaptionText
		del := shell.FadeDeleteIcon(func() {
			l.ui.ConfirmRemoval("Remove "+line[0]+"?", "Only the button goes. The file, folder or program it names is not touched.", "Remove", func() {
				l.remove(i)
				l.draw()
			})
		})
		fade := shell.NewFader(del)
		change := shell.QuietButton(settingsIconButton("", theme.DocumentCreateIcon(), func() { l.edit(i, l.draw) }))
		rows.add(container.NewBorder(nil, nil, nil, container.NewHBox(container.NewCenter(change), container.NewCenter(fade.View)), tightLines(name, about)), fade, del)
	}
	l.box.Objects = nil
	if len(l.names()) > 0 {
		l.box.Objects = []fyne.CanvasObject{rows.View}
	}
	l.box.Refresh()
}

// repoChoice picks the repository a button is for, from the clones in the
// repo folders.
func repoChoice(ui *shell.UI, repo string) (*shell.GoldSelect, func() string) {
	options := []string{everyRepo}
	if repo != "" {
		options = append(options, repo)
	}
	choice := shell.NewGoldSelect(options, nil)
	choice.Searchable = true
	choice.SetSelected(backend.OrDefault(repo, everyRepo))
	cfg := ui.Cfg
	var clones []backend.LocalClone
	ui.Async(func() error {
		clones = backend.LocalClones(cfg)
		return nil
	}, func() {
		for _, c := range clones {
			if name := filepath.Base(c.Dir); !slices.Contains(options, name) {
				options = append(options, name)
			}
		}
		choice.Options = options
		choice.Refresh()
	})
	return choice, func() string {
		if choice.Selected == everyRepo {
			return ""
		}
		return choice.Selected
	}
}

// editForm is a small form that stays open until what it holds is saved.
// check gives what is missing, or saves and gives "".
func editForm(ui *shell.UI, title string, check func() string, fields ...fyne.CanvasObject) {
	wrong := widget.NewLabel("")
	wrong.Wrapping = fyne.TextWrapWord
	wrong.Hide()
	var popup *widget.PopUp
	cancel := settingsButton("Cancel", func() { shell.ClosePopUp(popup) })
	save := settingsButton("Save", func() {
		if text := check(); text != "" {
			wrong.SetText(text)
			wrong.Show()
			popup.Content.Refresh()
			return
		}
		shell.ClosePopUp(popup)
	})
	popup = ui.ShowConfirmation(title, container.NewVBox(append(fields, wrong)...), shell.DialogButtons(cancel, save))
}

const notSaved = "This could not be saved."

func editPrompt(ui *shell.UI, t backend.PromptTemplate, save func(backend.PromptTemplate) bool) {
	name := widget.NewEntry()
	name.SetText(t.Name)
	name.SetPlaceHolder("Name on the button")
	text := widget.NewMultiLineEntry()
	text.Wrapping = fyne.TextWrapWord
	text.SetMinRowsVisible(8)
	text.SetText(t.Text)
	repo, picked := repoChoice(ui, t.Repo)
	editForm(ui, "Prompt button", func() string {
		next := backend.PromptTemplate{Name: strings.TrimSpace(name.Text), Text: strings.TrimSpace(text.Text), Repo: picked()}
		if next.Name == "" || next.Text == "" {
			return "Give it a name and a prompt."
		}
		if !save(next) {
			return notSaved
		}
		return ""
	}, shell.Labeled("Name", name), shell.Labeled("Prompt", text), shell.Labeled("Show in", repo))
}

func editSavedPath(ui *shell.UI, f backend.SavedPath, save func(backend.SavedPath) bool) {
	name := widget.NewEntry()
	name.SetText(f.Name)
	name.SetPlaceHolder("Blank uses the file's own name")
	path := widget.NewEntry()
	path.SetText(f.Path)
	path.SetPlaceHolder(`D:\notes\rules.md, or a folder`)
	repo, picked := repoChoice(ui, f.Repo)
	choose := func(label string, file bool) *widget.Button {
		var b *widget.Button
		b = settingsButton(label, func() {
			b.Disable()
			PickSavedPath(ui, file, func(chosen string, err error) {
				b.Enable()
				if err != nil {
					ui.Errf(err)
				} else if chosen != "" {
					path.SetText(chosen)
				}
			})
		})
		return b
	}
	buttons := container.NewHBox(choose("Choose file", true), choose("Choose folder", false))
	editForm(ui, "File button", func() string {
		// Copy as path, in Explorer, puts quotes round it.
		next := backend.SavedPath{Name: strings.TrimSpace(name.Text), Path: strings.Trim(strings.TrimSpace(path.Text), `"`), Repo: picked()}
		if next.Path == "" {
			return "Give the file or folder's path."
		}
		if !filepath.IsAbs(next.Path) {
			return "Give the whole path, from the drive on."
		}
		if _, err := os.Stat(next.Path); err != nil {
			return "Nothing is there: " + next.Path
		}
		next.Name = backend.OrDefault(next.Name, filepath.Base(next.Path))
		if !save(next) {
			return notSaved
		}
		return ""
	}, shell.Labeled("Path", container.NewVBox(path, buttons)), shell.Labeled("Name", name), shell.Labeled("Show in", repo))
}

func editAgent(ui *shell.UI, a backend.AgentCommand, save func(backend.AgentCommand) bool) {
	name := widget.NewEntry()
	name.SetText(a.Name)
	name.SetPlaceHolder("Gemini")
	command := widget.NewEntry()
	command.SetText(a.Command)
	command.SetPlaceHolder("gemini --yolo")
	editForm(ui, "Other agent", func() string {
		next := backend.AgentCommand{Name: strings.TrimSpace(name.Text), Command: strings.TrimSpace(command.Text)}
		if next.Name == "" || next.Command == "" {
			return "Give it a name and a command."
		}
		for _, own := range backend.Agents {
			if strings.EqualFold(backend.AgentLabel(own), next.Name) {
				return next.Name + " already has a chat in the app. Use another name."
			}
		}
		if !save(next) {
			return notSaved
		}
		return ""
	}, shell.Labeled("Name", name), shell.Labeled("Command", command))
}

// gold is the row theme for a figure that stands out.
func gold(o fyne.CanvasObject) fyne.CanvasObject {
	return container.NewThemeOverride(o, widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: widgets.LogoGold})
}
