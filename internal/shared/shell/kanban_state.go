package shell

import (
	"fmt"
	"image/color"
	"sort"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/widgets"
)

type KanbanTarget struct {
	Object             fyne.CanvasObject
	Clip               fyne.CanvasObject
	Frame              *canvas.Rectangle
	Board, Kind, Value string
	StrokeColor        color.Color
	StrokeWidth        float32
}

type KanbanUI struct {
	Ui                     *UI
	Plan                   backend.SprintPlan
	Root, Body, GhostLayer *fyne.Container
	SideClip, BoardClip    fyne.CanvasObject
	LegendClip             fyne.CanvasObject
	CalendarLegendClip     fyne.CanvasObject
	// CompletedOpen unfolds the finished sprints in the sidebar; folded by default.
	CompletedOpen bool
	// BoardStale and CalendarStale say a redraw skipped that page while it was
	// out of sight; it is drawn when next shown.
	BoardStale, CalendarStale bool
	// ColumnsOpen lists the status columns showing every card, not only the
	// first few; ColumnsOpenFor is the selection it was opened under.
	ColumnsOpen    map[string]bool
	ColumnsOpenFor string
	// CardsShown is which cards the board last showed (filter, sprint,
	// search); when it changes the cards arrive top to bottom.
	CardsShown string
	// LoadProgress counts the requests of the boards' load in progress.
	LoadProgress backend.FetchProgress
	// SprintsShowAll lists every upcoming sprint, not only the first few.
	SprintsShowAll                      bool
	Message                             *widget.Label
	Targets                             []*KanbanTarget
	Hover                               *KanbanTarget
	Loading, Busy                       bool
	Loaded                              bool
	StorageErr                          error
	Filter, board, Sprint, Search, Week string
	CalendarBody, CalendarGhost         *fyne.Container
	CalendarMessage                     *widget.Label
	CalendarMode, Month                 string
	// CalendarSearch filters the Sprint Calendar's issue tray.
	CalendarSearch string
	// CalendarShowDone opens the tray's Done section, folded by default.
	CalendarShowDone bool
	// TrayCards are the Sprint Issues tray's open issue cards, top to bottom,
	// which a tray card dragged among them is reordered against. TraySlot is
	// the gap under the pointer, and TrayDropLine marks it.
	TrayCards    []*PlannerDragCard
	TraySlot     KanbanSlot
	TrayDropLine *canvas.Rectangle
	// DayCards are each calendar day's blocks, top to bottom, which a card
	// dropped on that day is placed among; DaySlot is the gap under the
	// pointer, marked by the same gold line.
	DayCards map[string][]*PlannerDragCard
	DaySlot  KanbanSlot
	// PRAsked is the pull requests looked up this session, answered or not,
	// so a redraw does not ask GitHub again.
	PRAsked           map[string]bool
	Dates             []*PlannerDateTarget
	CalendarClip      fyne.CanvasObject
	CalendarIssueClip fyne.CanvasObject
	CalendarDrawnMode string
	CalendarOffsets   map[string]fyne.Position
	AutoStarted       map[string]bool // issues already auto-started this session
	AutoStartPending  bool            // next board fetch should start today's planned issues
	Pending           map[string]KanbanPending
	// Queue holds GitHub writes waiting their turn; Running is the one in
	// flight. Writes go one at a time, in the order they were made.
	Queue                      []*KanbanJob
	Running                    *KanbanJob
	ReloadAfterQueue           bool                         // a board refresh was asked for while writes were queued
	Dragging                   bool                         // a Kanban card is being dragged
	RedrawPending              bool                         // a redraw was held back until the drag ends
	ColumnCards                map[string][]*SprintDragCard // status value: cards as drawn
	HoverSlot                  KanbanSlot
	DropLine                   *canvas.Rectangle
	Activity, CalendarActivity *loadingIndicator
	CalendarPage               *fyne.Container
	RefreshButtons             []*widget.Button
	SprintRefresh              fyne.CanvasObject // keep its click animation across board redraws
	CalendarDrag               *PlannerDragCard
	CalendarResizing           bool
	CalendarActive             bool
	ProjectOff                 map[string]bool
	SourceVersion              int
	// CalendarSprint is the Sprint Calendar's chosen sprint. It holds while
	// the app is open, across tabs and redraws, and is never saved: each run
	// opens on the running sprint.
	CalendarSprint string
	// requested is the sprints EnsureSelectionLoaded has asked for since the
	// last full load.
	requested map[string]bool
	// searchAsked is the search (and load) EnsureSearchCounts last counted;
	// searchTimer waits for the search to settle first.
	searchTimer      *time.Timer
	searchAsked      string
	ExtraStatuses    map[string]bool
	StatusChoices    *widget.CheckGroup
	StatusChoiceView fyne.CanvasObject
	TypeChoiceView   fyne.CanvasObject
}

