package sprintcalendar

import (
	"fyne.io/fyne/v2"

	"worklog/internal/shared/shell"
)

// calendarTypeControls is the Sprint Issues tray's Issues | Pull Request key,
// Kanban's own: each one's count is the open items of that type in the
// selected sprint, hidden or not; with both shown they add up to the tray's
// count.
func calendarTypeControls(k *shell.KanbanUI) fyne.CanvasObject {
	counts := map[string]int{}
	for _, c := range k.OpenCalendarItems() {
		if c.Item.Kind != "DraftIssue" {
			counts[c.Item.ItemType()]++
		}
	}
	return shell.ItemTypeControls(k.VisibleCalendarType, counts, func(selected []string) {
		chosen := append([]string{}, selected...)
		p := k.Plan
		p.CalendarTypes = &chosen
		if k.Save(p) {
			DrawKeepingCalendarScroll(k)
		}
	})
}
