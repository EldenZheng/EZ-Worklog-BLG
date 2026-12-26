package sessions

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/shell"
)

// chatFooterLayout keeps the editor and its controls under a shared scroll
// for the queue, shortcuts and attachments. Only that scroll uses spare room.
type chatFooterLayout struct {
	composer  *composer
	controls  fyne.CanvasObject
	editor    *fyne.Container
	items     *fyne.Container
	scroll    *container.Scroll
	scrollMin fyne.Size
}

func newChatFooter(c *composer, queue, controls fyne.CanvasObject, preferred *float32) *fyne.Container {
	l := &chatFooterLayout{composer: c, controls: controls,
		editor: container.New(chatEditorLayout{preferred}, c.box, controls),
		items:  container.NewVBox(queue, c.chips, c.attachments)}
	l.scroll = container.NewScroll(l.items)
	return container.New(l, shell.NoScrollShadow(l.scroll), l.editor)
}

func (l *chatFooterLayout) editorMin() float32 {
	return max(l.composer.minEntry, l.controls.MinSize().Height)
}

func (l *chatFooterLayout) MinSize([]fyne.CanvasObject) fyne.Size {
	h := l.editorMin()
	if extra := l.items.MinSize().Height; extra > 0 {
		// Even at the minimum height, leave room to scroll the optional controls.
		h += min(extra, l.composer.minEntry) + theme.Padding()
	}
	return fyne.NewSize(l.editor.MinSize().Width, h)
}

// fit measures wrapping at the current width before deciding how much of the
// available height the footer needs.
func (l *chatFooterLayout) fit(width, room float32) float32 {
	itemsWidth := max(width, l.items.MinSize().Width)
	if l.composer.chips.Visible() {
		rows := l.composer.chipRows
		rows.Resize(fyne.NewSize(itemsWidth, rows.Size().Height))
	}
	if l.items.Size().Width != itemsWidth {
		l.items.Resize(fyne.NewSize(itemsWidth, l.items.MinSize().Height))
	}
	old := l.composer.entry.Size().Width
	l.editor.Resize(fyne.NewSize(width, max(l.editor.Size().Height, l.editorMin())))
	l.editor.Layout.Layout(l.editor.Objects, l.editor.Size())
	if l.composer.entry.Size().Width != old {
		l.composer.resizing = true
		l.composer.grow()
		l.composer.resizing = false
	}
	editor, extra := l.heights(room)
	return editor + extra
}

func (l *chatFooterLayout) heights(room float32) (editor, extra float32) {
	want := l.items.MinSize().Height
	if want > 0 {
		want += theme.Padding()
	}
	reserve := min(want, l.composer.minEntry+theme.Padding())
	editor = max(l.editorMin(), min(l.editor.MinSize().Height, room-reserve))
	return editor, min(want, max(room-editor, 0))
}

func (l *chatFooterLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	editor, extra := l.heights(size.Height)
	viewport := objects[0]
	shell.ShowIf(viewport, extra > 0)
	if extra > 0 {
		viewport.Resize(fyne.NewSize(size.Width, max(extra-theme.Padding(), 0)))
		// The fold can change content height while the viewport stays capped.
		if minSize := l.items.MinSize(); minSize != l.scrollMin {
			l.scrollMin = minSize
			shell.Reflow(true, l.scroll)
		}
	}
	if at := fyne.NewPos(0, extra); l.editor.Position() != at {
		l.editor.Move(at)
	}
	l.editor.Resize(fyne.NewSize(size.Width, editor))
	// A picker shown at the same size can change the width left for the entry.
	l.editor.Layout.Layout(l.editor.Objects, l.editor.Size())
}

// The pickers use their preferred width when there is room, while the draft
// keeps enough width to type into on a narrow chat.
type chatEditorLayout struct{ preferred *float32 }

func (l chatEditorLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	box, controls := objects[0].MinSize(), objects[1].MinSize()
	return fyne.NewSize(max(box.Width, 100)+theme.Padding()+controls.Width, max(box.Height, controls.Height))
}

func (l chatEditorLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	box, controls := objects[0], objects[1]
	least := controls.MinSize().Width
	available := max(size.Width-theme.Padding(), 0)
	side := min(max(least, *l.preferred), max(least, available*0.45), available)
	entryWidth := available - side
	box.Resize(fyne.NewSize(entryWidth, size.Height))
	at := fyne.NewPos(size.Width-side, 0)
	if controls.Position() != at {
		controls.Move(at)
	}
	controls.Resize(fyne.NewSize(side, size.Height))
}
