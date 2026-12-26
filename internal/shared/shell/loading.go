package shell

import (
	"fmt"
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
)

// The loading strip lives at the top of a tab as two thin rows: a slim gold
// bar on top, and a caption plus percentage on the row below. On a page it folds
// in and out over BarTime (Follow), so what is under it slides rather than
// jumps; elsewhere it is there or not.
type loadingIndicator struct {
	Bar         *LoadBar
	Caption     *widget.Label
	percentText *widget.Label
	View        *Fold
	active      bool
	// follow lays the page out around the strip on each frame of its fold.
	follow func(final bool)
	// away says its page is not the one open, or was not until now: it is up
	// at once for work that already ran, rather than folding in.
	away bool

	// counting says the work tells how far it is, so the percentage shows.
	counting     bool
	lastProgress backend.FetchProgress
	hasProgress  bool
}

// loadStripHeight is how thick the strip's bar is.
const loadStripHeight = 8

func NewLoadingIndicator() *loadingIndicator {
	caption := widget.NewLabel("")
	caption.TextStyle = fyne.TextStyle{Italic: true}
	percentText := widget.NewLabel("")
	percentText.Alignment = fyne.TextAlignTrailing
	// The percentage counts up beside the caption, so its room is fixed: the
	// caption would shift with every digit.
	room := canvas.NewRectangle(color.Transparent)
	room.SetMinSize(fyne.NewSize(widget.NewLabel("100%").MinSize().Width, 0))
	// Caption on the left, percent hugged to the right on the same row below
	// the bar, so the row reads as two edges.
	captionRow := container.NewBorder(nil, nil, nil, container.NewStack(room, percentText), caption)

	p := &loadingIndicator{Bar: NewLoadBar(loadStripHeight), Caption: caption, percentText: percentText, away: true}
	p.Bar.Moved = func(share float32) {
		if text := fmt.Sprintf("%d%%", int(share*100+0.5)); p.counting && text != percentText.Text {
			percentText.SetText(text)
		}
	}
	p.View = NewFold(container.NewVBox(p.Bar, captionRow), false)
	p.View.Duration = BarTime
	return p
}

// Follow has the strip fold in and out, with follow laying the page out around
// it on each frame.
func (p *loadingIndicator) Follow(follow func(final bool)) {
	if p != nil {
		p.follow = follow
	}
}

// Active says work is running, whether or not the strip is all the way in.
func (p *loadingIndicator) Active() bool { return p != nil && p.active }

// SetActive shows the strip or takes it away at once, and says whether that
// changed anything.
func (p *loadingIndicator) SetActive(active bool) bool { return p.show(active, false) }

// Leave takes the strip away with its page, which another took the place of.
func (p *loadingIndicator) Leave() bool {
	if p == nil {
		return false
	}
	p.away = true
	return p.show(false, false)
}

func (p *loadingIndicator) show(active, fold bool) bool {
	if p == nil || p.active == active && (fold || p.View.Visible() == active) {
		return false
	}
	started := active && !p.active
	p.active, p.hasProgress = active, false
	if started {
		p.counting = false
		p.percentText.SetText("")
		if !p.View.Visible() {
			p.Bar.Set(0)
		}
		p.Bar.Start()
	}
	if !fold {
		if active {
			p.View.Show()
		} else {
			p.Bar.Stop()
			p.View.Hide()
		}
		p.View.Set(active)
		return true
	}
	p.View.Slide(active, func(final bool) {
		if final && !p.active {
			p.Bar.Stop()
		}
		p.follow(final)
	})
	return false
}

// ShowProgress shows how far work is, or, once it is no longer active, takes
// the strip away. It says whether the page has to be laid out again around it:
// not when the strip folds, which does that itself.
func (p *loadingIndicator) ShowProgress(active bool, state backend.FetchProgress) bool {
	if p == nil {
		return false
	}
	started, resumed := active && !p.active, p.away
	changed := p.show(active, p.follow != nil && !p.away)
	p.away = false
	if !active || p.hasProgress && p.lastProgress == state {
		return changed
	}
	p.lastProgress, p.hasProgress = state, true
	p.counting = state.Total > 0
	if !p.counting {
		p.Bar.Start()
		p.Caption.SetText(state.Stage + "…")
		p.percentText.SetText("")
		return changed
	}
	share := float32(state.Done) / float32(state.Total)
	if started && resumed {
		p.Bar.Set(share) // back at a page whose work ran on
	} else {
		p.Bar.To(share)
	}
	p.Caption.SetText(state.Stage)
	return changed
}

// ProgressComposer stitches several sequential fetches into one 0-to-100 bar.
// Each fetch is given a weight (a share of the 100 total slots) via phase();
// the returned callback rescales that fetch's own done/total into the phase's
// slice, and advance() marks the phase complete once the caller knows nothing
// else will emit for it. Weights that undersell or oversell a phase either
// stall or under-fill the bar between phases — pick weights that reflect the
// rough share of wall-clock time each phase costs.
type ProgressComposer struct {
	out       func(backend.FetchProgress)
	completed float64
}

func NewProgressComposer(out func(backend.FetchProgress)) *ProgressComposer {
	return &ProgressComposer{out: out}
}

func (c *ProgressComposer) Phase(weight float64) func(backend.FetchProgress) {
	return func(p backend.FetchProgress) {
		frac := 0.0
		if p.Total > 0 {
			frac = float64(p.Done) / float64(p.Total)
		}
		if frac > 1 {
			frac = 1
		}
		done := c.completed + frac*weight
		c.out(backend.FetchProgress{
			Done:  int(done + 0.5),
			Total: 100,
			Stage: p.Stage,
		})
	}
}