func (k *KanbanUI) Save(p backend.SprintPlan) bool {
	if k.StorageErr != nil {
		k.Ui.Errf(fmt.Errorf("local planner could not be read; preserving its file: %w", k.StorageErr))
		return false
	}
	if err := k.Ui.Store.SaveSprintPlan(p); err != nil {
		k.Ui.Errf(err)
		return false
	}
	k.Plan = p
	// Log Work's day bars show the planned time; keep them in step.
	if k.Ui.WeekBox != nil {
		Hooks.DrawWeekStrip(k.Ui)
	}
	return true
}

func (k *KanbanUI) Load(force bool) { k.load(force, nil, false) }

// RefreshSprint refreshes one sprint; an empty key selects unscheduled items.
func (k *KanbanUI) RefreshSprint(key string) {
	if k.Loading || k.Busy || len(k.Queue) > 0 {
		k.SetMessage("Wait for the current GitHub operation, then refresh this sprint.")
		return
	}
	k.load(true, []string{key}, true)
}

// selectionKeys are the sprints (by SprintKey, "" for no sprint) that what is
// selected now shows: Kanban's sprint, filter or all of them, and the Sprint
// Calendar's sprint. It is read off the UI thread, so it works from a copy of
// the selection.
func (k *KanbanUI) selectionKeys() func(backend.SprintBoard) []string {
	return k.selected(k.CalendarSprint)
}

// kanbanKeys are the sprints Kanban's own selection shows.
func (k *KanbanUI) kanbanKeys() func(backend.SprintBoard) []string { return k.selected("") }

func (k *KanbanUI) selected(calendar string) func(backend.SprintBoard) []string {
	filter, sprint, today := k.Filter, k.Sprint, Today()
	return func(b backend.SprintBoard) []string {
		var keys []string
		if cur := b.Current(today); cur.ID != "" {
			keys = append(keys, backend.SprintKey(cur))
		}
		switch filter {
		case "sprint":
			keys = append(keys, sprint)
		case "none":
			keys = append(keys, "")
		case "all":
			keys = append(keys, "")
			for _, s := range b.Iterations() {
				keys = append(keys, backend.SprintKey(s))
			}
		}
		if calendar != "" && calendar != "current" {
			keys = append(keys, calendar)
		}
		return keys
	}
}

// startKeys are the sprints a full load fetches: those selected, the sprints
// either side of the current one (the sidebar keeps the last one in view, and
// the calendar runs into the next), and whatever was fetched before, kept
// fresh.
func (k *KanbanUI) startKeys() func(backend.SprintBoard) []string {
	selected, today := k.selectionKeys(), Today()
	before := map[string][]string{}
	for _, b := range k.Plan.Boards {
		for _, s := range b.Iterations() {
			if b.Loaded != nil && b.Loaded[s.ID] {
				before[b.URL] = append(before[b.URL], backend.SprintKey(s))
			}
		}
		if b.Loaded != nil && b.Loaded[""] {
			before[b.URL] = append(before[b.URL], "")
		}
	}
	return func(b backend.SprintBoard) []string {
		keys := selected(b)
		previous, next := b.NeighbourSprints(today)
		for _, s := range []backend.SprintIteration{previous, next} {
			if s.ID != "" {
				keys = append(keys, backend.SprintKey(s))
			}
		}
		for url, loaded := range before {
			if backend.SameSprintProject(url, b.URL) {
				keys = append(keys, loaded...)
			}
		}
		return keys
	}
}

