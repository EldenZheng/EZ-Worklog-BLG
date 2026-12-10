package shell

import (
	"fmt"
	"image/color"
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
	"worklog/internal/shared/widgets"
)

const (
	WeekendSlateTab = "Create Weekend Support Slate"
	WeekdaySlateTab = "Create Weekday Support Slate"
)

// SupportSlate saves a week of support drafts under the selected team epic.
type SupportSlate struct {
	View   fyne.CanvasObject
	Save   *widget.Button
	Reflow func()

	ui         *UI
	weekday    bool
	draftLink  *string
	link       *widget.Entry
	epic       *widget.Label
	week       string
	holidays   map[string]bool
	rangeLabel *widget.Label
	days       *fyne.Container
	preview    *widget.Label
	result     *fyne.Container
	version    int // bumped on each edit of the link, so a stale read is dropped

	// The days arrive one after another, as the other calendars' do; motion
	// is this form's own, so the popup and the tab do not share one.
	motion      UI
	arriveAfter time.Duration
}

// SupportAccent is the weekend support blue: the support bonus figures on the
// Report, and the slate's tab while it is not picked.
func SupportAccent() color.NRGBA {
	r, g, b, _ := theme.Color(theme.ColorNameBackground).RGBA()
	if r+g+b < 3*0x8000 {
		return color.NRGBA{R: 0x64, G: 0xb5, B: 0xf6, A: 0xff}
	}
	return color.NRGBA{R: 0x15, G: 0x65, B: 0xc0, A: 0xff}
}

// NewWeekendSlate builds the form on the current week.
func (ui *UI) NewWeekendSlate() *SupportSlate { return ui.newSupportSlate(false) }

func (ui *UI) NewWeekdaySlate() *SupportSlate { return ui.newSupportSlate(true) }

