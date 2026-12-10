package logwork

import (
	_ "embed"
	"fmt"
	"image/color"
	"net/url"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// ============================ recent entries ============================

// savedCommitDate uses the stored author date, or a commit already in memory
// when a row predates that field.
func savedCommitDate(ui *shell.UI, saved string, refs []backend.CommitRef) string {
	if backend.ValidPlannerDate(saved) {
		return saved
	}
	if len(refs) == 0 {
		return ""
	}
	dates := make(map[string]string)
	for _, commits := range ui.WeekCommits {
		for _, commit := range commits {
			if backend.ValidPlannerDate(commit.Date) {
				dates[backend.CommitRef{Repo: commit.Repo, Sha: backend.Short(commit.Sha)}.Key()] = commit.Date
			}
		}
	}
	for _, ref := range refs {
		if date := dates[backend.CommitRef{Repo: ref.Repo, Sha: backend.Short(ref.Sha)}.Key()]; date != "" {
			return date
		}
	}
	return ""
}

func localCommitDate(folders []string, refs []backend.CommitRef) string {
	clones := backend.ClonesOf(folders)
	for _, ref := range refs {
		for _, dir := range clones[strings.ToLower(ref.Repo)] {
			out, err := backend.Git(dir, nil, "", "show", "-s", "--format=%aI", "--end-of-options", ref.Sha+"^{commit}", "--")
			if date := backend.CommitWorkDate(strings.TrimSpace(out)); err == nil && backend.ValidPlannerDate(date) {
				return date
			}
		}
	}
	return ""
}

func DrawRecent(ui *shell.UI) {
	// The strip is part of this list, not a separate view: whatever changes the
	// saved entries — a drop, a push, an edit — changes what the week shows.
	ui.RefreshLoggedShas()
	DrawWeekStrip(ui)
	if ui.Kanban != nil && ui.Kanban.CalendarActive && !ui.Kanban.CalendarResizing && ui.Kanban.CalendarDrag == nil {
		shell.Hooks.KanbanUIDraw(ui.Kanban)
	}
	if ui.RecentBox == nil {
		return
	}
	rows, err := ui.Store.ReadRows()
	if err != nil {
		ui.RecentBox.Objects = []fyne.CanvasObject{shell.ColorLabel(err.Error(), theme.ColorNameError)}
		ui.RecentBox.Refresh()
		shell.Relayout(ui.LogBody)
		return
	}
	// Numbered before the filters below: hiding an entry does not change the
	// order its issue's work must be pushed in.
	order := shownPushOrder(ui, rows)
	if ui.PendingBox != nil && order.signature() != pendingOrderShown {
		RenderPending(ui) // the pending tiles carry these numbers too
	}
	// The key above the week governs this list too, not only the commits
	// above it: filtering the pending tiles to one employer and then listing the
	// other's saved entries underneath would defeat the point of filtering.
	rows = ui.ShownRows(rows)
	if strings.TrimSpace(ui.LogSearch) != "" {
		var matching []backend.Row
		for _, r := range rows {
			if ui.RowMatchesSearch(r) {
				matching = append(matching, r)
			}
		}
		rows = matching
	}
	// Default view is the to-do list: rows saved locally that GitHub has not
	// seen yet, whatever month they belong to — an entry left unpushed since
	// last month is exactly the one worth surfacing. Ticking the box brings the
	// pushed ones back, scoped to this month so the list stays finite.
	//
	// An entry standing on a day of the week below is not repeated here: it is
	// already on show, on the day it will be pushed with. What is left in this
	// list is the work belonging to some other week — walk the strip to it, or
	// drag it onto a day in view.
	showAll := SavedFilterOn(ui, FilterShowPushed)
	showDrafts := ui.DraftsShown()
	inStrip := map[string]bool{}
	for _, d := range shell.WeekDates(ui.WeekStart) {
		inStrip[d] = true
	}
	todayOnly := SavedFilterOn(ui, FilterTodayOnly)
	var shown []backend.Row
	pendingCount, onStrip, hiddenPartial, otherDays, reviews, bulk := 0, 0, 0, 0, 0, 0
	for _, r := range rows {
		if hidePartialPush(ui, r) {
			hiddenPartial++
			continue
		}
		waiting := r["pushed_at"] == ""
		if reviewHidden(ui, r) {
			switch {
			case !waiting || !showDrafts:
			case bulkReview(r):
				bulk++
			default:
				reviews++
			}
			continue
		}
		if waiting && !draftShown(ui, r) {
			if showDrafts && todayOnly {
				otherDays++
			}
			continue
		}
		if waiting {
			pendingCount++
			if inStrip[r["date"]] {
				onStrip++
				continue
			}
		}
		switch {
		case waiting && backend.RowIsSupportSlate(r):
			shown = append(shown, r)
		case showAll:
			if strings.HasPrefix(r["date"], shell.ThisMonth()) {
				shown = append(shown, r)
			}
		case waiting:
			shown = append(shown, r)
		}
	}
	SortDraftRows(shown, ui.DraftSort)
	const maxShown = 25
	hidden := 0
	if len(shown) > maxShown {
		kept := shown[:0]
		ordinary := 0
		for _, row := range shown {
			if !backend.RowIsSupportSlate(row) {
				ordinary++
				if ordinary > maxShown {
					hidden++
					continue
				}
			}
			kept = append(kept, row)
		}
		shown = kept
	}

	head := fmt.Sprintf("%d waiting to push", pendingCount)
	if showAll {
		head = fmt.Sprintf("%s so far — %d still waiting to push",
			shell.MonthName(shell.ThisMonth()), pendingCount)
	}
	if onStrip > 0 {
		head += fmt.Sprintf("   ·   %d on the week below", onStrip)
	}
	if hiddenPartial > 0 {
		head += fmt.Sprintf("   ·   %d partially pushed hidden", hiddenPartial)
	}
	if otherDays > 0 {
		head += fmt.Sprintf("   ·   %d from other days hidden", otherDays)
	}
	if reviews > 0 {
		head += fmt.Sprintf("   ·   %d code review(s) hidden", reviews)
	}
	if bulk > 0 {
		head += fmt.Sprintf("   ·   %d bulk review(s) hidden", bulk)
	}
	if !showDrafts {
		head = "Drafts hidden by the filter"
	}

	var headRow fyne.CanvasObject = widget.NewLabelWithStyle(head, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	if suggest := suggestTitlesButton(ui, rows); suggest != nil {
		headRow = container.NewHBox(headRow, suggest)
	}
	objs := []fyne.CanvasObject{headRow}
	// Nothing is drawn while GitHub is still fetching the week's worklogs or
	// the pending commits and their issue titles, which name these entries:
	// the list arrives once, when they have landed.
	days := shell.WeekDates(ui.WeekStart)
	_, weekState := WeekWorklogs(ui, days)
	if !savedShown(ui, days, weekState) {
		ui.RecentBox.Objects = []fyne.CanvasObject{widget.NewLabelWithStyle("Loading from GitHub…", fyne.TextAlignLeading, fyne.TextStyle{Italic: true})}
		var support []backend.Row
		for _, row := range shown {
			if backend.RowIsSupportSlate(row) {
				support = append(support, row)
			}
		}
		if len(support) > 0 {
			ui.RecentBox.Objects = append(ui.RecentBox.Objects, entryTable(ui, support, order, func() { DrawRecent(ui) }))
		}
		ui.RecentBox.Refresh()
		shell.Relayout(ui.LogBody)
		DrawLogLegend(ui)
		return
	}
	switch {
	case len(shown) > 0 || showAll:
		entries := entryTable(ui, shown, order, func() { DrawRecent(ui) })
		if grid, ok := entries.(*fyne.Container); ok {
			ui.Arrival("recent", ui.WeekStart).RevealIn(grid)
		}
		objs = append(objs, entries)
	case onStrip > 0:
		// Nothing to list: everything waiting is standing on its day below.
	case !showDrafts:
		// The heading says why; "everything has been pushed" may not be true.
	case todayOnly:
		objs = append(objs, widget.NewLabel("No drafts saved for today."))
	case hiddenPartial > 0, reviews > 0, bulk > 0:
		// The heading counts what the ticks hid; it is still waiting to push.
	default:
		objs = append(objs, widget.NewLabel("Everything logged has been pushed to GitHub."))
	}
	if hidden > 0 {
		objs = append(objs, widget.NewLabel(fmt.Sprintf("…and %d older entr(y/ies) not shown.", hidden)))
	}
	ui.RecentBox.Objects = objs
	ui.RecentBox.Refresh()
	shell.Relayout(ui.LogBody)
	// The key counts this list as well as the commits, so it is redrawn whenever
	// either of them changes.
	DrawLogLegend(ui)
}

// DrawLogLegend fills the key beside the Log work week's navigation.
//
// It counts everything the key governs on that tab — commits waiting to be
// logged, and entries saved but not yet pushed — because the two empty at
// different times. Counting only the commits meant the key vanished the moment
// the last one was logged, while a list of saved entries was still sitting
// under it with no way left to filter them.
func DrawLogLegend(ui *shell.UI) {
	if ui.LogLegend == nil {
		return
	}
	byOrg := map[string]int{}
	for _, g := range ui.Pending.Groups {
		byOrg[strings.ToLower(shell.OrgOf(g.Issue))] += len(g.Commits)
	}
	if rows, err := ui.Store.ReadRows(); err == nil {
		for _, r := range rows {
			if r["pushed_at"] == "" && !hidePartialPush(ui, r) {
				byOrg[shell.RowOrg(r)]++
			}
		}
	}
	// And the worklogs already pushed, standing on the week below. They are the
	// third thing this key governs and the one that outlives the other two: a
	// commit stops being pending once it is logged and an entry stops waiting
	// once it is pushed, but it goes on showing on its day. Leaving it out meant
	// an org could be on screen with no way to switch it off.
	//
	// Counted straight from the cache, not through monthWorklogs, because that
	// applies the filter — and an org counted as zero because it is hidden is an
	// org that can never be brought back.
	weekStart := ui.WeekStart
	if weekStart == "" {
		weekStart = backend.WeekStartOf(shell.Today())
	}
	onWeek := map[string]bool{}
	for _, d := range shell.WeekDates(weekStart) {
		onWeek[d] = true
	}
	for _, m := range shell.WeekMonths(weekStart) {
		items, ok := ui.ItemsFor(shell.StatusCacheKey(m))
		if !ok {
			continue
		}
		for _, it := range items {
			if onWeek[it.Date] {
				byOrg[shell.ItemOrg(it)]++
			}
		}
	}
	var offset fyne.Position
	if len(ui.LogLegend.Objects) > 0 {
		if previous, ok := ui.LogLegend.Objects[0].(*container.Scroll); ok {
			offset = previous.Offset
		}
	}
	scroll := container.NewHScroll(shell.OrgLegendWith(ui.Cfg, byOrg, ui.OrgOff, strconv.Itoa, ui.ToggleOrg))
	scroll.Resize(ui.LogLegend.Size())
	scroll.ScrollToOffset(offset)
	ui.LogLegend.Objects = []fyne.CanvasObject{scroll}
	ui.LogLegend.Refresh()
	shell.Relayout(ui.LogBody)
}

// githubItemsOn is one day's worklogs from the project, kicking that month's
// fetch off the first time it is asked. State is one of "ok", "loading", "off"
// (no project configured) or "error".
func githubItemsOn(ui *shell.UI, date string) ([]backend.WorklogItem, string) {
	if len(date) < 7 {
		return nil, "off"
	}
	items, state := monthWorklogs(ui, date[:7])
	if state != "ok" {
		return nil, state
	}
	var day []backend.WorklogItem
	for _, it := range items {
		if it.Date == date {
			day = append(day, it)
		}
	}
	return day, "ok"
}

// The readout that used to live here is now dayFillReadout, beside the picker
// it reports on — see datepicker.go.

// entryTable lays the saved rows out as tiles, the same shape the pending
// commits use above them. A row is a thing you act on — push it, fix it, drop
// it — and the buttons were the narrowest column of the table that replaced.
//
// A numbered entry wears its place in order.
func entryTable(ui *shell.UI, rows []backend.Row, order PushOrder, refresh func()) fyne.CanvasObject {
	if len(rows) == 0 {
		return widget.NewLabel("Nothing logged yet.")
	}
	tiles := make([]fyne.CanvasObject, 0, len(rows))
	dup := duplicateRows(rows)
	for _, r := range rows {
		tiles = append(tiles, rowTile(ui, r, refresh, dup[r["id"]], order.Row(r)))
	}
	return container.New(widgets.NewFlowGrid(BubbleMinWidth, BubbleMaxWidth, rowTileHeight).
		Compact(BubbleCompactBelow, BubbleCompactMinWidth), tiles...)
}

// rowTileHeight fits two wrapped lines of description over a footer and a row
// of buttons. Taller than a pending tile, which carries no buttons.
const rowTileHeight = 176

// RowLabel names a saved row: the issue's own title where it is known, and the
// commit's first real line where it is not — a row logged before the title
// arrived, or one with no issue ref at all.
func RowLabel(ui *shell.UI, issue string, commits []backend.Commit) string {
	if info, ok := ui.IssueInfo[issue]; ok && strings.TrimSpace(info.Title) != "" {
		return info.Title
	}
	if len(commits) == 1 {
		return backend.CommitSubject(commits[0])
	}
	if len(commits) > 1 {
		return fmt.Sprintf("%s (%d commits)", backend.CommitSubject(commits[0]), len(commits))
	}
	return issue
}

// RowTitle derives a manual row's current display name instead of trusting the
// description captured when it was first saved. That matters when a waiting
// row is dragged to another day: its Meeting/Review title must follow the new
// date. Issue-backed rows read like the issue list, using the loaded title and
// falling back to the ref while that title is unavailable.
func RowTitle(ui *shell.UI, r backend.Row) string {
	if title := strings.TrimSpace(r["display_title"]); title != "" {
		return title
	}
	if backend.RowIsSupportSlate(r) {
		return backend.OrDefault(r["worklog_title"], r["description"])
	}
	if r["type"] == backend.KindMeeting && strings.TrimSpace(r["meeting_title"]) != "" {
		return strings.TrimSpace(r["meeting_title"])
	}
	if r["type"] == backend.KindIndependent {
		if r["independent_batch"] != "" {
			return backend.IndependentWorklogTitle(ui.Cfg, r)
		}
		if title := backend.IndependentIssueTitle(ui.Cfg, r); title != "" {
			return title
		}
	}
	if info, ok := ui.IssueInfo[r["issue"]]; ok && strings.TrimSpace(info.Title) != "" {
		return strings.TrimSpace(info.Title)
	}
	if title := strings.TrimSpace(r["issue_title"]); title != "" {
		return title
	}
	switch r["type"] {
	case backend.KindMeeting:
		return backend.MeetingTitle(ui.Cfg, r["date"])
	case backend.KindBulkReview:
		return backend.BulkReviewLabel(ui.Cfg, r)
	case backend.KindCodeReview:
		// Interim bulk drafts used kindCodeReview with no issue ref. Keep their
		// daily title dynamic while preserving normal single-review rows.
		if r["issue"] == "" {
			if _, err := backend.ParseCodeReviewItems(r["remarks"]); err == nil {
				return backend.BulkReviewLabel(ui.Cfg, r)
			}
		}
		if r["issue"] != "" {
			return r["issue"]
		}
		return backend.CodeReviewTitle(r["date"])
	case backend.KindOther:
		if r["issue"] != "" {
			return r["issue"]
		}
		return "Worklog: " + r["date"]
	}
	if what := strings.TrimSpace(r["description"]); what != "" {
		return what
	}
	if what := shell.RemarkTitle(r["remarks"]); what != "" {
		return what
	}
	return "(no description)"
}

// RowTile is one locally saved entry: what it is, when, how long, and what can
// still be done to it.
func RowTile(ui *shell.UI, r backend.Row, refresh func()) fyne.CanvasObject {
	return rowTile(ui, r, refresh, false, 0)
}

// rowTile is RowTile, tagged when another entry on the same day goes to the
// same issue (or is another bulk review). pushOrder, when not 0, is the
// entry's place in its issue's push order (PushOrder).
func rowTile(ui *shell.UI, r backend.Row, refresh func(), duplicate bool, pushOrder int) fyne.CanvasObject {
	accent := shell.RowAccentColor(ui.Cfg, r)
	muted := theme.Color(theme.ColorNamePlaceHolder)
	if backend.RowIsSupportSlate(r) {
		muted = color.White
	}
	caption := func(s string) fyne.CanvasObject { return fitCaption(shell.Truncate(s, 56), muted) }

	what := RowTitle(ui, r)
	if what == r["issue"] {
		what = backend.OrDefault(shell.ShortIssueRef(what), what)
	}
	title := widget.NewLabelWithStyle(shell.Truncate(what, BubbleTitleChars),
		fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	title.Truncation = fyne.TextTruncateEllipsis // one line, so every tile keeps the same height

	fallback := ""
	if r["issue"] == "" {
		switch {
		case r["type"] == backend.KindMeeting:
			fallback = "meeting — " + backend.MeetingTitle(ui.Cfg, r["date"])
		case backend.RowIsBulkCodeReview(r):
			fallback = "bulk review — " + backend.BulkReviewLabel(ui.Cfg, r)
		case r["type"] == backend.KindCodeReview:
			fallback = "code review — no issue ref"
		case r["type"] == backend.KindIndependent && r["parent_repo"] != "":
			fallback = "new issue in " + r["parent_repo"]
		default:
			fallback = shell.OrDash(r["type"]) + " — no issue ref"
		}
	}
	state := "waiting to push"
	if shell.RowPartlySaved(r) {
		state = "partly saved on GitHub — retry push"
	} else if r["pushed_at"] != "" {
		state = "pushed " + strings.Replace(r["pushed_at"], "T", " ", 1)
	} else if backend.RowIsSupportSlate(r) && r["date"] > shell.Today() {
		state = "Available to push on " + r["date"]
	}
	// Minutes, not hours and minutes: this is the number that goes in the
	// worklog field, and reading "1h 30m" here meant converting it back to 90
	// every time before pushing.
	summaryText := fmt.Sprintf("%s  ·  %d min", r["date"], r.Minutes())
	summary := caption(summaryText)
	if tag := minutesTag(ui, r); tag != nil {
		full := fyne.MeasureText(summaryText, theme.CaptionTextSize(), fyne.TextStyle{}).Width + minutesTagGap()
		summary = container.New(&RefTagLayout{Full: full}, summary, tag)
	}
	footLines := container.NewVBox(savedReferenceLine(r, fallback), summary, caption(state))
	if line := refStateLine(r); line != "" && !backend.RefsLocked(r) {
		footLines.Add(caption(line))
	}
	foot := container.New(layout.NewCustomPaddedLayout(0, 0, theme.InnerPadding(), theme.InnerPadding()), footLines)

	push, edit, del := rowActions(ui, r, refresh)
	var actionItems []fyne.CanvasObject
	if push != nil {
		actionItems = append(actionItems, shell.CompactGitHubHoverButton(push))
	}
	if add := addRefsButton(ui, r, refresh); add != nil {
		actionItems = append(actionItems, shell.CompactGitHubHoverButton(add))
	}
	actionItems = append(actionItems, rowTags(ui, r, duplicate, false)...)
	if tag := titleTag(ui, r, refresh); tag != nil {
		actionItems = append(actionItems, tag)
	}
	actionItems = append(actionItems, layout.NewSpacer())
	if copyRef := copyRefButton(r); copyRef != nil {
		actionItems = append(actionItems, widgets.WithPointerCursor(copyRef))
	}
	if backend.RowIsSupportSlate(r) {
		if preview := supportCustomerPreview(r); preview != "" {
			footLines.Add(fitCaption(preview, muted))
		}
		return supportDraftTile(r, what, func(deleteView fyne.CanvasObject) fyne.CanvasObject {
			return container.NewVBox(foot, insetSupportActions(container.NewHBox(append(actionItems, deleteView)...)))
		}, edit.OnTapped, del.OnTapped)
	}
	actions := container.NewHBox(append(actionItems, widgets.WithPointerCursor(edit), widgets.WithPointerCursor(del))...)

	// Nothing is cut: the grid grows every tile to the tallest one, and the
	// title is held to two lines so one long name does not stretch them all.
	body := container.NewBorder(nil, container.NewVBox(foot, actions), nil, nil, withPushOrder(title, pushOrder))
	bg := canvas.NewRectangle(shell.BlendColor(
		theme.Color(theme.ColorNameInputBackground), accent, 0.10))
	bg.StrokeColor = shell.BlendColor(theme.Color(theme.ColorNameInputBorder), accent, 0.5)
	bg.StrokeWidth = 1
	bg.CornerRadius = 10
	stripe := canvas.NewRectangle(accent)
	stripe.SetMinSize(fyne.NewSize(shell.CardStripeWidth, 0))
	stripe.CornerRadius = 2
	inner := container.NewBorder(nil, nil, stripe, nil, container.NewPadded(body))
	content := container.NewStack(bg, container.NewPadded(inner))
	if r["pushed_at"] == "" {
		tile := newDragTile(ui, r, content)
		tile.OnTap = edit.OnTapped
		return tile
	}
	tile := shell.NewTappable(content, edit.OnTapped)
	tile.Press = true
	return tile
}

// minutesTag is what stands beside an entry's minutes: Legacy for one pending
// at the SOP cutover, Already merged for one whose commits can no longer name
// its Worklog, Pending Push for one whose commits are only on this machine,
// and Code review for a single review. Nil when there is none.
func minutesTag(ui *shell.UI, r backend.Row) fyne.CanvasObject {
	var tags []fyne.CanvasObject
	switch {
	case backend.RowIsLegacy(r):
		tags = append(tags, shell.LegacyTag())
	case backend.RefsLocked(r):
		tags = append(tags, shell.AlreadyMergedTag())
	case rowWaitsForPush(ui, r):
		tags = append(tags, shell.PendingPushTag())
	}
	if backend.RowIsSingleCodeReview(r) {
		tags = append(tags, shell.CodeReviewTag())
	}
	switch len(tags) {
	case 0:
		return nil
	case 1:
		return tags[0]
	}
	return container.NewHBox(tags...)
}

// minutesTagGap is the space between the minutes and the tag beside them.
func minutesTagGap() float32 { return 2.5 * theme.Padding() }

// savedReferenceLine is shared by the saved list and the week's day cards.
func savedReferenceLine(r backend.Row, fallback string) fyne.CanvasObject {
	label, issueURL := backend.OrDefault(r["issue"], fallback), ""
	issue, _ := backend.IssueRefFromAny(r["issue"])
	if owner, repo, num, err := backend.SplitIssue(issue); err == nil {
		label = fmt.Sprintf("%s#%d", repo, num)
		issueURL = fmt.Sprintf("https://github.com/%s/%s/issues/%d", owner, repo, num)
	}
	var where fyne.CanvasObject
	var full float32
	if issueURL != "" {
		// A plain link like the commits beside it, held at its text's width so
		// the rest of the row still opens the editor.
		link := shell.NewHoverLink(label, issueURL)
		full = link.MinSize().Width + theme.Padding()
		where = container.NewHBox(link)
		// Too long for its bubble, it ends in an ellipsis instead of
		// running out past the bubble's edge.
		if h, ok := link.(*shell.HoverLink); ok {
			where = container.New(&textWidthLayout{link: h, full: h.MinSize().Width}, h)
		}
	} else {
		plain := widget.NewLabel(label)
		plain.Wrapping = fyne.TextWrapBreak
		where = plain
		full = fyne.MeasureText(label, theme.TextSize(), plain.TextStyle).Width + 2*theme.InnerPadding() + 1
	}

	var beside []fyne.CanvasObject
	if r["type"] == backend.KindCommit || r["type"] == "" {
		var refs []backend.CommitRef
		for _, ref := range backend.ParseCommitRefs(r["refs"]) {
			if ref.Sha != "" {
				refs = append(refs, ref)
			}
		}
		for i, ref := range refs {
			// Older rows have only a SHA. The issue can live in a different repo.
			commitURL := ""
			if ref.Repo != "" {
				commitURL = fmt.Sprintf("https://github.com/%s/commit/%s", ref.Repo, ref.Sha)
			}
			// Several commits read as one list, "a1b2c3d, e4f5a6b".
			text := backend.Short(ref.Sha)
			if i < len(refs)-1 {
				text += ","
			}
			beside = append(beside, shell.NewHoverLink(text, commitURL))
		}
		if len(refs) > 1 {
			return container.New(&refFlowLayout{Full: full}, append([]fyne.CanvasObject{where}, beside...)...)
		}
	}
	// A single review's Code review tag stands beside its minutes (minutesTag).
	if backend.MissingMeetingRecording(r) {
		beside = append(beside, shell.MissingMeetingRecordingTag())
	}
	if len(beside) == 0 {
		return where
	}
	next := beside[0]
	if len(beside) > 1 {
		next = container.NewVBox(beside...)
	}
	return container.New(&RefTagLayout{Full: full}, where, next)
}

// refFlowLayout lays out an entry's issue reference and then its commits on
// one line, "repo#12  a1b2c3d, e4f5a6b", wrapping a commit to the next line
// only when the card is too narrow for it. The reference takes Full pixels
// when it can. The height is worked out for the width of the last layout, as
// widgets.FlowGrid does.
type refFlowLayout struct {
	Full  float32
	width float32
}

// place walks the objects at width (0: one line), calling at for each with
// its position and size, and returns the height used.
func (l *refFlowLayout) place(objects []fyne.CanvasObject, width float32, at func(fyne.CanvasObject, fyne.Position, fyne.Size)) float32 {
	refSize := objects[0].MinSize()
	refW := l.Full
	if width > 0 {
		refW = min(l.Full, width)
	}
	at(objects[0], fyne.NewPos(0, 0), fyne.NewSize(refW, refSize.Height))
	x, y, rowH := refW, float32(0), refSize.Height
	for _, o := range objects[1:] {
		m := o.MinSize()
		if width > 0 && x > 0 && x+m.Width > width {
			x, y, rowH = 0, y+rowH, 0
		}
		at(o, fyne.NewPos(x, y), m)
		x += m.Width
		rowH = max(rowH, m.Height)
	}
	return y + rowH
}

func (l *refFlowLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	l.width = size.Width
	l.place(objects, size.Width, func(o fyne.CanvasObject, p fyne.Position, s fyne.Size) {
		o.Move(p)
		o.Resize(s)
	})
}

func (l *refFlowLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	// As narrow as its widest piece: the card's width decides the wrapping.
	width := objects[0].MinSize().Width
	for _, o := range objects[1:] {
		width = max(width, o.MinSize().Width)
	}
	height := l.place(objects, l.width, func(fyne.CanvasObject, fyne.Position, fyne.Size) {})
	return fyne.NewSize(width, height)
}

// textWidthLayout holds a link at the width of its whole text. Only when the
// row is narrower than that is it cut short with an ellipsis, rather than
// pushing out of its bubble; a link that fits is never cut.
type textWidthLayout struct {
	link *shell.HoverLink
	full float32
}

func (l *textWidthLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(0, objects[0].MinSize().Height)
}

func (l *textWidthLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	cut := fyne.TextTruncateOff
	if size.Width < l.full {
		cut = fyne.TextTruncateEllipsis
	}
	if l.link.Truncation != cut {
		l.link.Truncation = cut
		l.link.Refresh()
	}
	objects[0].Move(fyne.NewPos(0, 0))
	objects[0].Resize(fyne.NewSize(min(l.full, size.Width), size.Height))
}

// rowActions are the three things that can be done to a saved entry. The same
// buttons serve the tile in the list and the card sitting on its day in the week
// strip, so the two never drift apart.
//
// Push doubles as re-push once a row has been sent: the fields on the board are
// overwritten, and the sub-issue is reused rather than made twice. All three
// keep the card they sit on lit while the pointer is on them.
func rowActions(ui *shell.UI, r backend.Row, refresh func()) (push, edit, del *shell.HoverButton) {
	label := "Push"
	if r["pushed_at"] != "" {
		label = "Re-push"
	}
	// Future drafts wait until their day: see backend.RowPushable.
	if PushDay == nil || backend.RowPushable(r, PushDay()) {
		push = shell.NewHoverButton(label, nil, func() { pushRow(ui, r, ui.NewPopupSequence(), refresh, nil) })
		if r["issue"] == "" && !backend.PushableWithoutIssue(r) {
			push.Disable() // nothing to push to; the editor is where a ref is added
		}
	}
	edit = shell.NewHoverButton("", theme.DocumentCreateIcon(), func() {
		openRowEditor(ui, r, refresh)
	})
	edit.Importance = widget.LowImportance
	del = shell.NewHoverButton("", theme.DeleteIcon(), func() {
		ConfirmDelete(ui, r, refresh)
	})
	del.Importance = widget.LowImportance
	return push, edit, del
}

// ConfirmDelete puts up the two-button "really delete this?" popup for a saved
// row, using the same red action and gold Cancel as Sprint Calendar Clear.
func ConfirmDelete(ui *shell.UI, r backend.Row, refresh func()) {
	message := "Delete this entry? Its commits become pending again. (Anything already pushed to GitHub stays there.)"
	if backend.RowIsSupportSlate(r) {
		message = "Delete this local support draft? Any Worklog already pushed stays on GitHub."
	}
	ui.ConfirmRemoval("Delete entry", message, "Delete", func() {
		if err := ui.Store.DeleteRow(r["id"]); err != nil {
			ui.Errf(err)
			return
		}
		ui.ReplayWorkArrivals()
		ui.ReplayArrival("planner")
		refresh()
	})
}

// pushRow sends one saved row to GitHub and reports what landed. Its progress,
// its result and a Push again all show in popup, one after another, so the
// popup changes into the next message rather than closing and another opening.
func pushRow(ui *shell.UI, r backend.Row, popup *shell.PopupSequence, refresh, onFinished func()) {
	pushSavedEntry(ui, r, popup, func(updated backend.Row, res backend.PushResult, plans []backend.PullRequestPlan, perr error) {
		r = updated
		if onFinished != nil {
			onFinished()
		}
		repush := func() { repushRow(ui, r["id"], popup, refresh) }
		if perr != nil {
			refresh()
			if perr == errReviewPushCancelled || perr == errPushOrderCancelled || perr == errSettingsNeeded {
				popup.Close()
				return
			}
			msg := widget.NewLabel(perr.Error())
			msg.Wrapping = fyne.TextWrapWord
			showPushFailedDialog(popup, "Push failed", container.NewVBox(msg,
				widget.NewLabel("The entry is still saved locally.")), repush)
			return
		}
		_, complete := applyPushResult(ui, r["id"], res)
		refresh()
		ui.RefreshAfterPush(r["date"])
		title := "Push incomplete"
		if complete {
			title = "Push complete"
		}
		showPushResultDialog(ui, popup, title, res, plans, repush)
	})
}

// repushRow pushes a saved row again, read fresh from disk so a retry sends
// whatever the failed attempt already recorded on it (the issue URL, the item
// it created) rather than starting over. The failed push's popup changes into
// the new push's progress.
func repushRow(ui *shell.UI, id string, popup *shell.PopupSequence, refresh func()) {
	rows, err := ui.Store.ReadRows()
	if err != nil {
		popup.Close()
		ui.Errf(err)
		return
	}
	for _, r := range rows {
		if r["id"] == id {
			pushRow(ui, r, popup, refresh, nil)
			return
		}
	}
	popup.Close()
	ui.Errf(fmt.Errorf("that entry is no longer saved, so there is nothing to push again"))
}

// showPushFailedDialog turns popup into the message for a push that did not
// finish: what went wrong, and a button to push the same entry again. Push
// again writes to GitHub, so it wears the same green pill as every other push
// button.
func showPushFailedDialog(popup *shell.PopupSequence, title string, content fyne.CanvasObject, repush func()) {
	closeBtn := widget.NewButton("Close", popup.Close)
	again := widget.NewButton("Push again", repush)
	popup.Show(title, content, shell.DialogButtons(closeBtn, shell.GitHubButton(again)))
}

// showPushResultDialog turns popup into "Pushed:" and a clickable link to the
// worklog on GitHub. Incomplete pushes carry their problem lines beneath the
// link so nothing is silently swallowed.
// A complete push lists any pull request its branch already has, and offers
// Push to PR for one it could have, in this same popup.
func showPushResultDialog(ui *shell.UI, popup *shell.PopupSequence, title string, res backend.PushResult, plans []backend.PullRequestPlan, repush func()) {
	rows := []fyne.CanvasObject{}
	if res.URL != "" {
		if u, err := url.Parse(res.URL); err == nil {
			rows = append(rows, container.NewHBox(
				widget.NewLabelWithStyle("Pushed:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
				shell.HyperlinkWithIcon(res.URL, u),
			))
		} else {
			rows = append(rows, widget.NewLabel("Pushed: "+res.URL))
		}
	}
	for _, note := range res.Notes {
		rows = append(rows, wrapped(note))
	}
	if !res.Complete() {
		rows = append(rows, widget.NewLabel(strings.Join(res.Problems, "\n")))
		rows = append(rows, widget.NewLabel("Push again to finish it, or later from the entry's push button."))
		showPushFailedDialog(popup, title, container.NewVBox(rows...), repush)
		return
	}
	for _, p := range plans {
		if p.Existing != "" {
			rows = append(rows, container.NewVBox(
				widget.NewLabelWithStyle("Pull request on "+p.Branch+":", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
				linkWithCopy(p.Existing)))
		}
	}
	ok := widget.NewButton("OK", popup.Close)
	fresh := newPullRequests(plans)
	if len(fresh) == 0 {
		popup.Show(title, container.NewVBox(rows...), shell.DialogButtons(ok))
		return
	}
	rows = append(rows, wrapped("Every commit of yours on "+fresh[0].Branch+" is logged, so it is ready for a pull request."))
	toPR := widget.NewButton("Push to PR", func() { offerPlans(ui, popup, fresh) })
	popup.Show(title, container.NewVBox(rows...), shell.DialogButtons(ok, toPR))
}

// rowWaitsForPush reports whether any of r's commits is only on this machine,
// as the last pending fetch found them in the clones.
func rowWaitsForPush(ui *shell.UI, r backend.Row) bool {
	if ui == nil || len(ui.Pending.Local) == 0 {
		return false
	}
	for _, c := range backend.RowCommitRefs(r) {
		if ui.Pending.Local[c.Key()] {
			return true
		}
	}
	return false
}
