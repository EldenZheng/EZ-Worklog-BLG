package kanban

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

func BuildKanbanTab(ui *shell.UI) fyne.CanvasObject {
	k := &shell.KanbanUI{Ui: ui, CalendarMode: "Week", Month: shell.ThisMonth(), Filter: "current", Week: backend.WeekStartOf(shell.Today())}
	ui.Kanban = k
	var err error
	k.Plan, err = ui.Store.LoadSprintPlan()
	k.StorageErr = err
	if k.Plan.KanbanColumns != nil {
		k.ExtraStatuses = map[string]bool{}
		for _, name := range *k.Plan.KanbanColumns {
			k.ExtraStatuses[name] = true
		}
	}
	if k.Plan.CalendarMode == "Month" || k.Plan.CalendarMode == "Sprint" {
		k.CalendarMode = k.Plan.CalendarMode
	}
	k.Body = container.NewStack()
	k.GhostLayer = container.NewWithoutLayout()
	k.Message = widget.NewLabel("")
	k.Message.Wrapping = fyne.TextWrapWord
	k.Message.Hide()
	if err != nil {
		k.SetMessage("Cannot read local planner: " + err.Error())
	}
	// Each redraw builds the board afresh, so typing waits for a pause before
	// drawing rather than drawing once per key. Clearing the field is at once.
	var pause *time.Timer
	search := shell.NewSearchEntry("Search issues or project", "", func(s string) {
		k.Search = strings.ToLower(s)
		if pause != nil {
			pause.Stop()
		}
		if s == "" {
			Draw(k)
			return
		}
		query := k.Search
		pause = time.AfterFunc(SearchPause, func() {
			fyne.Do(func() {
				if k.Search == query {
					Draw(k)
				}
			})
		})
	})
	refresh := widget.NewButtonWithIcon("Refresh GitHub", theme.ViewRefreshIcon(), func() {
		ui.NeedSettings("Loading Kanban", "", []shell.Setting{shell.KanbanBoardsSetting}, func() { k.Load(true) }, nil)
	})
	k.RefreshButtons = append(k.RefreshButtons, refresh)
	k.Activity = shell.NewLoadingIndicator()
	top := container.NewBorder(nil, nil, widget.NewLabelWithStyle("Kanban", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), shell.LeadGap(refresh), search)
	k.Root = container.NewBorder(container.NewVBox(top, k.Activity.View, k.Message), nil, nil, nil, container.NewStack(k.Body, k.GhostLayer))
	Draw(k)
	return k.Root
}

// SearchPause is how long Kanban's search waits after the last key before it
// redraws the board. GitHub is asked to count matches later still (see
// shell.SearchCountPause).
const SearchPause = 400 * time.Millisecond

func currentItems(k *shell.KanbanUI) []backend.SprintCandidate {
	var out []backend.SprintCandidate
	for _, b := range k.Plan.Boards {
		if !k.VisibleBoard(b) {
			continue
		}
		s := b.Current(shell.Today())
		if s.ID == "" {
			continue
		}
		for _, it := range b.Items {
			if it.SprintID == s.ID {
				out = append(out, backend.SprintCandidate{Key: it.Key(b.ID), Item: it, Sprint: s})
			}
		}
	}
	return out
}

func Matches(k *shell.KanbanUI, b backend.SprintBoard, it backend.SprintItem) bool {
	return k.VisibleBoard(b) && MatchesIssueFilter(k, b, it)
}

func MatchesIssueFilter(k *shell.KanbanUI, b backend.SprintBoard, it backend.SprintItem) bool {
	return k.VisibleItemType(it) && matchesSprintAndSearch(k, b, it)
}