// EnsureSelectionLoaded fetches the sprints the selection shows that are not on
// the boards yet: opening a sprint fetches it. Each is asked for once per full
// load, so a sprint GitHub will not give is not asked for again and again.
func (k *KanbanUI) EnsureSelectionLoaded() {
	if k.Loading || k.Busy || len(k.Queue) > 0 || len(k.Plan.Boards) == 0 {
		return
	}
	keys := k.selectionKeys()
	var missing []string
	for _, b := range k.Plan.Boards {
		if !k.VisibleBoard(b) {
			continue
		}
		for _, key := range keys(b) {
			id := ""
			if key != "" {
				if id = b.SprintByKey(key).ID; id == "" {
					continue
				}
			}
			if !b.SprintLoaded(id) && !k.requested[key] {
				if k.requested == nil {
					k.requested = map[string]bool{}
				}
				k.requested[key] = true
				missing = append(missing, key)
			}
		}
	}
	if len(missing) > 0 {
		k.load(true, missing, true)
	}
}

// load fetches the boards. A full load reads each board's sprints and their
// counts and fetches the sprints in view (see startKeys); a scoped one fetches
// just the sprints keys names, on the boards already here.
func (k *KanbanUI) load(force bool, keys []string, scoped bool) {
	if k.Busy || len(k.Queue) > 0 {
		// Never refresh under queued writes: the fresh boards would race
		// them. Refresh once the queue is empty instead.
		if force || !k.Loaded {
			k.ReloadAfterQueue = true
		}
		return
	}
	if k.Loading || (k.Loaded && !force) {
		return
	}
	k.Loading = true
	k.SyncActivity()
	if scoped {
		k.SetMessage("Loading the sprint from GitHub…")
	} else {
		k.requested = nil
		k.SetMessage("Loading configured project boards… You can use the saved local calendar while loading.")
	}
	previousBoards := append([]backend.SprintBoard{}, k.Plan.Boards...)
	sources := append([]backend.KanbanSource{}, backend.KanbanSources(k.Ui.Cfg)...)
	version := k.SourceVersion
	want := k.startKeys()
	results := make([]*backend.SprintBoard, len(sources))
	failures := make([]string, len(sources))
	// Async rather than a bare goroutine, so the tests can run it in step:
	// the save at the end writes the planner file, and one landing after its
	// test had finished wrote into a folder already being deleted.
	// The bar counts requests: each board's details and pages of items, and
	// the further pages and passes it finds it needs as it reads.
	var counted, inline sync.Mutex
	progress := backend.FetchProgress{Total: len(sources) * backend.SprintBoardSteps}
	if scoped {
		progress.Total = 0 // each sprint counts itself in as it starts
	}
	k.LoadProgress = progress
	step := func(done, more int) {
		counted.Lock()
		progress.Done += done
		progress.Total += more
		now := progress
		counted.Unlock()
		apply := func() {
			if k.Loading {
				k.LoadProgress = now
				k.SyncActivity()
			}
		}
		if RunAsyncInline {
			// The sprints are fetched side by side: one update at a time.
			inline.Lock()
			defer inline.Unlock()
			apply()
		} else {
			fyne.Do(apply)
		}
	}
	// Tests that run loads in step want each request on this goroutine.
	backend.SequentialFetch = RunAsyncInline
	k.Ui.Async(func() error {
		// The boards load side by side.
		var wg sync.WaitGroup
		for i, source := range sources {
			wg.Add(1)
			load := func(i int, source backend.KanbanSource) {
				defer wg.Done()
				var old *backend.SprintBoard
				for j := range previousBoards {
					if backend.SameSprintProject(previousBoards[j].URL, source.URL) {
						old = &previousBoards[j]
						break
					}
				}
				var b backend.SprintBoard
				var err error
				if !scoped {
					b, err = backend.FetchSprintBoardLazy(source.URL, source.Filter, want, step)
				} else {
					if old == nil {
						return
					}
					b = *old
					b.Filter = source.Filter
					// A board that is not fetched a sprint at a time has every
					// sprint already; refreshing one asks GitHub again.
					if b.Loaded == nil && len(keys) == 1 {
						if keys[0] == "" || b.SprintByKey(keys[0]).ID != "" {
							b, err = backend.RefreshSprint(b, keys[0], step)
						}
					} else {
						b, err = backend.RefreshSprints(b, keys, step)
					}
				}
				if err != nil {
					failures[i] = source.URL + ": " + err.Error()
					// A board that could not be read at all keeps what it had;
					// one that read some of its sprints keeps those.
					if b.ID == "" || b.Loaded == nil {
						if old != nil {
							results[i] = old
						}
						return
					}
				}
				results[i] = &b
			}
			if RunAsyncInline {
				load(i, source)
			} else {
				go load(i, source)
			}
		}
		wg.Wait()
		return nil
	}, func() {
		k.Loading = false
		if version != k.SourceVersion {
			k.Load(true)
			return
		}
		boards := make([]backend.SprintBoard, 0, len(sources))
		var errors []string
		for i := range sources {
			if results[i] != nil {
				boards = append(boards, *results[i])
			}
			if failures[i] != "" {
				errors = append(errors, failures[i])
			}
		}
		if !scoped {
			k.Loaded = len(errors) == 0
		}
		p := k.Plan
		p.Boards = boards
		p.Fetched = time.Now().Format(time.RFC3339)
		if k.Save(p) {
			k.SetMessage("")
			if len(errors) > 0 {
				k.SetMessage("Refresh incomplete; saved data retained for unavailable boards. " + strings.Join(errors, "; "))
			}
			// Fresh statuses: drop plans for issues that have left the
			// boards. Today's planned issues are started only when the
			// fetch came from the Sprint Calendar or app start, never from
			// Kanban, where status changes are made by dragging.
			k.PrunePlan()
			if k.AutoStartPending {
				k.AutoStartPending = false
				Hooks.KanbanUIStartPlannedToday(k)
			}
		}
		Hooks.KanbanUIDraw(k)
		// Writes made while the boards loaded can go now.
		Hooks.KanbanKick(k)
	})
}

