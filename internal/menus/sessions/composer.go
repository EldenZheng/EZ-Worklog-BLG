package sessions

import (
	"errors"
	"image/color"
	"os"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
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
	send  func()
	image func([]byte)
	fail  func(error)
	// escape stops the agent, and says whether there was one to stop.
	escape func() bool
}

func (e *messageEntry) TypedKey(k *fyne.KeyEvent) {
	if e.Disabled() {
		return
	}
	if k.Name == fyne.KeyEscape && e.escape != nil && e.escape() {
		return
	}
	if e.send != nil && (k.Name == fyne.KeyReturn || k.Name == fyne.KeyEnter) {
		driver, ok := fyne.CurrentApp().Driver().(desktop.Driver)
		mods := fyne.KeyModifier(0)
		if ok {
			mods = driver.CurrentKeyModifiers()
		}
		switch mods {
		case 0:
			e.send()
		case fyne.KeyModifierShift:
			e.Entry.TypedKey(k)
		}
		return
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
	ui          *shell.UI
	entry       *messageEntry
	box         *container.ThemeOverride // the entry in the chats' font
	images      []string
	thumbs      *fyne.Container
	chips       *shell.Fold
	chipRows    *fyne.Container
	chipToggle  *shell.TipCaption
	arrow       *shell.SpinTriangle // in chipToggle
	roomy       bool                // the chips start open (see fitChips)
	form        *fyne.Container     // see view
	attachments fyne.CanvasObject
	grow        func()
	minEntry    float32
	resizing    bool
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
	c := &composer{ui: ui, thumbs: container.NewHBox(), chipRows: container.NewVBox(), facts: facts, changed: changed}
	c.entry = &messageEntry{send: send, image: c.addImage, fail: ui.Errf}
	c.entry.MultiLine = true
	c.entry.Wrapping = fyne.TextWrapWord
	c.entry.ExtendBaseWidget(c.entry)
	c.entry.SetPlaceHolder(placeholder)
	c.entry.SetMinRowsVisible(minRows)
	c.grow = shell.AutoGrow(&c.entry.Entry, minRows, maxRows, func() {
		if !c.resizing {
			c.relayout()
		}
	})
	c.entry.OnChanged = func(string) {
		c.grow()
		c.edit()
	}
	c.box = container.NewThemeOverride(c.entry, writingTheme{chatTheme{theme.Current()}})
	c.minEntry = c.box.MinSize().Height
	c.thumbs.Hide()
	c.attachments = shell.NoScrollShadow(container.NewHScroll(c.thumbs))
	c.attachments.Hide()
	c.chips = shell.NewFold(c.chipRows, false)
	c.chips.Duration = motionTime
	c.arrow = shell.NewSpinTriangle(widgets.LogoGold, false)
	c.chipToggle = shell.NewTipCaption(c.arrow, "Prompts and Files", func() {
		open := !c.chips.Open()
		c.arrow.Turn(open)
		c.chips.Slide(open, func(bool) { c.relayout() })
		c.focus()
	})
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

// composerSection keeps its disclosure and fold when its contents change.
type composerSection struct {
	view, body *fyne.Container
	title      *widget.Label
	fold       *shell.Fold
}

func newComposerSection(name string, relayout func()) *composerSection {
	s := &composerSection{body: container.NewStack(), title: caption(name, false)}
	s.title.TextStyle.Bold = true
	head, area := shell.CollapseLine(gold(s.title), nil, s.body, true, motionTime, nil, func(bool) { relayout() })
	s.fold = area.(*shell.Fold)
	s.view = container.New(layout.NewCustomPaddedVBoxLayout(theme.Padding()/2), head, divider(), area)
	return s
}

// A chat row measures its natural height at the assigned width. Giving the
// shared wrap layout its previous height would keep a single row stretched
// after it had wrapped onto several lines.
type chatWrapRow struct{ widgets.WrapRowLayout }

func (l *chatWrapRow) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	l.WrapRowLayout.Layout(objects, fyne.NewSize(size.Width, 0))
}

// drawChips lays the prompt and file buttons that belong to the chat's
// repository. Settings is where they are edited.
func (c *composer) drawChips() {
	repo := c.facts().Repo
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
	if shell.Hooks.EditSavedPath != nil {
		files = append(files, shell.NewCardTappable(chip(addPathLabel, widgets.LogoGold), func() { addPath(c.ui) }))
	}
	c.chipRows.Objects = nil
	for _, row := range []struct {
		name  string
		chips []fyne.CanvasObject
	}{{"Prompts", prompts}, {"Files", files}} {
		if len(row.chips) > 0 {
			label := widget.NewLabel(row.name)
			label.SizeName = theme.SizeNameCaptionText
			c.chipRows.Add(container.NewBorder(nil, nil, container.NewVBox(label), nil,
				shell.FilterGroup(&chatWrapRow{}, row.chips...)))
		}
	}
	hasChips := len(c.chipRows.Objects) > 0
	shell.ShowIf(c.chipToggle, hasChips)
	if !hasChips || c.chips.Open() {
		shell.ShowIf(c.chips, hasChips)
	}
	c.chipRows.Refresh()
	c.relayout()
}

// The prompt and file buttons start open in a chat or form at least roomyHeight
// high, unless they take more than chipShare of it. In a maximised window that
// is folded on a 1366 x 768 screen and open on a 1920 x 1080 one.
const (
	roomyHeight = 700
	chipShare   = 1.0 / 6
)

// fitChips opens or folds the prompt and file buttons as the chat or form comes
// to have the room for them or loses it. In between, the arrow decides.
func (c *composer) fitChips(width, height float32) {
	if width <= 0 {
		return // not laid out yet
	}
	c.chipRows.Resize(fyne.NewSize(width, c.chipRows.Size().Height)) // how many lines they wrap onto
	roomy := height >= roomyHeight && c.chipRows.MinSize().Height <= height*chipShare
	if roomy == c.roomy {
		return
	}
	c.roomy = roomy
	c.arrow.Turn(roomy)
	c.chips.Set(roomy)
	shell.ShowIf(c.chips, roomy && len(c.chipRows.Objects) > 0)
}

// addPathLabel is the last of the file buttons, which makes another.
const addPathLabel = "+ Add"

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
		c.thumbs.Add(container.NewHBox(thumbnail(c.ui, path, 72), container.NewVBox(remove)))
	}
	shell.ShowIf(c.thumbs, len(c.images) > 0)
	shell.ShowIf(c.attachments, c.thumbs.Visible())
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

// view is the composer in a form. A chat lays its parts out itself.
func (c *composer) view() fyne.CanvasObject {
	c.form = container.NewVBox(c.chips, c.attachments, container.NewBorder(nil, nil, nil, c.chipToggle, c.box))
	return c.form
}

func thumbnail(ui *shell.UI, path string, height float32) fyne.CanvasObject {
	picture := canvas.NewImageFromFile(path)
	picture.FillMode = canvas.ImageFillContain
	picture.SetMinSize(fyne.NewSize(height*1.5, height))
	return ui.ImageButton(picture, backend.ChatPictureAt(path))
}