// matchesSprintAndSearch is MatchesIssueFilter without the item type filter.
func matchesSprintAndSearch(k *shell.KanbanUI, b backend.SprintBoard, it backend.SprintItem) bool {
	if !k.MatchesSearch(b, it) {
		return false
	}
	switch k.Filter {
	case "current":
		s := b.Current(shell.Today())
		return s.ID != "" && it.SprintID == s.ID
	case "none":
		return it.SprintID == ""
	case "sprint":
		s := b.SprintByKey(k.Sprint)
		return s.ID != "" && it.SprintID == s.ID
	}
	return true
}

func BuildPlannerTab(ui *shell.UI) fyne.CanvasObject {
	k := ui.Kanban
	if k == nil {
		BuildKanbanTab(ui)
		k = ui.Kanban
	}
	k.CalendarBody = container.NewStack()
	k.CalendarGhost = container.NewWithoutLayout()
	k.CalendarMessage = widget.NewLabel(k.Message.Text)
	k.CalendarMessage.Wrapping = fyne.TextWrapWord
	shell.ShowIf(k.CalendarMessage, strings.TrimSpace(k.Message.Text) != "")
	headingText := canvas.NewText("Sprint Calendar · Local Planning", widgets.LogoGold)
	headingText.TextStyle = fyne.TextStyle{Bold: true}
	heading := container.NewCenter(headingText)
	note := widget.NewLabel("Select a sprint, then drag bubbles onto highlighted dates. Drag a scheduled bubble's bottom edge to resize its local duration.")
	note.Wrapping = fyne.TextWrapWord
	refresh := widget.NewButtonWithIcon("Refresh GitHub", theme.ViewRefreshIcon(), func() {
		ui.NeedSettings("Loading the Sprint Calendar", "", []shell.Setting{shell.KanbanBoardsSetting},
			func() { shell.Hooks.KanbanUIRefreshCalendarSources(k) }, nil)
	})
	k.RefreshButtons = append(k.RefreshButtons, refresh)
	k.CalendarActivity = shell.NewLoadingIndicator()
	top := container.NewBorder(nil, nil, heading, refresh, nil)
	page := container.NewBorder(container.NewVBox(top, note, k.CalendarActivity.View, k.CalendarMessage), nil, nil, nil, container.NewStack(k.CalendarBody, k.CalendarGhost))
	k.CalendarPage = page
	Draw(k)
	return page
}

// ColumnCardsShown is how many cards a status column draws before its
// "Show N more" toggle.
const ColumnCardsShown = 20

// columnMoreToggle opens a long column to all its cards, or folds it back to
// the first ColumnCardsShown. hidden is how many are not drawn now.
func columnMoreToggle(k *shell.KanbanUI, status string, hidden int) fyne.CanvasObject {
	open := k.ColumnsOpen[status]
	text := fmt.Sprintf("Show %d more", hidden)
	if open {
		text = "Show less"
	}
	toggle := shell.NewHoverTag(text, color.Transparent, widgets.LogoGold, widgets.LogoGold, shell.TagHoverInk, func() {
		if k.ColumnsOpen == nil {
			k.ColumnsOpen = map[string]bool{}
		}
		k.ColumnsOpen[status] = !open
		Draw(k)
	})
	toggle.Wide = true
	return toggle
}

// pageShown says a page is on screen, or not yet in the tab bar at all.
func pageShown(page fyne.CanvasObject) bool {
	return page == nil || page.Visible()
}

// CatchUp draws Kanban and the Sprint Calendar when either missed a redraw
// while out of sight.
func CatchUp(k *shell.KanbanUI) {
	if k != nil && (k.BoardStale || k.CalendarStale) {
		Draw(k)
	}
}

