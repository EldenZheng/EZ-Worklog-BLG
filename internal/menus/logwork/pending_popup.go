package logwork

import (
	"fmt"
	"sort"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// OpenPendingIssue reuses the Log Work editors; an aggregate with several
// entries first lets the user choose the date or draft to edit.
func OpenPendingIssue(ui *shell.UI, rows []backend.Row, groups []backend.Group) {
	shell.DismissSummaryTooltip()
	refresh := func() { DrawRecent(ui); shell.Hooks.DrawLogList(ui) }
	if len(rows) == 1 && len(groups) == 0 {
		openRowEditor(ui, rows[0], refresh)
		return
	}
	if len(groups) == 1 && len(rows) == 0 {
		OpenGroupEditor(ui, groups[0])
		return
	}
	choices := container.NewVBox()
	var popup dialog.Dialog
	// Saved entries and unlogged commits together, in the order they have to
	// go to GitHub, each with its number in the Kanban count badge, as Log
	// Work shows them.
	order := pushOrderNow(ui)
	type choice struct {
		n, kind int // kind: 0 saved entry, 1 unlogged commits
		date    string
		view    fyne.CanvasObject
	}
	var list []choice
	for _, row := range rows {
		list = append(list, choice{order.Row(row), 0, row["date"], widget.NewButton(
			fmt.Sprintf("%s · %dm · %s", row["date"], row.Minutes(), RowTitle(ui, row)), func() {
				shell.CloseDialog(popup, ui.Win)
				openRowEditor(ui, row, refresh)
			})})
	}
	for _, group := range groups {
		list = append(list, choice{order.Group(group), 1, group.Date, widget.NewButton(
			fmt.Sprintf("%s · %d unlogged commits", group.Date, len(group.Commits)), func() {
				shell.CloseDialog(popup, ui.Win)
				OpenGroupEditor(ui, group)
			})})
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if (a.n > 0) != (b.n > 0) {
			return a.n > 0
		}
		if a.n != b.n {
			return a.n < b.n
		}
		if a.date != b.date {
			return a.date < b.date
		}
		return a.kind < b.kind
	})
	for _, c := range list {
		view := c.view
		if c.n > 0 {
			view = container.NewBorder(nil, nil, container.NewCenter(shell.CountBadge(c.n)), nil, view)
		}
		choices.Add(view)
	}
	close := widget.NewButton("Close", func() { shell.CloseDialog(popup, ui.Win) })
	popup = dialog.NewCustomWithoutButtons("Pending work", container.NewBorder(nil, shell.DialogButtons(close), nil, nil, container.NewVScroll(choices)), ui.Win)
	popup.Resize(ui.PopupSize())
	shell.ShowDialog(popup, ui.Win)
}