func (k *KanbanUI) SetMessage(text string) {
	if k.Message != nil {
		k.Message.SetText(text)
		ShowIf(k.Message, strings.TrimSpace(text) != "")
	}
	if k.CalendarMessage != nil {
		k.CalendarMessage.SetText(text)
		ShowIf(k.CalendarMessage, strings.TrimSpace(text) != "")
	}
}

func (k *KanbanUI) Accent(b backend.SprintBoard, it backend.SprintItem) color.NRGBA {
	// The meeting bubble takes the planned-time colour of the day bars: it
	// belongs to no org, and what it plans is time set aside.
	if b.ID == plannerMeetingBoard.ID {
		return PlannerPlanColor
	}
	org := OrgOf(it.URL)
	if org == "" {
		ref, err := backend.ParseProjectRef(b.URL)
		if err == nil {
			org = ref.Login
		}
	}
	cfg := k.ColorConfig()
	return OrgColor(cfg, org)
}

func (k *KanbanUI) Bubble(b backend.SprintBoard, it backend.SprintItem, caption string, compact bool) fyne.CanvasObject {
	return k.BadgedBubble(b, it, caption, nil)
}

// BadgedBubble is Bubble with badge (a CountBadge, say) at the right of the
// title's line. A nil badge leaves the title the whole width.
func (k *KanbanUI) BadgedBubble(b backend.SprintBoard, it backend.SprintItem, caption string, badge fyne.CanvasObject) fyne.CanvasObject {
	label := widget.NewLabelWithStyle(it.Title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	label.Wrapping = fyne.TextWrapWord
	var title fyne.CanvasObject = label
	var icon fyne.CanvasObject
	if b.ID != plannerMeetingBoard.ID {
		// The issue or pull request mark, gold as on Kanban's cards, level
		// with the title's first line.
		mark := container.NewThemeOverride(widget.NewIcon(it.TypeIcon()), widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: widgets.LogoGold})
		icon = container.NewVBox(container.New(layout.NewCustomPaddedLayout(theme.InnerPadding()-2, 0, 0, 0), container.NewGridWrap(fyne.NewSize(16, 16), mark)))
	}
	var side fyne.CanvasObject
	if badge != nil {
		side = container.NewVBox(container.NewPadded(badge))
	}
	if icon != nil || side != nil {
		title = container.NewBorder(nil, nil, icon, side, label)
	}
	if caption == "" {
		body := container.NewVBox(title)
		if it.URL != "" {
			body.Add(GithubHyperlink(IssueLinkLabel(it.URL), it.URL))
		}
		return Hooks.KanbanUIBubbleSurface(k, b, it, body)
	}
	foot := widget.NewLabel(caption)
	foot.Wrapping = fyne.TextWrapWord
	return Hooks.KanbanUIBubbleSurface(k, b, it, Hooks.KanbanUIBubbleContents(k, title, foot, it.URL))
}