// Draw rebuilds Kanban and the Sprint Calendar. With hundreds of issues each
// page takes a noticeable moment to build, so a page out of sight is skipped
// and drawn when it is next opened (see CatchUp).
func Draw(k *shell.KanbanUI) {
	k.RedrawPending = false
	drawBoard := pageShown(k.Root)
	drawCalendar := k.CalendarBody != nil && pageShown(k.CalendarPage)
	k.BoardStale = !drawBoard
	k.CalendarStale = k.CalendarBody != nil && !drawCalendar
	sideOffset := shell.ScrollOffset(k.SideClip)
	boardOffset := shell.ScrollOffset(k.BoardClip)
	legendOffset := shell.ScrollOffset(k.LegendClip)
	calendarLegendOffset := shell.ScrollOffset(k.CalendarLegendClip)
	issuesOffset := shell.ScrollOffset(k.CalendarIssueClip)
	if k.CalendarOffsets == nil {
		k.CalendarOffsets = map[string]fyne.Position{}
	}
	if k.CalendarClip != nil && drawCalendar {
		k.CalendarOffsets[k.CalendarDrawnMode] = shell.ScrollOffset(k.CalendarClip)
	}
	k.SyncActivity()
	k.Targets = nil
	k.Hover = nil
	if drawBoard {
		k.ColumnCards = map[string][]*shell.SprintDragCard{}
		k.Body.Objects = []fyne.CanvasObject{boardView(k)}
		k.Body.Refresh()
		shell.RestoreScroll(k.SideClip, sideOffset)
		shell.RestoreScroll(k.BoardClip, boardOffset)
		shell.RestoreScroll(k.LegendClip, legendOffset)
	}
	if drawCalendar {
		k.Dates = nil
		k.CalendarBody.Objects = []fyne.CanvasObject{shell.Hooks.KanbanUICalendar(k)}
		k.CalendarBody.Refresh()
		shell.RestoreScroll(k.CalendarClip, k.CalendarOffsets[k.CalendarMode])
		shell.RestoreScroll(k.CalendarIssueClip, issuesOffset)
		shell.RestoreScroll(k.CalendarLegendClip, calendarLegendOffset)
		k.CalendarDrawnMode = k.CalendarMode
	}
	// A sprint opened that is not fetched yet is fetched now; the redraw when
	// it lands shows its cards. A search counts its matches in the sprints
	// not fetched, once the typing has settled.
	k.EnsureSelectionLoaded()
	k.ScheduleSearchCounts()
}

func dropArea(k *shell.KanbanUI, content fyne.CanvasObject, b, kind, value string) fyne.CanvasObject {
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	if kind == "sprint" {
		bg.FillColor = color.Transparent
	}
	bg.CornerRadius = 8
	obj := container.NewStack(bg, content)
	k.Targets = append(k.Targets, &shell.KanbanTarget{Object: obj, Frame: bg, Board: b, Kind: kind, Value: value})
	return obj
}