func (ui *UI) newSupportSlate(weekday bool) *SupportSlate {
	s := &SupportSlate{ui: ui, weekday: weekday, week: backend.WeekStartOf(Today()), holidays: map[string]bool{}}
	label, remembered := "Weekend support epic", ui.Cfg.WeekendSlateEpic
	s.draftLink = &ui.SlateEpic
	if weekday {
		label, remembered = "Weekday support epic", ui.Cfg.WeekdaySlateEpic
		s.draftLink = &ui.WeekdaySlateEpic
	}
	s.link = widget.NewEntry()
	s.link.SetPlaceHolder("https://github.com/owner/repo/issues/123")
	s.link.SetText(backend.OrDefault(*s.draftLink, remembered))
	// The epic is read once typing settles, as Code Review reads its link.
	s.link.OnChanged = func(t string) {
		*s.draftLink = strings.TrimSpace(t)
		s.version++
		s.epic.SetText("")
		s.result.RemoveAll()
		s.sync()
		if _, err := s.ref(); err != nil {
			return
		}
		version := s.version
		AfterTyping(func() {
			if version == s.version {
				s.check(version)
			}
		})
	}
	s.epic = widget.NewLabel("")
	s.epic.Wrapping = fyne.TextWrapWord

	prev := widget.NewButtonWithIcon("", theme.NavigateBackIcon(), func() { s.setWeek(ShiftWeek(s.week, -1)) })
	next := widget.NewButtonWithIcon("", theme.NavigateNextIcon(), func() { s.setWeek(ShiftWeek(s.week, 1)) })
	s.rangeLabel = widget.NewLabelWithStyle("", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	// Gold, arrows and all, like the epic's caption above it.
	weekRow := container.NewThemeOverride(
		container.NewBorder(nil, nil, QuietButton(prev), QuietButton(next), s.rangeLabel),
		goldTextTheme{Theme: theme.Current()})

	s.days = container.NewGridWithColumns(s.dayCount())
	s.preview = widget.NewLabel("")
	s.preview.Wrapping = fyne.TextWrapWord
	s.result = container.NewVBox()

	s.Save = widget.NewButton("Save drafts", s.saveDrafts)

	holidayHint := "Tap a weekday that is a public holiday to cover it the whole day."
	if weekday {
		holidayHint = "Tap a public holiday to skip that day's draft. Tap it again to include it."
	}
	hint := widget.NewLabel(holidayHint)
	hint.Wrapping = fyne.TextWrapWord
	s.View = container.NewVBox(
		SectionTitle(label),
		s.link,
		s.epic,
		weekRow,
		s.days,
		hint,
		s.preview,
		s.result,
	)
	s.setWeek(s.week)
	if _, err := s.ref(); err == nil {
		s.check(s.version) // the link remembered from last time
	}
	return s
}

// ShowWeekendSlatePopup opens the slate form as a popup.
func (ui *UI) ShowWeekendSlatePopup() {
	s := ui.NewWeekendSlate()
	var d dialog.Dialog
	closeBtn := widget.NewButton("Close", func() { CloseDialog(d, ui.Win) })
	content := container.NewBorder(nil, DialogButtons(closeBtn, s.Save), nil, nil, FitPopup(s.View))
	d = dialog.NewCustomWithoutButtons(ui.PopupTitle("Weekend support slate"), content, ui.Win)
	d.Resize(ui.PopupSizeFor(s.View))
	ShowDialog(d, ui.Win)
	s.Arrive(popupOpenTime) // the days come in once the popup has expanded
}

// Arrive brings the days in again after delay, for a tab that has just been
// opened onto the form.
func (s *SupportSlate) Arrive(delay time.Duration) {
	s.motion.ReplayArrival("slate")
	s.arriveAfter = delay
	s.drawDays()
}

// InlineView is the form as a page: the button under it, at the right.
func (s *SupportSlate) InlineView() fyne.CanvasObject {
	return container.NewVBox(s.View, container.NewHBox(layout.NewSpacer(), s.Save))
}

func (s *SupportSlate) ref() (string, error) { return backend.IssueRefFromAny(s.link.Text) }

// check reads the epic's title and picks the week it names.
func (s *SupportSlate) check(version int) {
	ref, err := s.ref()
	if err != nil {
		return
	}
	s.epic.SetText("Reading " + ref + "…")
	selected := s.week
	var node backend.IssueNode
	var readErr error
	s.ui.Async(func() error {
		_, _, _, node, readErr = backend.GetIssueContext(ref)
		return nil
	}, func() {
		if version != s.version {
			return // the link changed while this was being read
		}
		if readErr != nil {
			s.epic.SetText(readErr.Error())
			s.sync()
			return
		}
		s.epic.SetText(node.Title)
		if s.week == selected {
			if week := backend.WeekendSupportWeekFromTitle(node.Title, time.Now().In(backend.MalaysiaTime)); week != "" {
				s.setWeek(week)
			}
		}
		s.sync()
	})
}

func (s *SupportSlate) setWeek(week string) {
	if week != s.week {
		s.holidays = map[string]bool{}
		s.result.RemoveAll()
	}
	s.week = week
	s.rangeLabel.SetText(weekRangeLabel(week, s.dayCount()))
	s.drawDays()
	s.sync()
}

func (s *SupportSlate) dayCount() int {
	if s.weekday {
		return backend.WeekdaySupportDays
	}
	return backend.SupportSetSize
}

func (s *SupportSlate) draftDayCount() int {
	if s.weekday {
		return s.dayCount() - len(s.holidays)
	}
	return s.dayCount()
}

// drawDays lays out the week, Monday first.
func (s *SupportSlate) drawDays() {
	var tiles []fyne.CanvasObject
	days := WeekDates(s.week)
	for _, ds := range days[:min(len(days), s.dayCount())] {
		tiles = append(tiles, s.dayTile(ds))
	}
	arrive := s.motion.Arrival("slate", s.week).After(s.arriveAfter)
	s.arriveAfter = 0
	s.days.Objects = arrive.Reveal(tiles, GridDelays(len(tiles), s.dayCount(), 0), nil)
	s.days.Refresh()
}

// dayTile shows the date and shift. Tapping a workday marks it as a holiday,
// refreshing the shift or skipping the draft according to the slate.
func (s *SupportSlate) dayTile(ds string) fyne.CanvasObject {
	t, _ := time.Parse("2006-01-02", ds)
	weekend := backend.IsWeekend(ds)
	fg := theme.Color(theme.ColorNameForeground)
	bg := theme.Color(theme.ColorNameBackground)
	caption := func(txt string, bold bool) *canvas.Text {
		c := canvas.NewText(txt, fg)
		c.TextSize = theme.CaptionTextSize()
		c.TextStyle = fyne.TextStyle{Bold: bold}
		c.Alignment = fyne.TextAlignCenter
		return c
	}
	if weekend {
		wash := canvas.NewRectangle(BlendColor(bg, widgets.LogoGold, 0.35))
		wash.CornerRadius = CellCornerRadius
		wash.StrokeWidth = 1
		wash.StrokeColor = theme.Color(theme.ColorNameInputBorder)
		return container.NewStack(wash, container.NewPadded(container.NewVBox(
			caption(t.Format("Mon"), true), caption(t.Format("02 Jan"), false),
			caption("Weekend", true), caption("8am - 11pm", false))))
	}

	// A weekday holds both readings, workday and holiday, one over the other,
	// and fades from one to the other.
	restKind, restShift := caption("Workday", false), caption("8-9am, 5-11pm", false)
	fullKind, fullShift := caption("Holiday", true), caption("8am - 11pm", false)
	restEdge := theme.Color(theme.ColorNameInputBorder)
	shiftInk := fg
	if s.weekday {
		restShift = caption(fmt.Sprintf("%d min", s.ui.Cfg.WeekdaySupportMinutes(ds)), true)
		fullShift = caption("No draft", false)
		shiftInk = WeekdaySupportColor()
		restEdge = shiftInk
	}
	weekdayFill := SupportFill(0.22)
	holidayFill := BlendColor(bg, widgets.LogoGold, 0.35)
	wash := canvas.NewRectangle(bg)
	wash.CornerRadius = CellCornerRadius
	paint := func(level float32) {
		wash.FillColor = BlendColor(bg, widgets.LogoGold, 0.35*level)
		if s.weekday {
			wash.FillColor = BlendColor(weekdayFill, holidayFill, level)
		}
		wash.StrokeColor = MixColor(restEdge, widgets.LogoGold, level)
		wash.StrokeWidth = 1 + level
		wash.Refresh()
		restKind.Color = MixColor(fg, color.Transparent, level)
		restKind.Refresh()
		restShift.Color = MixColor(shiftInk, color.Transparent, level)
		restShift.Refresh()
		for _, c := range []*canvas.Text{fullKind, fullShift} {
			c.Color = MixColor(color.Transparent, fg, level)
			c.Refresh()
		}
	}
	glow, hover := &Glow{}, &Glow{}
	if s.holidays[ds] {
		glow.level = 1
	}
	// Under the pointer the tile lifts a little and its edge warms to gold,
	// fading in and out like the tabs above.
	draw := func(float32) {
		paint(glow.level)
		wash.FillColor = MixColor(wash.FillColor, fg, 0.08*hover.level)
		wash.StrokeColor = MixColor(wash.StrokeColor, widgets.LogoGold, 0.7*hover.level)
		wash.Refresh()
	}
	draw(0)
	ease := func(g *Glow, target float32) {
		if !animationsOn() {
			g.level = target
			draw(target)
			return
		}
		g.To(target, draw)
	}
	body := container.NewVBox(caption(t.Format("Mon"), true), caption(t.Format("02 Jan"), false),
		container.NewStack(restKind, fullKind), container.NewStack(restShift, fullShift))
	tile := NewTappable(container.NewStack(wash, container.NewPadded(body)), func() {
		target := float32(0)
		if s.holidays[ds] {
			delete(s.holidays, ds)
		} else {
			s.holidays[ds] = true
			target = 1
		}
		ease(glow, target)
		if s.weekday {
			s.result.RemoveAll()
			s.sync()
		}
	})
	tile.OnHover = func(on bool) {
		target := float32(0)
		if on {
			target = 1
		}
		ease(hover, target)
	}
	return tile
}

// sync previews the local action and requires a team epic for the drafts.
func (s *SupportSlate) sync() {
	if s.weekday {
		s.preview.SetText(fmt.Sprintf("%d of %d weekdays selected.", s.draftDayCount(), s.dayCount()))
	} else {
		s.preview.SetText("Saves one draft per day in Saved locally.")
	}
	if _, err := s.ref(); err != nil || s.draftDayCount() == 0 {
		s.Save.Disable()
	} else {
		s.Save.Enable()
	}
	if s.Reflow != nil {
		s.Reflow()
	}
}

func (s *SupportSlate) saveDrafts() {
	link := strings.TrimSpace(s.link.Text)
	var made []backend.Row
	var err error
	if s.weekday {
		made, err = s.ui.Store.SaveWeekdaySupportSlate(s.ui.Cfg, link, s.week, s.holidays)
	} else {
		made, err = s.ui.Store.SaveWeekendSupportSlate(s.ui.Cfg, link, s.week, s.holidays)
	}
	message := "All seven days are already in your local worklog."
	if s.weekday {
		message = "The selected weekdays are already in your local worklog."
	}
	s.result.RemoveAll()
	if err != nil {
		message = err.Error()
	} else if len(made) > 0 {
		message = fmt.Sprintf("Saved %d of %d daily drafts.", len(made), s.draftDayCount())
	}
	if err == nil {
		if len(made) > 0 || s.ui.WeekStart != s.week {
			s.ui.ReplayArrival("week")
		}
		s.ui.WeekStart = s.week
		if Hooks.DrawRecent != nil && s.ui.RecentBox != nil {
			Hooks.DrawRecent(s.ui)
		}
		if Hooks.DrawReport != nil && s.ui.RepBox != nil && s.ui.TabVisible(ReportTabName) {
			Hooks.DrawReport(s.ui)
		}
	}
	result := widget.NewLabel(message)
	result.Wrapping = fyne.TextWrapWord
	s.result.Add(result)
	cfg := s.ui.Cfg
	savedLink := &cfg.WeekendSlateEpic
	if s.weekday {
		savedLink = &cfg.WeekdaySlateEpic
	}
	if err == nil && *savedLink != link {
		*savedLink = link
		if e := s.ui.Store.SaveConfig(cfg); e != nil {
			s.result.Add(widget.NewLabel("Could not remember the team epic link: " + e.Error()))
		} else {
			s.ui.Cfg = cfg
		}
	}
	s.sync()
}
