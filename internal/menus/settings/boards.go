package settings

import (
	"fmt"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// boardList edits the project boards Kanban reads, each with its filter. It
// saves itself as the page's other fields do.
type boardList struct {
	ui   *shell.UI
	rows []*boardRow
	list *fyne.Container
	say  func(error)
	// save writes down what the rows hold.
	save func([]backend.KanbanSource) error
}

type boardRow struct {
	url, filter *SavedField
	box         *fyne.Container
	// known says the board is, or was, one of the settings. A row just added
	// waits for its URL rather than being called wrong without one.
	known bool
}

func newBoardList(ui *shell.UI, save func([]backend.KanbanSource) error) (*boardList, fyne.CanvasObject) {
	b := &boardList{ui: ui, list: container.NewVBox(), save: save}
	note, say := warningLine()
	b.say = say
	b.show(backend.KanbanSources(ui.Cfg))
	return b, container.NewVBox(
		container.NewGridWithColumns(2, widget.NewLabel("Project board URL"), widget.NewLabel("GitHub project filter")),
		b.list, note,
		widget.NewButton("Add Kanban board", func() { b.add(backend.KanbanSource{Filter: backend.SprintProjectFilter}, false) }))
}

// show lists sources, in place of what the rows held.
func (b *boardList) show(sources []backend.KanbanSource) {
	b.rows = nil
	b.list.RemoveAll()
	for _, source := range sources {
		b.add(source, true)
	}
}

func (b *boardList) add(source backend.KanbanSource, known bool) {
	r := &boardRow{known: known,
		url:    newSavedField(source.URL, "https://github.com/orgs/organization/projects/1"),
		filter: newSavedField(source.Filter, "assignee:@me is:open (blank = all project items)")}
	r.url.Commit, r.filter.Commit = b.commit, b.commit
	drop := func() {
		b.rows = slices.DeleteFunc(b.rows, func(x *boardRow) bool { return x == r })
		b.list.Remove(r.box)
		b.commit()
	}
	remove := widget.NewButton("Remove", func() {
		if !r.known {
			drop()
			return
		}
		b.ui.ConfirmRemoval("Remove this Kanban board?", "Kanban and Sprint Calendar stop showing its sprints and issues. Nothing on GitHub changes.", "Remove", drop)
	})
	r.box = container.NewBorder(nil, nil, nil, remove, container.NewGridWithColumns(2, r.url, r.filter))
	b.rows = append(b.rows, r)
	b.list.Add(r.box)
}

// read is the boards of the rows, or what is wrong with them.
func (b *boardList) read() ([]backend.KanbanSource, error) {
	out := []backend.KanbanSource{} // never nil: that would stand for the project boards
	for _, r := range b.rows {
		source := backend.KanbanSource{URL: strings.TrimSpace(r.url.Text), Filter: strings.TrimSpace(r.filter.Text)}
		if source.URL == "" {
			if !r.known {
				continue
			}
			return nil, fmt.Errorf("Kanban board %d has no URL; press Remove to take it off", len(out)+1)
		}
		out = append(out, source)
	}
	return out, backend.ValidateKanbanSources(out)
}

func (b *boardList) commit() {
	sources, err := b.read()
	if err == nil && !slices.Equal(sources, backend.KanbanSources(b.ui.Cfg)) {
		err = b.save(sources)
	}
	if err == nil {
		for _, r := range b.rows {
			r.known = r.known || strings.TrimSpace(r.url.Text) != ""
		}
	}
	b.say(err)
}
