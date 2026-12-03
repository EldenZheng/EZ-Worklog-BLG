package logwork

import (
	"slices"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// The ticks over Saved locally. Their choices last while the app is open and
// are never saved: each start shows the default view.
const (
	FilterShowPushed  = "Show pushed this month"
	FilterHidePartial = "Hide partially pushed"
	FilterTodayOnly   = "Today's drafts only"
	FilterHideReviews = "Hide code reviews"
	FilterHideBulk    = "Hide bulk reviews"
)

var savedFilterOptions = []string{FilterShowPushed, FilterHidePartial, FilterTodayOnly, FilterHideReviews, FilterHideBulk}

// savedFilterChecks builds the row of ticks, picking up what was ticked
// before the tab was last built. changed redraws the list.
func savedFilterChecks(ui *shell.UI, changed func()) *widgets.CompactCheckGroup {
	group := widgets.NewCompactCheckGroup(savedFilterOptions, func(selected []string) {
		ui.SavedFilters = map[string]bool{}
		for _, option := range selected {
			ui.SavedFilters[option] = true
		}
		changed()
	})
	for _, option := range savedFilterOptions {
		if ui.SavedFilters[option] {
			group.Selected = append(group.Selected, option)
		}
	}
	ui.SavedFilterChecks = group
	return group
}

// SavedFilterOn reports whether one of the ticks over Saved locally is on.
func SavedFilterOn(ui *shell.UI, option string) bool { return ui.SavedFilters[option] }

// SetSavedFilter ticks or clears one of them, redrawing the list as a click
// does once the tab is built.
func SetSavedFilter(ui *shell.UI, option string, on bool) {
	if group := ui.SavedFilterChecks; group != nil {
		selected := slices.DeleteFunc(slices.Clone(group.Selected), func(s string) bool { return s == option })
		if on {
			selected = append(selected, option)
		}
		group.SetSelected(selected)
		return
	}
	if ui.SavedFilters == nil {
		ui.SavedFilters = map[string]bool{}
	}
	ui.SavedFilters[option] = on
}

func hidePartialPush(ui *shell.UI, r backend.Row) bool {
	return SavedFilterOn(ui, FilterHidePartial) && shell.RowPartlySaved(r)
}

// reviewHidden reports whether a review tick hides an entry: the code-review
// tick takes single reviews, the bulk tick a day's bulk review.
func reviewHidden(ui *shell.UI, r backend.Row) bool {
	switch {
	case bulkReview(r):
		return SavedFilterOn(ui, FilterHideBulk)
	case r["type"] == backend.KindCodeReview:
		return SavedFilterOn(ui, FilterHideReviews)
	}
	return false
}

// bulkReview reports whether an entry is a bulk review, counting the interim
// bulk drafts saved as a code review with no issue (see RowTitle).
func bulkReview(r backend.Row) bool {
	switch r["type"] {
	case backend.KindBulkReview:
		return true
	case backend.KindCodeReview:
		if r["issue"] == "" {
			_, err := backend.ParseCodeReviewItems(r["remarks"])
			return err == nil
		}
	}
	return false
}

// draftShown reports whether Saved locally draws an unpushed entry, in the
// list or on the week. Support bubbles are not drafts: neither the key's
// Draft logs nor the ticks hide them.
func draftShown(ui *shell.UI, r backend.Row) bool {
	if backend.RowIsSupportSlate(r) {
		return true
	}
	if !ui.DraftsShown() || reviewHidden(ui, r) {
		return false
	}
	return !SavedFilterOn(ui, FilterTodayOnly) || r["date"] == shell.Today()
}

// shownDrafts keeps the unpushed entries draftShown lets through.
func shownDrafts(ui *shell.UI, rows []backend.Row) []backend.Row {
	var out []backend.Row
	for _, r := range rows {
		if draftShown(ui, r) {
			out = append(out, r)
		}
	}
	return out
}
