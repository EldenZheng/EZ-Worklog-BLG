package logwork

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// errPushOrderCancelled is a push the user held back because earlier work on
// the same issue has not gone up yet.
var errPushOrderCancelled = errors.New("not pushed: earlier work on this issue goes first")

// PushOrder is the order an issue's work has to reach GitHub in, numbered from
// 1. It covers everything the issue has not sent yet: entries saved here and
// waiting to push, and days of commits not logged at all (the same commits
// that put "Commits remaining" on a card). They go oldest commit first, since
// later commits pushed ahead of earlier ones spoil the messages. Each commit
// not logged yet is a place of its own, as each is logged on its own, and
// commits on one day go by their author time. An issue with only one thing
// outstanding has no numbers.
type PushOrder map[string]int

// Row is r's number, 0 when it has none.
func (o PushOrder) Row(r backend.Row) int { return o[rowOrderKey(r["id"])] }

// Group is the number of a day of commits not logged yet, 0 when it has none.
func (o PushOrder) Group(g backend.Group) int { return o[groupOrderKey(g)] }

func rowOrderKey(id string) string { return "row " + id }

// groupOrderKey names a pending tile by its commit: every tile is one commit,
// and two on the same day are two places in the order.
func groupOrderKey(g backend.Group) string {
	if len(g.Commits) == 0 {
		return "group " + g.Date + " " + pushOrderKey(g.Issue)
	}
	return "commit " + backend.CommitTimeKey(g.Commits[0].Repo, g.Commits[0].Sha)
}

// pushItem is one thing an issue still has to send: a saved entry or a commit
// not logged yet.
type pushItem struct {
	key   string
	issue string    // pushOrderKey
	day   string    // the day of its commits, or its worklog date when it has none
	at    time.Time // its earliest commit's author time, zero when unknown
	saved string    // logged_at, the last word when the commit times are unknown
	row   backend.Row
	group *backend.Group
}

// commitTime parses an author timestamp; zero when there is none.
func commitTime(ts string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(ts))
	if err != nil {
		return time.Time{}
	}
	return t
}

// rowCommitTime is the author time of r's earliest commit: as saved on the
// entry, or else the earliest pending knows; zero when neither does.
func rowCommitTime(r backend.Row, pending backend.PendingResult) time.Time {
	if t := commitTime(r["commit_time"]); !t.IsZero() {
		return t
	}
	var first time.Time
	for _, ref := range backend.ParseCommitRefs(r["refs"]) {
		t := commitTime(pending.Times[backend.CommitTimeKey(ref.Repo, ref.Sha)])
		if !t.IsZero() && (first.IsZero() || t.Before(first)) {
			first = t
		}
	}
	return first
}

// pushItems is everything still to send in rows and pending, issue by issue,
// oldest commit first. Pass every saved row and the whole pending result, not
// the filtered ones: a filter hides work but does not change the order it
// must go in.
func pushItems(rows []backend.Row, pending backend.PendingResult) map[string][]pushItem {
	byIssue := map[string][]pushItem{}
	for _, r := range rows {
		if backend.RowIsSupportSlate(r) {
			continue
		}
		key := pushOrderKey(r["issue"])
		if rowSent(r) || r["id"] == "" || key == "" {
			continue
		}
		it := pushItem{key: rowOrderKey(r["id"]), issue: key, day: r["date"], saved: r["logged_at"], row: r,
			at: rowCommitTime(r, pending)}
		switch {
		case !it.at.IsZero():
			it.day = backend.WorkDate(it.at)
		case backend.ValidPlannerDate(r["commit_date"]):
			it.day = r["commit_date"]
		}
		byIssue[key] = append(byIssue[key], it)
	}
	for i := range pending.Groups {
		g := &pending.Groups[i]
		key := pushOrderKey(g.Issue)
		if g.Ignored || len(g.Commits) == 0 || key == "" {
			continue
		}
		it := pushItem{key: groupOrderKey(*g), issue: key, day: g.Date, group: g, at: commitTime(g.Commits[0].Time)}
		if it.at.IsZero() {
			it.at = commitTime(pending.Times[backend.CommitTimeKey(g.Commits[0].Repo, g.Commits[0].Sha)])
		}
		byIssue[key] = append(byIssue[key], it)
	}
	for _, items := range byIssue {
		sort.SliceStable(items, func(i, j int) bool {
			a, b := items[i], items[j]
			if a.day != b.day {
				return a.day < b.day
			}
			if !a.at.IsZero() && !b.at.IsZero() && !a.at.Equal(b.at) {
				return a.at.Before(b.at)
			}
			if a.saved != b.saved {
				return a.saved < b.saved
			}
			return a.key < b.key
		})
	}
	return byIssue
}