func boardView(k *shell.KanbanUI) fyne.CanvasObject {
	side := sprintSidebar(k)
	// The sprint list is its own menu, so it sits in a rounded panel like
	// Settings and scrolls inside it.
	sideScroll := shell.PanelScroll(side, true)
	sideScroll.SetMinSize(fyne.NewSize(255, 0))
	k.SideClip = sideScroll
	sidePanel := container.NewPadded(shell.PanelFrame(sideScroll))
	statuses, extra := StatusColumns(k)
	columns := container.New(KanbanColumnsLayout{})
	// Each column's heading can be dragged along the row to reorder them.
	var grips []*columnGrip
	drawn := map[string]fyne.CanvasObject{}
	boardColumns[k] = drawn
	// A new selection (sprint, filter, search) brings each column's cards in
	// from the top down, one after another; any other redraw leaves them be.
	shown := fmt.Sprint(k.Filter, "|", k.Sprint, "|", k.Search, "|", k.ProjectOff, "|", k.Plan.KanbanTypes)
	// No cards until the sprints shown are fetched: they arrive when they
	// land, rather than turning up after the arrival has already played.
	ready := k.SelectionReady()
	arrive := ready && shown != k.CardsShown
	if ready {
		k.CardsShown = shown
	}
	// A column opened to all its cards folds back when the selection changes.
	if k.ColumnsOpenFor != shown {
		k.ColumnsOpen, k.ColumnsOpenFor = nil, shown
	}
	for _, status := range statuses {
		status := status
		value := status
		if value == "No status" {
			value = ""
		}
		cards := container.NewVBox()
		var order []ColumnCard
		if ready {
			order = ColumnOrder(k, value)
		}
		count := len(order)
		// A long column draws its first cards only: hundreds of cards take
		// seconds to build, and every move redraws the board.
		limit := count
		if !k.ColumnsOpen[status] && count > ColumnCardsShown {
			limit = ColumnCardsShown
		}
		for i, c := range order[:limit] {
			card := Card(k, c.Board, c.Item)
			if d, ok := card.(*shell.SprintDragCard); ok {
				k.ColumnCards[value] = append(k.ColumnCards[value], d)
			}
			if arrive {
				cards.Add(shell.NewWipe(card, time.Duration(min(i+1, 12))*40*time.Millisecond))
			} else {
				cards.Add(card)
			}
		}
		if count > ColumnCardsShown {
			cards.Add(columnMoreToggle(k, status, count-limit))
		}
		header := widget.NewLabelWithStyle(status, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		header.Wrapping = fyne.TextWrapWord
		// The title sits in its own rounded capsule, a shade brighter than the
		// column, with a gap before the cards scrolling under it.
		capsule := canvas.NewRectangle(KanbanHeaderFill(status))
		capsule.CornerRadius = 8
		titleRow := container.NewPadded(container.NewBorder(nil, nil, nil, container.NewCenter(shell.CountBadge(count)), container.NewThemeOverride(header, widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: statusHeaderInk(status)})))
		pad := theme.Padding()
		heading := container.New(layout.NewCustomPaddedLayout(pad, 0, pad, pad), newColumnGrip(k, status, &grips,
			container.NewStack(capsule, titleRow)))
		// The cards scroll the column's full height and pass behind the
		// capsule, which floats over their top; at rest they start a gap
		// below it.
		inset := &shell.ColumnInset{}
		list := shell.NoScrollShadow(container.NewVScroll(container.New(inset, container.NewPadded(cards))))
		col := dropArea(k, container.New(&shell.FloatingHeaderLayout{Inset: inset, Gap: theme.InnerPadding() + 2}, list, heading), "", "status", value)
		frame := k.Targets[len(k.Targets)-1].Frame
		frame.FillColor = KanbanColumnFill(status)
		frame.StrokeColor = KanbanColumnBorder(status)
		frame.StrokeWidth = 1
		column := container.New(kanbanColumnLayout{}, col)
		drawn[status] = column
		columns.Add(column)
	}
	boardScroll := container.NewHScroll(columns)
	k.BoardClip = boardScroll
	for _, t := range k.Targets {
		t.StrokeColor = t.Frame.StrokeColor
		t.StrokeWidth = t.Frame.StrokeWidth
		if t.Kind == "status" {
			t.Clip = boardScroll
		} else {
			t.Clip = sideScroll
		}
	}
	if len(k.Plan.Boards) == 0 {
		return container.NewCenter(widget.NewLabel("Add project board URLs and filters in Settings, then refresh GitHub."))
	}
	board := container.NewBorder(nil, columnControls(k, extra), nil, nil, boardScroll)
	legend := container.NewBorder(nil, nil, nil, itemTypeControls(k), k.ProjectLegend(false))
	return container.NewBorder(legend, nil, sidePanel, nil, board)
}

// BubbleSurface is a Sprint Calendar bubble: the shared card look, lit by the
// card holding it (which watches the pointer for its own reasons).
func BubbleSurface(k *shell.KanbanUI, b backend.SprintBoard, it backend.SprintItem, body fyne.CanvasObject) fyne.CanvasObject {
	return shell.NewStripeBubble(k.Accent(b, it), body)
}

