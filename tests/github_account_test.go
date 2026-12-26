package tests

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/assemble"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// stubAccounts stands gh in with accounts, the first of them active, and hands
// back the active one. refuse makes the next switch fail.
func stubAccounts(t *testing.T, logins ...string) (active *string, refuse *bool) {
	t.Helper()
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	gh, inline := backend.Gh, shell.RunAsyncInline
	t.Cleanup(func() { backend.Gh, shell.RunAsyncInline = gh, inline })
	shell.RunAsyncInline = true
	now := logins[0]
	active, refuse = &now, new(bool)
	backend.Gh = func(args []string, _ ...string) (string, error) {
		line := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(line, "auth status"):
			var list []string
			for _, login := range logins {
				on := "false"
				if login == now {
					on = "true"
				}
				list = append(list, `{"login":"`+login+`","active":`+on+`,"state":"success"}`)
			}
			return `{"hosts":{"github.com":[` + strings.Join(list, ",") + `]}}`, nil
		case strings.HasPrefix(line, "config get user"):
			return now + "\n", nil
		case strings.HasPrefix(line, "auth switch"):
			if *refuse {
				return "", errors.New("gh said no")
			}
			now = args[len(args)-1]
			return "", nil
		}
		return "", errors.New("no network in a test")
	}
	return active, refuse
}

func accountUI(t *testing.T) *shell.UI {
	t.Helper()
	a := test.NewApp()
	t.Cleanup(a.Quit)
	a.Settings().SetTheme(shell.GoldTheme{Theme: theme.DefaultTheme()})
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: a.NewWindow("accounts"), HasCfg: true,
		CalMonth: shell.ThisMonth(), RepMonth: shell.CurrentPeriod(),
		Cfg: backend.Config{ArchiveDir: tempDir(t), GithubAuthor: "Work-Login", WorklogOwner: "work-login"}}
	assemble.BuildAllTabs(ui)
	ui.Win.SetContent(ui.Tabs)
	ui.Win.Resize(fyne.NewSize(1500, 900))
	return ui
}

// accountPicks finds the account dropdowns in view: the bar's, and Settings'.
func accountPicks(ui *shell.UI) (bar, settings *shell.GoldSelect) {
	findObject(ui.Win.Content(), func(o fyne.CanvasObject) bool {
		if s, ok := o.(*shell.GoldSelect); ok && slices.Contains(s.Options, "work-login") {
			if s.Capsule {
				bar = s
			} else {
				settings = s
			}
		}
		return false
	})
	return bar, settings
}

func TestAccountIsOnTheBarInEveryMenu(t *testing.T) {
	stubAccounts(t, "work-login", "home-login")
	ui := accountUI(t)
	if bar, _ := accountPicks(ui); bar != nil {
		t.Error("the bar names an account before gh has said")
	}
	ui.CheckAccount()
	for _, tab := range ui.Tabs.Items {
		ui.Tabs.SelectName(tab.Text)
		bar, _ := accountPicks(ui)
		if bar == nil || bar.Selected != "work-login" || bar.Alert {
			t.Fatalf("%s: the bar does not show the work account as in use: %+v", tab.Text, bar)
		}
		at := fyne.CurrentApp().Driver().AbsolutePositionForObject(bar)
		if bar.Size().Width < bar.MinSize().Width || at.X+bar.Size().Width > ui.Win.Canvas().Size().Width {
			t.Errorf("%s: the account is cut off at %v, %v wide", tab.Text, at, bar.Size())
		}
	}
	snapshot(t, ui, "account-settings-work")
}

func TestSwitchingAccount(t *testing.T) {
	active, refuse := stubAccounts(t, "work-login", "home-login")
	ui := accountUI(t)
	ui.CheckAccount()
	ui.Tabs.SelectName(shell.SettingsTabName)
	bar, picker := accountPicks(ui)
	if picker == nil {
		t.Fatal("Settings has no account dropdown")
	}
	opened := 0
	ui.Tabs.OnSelected = func(*container.TabItem) { opened++ }
	ui.EnsureProjectCache()
	ui.ProjLoaded["status:2026-12"] = true

	// To the other account: both say so in the warning look, and what was read
	// as the work account stays.
	picker.Choose(1)
	if *active != "home-login" || bar.Selected != "home-login" || !bar.Alert {
		t.Fatalf("gh is on %s, the bar on %s, warning %v", *active, bar.Selected, bar.Alert)
	}
	if !ui.ProjLoaded["status:2026-12"] || opened != 0 {
		t.Error("leaving the work account threw its worklogs away")
	}
	if !shows(ui, "Switch back before you push") {
		t.Error("Settings does not warn about the account")
	}
	snapshot(t, ui, "account-settings-home")

	// Back from the bar: what was read meanwhile is read again.
	bar.Choose(0)
	if *active != "work-login" || picker.Selected != "work-login" || bar.Alert {
		t.Fatalf("gh is on %s, Settings on %s, warning %v", *active, picker.Selected, bar.Alert)
	}
	if ui.ProjLoaded["status:2026-12"] || opened != 1 {
		t.Error("worklogs read as the other account were kept")
	}

	// A switch gh refuses leaves both on the account still in use.
	*refuse = true
	picker.Choose(1)
	if picker.Selected != "work-login" || bar.Selected != "work-login" || bar.Alert {
		t.Errorf("after a refused switch Settings says %s and the bar %s", picker.Selected, bar.Selected)
	}
}

// A switch made in a terminal shows once the app is in front again.
func TestAccountSwitchedElsewhere(t *testing.T) {
	active, _ := stubAccounts(t, "work-login", "home-login")
	ui := accountUI(t)
	ui.CheckAccount()
	*active = "home-login"
	ui.CheckAccount()
	if bar, _ := accountPicks(ui); bar == nil || bar.Selected != "home-login" || !bar.Alert {
		t.Fatalf("the bar missed the switch: %+v", bar)
	}
}

func TestOneAccountStaysOffTheBar(t *testing.T) {
	stubAccounts(t, "work-login")
	ui := accountUI(t)
	ui.CheckAccount()
	ui.Tabs.SelectName(shell.SettingsTabName)
	bar, picker := accountPicks(ui)
	if bar != nil {
		t.Error("the bar offers a switch with nothing to switch to")
	}
	if picker == nil || picker.Selected != "work-login" {
		t.Error("Settings does not name the account")
	}
	if findObject(ui.Win.Content(), func(o fyne.CanvasObject) bool {
		l, ok := o.(*widget.Label)
		return ok && strings.Contains(l.Text, "gh auth login")
	}) == nil {
		t.Error("Settings does not say how to add an account")
	}
}