func SprintSummary(s backend.SprintIteration) string {
	end := backend.AddDays(s.StartDate, s.Duration-1)
	days := 0
	for date := Today(); s.Contains(date); date = backend.AddDays(date, 1) {
		days++
	}
	label := fmt.Sprintf("%s · %s – %s · %d days", s.Title, s.StartDate, end, s.Duration)
	if s.Contains(Today()) {
		label += fmt.Sprintf(" · %d days left", days)
	}
	return label
}

func pointIn(obj fyne.CanvasObject, p fyne.Position) bool {
	if obj == nil || !obj.Visible() {
		return false
	}
	o := fyne.CurrentApp().Driver().AbsolutePositionForObject(obj)
	s := obj.Size()
	return p.X >= o.X && p.Y >= o.Y && p.X < o.X+s.Width && p.Y < o.Y+s.Height
}

type SprintDragCard struct {
	widget.BaseWidget
	K       *KanbanUI
	Board   backend.SprintBoard
	Item    backend.SprintItem
	Content fyne.CanvasObject
	lifted  bool
	press   *CardPress
	held    bool // the button is down on it
}

// A Kanban card presses as Log Work's tiles do (see CardPress).
func (c *SprintDragCard) CreateRenderer() fyne.WidgetRenderer {
	if c.press == nil {
		c.press = NewCardPress(c, func() fyne.CanvasObject { return c.Content })
	}
	return c.press.Wrap(widget.NewSimpleRenderer(c.Content))
}

func (c *SprintDragCard) MouseDown(e *desktop.MouseEvent) { c.held = true; c.press.Down(e) }
func (c *SprintDragCard) MouseUp(*desktop.MouseEvent)     { c.PressReleased() }
func (c *SprintDragCard) PressReleased()                  { c.held = false; c.press.Up() }

// Cursor is the pointing hand, and the grabbing hand while it is held.
func (c *SprintDragCard) Cursor() desktop.Cursor { return CardCursor(c.held || c.lifted) }

func (c *SprintDragCard) Tapped(*fyne.PointEvent) {
	c.press.Play()
	Hooks.KanbanUIEditor(c.K, c.Board, c.Item)
}

func (c *SprintDragCard) Dragged(e *fyne.DragEvent) {
	k := c.K
	// Saves in flight do not block a drag: the drop joins the queue. Only a
	// board refresh does, because it replaces every card.
	if k.Loading && !c.lifted {
		return
	}
	if !c.lifted {
		c.press.Cancel() // the ghost carries it now
		c.lifted = true
		k.Dragging = true
		ghost := DragGhost(c.Item.Title, backend.SprintEstimate(c.Item, k.Plan.Tasks[c.Item.Key(c.Board.ID)]), k.Accent(c.Board, c.Item))
		HoldBubble(c.Content)
		k.DropLine = newDropLine()
		k.GhostLayer.Objects = []fyne.CanvasObject{ghost, k.DropLine}
	}
	if len(k.GhostLayer.Objects) > 0 {
		k.GhostLayer.Objects[0].Move(e.AbsolutePosition.Subtract(fyne.CurrentApp().Driver().AbsolutePositionForObject(k.GhostLayer)).Add(fyne.NewPos(12, 12)))
		k.GhostLayer.Refresh()
	}
	k.Hover = nil
	for _, t := range k.Targets {
		valid := t.Board == "" || t.Board == c.Board.ID
		if t.Kind == "status" && t.Value != "" {
			valid = false
			for _, o := range c.Board.Field("Status").Options {
				if o.Name == t.Value {
					valid = true
				}
			}
		}
		if t.Kind == "sprint" && t.Value != "" {
			valid = valid && c.Board.SprintByKey(t.Value).ID != ""
		}
		hover := valid && pointIn(t.Object, e.AbsolutePosition) && pointIn(t.Clip, e.AbsolutePosition)
		t.Frame.StrokeWidth = t.StrokeWidth
		t.Frame.StrokeColor = t.StrokeColor
		if hover {
			k.Hover = t
			t.Frame.StrokeWidth = 3
			t.Frame.StrokeColor = widgets.LogoGold
		}
		t.Frame.Refresh()
	}
	Hooks.KanbanUIShowDropSlot(k, c, k.Hover, e.AbsolutePosition)
}

