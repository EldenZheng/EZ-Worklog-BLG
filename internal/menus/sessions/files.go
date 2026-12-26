package sessions

import (
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// An agent puts a copy of the user's files somewhere and says where. Its answer
// then has a button that keeps the place under Files, over the message box.

// findPaths notes the files and folders saved answers name, off the UI thread.
func findPaths(messages []backend.ChatMessage, dir string) {
	for i, m := range messages {
		if m.Role == backend.RoleAgent {
			messages[i].Paths = backend.PathsNamed(m.Text, dir)
		}
	}
}

// keepPaths is the button of an answer that names paths, nil when each of them
// is under Files already. One is saved at once; of several the user picks.
func (c *chat) keepPaths(paths []string) fyne.CanvasObject {
	fresh := func() (out []string) {
		for _, path := range paths {
			if !backend.PathSaved(c.p.ui.Cfg, path) {
				out = append(out, path)
			}
		}
		return out
	}
	n := len(fresh())
	if n == 0 {
		return nil
	}
	label := "Save path to Files"
	if n > 1 {
		label = "Save paths to Files"
	}
	b := widget.NewButton(label, nil)
	done := func() {
		if len(fresh()) == 0 {
			b.SetText("Saved to Files")
			b.Disable()
		}
	}
	b.OnTapped = func() {
		if left := fresh(); len(left) > 1 {
			c.pickPaths(left, done)
		} else {
			savePaths(c.p.ui, left)
			done()
		}
	}
	return b
}

// pickPaths asks which of the paths an answer names to save.
func (c *chat) pickPaths(paths []string, done func()) {
	track := shell.NewHoverTrack()
	list := container.NewVBox()
	ticks := make([]*widget.Check, len(paths))
	var save *widget.Button
	ticked := func() (out []string) {
		for i, tick := range ticks {
			if tick.Checked {
				out = append(out, paths[i])
			}
		}
		return out
	}
	for i, path := range paths {
		ticks[i] = widget.NewCheck(backend.ProjectName(path), func(bool) {
			if len(ticked()) == 0 {
				save.Disable()
			} else {
				save.Enable()
			}
		})
		ticks[i].Checked = true
		in := caption(shortFolder(path), false)
		in.Alignment = fyne.TextAlignTrailing
		list.Add(container.NewBorder(nil, nil, track.Tick(ticks[i]), nil,
			tip(container.NewVBox(layout.NewSpacer(), muted(in), layout.NewSpacer()), path)))
	}
	var popup *widget.PopUp
	save = widget.NewButton("Save", func() {
		picked := ticked()
		shell.ClosePopUp(popup)
		savePaths(c.p.ui, picked)
		done()
	})
	popup = c.p.ui.ShowConfirmation("Save paths to Files", container.NewVBox(
		wrapped("Each gets a button under Files, over the message box, that points an agent at it. Settings renames or removes them."),
		track.Layer(list)),
		shell.DialogButtons(widget.NewButton("Cancel", func() { shell.ClosePopUp(popup) }), save))
}

// shortFolder is the folder path is in, its start left out when it is long.
func shortFolder(path string) string {
	folder := filepath.Dir(path)
	if r := []rune(folder); len(r) > 48 {
		return "…" + string(r[len(r)-47:])
	}
	return folder
}

// savePaths gives each path a file button in every chat, and shows it in
// Settings too.
func savePaths(ui *shell.UI, paths []string) {
	saveChats(ui, func(cfg *backend.Config) {
		for _, path := range paths {
			backend.SavePath(cfg, path)
		}
	})
}

// saveChats changes the settings from a chat and brings the chats and Settings
// in line.
func saveChats(ui *shell.UI, change func(*backend.Config)) {
	cfg := ui.Cfg
	change(&cfg)
	if err := ui.Store.SaveConfig(cfg); err != nil {
		ui.Errf(err)
		return
	}
	ui.Cfg = cfg
	SettingsChanged(ui)
	if shell.Hooks.ChatListsChanged != nil {
		shell.Hooks.ChatListsChanged(ui)
	}
}

// addPath opens the form for a new file button, on the path in the clipboard
// when there is one.
func addPath(ui *shell.UI) {
	path := strings.Trim(strings.TrimSpace(fyne.CurrentApp().Clipboard().Content()), `"`)
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\r\n") {
		path = ""
	} else if _, err := os.Stat(path); err != nil {
		path = ""
	}
	shell.Hooks.EditSavedPath(ui, path)
}

// keepIcon is the plus beside a temp file that saves its path to Files, nil for
// one saved already.
func (f *figures) keepIcon(item backend.ChatTempFile) fyne.CanvasObject {
	if backend.PathSaved(f.p.ui.Cfg, item.Path()) {
		return nil
	}
	plus := container.NewThemeOverride(widget.NewIcon(theme.ContentAddIcon()), widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: widgets.LogoGold})
	return container.NewCenter(shell.NewTipCaption(container.NewGridWrap(fyne.NewSquareSize(theme.IconInlineSize()), plus),
		"Save its path to Files, over the message box", func() { savePaths(f.p.ui, []string{item.Path()}) }))
}