func Card(k *shell.KanbanUI, b backend.SprintBoard, it backend.SprintItem) fyne.CanvasObject {
	// The worklog card look of Log Work and Status: a darker org tint, and the
	// org bar down the left sliding in only under the pointer.
	area := shell.HoverBubble(k.Accent(b, it), CardContents(k, b, it))
	// Keep the regular dark theme's contrast under the white issue text.
	// The columns and the other menus keep their own Black surfaces.
	if t, ok := theme.Current().(shell.GoldTheme); ok && t.Black {
		t.Black = false
		area.Bubble().SetBaseColors(t.Color(theme.ColorNameInputBackground, theme.VariantDark),
			t.Color(theme.ColorNameInputBorder, theme.VariantDark))
	}
	// The footer's captions carry their own padding: less below them reads as
	// even with the top.
	area.Bubble().TightBottom = true
	var content fyne.CanvasObject = area
	if p, ok := k.Pending[it.Key(b.ID)]; ok {
		content = SavingOverlay(content, p)
	}
	d := &shell.SprintDragCard{K: k, Board: b, Item: it, Content: content}
	d.ExtendBaseWidget(d)
	return d
}

func Move(k *shell.KanbanUI, b backend.SprintBoard, it backend.SprintItem, kind, value string) {
	MoveThen(k, b, it, kind, value, nil, nil)
}

// MoveThen queues a status or sprint change for GitHub (see kanban_queue.go).
// The card shows the change at once; start, if given, runs on the UI thread
// just before the request goes out, and done with the outcome. It reports
// whether a change was queued: false when the card is already there.
func MoveThen(k *shell.KanbanUI, b backend.SprintBoard, it backend.SprintItem, kind, value string, start func(), done func(error)) bool {
	return enqueue(k, b, it, kind, value, "", start, done)
}

func OpenCandidate(k *shell.KanbanUI, c backend.SprintCandidate) {
	for _, b := range k.Plan.Boards {
		for _, it := range b.Items {
			if it.Key(b.ID) == c.Key {
				EditorFor(k, b, it, true)
				return
			}
		}
	}
}

func Editor(k *shell.KanbanUI, b backend.SprintBoard, it backend.SprintItem) {
	EditorFor(k, b, it, false)
}