func (c *SprintDragCard) DragEnd() {
	if !c.lifted {
		return
	}
	c.lifted, c.held = false, false
	ReleaseBubble()
	k := c.K
	k.Dragging = false
	// A save that finished mid-drag held its redraw back; do it now unless
	// the drop below redraws anyway.
	defer func() {
		if k.RedrawPending {
			Hooks.KanbanUIDraw(k)
		}
	}()
	k.GhostLayer.Objects = nil
	k.GhostLayer.Refresh()
	t := k.Hover
	k.Hover = nil
	slot := k.HoverSlot
	k.HoverSlot = KanbanSlot{}
	k.DropLine = nil
	for _, target := range k.Targets {
		target.Frame.StrokeWidth = target.StrokeWidth
		target.Frame.StrokeColor = target.StrokeColor
		target.Frame.Refresh()
	}
	if t != nil {
		value := t.Value
		if t.Kind == "sprint" && value != "" {
			value = c.Board.SprintByKey(value).ID
		}
		if t.Kind == "status" {
			Hooks.KanbanUIPlace(k, c.Board, c.Item, value, slot)
			return
		}
		Hooks.KanbanUIMove(k, c.Board, c.Item, t.Kind, value)
	}
}

func (k *KanbanUI) ColorConfig() backend.Config {
	cfg := k.Ui.Cfg
	cfg.ExtraProjectURLs = append([]string{}, cfg.ExtraProjectURLs...)
	for _, b := range k.Plan.Boards {
		cfg.ExtraProjectURLs = append(cfg.ExtraProjectURLs, b.URL)
	}
	return cfg
}

func (k *KanbanUI) VisibleItemType(it backend.SprintItem) bool {
	if it.Kind == "DraftIssue" {
		return false
	}
	if k.Plan.KanbanTypes == nil {
		return true
	}
	for _, selected := range *k.Plan.KanbanTypes {
		if selected == it.ItemType() {
			return true
		}
	}
	return false
}

// KanbanSlot is where a dragged card would land in a status column.
type KanbanSlot struct {
	Ok           bool    // the column holds other cards of the same project
	AfterID      string  // place after this item; "" is the top
	CurrentAfter string  // the card's own predecessor, when it is in this column
	InColumn     bool    // the dragged card is drawn in this column
	LineY        float32 // where to draw the drop line
}

// Unchanged: dropped back into its own gap in its own column.
func (s KanbanSlot) Unchanged() bool { return s.InColumn && s.AfterID == s.CurrentAfter }

// SlotCard is a drawn card's place in a column, in absolute coordinates.
type SlotCard struct {
	BoardID, ItemID string
	Top, Bottom     float32
}

// DropSlotFor finds the gap nearest y among the column's cards of boardID.
func DropSlotFor(cards []SlotCard, boardID, dragID string, y, gap float32) KanbanSlot {
	var s KanbanSlot
	prev := ""
	var same []SlotCard
	for _, c := range cards {
		if c.BoardID != boardID {
			continue
		}
		if c.ItemID == dragID {
			s.InColumn, s.CurrentAfter = true, prev
			continue
		}
		prev = c.ItemID
		same = append(same, c)
	}
	if len(same) == 0 {
		return s
	}
	s.Ok = true
	for _, c := range same {
		if y < (c.Top+c.Bottom)/2 {
			s.LineY = c.Top - gap/2
			return s
		}
		s.AfterID = c.ItemID
	}
	s.LineY = same[len(same)-1].Bottom + gap/2
	return s
}

func newDropLine() *canvas.Rectangle {
	line := canvas.NewRectangle(widgets.LogoGold)
	line.CornerRadius = 1.5
	line.Hide()
	return line
}

// KanbanPending is a status or sprint change on its way to GitHub. While it
// is in flight the card is drawn where it is headed (status) or where it is
// (sprint), dimmed, with what is being saved written across it.
type KanbanPending struct {
	Kind, Value string
	Label       string // "In Progress", "Sprint 5", "No status"
	// Status is the column the card is headed for once every queued write
	// for it lands; HasStatus says whether any of them changes the status.
	Status    string
	HasStatus bool
	Queued    bool // waiting behind another card's save, not yet sent
}

// KanbanJob is one write to GitHub: a status, a sprint, or a drop into a
// column at a position ("place").
type KanbanJob struct {
	Board     backend.SprintBoard
	Item      backend.SprintItem
	Kind      string // "status", "sprint" or "place"
	Value     string // the status or sprint; for place, the status
	AfterID   string // place: the card it goes after ("" for the top)
	PrevAfter string // place: the card it was after, to put it back on failure
	Start     []func()
	Done      []func(error)
}