// PushOrderOf numbers what rows and pending still have to send.
func PushOrderOf(rows []backend.Row, pending backend.PendingResult) PushOrder {
	order := PushOrder{}
	for _, items := range pushItems(rows, pending) {
		if len(items) < 2 {
			continue
		}
		for i, it := range items {
			order[it.key] = i + 1
		}
	}
	return order
}

// signature spells o out in a fixed order, so two orders can be compared.
func (o PushOrder) signature() string {
	parts := make([]string, 0, len(o))
	for key, n := range o {
		parts = append(parts, key+"="+strconv.Itoa(n))
	}
	sort.Strings(parts)
	return strings.Join(parts, ";")
}

// pendingOrderShown is the push order the pending tiles were last numbered
// with. Saving, pushing or deleting an entry renumbers the issue's other work,
// so Saved locally redraws the pending tiles when it differs.
var pendingOrderShown string

// earliestCommitTime is the author time of the earliest of commits, as read,
// or "" when none has one.
func earliestCommitTime(commits []backend.Commit) string {
	var first time.Time
	stamp := ""
	for _, c := range commits {
		if t := commitTime(c.Time); !t.IsZero() && (first.IsZero() || t.Before(first)) {
			first, stamp = t, c.Time
		}
	}
	return stamp
}

// shownPushOrder is PushOrderOf for drawing, with the pending commits once
// they have been fetched (see pushOrderFor).
func shownPushOrder(ui *shell.UI, rows []backend.Row) PushOrder {
	return pushOrderFor(rows, ui.Pending, ui.PendingLoaded)
}

// pushOrderFor is PushOrderOf over rows and pending once pending has been
// fetched. Before then, as at start-up, the saved entries are numbered among
// themselves by the commit times they carry; an issue with an entry whose
// time is not saved yet waits for the fetch rather than guess. The fetch can
// still put commits not logged yet ahead of them.
func pushOrderFor(rows []backend.Row, pending backend.PendingResult, fetched bool) PushOrder {
	if fetched {
		return PushOrderOf(rows, pending)
	}
	order := PushOrder{}
	for _, items := range pushItems(rows, backend.PendingResult{}) {
		if len(items) < 2 || !commitTimesSaved(items) {
			continue
		}
		for i, it := range items {
			order[it.key] = i + 1
		}
	}
	return order
}

// commitTimesSaved reports whether every entry in items that logs commits
// carries their time.
func commitTimesSaved(items []pushItem) bool {
	for _, it := range items {
		if it.row != nil && strings.TrimSpace(it.row["refs"]) != "" && it.at.IsZero() {
			return false
		}
	}
	return true
}

// pushOrderNow is shownPushOrder over everything saved.
func pushOrderNow(ui *shell.UI) PushOrder {
	rows, _ := ui.Store.ReadRows()
	return shownPushOrder(ui, rows)
}

// pushOrderKey is the issue an entry goes to, the same however it was typed.
func pushOrderKey(issue string) string {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return ""
	}
	if ref, err := backend.IssueRefFromAny(issue); err == nil {
		issue = ref
	}
	return strings.ToLower(issue)
}

// newEntryID stands in for an entry not saved yet while its number is worked
// out. It is saved after everything already saved, so it goes last on its day.
const (
	newEntryID      = "\x00new"
	newEntrySavedAt = "9999-12-31T23:59:59"
)

// withEntry is rows with probe, the entry being edited as it stands in the
// editor, in place of its saved copy. An entry already sent keeps no number,
// so rows come back unchanged and ok is false.
func withEntry(rows []backend.Row, probe backend.Row) (placed []backend.Row, ok bool) {
	if pushOrderKey(probe["issue"]) == "" || normalDate(probe["date"]) == "" {
		return rows, false
	}
	placed = make([]backend.Row, 0, len(rows)+1)
	for _, r := range rows {
		if r["id"] == probe["id"] {
			if rowSent(r) {
				return rows, false
			}
			continue
		}
		placed = append(placed, r)
	}
	return append(placed, probe), true
}