func EditorFor(k *shell.KanbanUI, b backend.SprintBoard, it backend.SprintItem, localOnly bool) {
	key := it.Key(b.ID)
	task := k.Plan.Tasks[key]
	estimate := widget.NewEntry()
	estimate.SetText(strconv.Itoa(backend.SprintEstimate(it, task)))
	complexity := shell.NewGoldSelect(append([]string{"Use GitHub value"}, backend.SprintComplexities...), nil)
	complexity.SetSelected(backend.OrDefault(task.Complexity, "Use GitHub value"))
	complexity.OnChanged = func(v string) {
		t := backend.SprintTask{}
		if v != "Use GitHub value" {
			t.Complexity = v
		}
		estimate.SetText(strconv.Itoa(backend.SprintEstimate(it, t)))
	}
	notes := widget.NewMultiLineEntry()
	notes.SetText(task.Notes)
	notes.SetMinRowsVisible(2)
	done := widget.NewCheck("Completed locally", nil)
	done.SetChecked(task.Done)
	local := container.NewVBox(container.NewGridWithColumns(2, shell.Labeled("Local effort (minutes)", estimate), shell.Labeled("Complexity", complexity)), shell.Labeled("Local notes", notes), shell.GoldChoice(done))
	statusOptions := []string{"No status"}
	for _, o := range b.Field("Status").Options {
		statusOptions = append(statusOptions, o.Name)
	}
	status := shell.NewGoldSelect(statusOptions, nil)
	status.SetSelected(backend.OrDefault(it.Status, "No status"))
	sprintOptions := []string{"No sprint"}
	ids := []string{""}
	for _, s := range b.Iterations() {
		sprintOptions = append(sprintOptions, s.Title+" · "+s.StartDate)
		ids = append(ids, s.ID)
	}
	sprint := shell.NewGoldSelect(sprintOptions, nil)
	sprint.SetSelectedIndex(0)
	for i, id := range ids {
		if id == it.SprintID {
			sprint.SetSelectedIndex(i)
		}
	}
	// The popup covers the page message, so a save started here reports in
	// the popup too: bar running and buttons off while it is in flight.
	applyProgress := shell.NewLoadingIndicator()
	applyProgress.Follow(func(bool) {})
	applyProgress.ShowProgress(false, backend.FetchProgress{}) // open from here on, so it folds in
	applyState := widget.NewLabel("")
	applyState.Wrapping = fyne.TextWrapWord
	applyState.Hide()
	var applyStatus, applySprint *widget.Button
	apply := func(kind, value string) {
		started := MoveThen(k, b, it, kind, value, func() {
			applyState.Hide()
			applyProgress.ShowProgress(true, backend.FetchProgress{Stage: "Saving " + kind + " to GitHub: " + backend.FieldValueLabel(b, kind, value)})
			applyStatus.Disable()
			applySprint.Disable()
		}, func(err error) {
			applyProgress.ShowProgress(false, backend.FetchProgress{})
			applyState.Show()
			applyStatus.Enable()
			applySprint.Enable()
			if err == nil {
				if kind == "status" {
					it.Status = value
				} else {
					it.SprintID = value
				}
			}
			applyState.SetText(moveResult(it, shell.KanbanPending{Kind: kind, Label: backend.FieldValueLabel(b, kind, value)}, err))
		})
		switch {
		case started && k.Running != nil && k.Running.Item.ID != it.ID:
			applyState.SetText("Queued: it is saved after the changes ahead of it.")
			applyState.Show()
		case started:
		default:
			applyState.SetText("Already " + backend.FieldValueLabel(b, kind, value) + " on GitHub.")
			applyState.Show()
		}
	}
	applyStatus = widget.NewButton("Apply status", func() {
		v := status.Selected
		if v == "No status" {
			v = ""
		}
		apply("status", v)
	})
	applySprint = widget.NewButton("Apply sprint", func() {
		if i := sprint.SelectedIndex(); i >= 0 {
			apply("sprint", ids[i])
		}
	})
	remote := container.NewVBox(widget.NewLabel("GitHub fields · each Apply saves to the source project"),
		container.NewBorder(nil, nil, nil, shell.GitHubButton(applyStatus), status),
		container.NewBorder(nil, nil, nil, shell.GitHubButton(applySprint), sprint),
		applyProgress.View, applyState)
	title := widget.NewLabelWithStyle(it.Title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	title.Wrapping = fyne.TextWrapWord
	subtitle := container.NewBorder(nil, nil, nil, shell.GithubHyperlink("Open issue", it.URL), widget.NewLabel(fmt.Sprintf("Project estimate: %dm | Local changes stay on this computer", backend.SprintEstimate(it, backend.SprintTask{}))))
	left := container.NewVBox()
	if !localOnly {
		left.Add(remote)
		// Grey, like the cards' line, with room above it.
		left.Add(container.New(layout.NewCustomPaddedLayout(theme.InnerPadding(), 0, 0, 0), shell.CardDivider()))
	}
	left.Add(local)
	// Time blocks are planned by dragging on the Sprint Calendar; the popup
	// edits the issue and its local estimate only, and keeps its blocks.
	columns := left
	popupBody := container.NewStack()
	popupTitle := "Kanban issue"
	if localOnly {
		popupTitle = "Local plan"
	}
	popup := dialog.NewCustomWithoutButtons(popupTitle, popupBody, k.Ui.Win)
	save := widget.NewButton("Save local plan", func() {
		n, err := strconv.Atoi(strings.TrimSpace(estimate.Text))
		if err != nil || n <= 0 || n > 1000000 {
			k.Ui.Errf(fmt.Errorf("effort must be between 1 and 1000000 minutes"))
			return
		}
		t := task
		t.Estimate = n
		t.Complexity = ""
		if complexity.Selected != "Use GitHub value" {
			t.Complexity = complexity.Selected
		}
		t.Notes = notes.Text
		t.Done = done.Checked
		p := k.Plan
		tasks := map[string]backend.SprintTask{}
		for key, value := range p.Tasks {
			tasks[key] = value
		}
		tasks[key] = t
		p.Tasks = tasks
		if k.Save(p) {
			shell.CloseDialog(popup, k.Ui.Win)
			k.SetMessage("Local plan saved on this computer.")
			Draw(k)
		}
	})
	actions := container.NewHBox()
	if shell.Hooks.StartSession != nil && backend.IssueURLRef(it.URL) != "" {
		chat := func(label string, open func(*shell.UI, shell.SessionIssue)) {
			actions.Add(shell.AIButton(widget.NewButton(label, func() {
				shell.CloseDialog(popup, k.Ui.Win)
				open(k.Ui, shell.SessionIssue{Title: it.Title, URL: it.URL})
			})))
		}
		if shell.Hooks.HasChat(k.Ui, it.URL) {
			chat("Open chat", shell.Hooks.OpenChat)
			chat("New chat", shell.Hooks.StartSession)
		} else {
			chat("Start a chat", shell.Hooks.StartSession)
		}
	}
	for _, o := range []fyne.CanvasObject{layout.NewSpacer(), widget.NewButton("Close", func() { shell.CloseDialog(popup, k.Ui.Win) }), save} {
		actions.Add(o)
	}
	popupBody.Add(container.NewBorder(container.NewVBox(title, subtitle), actions, nil, nil, columns))
	size := fyne.NewSize(640, 560)
	if available := k.Ui.Win.Canvas().Size(); available.Width > 0 && available.Height > 0 {
		size.Width = fyne.Min(size.Width, available.Width*0.94)
		size.Height = fyne.Min(size.Height, available.Height*0.9)
	}
	popup.Resize(size)
	shell.ShowDialog(popup, k.Ui.Win)
}

type kanbanColumnLayout struct{}

// Fill the board viewport when there are few columns; retain horizontal
// scrolling once the readable minimum width no longer fits.
type KanbanColumnsLayout struct{}

func (KanbanColumnsLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	if len(objects) == 0 {
		return fyne.Size{}
	}
	return fyne.NewSize(float32(len(objects))*260+float32(len(objects)-1)*theme.Padding(), 240)
}

func (KanbanColumnsLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if len(objects) == 0 {
		return
	}
	gap := theme.Padding()
	width := fyne.Max(260, (size.Width-float32(len(objects)-1)*gap)/float32(len(objects)))
	for i, o := range objects {
		o.Move(fyne.NewPos(float32(i)*(width+gap), 0))
		o.Resize(fyne.NewSize(width, size.Height))
	}
}

func (kanbanColumnLayout) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.NewSize(260, 240) }

func (kanbanColumnLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objects {
		o.Move(fyne.NewPos(1, 1))
		o.Resize(fyne.NewSize(fyne.Max(1, size.Width-2), fyne.Max(1, size.Height-2)))
	}
}

func BubbleContents(k *shell.KanbanUI, title, foot fyne.CanvasObject, issueURL string) fyne.CanvasObject {
	body := container.NewVBox(title, foot)
	if issueURL != "" {
		link := shell.GithubHyperlink(shell.IssueLinkLabel(issueURL), issueURL)
		// Shortened rather than widening the Sprint Calendar's tray.
		if h, ok := link.(*widget.Hyperlink); ok {
			h.Truncation = fyne.TextTruncateEllipsis
		}
		body.Add(link)
	}
	return body
}