func (j *KanbanJob) Key() string { return j.Item.Key(j.Board.ID) }

// PendingWrites counts the writes not yet on GitHub, the one in flight
// included.
func (k *KanbanUI) PendingWrites() int {
	n := len(k.Queue)
	if k.Running != nil {
		n++
	}
	return n
}

// SyncActivity runs the app's loading strip on Kanban and Sprint Calendar
// while a fetch or a write is running (only on the tab in view, as the other
// tabs do), and disables Refresh GitHub meanwhile.
func (k *KanbanUI) SyncActivity() {
	if !k.Loading {
		if refresh, ok := k.SprintRefresh.(interface{ FinishRefresh() }); ok {
			refresh.FinishRefresh()
		}
	}
	on := k.Busy || k.Loading
	stage := "Loading project boards"
	if k.Busy {
		stage = "Saving to GitHub"
	}
	selected := ""
	if k.Ui.Tabs != nil && k.Ui.Tabs.Selected() != nil {
		selected = k.Ui.Tabs.Selected().Text
	}
	for _, page := range []struct {
		name      string
		indicator *loadingIndicator
		page      *fyne.Container
	}{{KanbanTabName, k.Activity, k.Root}, {PlannerTabName, k.CalendarActivity, k.CalendarPage}} {
		if k.Ui.Tabs != nil && selected != page.name {
			if page.indicator.Leave() {
				Relayout(page.page)
			}
			continue
		}
		page.indicator.Follow(func(bool) { reflowPage(page.page) })
		// Loading counts its requests, as the other tabs' loads do; a save to
		// GitHub has no count to give.
		progress := backend.FetchProgress{Stage: stage}
		if k.Loading && !k.Busy {
			progress.Done, progress.Total = k.LoadProgress.Done, k.LoadProgress.Total
		}
		if page.indicator.ShowProgress(on, progress) {
			Relayout(page.page)
		}
	}
	for _, b := range k.RefreshButtons {
		if on {
			b.Disable()
		} else {
			b.Enable()
		}
	}
}

type CombinedSprint struct {
	Key    string
	Sprint backend.SprintIteration
	Count  int
	// Matches is how many answer Kanban's search, -1 while GitHub is still
	// counting a sprint not fetched yet. It is Count with no search.
	Matches int
}

func (k *KanbanUI) VisibleBoard(b backend.SprintBoard) bool { return !k.ProjectOff[b.ID] }

func (k *KanbanUI) CombinedSprints(kanban ...bool) []CombinedSprint {
	groups := map[string]*CombinedSprint{}
	for _, b := range k.Plan.Boards {
		if !k.VisibleBoard(b) {
			continue
		}
		counted := func(it backend.SprintItem) bool { return len(kanban) == 0 || !kanban[0] || k.VisibleItemType(it) }
		for _, s := range b.Iterations() {
			// A sprint not fetched yet gives GitHub's count.
			count := b.SprintCount(s.ID, counted)
			if count == 0 {
				continue
			}
			key := backend.SprintKey(s)
			if groups[key] == nil {
				groups[key] = &CombinedSprint{Key: key, Sprint: s}
			}
			groups[key].Count += count
			switch matches := k.SprintMatches(b, s.ID, counted); {
			case groups[key].Matches < 0:
			case matches < 0:
				groups[key].Matches = -1
			default:
				groups[key].Matches += matches
			}
		}
	}
	var result []CombinedSprint
	for _, g := range groups {
		result = append(result, *g)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Sprint.StartDate < result[j].Sprint.StartDate })
	return result
}

