package shell

import (
	"image/color"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/widgets"
)

// AccountState is the GitHub account gh is on. Every menu reads and writes
// GitHub as that account.
type AccountState struct {
	Login  string   // the one in use, "" until gh has said
	Logins []string // those gh is signed in to
	// Changed runs when another account is in use, for Settings' profile card.
	Changed func()

	err   error // why they could not be listed
	busy  bool
	reads int // times readAgain ran
	picks []*GoldSelect
	badge *fyne.Container // the one of them on the bar
	note  *widget.Label
	ink   *container.ThemeOverride // around note
}

// WorkAccount is the signed-in account the worklogs are for: the one Settings
// names as GitHub username or Worklog owner. "" when gh is not signed in to it.
func (ui *UI) WorkAccount() string {
	for _, name := range []string{ui.Cfg.GithubAuthor, ui.Cfg.WorklogOwner} {
		for _, login := range ui.Account.Logins {
			if strings.EqualFold(login, strings.TrimSpace(name)) {
				return login
			}
		}
	}
	return ""
}

// WrongAccount says GitHub is on an account other than WorkAccount.
func (ui *UI) WrongAccount() bool {
	work := ui.WorkAccount()
	return work != "" && ui.Account.Login != "" && !strings.EqualFold(work, ui.Account.Login)
}

func (ui *UI) accountPick() *GoldSelect {
	s := NewGoldSelect(nil, ui.SwitchAccount)
	s.StayOpen = false
	s.PlaceHolder = "Not signed in"
	ui.Account.picks = append(ui.Account.picks, s)
	return s
}

// AccountField is Settings' dropdown of accounts, with a line that says what
// the pick does.
func (ui *UI) AccountField() fyne.CanvasObject {
	pick := ui.accountPick()
	ui.Account.note = widget.NewLabel("")
	ui.Account.note.Wrapping = fyne.TextWrapWord
	ui.Account.note.SizeName = theme.SizeNameCaptionText
	ui.Account.ink = container.NewThemeOverride(ui.Account.note, theme.Current())
	ui.DrawAccount()
	return container.NewVBox(pick, ui.Account.ink)
}

// AccountBadge is the dropdown on the bar, seen from every menu. It stays away
// until gh turns out to have more than one account.
func (ui *UI) AccountBadge() fyne.CanvasObject {
	pick := ui.accountPick()
	pick.Capsule = true
	ui.Account.badge = container.NewCenter(pick)
	ui.Account.badge.Hide()
	return ui.Account.badge
}

// CheckAccount follows a switch made outside the app, such as gh auth switch in
// a terminal. The first time, it lists the accounts too.
func (ui *UI) CheckAccount() {
	if ui.Account.busy {
		return
	}
	var login string
	var err error
	ui.Async(func() error {
		login, err = backend.ActiveGitHubAccount()
		return nil // Settings says what is wrong with gh
	}, func() {
		if ui.Account.busy || err != nil || login == "" {
			return
		}
		if !slices.Contains(ui.Account.Logins, login) {
			ui.ReadAccounts()
			return
		}
		ui.setAccount(login)
	})
}

// ReadAccounts lists the accounts gh is signed in to.
func (ui *UI) ReadAccounts() {
	if ui.Account.busy {
		return
	}
	var logins []string
	var active string
	var err error
	ui.Async(func() error {
		logins, active, err = backend.GitHubAccounts()
		return nil
	}, func() {
		if ui.Account.busy {
			return // a switch began meanwhile, and knows better
		}
		ui.Account.err = err
		if err != nil {
			ui.DrawAccount()
			return
		}
		ui.Account.Logins = logins
		ui.setAccount(active)
	})
}

// SwitchAccount puts gh, and with it every menu, on another account.
func (ui *UI) SwitchAccount(login string) {
	a := &ui.Account
	if a.busy || login == "" || strings.EqualFold(login, a.Login) {
		ui.DrawAccount()
		return
	}
	if ui.Kanban != nil && ui.Kanban.PendingWrites() > 0 {
		ui.DrawAccount()
		ShowInformation("Not switched", "Kanban changes are still being saved to GitHub as "+a.Login+". Switch once they are done.", ui.Win)
		return
	}
	a.busy = true
	var err error
	ui.Async(func() error {
		err = backend.SwitchGitHubAccount(login)
		return nil
	}, func() {
		a.busy = false
		if err != nil {
			ui.DrawAccount()
			ui.Errf(err)
			return
		}
		ui.setAccount(login)
	})
}

func (ui *UI) setAccount(login string) {
	a := &ui.Account
	last := a.Login
	a.Login = login
	ui.DrawAccount()
	if last == "" || strings.EqualFold(last, login) {
		return
	}
	backend.ForgetGitHubUser()
	if !ui.WrongAccount() {
		ui.readAgain()
	}
	if a.Changed != nil {
		a.Changed()
	}
}

