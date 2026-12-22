package sessions

import (
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"golang.design/x/clipboard"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// readClipboardImage is held in a variable so tests can stand in for it.
var readClipboardImage = shell.ReadClipboardImage

// messageEntry is a message box: Enter sends, Shift+Enter starts a new line,
// and pasting takes an image as well as text.
type messageEntry struct {
	widget.Entry
	send  func() // nil in a form with a button of its own; Enter is then a new line
	image func([]byte)
	fail  func(error)
	// escape stops the agent, and says whether there was one to stop.
	escape func() bool
}

func (e *messageEntry) TypedKey(k *fyne.KeyEvent) {
	if k.Name == fyne.KeyEscape && e.escape != nil && e.escape() {
		return
	}
	if e.send != nil && (k.Name == fyne.KeyReturn || k.Name == fyne.KeyEnter) {
		driver, ok := fyne.CurrentApp().Driver().(desktop.Driver)
		if !ok || driver.CurrentKeyModifiers() == 0 {
			e.send()
			return
		}
	}
	e.Entry.TypedKey(k)
}

func (e *messageEntry) TypedShortcut(shortcut fyne.Shortcut) {
	paste, ok := shortcut.(*fyne.ShortcutPaste)
	if !ok || e.Disabled() || paste.Clipboard != fyne.CurrentApp().Clipboard() {
		e.Entry.TypedShortcut(shortcut)
		return
	}
	data, err := readClipboardImage()
	switch {
	case err == nil:
		e.image(data)
	case errors.Is(err, clipboard.ErrNoData) || paste.Clipboard.Content() != "":
		e.Entry.TypedShortcut(shortcut)
	default:
		e.fail(err)
	}
}

// insertion pastes text of the app's own through the entry, so it lands at the
// caret and can be undone like typing. The system's clipboard is untouched.
type insertion string

func (i insertion) Content() string { return string(i) }
func (insertion) SetContent(string) {}

// composer is a message being written: its text, its pasted images, and the
// buttons that write a prompt or name a saved file. A chat's foot and the form
// that starts a chat are both built on it.
type composer struct {
	ui     *shell.UI
	entry  *messageEntry
	images []string
	thumbs *fyne.Container
	chips  *fyne.Container
	// facts is what the prompts are filled in with.
	facts func() backend.PromptFacts
	// named hears the link given for a prompt that needed one.
	named func(link string)
	// changed runs when the composer's height may have changed.
	changed func()
	// edited runs when what it holds changes.
	edited func()
}

func newComposer(ui *shell.UI, placeholder string, minRows, maxRows int, facts func() backend.PromptFacts, send, changed func()) *composer {
	c := &composer{ui: ui, thumbs: container.NewHBox(), chips: container.NewVBox(), facts: facts, changed: changed}
	c.entry = &messageEntry{send: send, image: c.addImage, fail: ui.Errf}
	c.entry.MultiLine = true
	c.entry.Wrapping = fyne.TextWrapWord
	c.entry.ExtendBaseWidget(c.entry)
	c.entry.SetPlaceHolder(placeholder)
	c.entry.SetMinRowsVisible(minRows)
	grow := shell.AutoGrow(&c.entry.Entry, minRows, maxRows, c.relayout)
	c.entry.OnChanged = func(string) {
		grow()
		c.edit()
	}
	c.thumbs.Hide()
	c.drawChips()
	return c
}

func (c *composer) edit() {
	if c.edited != nil {
		c.edited()
	}
}

// empty says nothing has been written or pasted.
func (c *composer) empty() bool {
	return strings.TrimSpace(c.entry.Text) == "" && len(c.images) == 0
}

func (c *composer) relayout() {
	if c.changed != nil {
		c.changed()
	}
}

// drawChips lays the prompt and file buttons that belong to the chat's
// repository. Settings is where they are edited.
func (c *composer) drawChips() {
	repo := c.facts().Repo
	c.chips.Objects = nil
	line := func(name string, chips []fyne.CanvasObject) {
		if len(chips) == 0 {
			return
		}
		caption := widget.NewLabel(name)
		caption.SizeName = theme.SizeNameCaptionText
		c.chips.Add(container.NewBorder(nil, nil, container.NewVBox(caption), nil, shell.FilterGroup(&widgets.WrapRowLayout{}, chips...)))
	}
	var prompts, files []fyne.CanvasObject
	for _, t := range backend.PromptTemplates(c.ui.Cfg) {
		if backend.ForRepo(t.Repo, repo) {
			prompts = append(prompts, shell.NewCardTappable(chip(t.Name, widgets.LogoGold), func() {
				c.prompt(t)
			}))
		}
	}
	for _, f := range c.ui.Cfg.SavedPaths {
		if backend.ForRepo(f.Repo, repo) {
			files = append(files, shell.NewCardTappable(chip(f.Name, theme.Color(theme.ColorNameForeground)), func() {
				c.insert(savedPathPrompt(f.Path))
			}))
		}
	}
	line("Prompts", prompts)
	line("Files", files)
	c.chips.Refresh()
	c.relayout()
}

// chip is a button over the message box, edged like the box itself.
func chip(text string, ink color.Color) fyne.CanvasObject {
	tag, _ := shell.EdgedTagText(text, ink, theme.Color(theme.ColorNameInputBorder))
	return tag
}

// prompt writes a template filled in. One about an issue or pull request the
// chat does not know asks for its link first.
func (c *composer) prompt(t backend.PromptTemplate) {
	if c.facts().IssueURL != "" || !strings.Contains(t.Text, "{issue_url}") {
		c.insert(backend.FillPrompt(t.Text, c.facts()))
		return
	}
	link := widget.NewEntry()
	link.SetPlaceHolder("https://github.com/owner/repo/pull/123 or /issues/123")
	link.SetText(backend.FirstIssueURL(fyne.CurrentApp().Clipboard().Content()))
	state := caption("", true)
	state.Hide()
	var popup *widget.PopUp
	use := func() {
		url := backend.FirstIssueURL(link.Text)
		if url == "" {
			state.SetText("That is not a link to a GitHub issue or pull request.")
			state.Show()
			return
		}
		shell.ClosePopUp(popup)
		facts := c.facts()
		facts.IssueURL = url
		if c.named != nil {
			c.named(url)
		}
		c.insert(backend.FillPrompt(t.Text, facts))
	}
	link.OnSubmitted = func(string) { use() }
	popup = c.ui.ShowConfirmation(t.Name, container.NewVBox(shell.Labeled("Link to the pull request or issue", link), gold(state)),
		shell.DialogButtons(widget.NewButton("Cancel", func() { shell.ClosePopUp(popup) }), widget.NewButton("Use this link", use)))
	c.ui.Win.Canvas().Focus(link)
}

// savedPathPrompt points the agent at a saved file or folder.
func savedPathPrompt(path string) string {
	what := "file"
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		what = "folder"
	}
	return "Check this " + what + `: "` + path + `"`
}