// projectTappable is a project's legend entry: its counts for the menu's
// selection, and a tap that hides or shows the project.
func (k *KanbanUI) projectTappable(b backend.SprintBoard, calendar bool) *Tappable {
	count, minutes := 0, 0
	hasPR := false
	for _, it := range b.Items {
		include := Hooks.KanbanUIMatchesIssueFilter(k, b, it)
		if calendar {
			selected := b.Current(Today())
			if k.CalendarSprint != "" && k.CalendarSprint != "current" {
				selected = b.SprintByKey(k.CalendarSprint)
			}
			include = selected.ID != "" && it.SprintID == selected.ID
		}
		if include {
			count++
			hasPR = hasPR || it.ItemType() == backend.KanbanPullRequests
			minutes += backend.SprintEstimate(it, backend.SprintTask{})
		}
	}
	quantity := "issues"
	if count == 1 {
		quantity = "issue"
	}
	if hasPR {
		quantity = "items"
		if count == 1 {
			quantity = "item"
		}
	}
	label := fmt.Sprintf("%s (%d %s | %s estimated)", b.Title, count, quantity, backend.HoursMins(minutes))
	return LegendChip(k.Accent(b, backend.SprintItem{}), label, !k.VisibleBoard(b), func() {
		if k.ProjectOff == nil {
			k.ProjectOff = map[string]bool{}
		}
		k.ProjectOff[b.ID] = !k.ProjectOff[b.ID]
		Hooks.KanbanUIDraw(k)
	})
}

func SprintDateLabel(s backend.SprintIteration) string {
	start, e := time.Parse("2006-01-02", s.StartDate)
	if e != nil {
		return s.StartDate
	}
	end := start.AddDate(0, 0, s.Duration-1)
	if start.Year() == end.Year() && start.Year() == time.Now().Year() {
		return start.Format("Jan 02") + " – " + end.Format("Jan 02")
	}
	return start.Format("Jan 02, 2006") + " – " + end.Format("Jan 02, 2006")
}

func (k *KanbanUI) CalendarItems() []backend.SprintCandidate {
	var out []backend.SprintCandidate
	for _, b := range k.Plan.Boards {
		out = append(out, k.calendarBoardItems(b)...)
	}
	return out
}

// OpenCalendarItems is the Sprint Issues list: the selected sprint's unfinished
// issues, merged by position. A position counts only the issues left, so a
// project's finished issues do not push its open ones down the list.
func (k *KanbanUI) OpenCalendarItems() []backend.SprintCandidate {
	return backend.ApplyTrayOrder(k.calendarItemsFinished(false), k.Plan.TrayOrder)
}

// DoneCalendarItems is the selected sprint's finished issues (Done, closed or
// merged, or marked done here), which the tray keeps folded at its foot.
func (k *KanbanUI) DoneCalendarItems() []backend.SprintCandidate {
	return k.calendarItemsFinished(true)
}

func (k *KanbanUI) calendarItemsFinished(finished bool) []backend.SprintCandidate {
	seen := map[string]bool{}
	var projects [][]backend.SprintCandidate
	for _, b := range k.OrderedBoards() {
		var picked []backend.SprintCandidate
		for _, c := range k.calendarBoardItems(b) {
			if !seen[c.Key] && backend.PlannerIssueFinished(c.Item, k.Plan.Tasks[c.Key]) == finished {
				seen[c.Key] = true
				picked = append(picked, c)
			}
		}
		projects = append(projects, picked)
	}
	return MergeByPosition(projects)
}

func (k *KanbanUI) calendarBoardItems(b backend.SprintBoard) []backend.SprintCandidate {
	if !k.VisibleBoard(b) {
		return nil
	}
	s := b.Current(Today())
	if k.CalendarSprint != "" && k.CalendarSprint != "current" {
		s = b.SprintByKey(k.CalendarSprint)
	}
	if s.ID == "" {
		return nil
	}
	var out []backend.SprintCandidate
	for _, it := range b.Items {
		// Support rota issues are not planned work.
		if it.SprintID == s.ID && !backend.IsSupportIssue(it.Title) {
			out = append(out, backend.SprintCandidate{Key: it.Key(b.ID), Item: it, Sprint: s})
		}
	}
	return out
}

// PrunePlan saves a pruned plan if pruning removed anything.
func (k *KanbanUI) PrunePlan() {
	if k.StorageErr != nil {
		return
	}
	if p, changed := backend.PruneSprintPlan(k.Plan, Today()); changed {
		k.Save(p)
	}
}

func (k *KanbanUI) BoardItem(c backend.SprintCandidate) (backend.SprintBoard, backend.SprintItem, bool) {
	if c.Key == PlannerMeetingKey {
		return plannerMeetingBoard, PlannerMeetingCandidate().Item, true
	}
	for _, b := range k.Plan.Boards {
		for _, it := range b.Items {
			if it.Key(b.ID) == c.Key {
				return b, it, true
			}
		}
	}
	return backend.SprintBoard{}, backend.SprintItem{}, false
}