// withoutGroup is pending less the tile whose key is skip: the commit the
// editor is logging, which the probe entry stands for.
func withoutGroup(pending backend.PendingResult, skip string) backend.PendingResult {
	if skip == "" {
		return pending
	}
	groups := make([]backend.Group, 0, len(pending.Groups))
	for _, g := range pending.Groups {
		if groupOrderKey(g) != skip {
			groups = append(groups, g)
		}
	}
	pending.Groups = groups
	return pending
}

// earlierWork is what r's issue still has to send before r, in order, with
// r's own number.
func earlierWork(rows []backend.Row, pending backend.PendingResult, r backend.Row) (earlier []pushItem, order PushOrder, mine int) {
	placed, ok := withEntry(rows, r)
	if !ok || r["id"] == "" {
		return nil, nil, 0
	}
	order = PushOrderOf(placed, pending)
	mine = order.Row(r)
	if mine <= 1 {
		return nil, order, mine
	}
	for _, it := range pushItems(placed, pending)[pushOrderKey(r["issue"])] {
		if n := order[it.key]; n > 0 && n < mine {
			earlier = append(earlier, it)
		}
	}
	return earlier, order, mine
}

// confirmPushOrder runs push straight away when nothing on r's issue has to go
// to GitHub before it. Otherwise it names the earlier work, saved entries and
// commits not logged yet, and asks: Push anyway runs push, Cancel runs cancel.
func confirmPushOrder(ui *shell.UI, r backend.Row, push, cancel func()) {
	rows, err := ui.Store.ReadRows()
	if err != nil {
		push()
		return
	}
	earlier, order, mine := earlierWork(rows, ui.Pending, r)
	if len(earlier) == 0 {
		push()
		return
	}
	waiting, first := "earlier work on the same issue has", "it"
	if len(earlier) > 1 {
		first = "those"
	}
	intro := widget.NewLabel(fmt.Sprintf(
		"This entry is number %d for this issue, and %s not gone to GitHub yet. "+
			"Work on one issue goes up oldest commit first, so log and push %s first.", mine, waiting, first))
	intro.Wrapping = fyne.TextWrapWord
	list := container.NewVBox()
	for _, it := range earlier {
		var what string
		if it.group != nil {
			c := it.group.Commits[0]
			what = fmt.Sprintf("%s · %s · not logged yet", it.group.Date, backend.Short(c.Sha))
			if strings.TrimSpace(c.Message+c.Full) != "" {
				what += " · " + shell.Truncate(backend.CommitSubject(c), 60)
			}
		} else {
			what = fmt.Sprintf("%s · %d min · saved, waiting to push", it.row["date"], it.row.Minutes())
		}
		line := widget.NewLabel(what)
		list.Add(container.NewBorder(nil, nil, container.NewCenter(shell.CountBadge(order[it.key])), nil, line))
	}
	content := container.NewVBox(shell.IssueHyperlink(r["issue"]), intro, list)

	var popup *widget.PopUp
	back := widget.NewButton("Cancel", func() {
		shell.ClosePopUp(popup)
		cancel()
	})
	anyway := widget.NewButton("Push anyway", func() {
		shell.ClosePopUp(popup)
		push()
	})
	popup = ui.ShowConfirmation("Push the earlier work first?", content,
		shell.DialogButtons(back, shell.GitHubButton(anyway)))
}

// withPushOrder stands a place in its issue's push order, in the Kanban count
// badge, at the right of a title line. Nothing is added when n is 0.
func withPushOrder(title fyne.CanvasObject, n int) fyne.CanvasObject {
	if n <= 0 {
		return title
	}
	return container.NewBorder(nil, nil, nil, container.NewCenter(shell.CountBadge(n)), title)
}

// pushOrderBadge is one or more push-order numbers in the Kanban count badge:
// a day can hold two things on the same issue.
func pushOrderBadge(numbers []int) fyne.CanvasObject {
	if len(numbers) == 1 {
		return shell.CountBadge(numbers[0])
	}
	text := make([]string, len(numbers))
	for i, n := range numbers {
		text[i] = strconv.Itoa(n)
	}
	return shell.TextBadge(strings.Join(text, ","))
}
