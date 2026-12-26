package sessions

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// tempShown is how many of a chat's temporary files are listed.
const tempShown = 6

// tempView lists what the chat left in the temp folder, with a way to delete
// one or all of it, and to keep where one is under Files.
func (f *figures) tempView(c *chat) fyne.CanvasObject {
	if len(c.temp) == 0 {
		return muted(caption("None left by this chat.", true))
	}
	box := tight()
	for _, item := range c.temp[:min(len(c.temp), tempShown)] {
		one := []backend.ChatTempFile{item}
		bin := shell.FadeDeleteIcon(func() { f.clear(c, one) })
		name := container.NewVBox(layout.NewSpacer(), tip(caption(item.Name, false), item.Name), layout.NewSpacer())
		side := container.NewHBox(container.NewCenter(muted(size(item.Bytes))))
		if keep := f.keepIcon(item); keep != nil {
			side.Add(keep)
		}
		side.Add(container.NewCenter(bin))
		box.Add(container.NewBorder(nil, nil, nil, side, name))
	}
	if more := len(c.temp) - tempShown; more > 0 {
		box.Add(muted(caption(fmt.Sprintf("and %d more", more), false)))
	}
	var bytes int64
	for _, item := range c.temp {
		bytes += item.Bytes
	}
	all := shell.DestructiveButton(widget.NewButton("Delete all", func() { f.clear(c, c.temp) }))
	return container.NewVBox(box, container.NewBorder(nil, nil, container.NewCenter(muted(size(bytes))), all))
}

// size is how much room something takes, never cut short.
func size(bytes int64) *widget.Label {
	return fixed(caption(backend.FormatBytes(uint64(max(bytes, 0))), false))
}

func fixed(l *widget.Label) *widget.Label {
	l.Truncation = fyne.TextTruncateOff
	return l
}

// clear deletes temporary files of the chat once the user agrees.
func (f *figures) clear(c *chat, files []backend.ChatTempFile) {
	ui := f.p.ui
	if !c.idle() {
		shell.ShowInformation("Still working", "The agent may be using its temp files. Delete them once it stops.", ui.Win)
		return
	}
	var names, repos []string
	for i, item := range files {
		if i < filesNamed {
			names = append(names, item.Name+"  ·  "+backend.FormatBytes(uint64(item.Bytes)))
		}
		if item.Git {
			repos = append(repos, item.Name)
		}
	}
	if more := len(files) - filesNamed; more > 0 {
		names = append(names, fmt.Sprintf("and %d more", more))
	}
	message := strings.Join(names, "\n") + "\n\nThe chat itself is kept. This cannot be undone."
	if len(repos) > 0 {
		message += "\n\nHolds a git repository, so work in it that was never pushed is lost: " + strings.Join(repos, ", ")
	}
	title := "Delete this temp file?"
	if len(files) > 1 {
		title = fmt.Sprintf("Delete %d temp files?", len(files))
	}
	ui.ConfirmRemoval(title, message, "Delete", func() {
		var result backend.TempResult
		ui.Async(func() error {
			result = backend.ClearChatTemp(files)
			return nil
		}, func() {
			if left := append(result.InUse, result.Failed...); len(left) > 0 {
				shell.ShowInformation("Some are still there", "A program is using these, or they changed since they were listed:\n"+strings.Join(left, "\n"), ui.Win)
			}
			c.readFigures()
		})
	})
}