// readAgain drops what the menus read as another account, and reads the open
// one's anew. A search for worklogs of one's own finds none as someone else,
// with no error, and that would pass for a month without work.
func (ui *UI) readAgain() {
	ui.Account.reads++
	ui.ProjItems = nil
	ui.EnsureProjectCache()
	ui.PendingAt = time.Time{}
	clear(ui.WeekCommitAt)
	if ui.Tabs == nil || ui.Tabs.OnSelected == nil {
		return
	}
	// A chat shows nothing read as the account.
	if tab := ui.Tabs.Selected(); tab != nil && tab.Text != SessionsTabName && tab.Text != EnhancementTabName {
		ui.Tabs.OnSelected(tab)
	}
}

// readAt is the time to note against what a fetch brought in. One that began
// before the last readAgain may have read as the other account, so it counts
// as stale at once.
func (ui *UI) readAt(reads int) time.Time {
	if reads != ui.Account.reads {
		return time.Time{}
	}
	return time.Now()
}

// DrawAccount shows the account in use on the bar and in Settings.
func (ui *UI) DrawAccount() {
	a := &ui.Account
	wrong := ui.WrongAccount()
	for _, s := range a.picks {
		s.Options, s.Selected, s.Alert = a.Logins, a.Login, wrong
		s.Refresh()
	}
	if a.badge != nil {
		ShowIf(a.badge, len(a.Logins) > 1 && a.Login != "")
		if ui.Tabs != nil {
			ui.Tabs.fitRight()
		}
	}
	if a.note == nil {
		return
	}
	text, ink := "Every menu reads and writes GitHub as this account. So do your chats, and gh in a terminal.", theme.Color(theme.ColorNamePlaceHolder)
	switch {
	case a.err != nil:
		text = "Could not list gh's accounts: " + a.err.Error()
	case wrong:
		text = "Worklogs are for " + ui.WorkAccount() + ", but GitHub is on " + a.Login + ". Switch back before you push."
		ink = theme.Color(theme.ColorNameWarning)
	case len(a.Logins) < 2:
		text = "Every menu reads and writes GitHub as this account. To add another, run gh auth login in a terminal."
	}
	a.ink.Theme = widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: ink}
	a.note.SetText(text)
	a.ink.Refresh()
}

// capsuleSelect is a GoldSelect's field as a small capsule on the bar: grey, so
// it does not compete with the tabs, or filled with the warning colour while
// Alert is set.
type capsuleSelect struct {
	s     *GoldSelect
	bg    *canvas.Rectangle
	label *canvas.Text
	arrow *SpinTriangle
}

func newCapsuleSelect(s *GoldSelect) *capsuleSelect {
	s.fieldHover = widgets.NewHoverPill()
	r := &capsuleSelect{s: s, bg: canvas.NewRectangle(color.Transparent), label: canvas.NewText("", color.White),
		arrow: NewSpinTriangle(color.White, s.Popup != nil)}
	r.label.TextStyle.Bold = true
	s.arrow = r.arrow
	r.Refresh()
	return r
}

const (
	capsuleSelectPad   = 12
	capsuleSelectArrow = 14
)

func (r *capsuleSelect) MinSize() fyne.Size {
	text := r.label.MinSize()
	return fyne.NewSize(text.Width+3*capsuleSelectPad+capsuleSelectArrow-4, text.Height+capsuleSelectPad)
}

func (r *capsuleSelect) Layout(size fyne.Size) {
	r.bg.Resize(size)
	r.bg.CornerRadius = size.Height / 2
	r.s.fieldHover.Rect.CornerRadius = size.Height / 2
	r.s.fieldHover.Fit(fyne.Position{}, size)
	text := r.label.MinSize()
	r.label.Resize(text)
	r.label.Move(fyne.NewPos(capsuleSelectPad, (size.Height-text.Height)/2))
	r.arrow.Resize(fyne.NewSquareSize(capsuleSelectArrow))
	r.arrow.Move(fyne.NewPos(size.Width-capsuleSelectPad-capsuleSelectArrow, (size.Height-capsuleSelectArrow)/2))
}

func (r *capsuleSelect) Refresh() {
	ink := theme.Color(theme.ColorNamePlaceHolder)
	r.bg.FillColor, r.bg.StrokeColor, r.bg.StrokeWidth = color.Transparent, theme.Color(theme.ColorNameInputBorder), 1
	if r.s.Alert {
		ink = tabSelectedInk
		r.bg.FillColor, r.bg.StrokeColor = theme.Color(theme.ColorNameWarning), color.Transparent
	}
	r.label.Text, r.label.Color, r.label.TextSize = r.s.Selected, ink, theme.CaptionTextSize()
	r.arrow.SetInk(ink)
	r.Layout(r.s.Size())
	r.bg.Refresh()
	r.label.Refresh()
}

func (r *capsuleSelect) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.bg, r.s.fieldHover.Rect, r.label, r.arrow}
}

func (r *capsuleSelect) Destroy() {
	r.s.fieldHover.Stop()
	r.arrow.Stop()
}