// insert writes text at the caret, on a line of its own.
func (c *composer) insert(text string) {
	before := string([]rune(c.entry.Text)[:c.entry.CursorTextOffset()])
	if before != "" && !strings.HasSuffix(before, "\n") {
		text = "\n" + text
	}
	c.entry.Entry.TypedShortcut(&fyne.ShortcutPaste{Clipboard: insertion(text)})
	c.focus()
}

func (c *composer) focus() {
	if canvas := fyne.CurrentApp().Driver().CanvasForObject(c.entry); canvas != nil {
		canvas.Focus(c.entry)
	}
}

func (c *composer) addImage(data []byte) {
	path, err := backend.SaveChatImage(data)
	if err != nil {
		c.ui.Errf(err)
		return
	}
	c.images = append(c.images, path)
	c.drawImages()
}

func (c *composer) drawImages() {
	c.thumbs.Objects = nil
	for i, path := range c.images {
		remove := shell.FadeDeleteIcon(func() {
			c.images = append(append([]string(nil), c.images[:i]...), c.images[i+1:]...)
			c.drawImages()
		})
		c.thumbs.Add(container.NewHBox(thumbnail(path, 72), container.NewVBox(remove)))
	}
	shell.ShowIf(c.thumbs, len(c.images) > 0)
	c.thumbs.Refresh()
	c.relayout()
	c.edit()
}

// take empties the composer and returns what it held. ok is false when there
// is nothing to send.
func (c *composer) take() (text string, images []string, ok bool) {
	text, images = strings.TrimSpace(c.entry.Text), c.images
	if text == "" && len(images) == 0 {
		return "", nil, false
	}
	c.images = nil
	c.entry.SetText("")
	c.drawImages()
	return text, images, true
}

// giveBack returns a message that could not be sent, unless another has been
// started since.
func (c *composer) giveBack(text string, images []string) {
	if c.entry.Text == "" && len(c.images) == 0 {
		c.images = images
		c.entry.SetText(text)
		c.drawImages()
	}
}

// restore puts a message back in the box to be edited, before anything
// written there since.
func (c *composer) restore(text string, images []string) {
	if now := strings.TrimSpace(c.entry.Text); now != "" {
		text = strings.TrimSpace(text + "\n\n" + now)
	}
	c.entry.SetText(text)
	c.images = append(append([]string(nil), images...), c.images...)
	c.drawImages()
	c.focus()
}

func (c *composer) view(right fyne.CanvasObject) fyne.CanvasObject {
	return container.NewVBox(c.chips, c.thumbs, container.NewBorder(nil, nil, nil, right, c.entry))
}

func thumbnail(path string, height float32) fyne.CanvasObject {
	picture := canvas.NewImageFromFile(filepath.Clean(path))
	picture.FillMode = canvas.ImageFillContain
	picture.SetMinSize(fyne.NewSize(height*1.5, height))
	return picture
}