func (c *ProgressComposer) Advance(weight float64) {
	c.completed += weight
	c.out(backend.FetchProgress{Done: int(c.completed + 0.5), Total: 100})
}

type fetchJob struct {
	key      string
	progress backend.FetchProgress
}

// BeginCommitFetch starts at a known zero even while GitHub is still
// identifying the author. The bar never needs a looping initial animation.
func (ui *UI) BeginCommitFetch(key string) (func(backend.FetchProgress), func()) {
	return ui.beginFetch(key, backend.FetchProgress{Stage: "Discovering repositories and branches", Total: 100})
}

func (ui *UI) BeginFetch(key, stage string) (func(backend.FetchProgress), func()) {
	return ui.beginFetch(key, backend.FetchProgress{Stage: stage})
}

// Background callbacks only enqueue UI updates. Removed jobs ignore late
// updates, and overlapping title lookups retain their own progress entries.
func (ui *UI) beginFetch(key string, initial backend.FetchProgress) (func(backend.FetchProgress), func()) {
	if ui.fetchJobs == nil {
		ui.fetchJobs = map[*fetchJob]bool{}
	}
	job := &fetchJob{key: key, progress: initial}
	ui.fetchJobs[job] = true
	ui.SyncLoading()
	return func(p backend.FetchProgress) {
			fyne.Do(func() {
				if !ui.fetchJobs[job] {
					return
				}
				// Advance completes a phase without supplying a new caption.
				if p.Stage == "" {
					p.Stage = job.progress.Stage
				}
				job.progress = p
				ui.SyncLoading()
			})
		}, func() {
			delete(ui.fetchJobs, job)
			ui.SyncLoading()
		}
}

func (ui *UI) progressFor(keys []string, fallback bool) (bool, backend.FetchProgress) {
	state := backend.FetchProgress{Stage: "Loading from GitHub"}
	count := 0
	for job := range ui.fetchJobs {
		match := false
		for _, key := range keys {
			if job.key == key {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		count++
		state.Done += job.progress.Done
		state.Total += job.progress.Total
		state.Stage = job.progress.Stage
	}
	if count > 1 {
		state.Stage = "GitHub tasks"
	}
	return count > 0 || fallback, state
}

func (ui *UI) SyncLoading() {
	selected := ""
	if ui.Tabs != nil && ui.Tabs.Selected() != nil {
		selected = ui.Tabs.Selected().Text
	}
	week := backend.OrDefault(ui.WeekStart, backend.WeekStartOf(Today()))
	// Log Work's top bar only tracks the pending commit sweep — the calendar
	// below it has its own weekStripProgress that lights up while boards load,
	// and reporting the same fetch on both bars had users chasing the top one
	// when the answer was under their eyes on the strip. Log List has no
	// strip of its own, so its top bar still covers the board load.
	logWorkKeys := []string{"pending"}
	logWorkLoading := ui.PendingLoading
	logListKeys := []string{"pending"}
	logListLoading := ui.PendingLoading
	var calendarKeys []string
	calendarLoading := false
	for _, month := range ui.LogTabMonths() {
		key := StatusCacheKey(month)
		logListKeys = append(logListKeys, key)
		logListLoading = logListLoading || ui.ProjLoading[key]
		calendarKeys = append(calendarKeys, key)
		calendarLoading = calendarLoading || ui.ProjLoading[key]
	}
	pages := []struct {
		name      string
		indicator *loadingIndicator
		body      *fyne.Container
		keys      []string
		fallback  bool
	}{
		{LogWorkTabName, ui.LogProgress, ui.LogBody, logWorkKeys, logWorkLoading},
		// Second entry for the same tab: the strip's own indicator, driven by
		// the calendar keys only. Both bars can light up together — one at the
		// top for the pending sweep, one over the strip for the boards — but
		// each shows only what its own fetch is doing.
		{LogWorkTabName, ui.WeekStripProgress, ui.WeekBox, calendarKeys, calendarLoading},
		{LogListTabName, ui.ListProgress, ui.ListBody, logListKeys, logListLoading},
		{CommitListTabName, ui.CommitProgress, ui.CommitBody, []string{"commits:" + week}, ui.WeekCommitLoad[week]},
		{MeetingTabName, ui.MeetingProgress, ui.MeetingBody, []string{"meeting:" + backend.OrDefault(ui.MeetingStart, MeetingWeekStartOf(Today()))}, ui.MeetingCommitLoad[backend.OrDefault(ui.MeetingStart, MeetingWeekStartOf(Today()))]},
		{StatusTabName, ui.StatusProgress, ui.CalBody, []string{StatusCacheKey(ui.CalMonth)}, ui.ProjLoading[StatusCacheKey(ui.CalMonth)]},
		{ReportTabName, ui.ReportProgress, ui.RepBody, []string{ReportCacheKey(ui.RepMonth), "rate"}, ui.ProjLoading[ReportCacheKey(ui.RepMonth)] || ui.RateLoading},
		{SettingsTabName, ui.SettingsProgress, nil, []string{"profile", "settings-rate", "history-backup"}, ui.ProfileLoading},
	}
	for _, page := range pages {
		if selected != page.name {
			if page.indicator.Leave() {
				Relayout(page.body)
			}
			continue
		}
		page.indicator.Follow(func(bool) {
			if page.name == LogWorkTabName && page.body != ui.LogBody {
				reflowPage(ui.LogBody) // the week stands in it
			}
			reflowPage(page.body)
		})
		active, state := ui.progressFor(page.keys, page.fallback)
		if page.indicator.ShowProgress(active, state) {
			Relayout(page.body)
		}
	}
	if ui.Kanban != nil {
		ui.Kanban.SyncActivity()
	}
}
