package kanban

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

func itemTypeControls(k *shell.KanbanUI) fyne.CanvasObject {
	row := shell.ItemTypeControls(k.VisibleItemType, TypeCounts(k), func(selected []string) { SetItemTypes(k, selected) })
	k.TypeChoiceView = row
	return row
}

// TypeCounts is how many cards of each item type the board would show with
// that type ticked: the sprint, search and project filters apply, the type
// filter does not, so a hidden type still says what it holds. Nil until the
// sprints shown are fetched, as StatusCounts.
func TypeCounts(k *shell.KanbanUI) map[string]int {
	if !k.SelectionReady() {
		return nil
	}
	counts := map[string]int{}
	for _, b := range k.Plan.Boards {
		if !k.VisibleBoard(b) {
			continue
		}
		for _, it := range b.Items {
			if it.Kind != "DraftIssue" && matchesSprintAndSearch(k, b, it) {
				counts[it.ItemType()]++
			}
		}
	}
	return counts
}

func SetItemTypes(k *shell.KanbanUI, selected []string) {
	types := append([]string{}, selected...)
	p := k.Plan
	p.KanbanTypes = &types
	if k.Save(p) {
		Draw(k)
	}
}

// CardContents is a Kanban card's body; the Sprint Calendar's bubbles share
// its look (shell.CardBody).
func CardContents(k *shell.KanbanUI, b backend.SprintBoard, it backend.SprintItem) fyne.CanvasObject {
	options := shell.CardOptions{Estimate: backend.SprintEstimate(it, backend.SprintTask{}), Badge: k.Ui.ChatIcon(it.Title, it.URL)}
	body := shell.CardBody(b, it, options)
	if k.Filter == "all" && it.SprintID != "" {
		for _, sprint := range b.Iterations() {
			if sprint.ID == it.SprintID {
				tag := shell.HugTag(shell.NewHoverTag(sprint.Title, shell.GitHubGreen, shell.GitHubGreen, color.White, color.White, nil))
				// Restore the full card inset when the last row is a tag.
				body.Add(container.New(layout.NewCustomPaddedLayout(0, theme.Padding(), 0, 0), tag))
				break
			}
		}
	}
	return body
}
