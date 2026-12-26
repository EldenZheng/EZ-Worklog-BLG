package sessions

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/shell"
)

// The scroll lays out messages at its own width. A message measured at an
// earlier width must not determine the width of the next layout.
type chatTranscriptInset struct{ shell.ColumnInset }

func (l *chatTranscriptInset) MinSize(objects []fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(0, l.ColumnInset.MinSize(objects).Height)
}

// The actions move below the chat's title on narrow panes. The action scroll
// keeps the whole row reachable when there is less room than that.
type chatHeadingLayout struct {
	tools  fyne.CanvasObject
	narrow bool
}

func (l *chatHeadingLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	title, actions := objects[0].MinSize(), objects[1].MinSize()
	height := max(title.Height, actions.Height)
	if l.narrow {
		height = title.Height + theme.Padding() + actions.Height
	}
	return fyne.NewSize(max(title.Width, actions.Width), height)
}

func (l *chatHeadingLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	title, actions := objects[0], objects[1]
	titleHeight, actionHeight := title.MinSize().Height, actions.MinSize().Height
	actionWidth := l.tools.MinSize().Width
	pad := theme.Padding()
	const titleRoom = 160
	l.narrow = size.Width < actionWidth+pad+titleRoom
	if l.narrow {
		title.Move(fyne.Position{})
		title.Resize(fyne.NewSize(size.Width, titleHeight))
		actions.Move(fyne.NewPos(0, titleHeight+pad))
		actions.Resize(fyne.NewSize(size.Width, actionHeight))
		return
	}
	title.Move(fyne.NewPos(0, max(0, (size.Height-titleHeight)/2)))
	title.Resize(fyne.NewSize(size.Width-actionWidth-pad, titleHeight))
	actions.Move(fyne.NewPos(size.Width-actionWidth, max(0, (size.Height-actionHeight)/2)))
	actions.Resize(fyne.NewSize(actionWidth, actionHeight))
}
