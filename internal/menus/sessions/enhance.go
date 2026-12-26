package sessions

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// EZ Worklog Enhancement is a page of chats like EZ Chats, all of them in the
// app's own source. The agents are told the app stays open while they work.
// Once none is working, a button beside the menu's tab builds the app from what
// they changed, closes it and opens the new one.

// BuildEnhancementTab lays out the menu for the chats in the app's own source.
func BuildEnhancementTab(ui *shell.UI, source backend.AppSource) fyne.CanvasObject {
	return build(ui, &source)
}

// OpenEnhancement runs when its tab is selected.
func OpenEnhancement(ui *shell.UI) {
	for _, p := range pages[ui] {
		if p.app != nil {
			p.opened()
		}
	}
}

// QuitForRebuild closes the app once its new build has been started. A
// variable so tests can see it called.
var QuitForRebuild = func() { fyne.CurrentApp().Quit() }

// checkSource looks whether the app's source changed since the running app was
// built, which is when building it again brings something.
func (p *page) checkSource() {
	if p.app == nil {
		return
	}
	source, due := *p.app, false
	p.ui.Async(func() error {
		due = source.Changed()
		return nil
	}, func() {
		p.due = due
		p.showRebuild()
	})
}

// idle says the chat's agent has nothing to do.
func (c *chat) idle() bool {
	return !c.working && len(c.waiting) == 0 && (len(c.queued) == 0 || c.wait != nil)
}

const rebuildLabel = "Close and rebuild"

// showRebuild offers Close and rebuild beside the menu's tab once the app's
// source changed and none of its chats is still at work on it.
func (p *page) showRebuild() {
	if p.app == nil { // a chat in EZ Chats may be what a new build waits for
		for _, other := range pages[p.ui] {
			if other.app != nil && other.built != nil {
				other.showRebuild()
			}
		}
		return
	}
	if p.ui.Tabs == nil {
		return
	}
	if p.rebuild == nil {
		p.rebuild = shell.NewBusyConfirmButton(rebuildLabel)
		p.rebuild.OnTapped = p.startRebuild
		p.ui.Tabs.SetBeside(p.rebuild.View)
	}
	busy := slices.ContainsFunc(p.chats, func(c *chat) bool { return !c.idle() })
	p.ui.Tabs.ShowBeside(p.shown() && (p.building || p.due && !busy))
	if p.built != nil {
		if _, losing := lostByClosing(p.ui); losing == "" {
			swap := p.built
			p.built = nil
			swap()
		}
	}
}

// setBuilding shows the button at work, or puts it back.
func (p *page) setBuilding(on bool) {
	p.building = on
	p.rebuild.Busy(on, "Rebuilding…")
	p.showRebuild()
}

// startRebuild builds the app from its source, then closes it and opens the new
// one. The app stays usable meanwhile, and nothing is replaced unless it builds.
func (p *page) startRebuild() {
	if !p.building {
		AskToClose(p.ui, "Rebuild anyway", p.build)
	}
}

func (p *page) build() {
	_, agreed := lostByClosing(p.ui)
	p.built = nil
	p.setBuilding(true)
	var exe, path string
	var err error
	p.ui.Async(func() error {
		if exe, err = backend.ExecutablePath(); err == nil {
			path, err = backend.BuildApp(*p.app)
		}
		return nil
	}, func() {
		if err != nil {
			p.notRebuilt(err)
			return
		}
		// Something may have started while it was building, such as a message
		// to a chat: the new build waits for it to finish, then goes in.
		if _, now := lostByClosing(p.ui); now != "" && now != agreed {
			p.rebuild.Busy(true, "Rebuilds when chats finish")
			p.built = func() { p.swap(path, exe) }
			return
		}
		p.swap(path, exe)
	})
}

func (p *page) swap(path, exe string) {
	p.setBuilding(true)
	var err error
	p.ui.Async(func() error {
		err = swapApp(path, exe)
		return nil
	}, func() {
		if err != nil {
			p.notRebuilt(err)
			return
		}
		QuitForRebuild()
	})
}

// notRebuilt says why the app is still the old one. What the source itself is
// at fault for can go back to a chat.
func (p *page) notRebuilt(err error) {
	p.setBuilding(false)
	title := "Not rebuilt"
	why := widget.NewLabel(err.Error())
	why.Wrapping = fyne.TextWrapWord
	why.Selectable = true
	var popup *widget.PopUp
	buttons := []fyne.CanvasObject{widget.NewButton("Close", func() { shell.ClosePopUp(popup) })}
	var broken backend.ErrBuild
	if errors.As(err, &broken) {
		title = "The build failed"
		why.TextStyle.Monospace = true
		buttons = append(buttons, widget.NewButton("Ask to fix it", func() {
			shell.ClosePopUp(popup)
			p.askToFix(broken)
		}))
	}
	popup = p.ui.ShowConfirmation(title, container.NewVBox(wrapped("The app you have open is unchanged."), why), shell.DialogButtons(buttons...))
}

// askToFix gives the build's errors to the chat on screen, or the one used
// last, or a new one.
func (p *page) askToFix(broken backend.ErrBuild) {
	text := "The app does not build from your changes:\n\n```\n" + broken.Output + "\n```\n\nFix it."
	c := p.open
	if c == nil {
		for _, one := range p.chats {
			if c == nil || one.used.After(c.used) {
				c = one
			}
		}
	}
	if c == nil || c.s.Missing {
		p.showStart(shell.SessionIssue{}, text)
		return
	}
	p.ui.Tabs.SelectName(p.tabName())
	if p.open != c {
		p.show(c)
	}
	c.submit(text, nil)
}

// swapApp puts the new build in place of the running app and starts it. One
// that does not start is taken out again.
func swapApp(path, exe string) error {
	if err := backend.InstallUpdate(path, exe); err != nil {
		return err
	}
	if err := backend.Relaunch(exe); err != nil {
		if back := backend.RestorePrevious(exe); back != nil {
			return fmt.Errorf("the new app did not start (%w), and the old one could not be put back: %v", err, back)
		}
		return fmt.Errorf("the new app did not start, so the old one was put back: %w", err)
	}
	return nil
}

// ---- closing the app ----

// lostByClosing is what closing the app now would cut short, "" for nothing.
func lostByClosing(ui *shell.UI) (title, what string) {
	var losing []string
	if ui.Kanban != nil {
		if n := ui.Kanban.PendingWrites(); n > 0 {
			title = "Changes still saving"
			losing = append(losing, fmt.Sprintf("%d Kanban change(s) have not reached GitHub yet. Closing loses them.", n))
		}
	}
	if n := Working(ui); n > 0 {
		title = backend.OrDefault(title, "Chats still working")
		losing = append(losing, fmt.Sprintf("%d chat(s) are still working. Closing stops them where they are; the conversations are kept.", n))
	}
	waits := 0
	for _, c := range held(ui) {
		if c.wait != nil {
			waits++
		}
	}
	if waits > 0 {
		title = backend.OrDefault(title, "Chats waiting for a limit")
		losing = append(losing, fmt.Sprintf("%d chat(s) will continue when their usage limit resets. Closing cancels that; each keeps a button to continue.", waits))
	}
	return title, strings.Join(losing, "\n\n")
}

// AskToClose runs then at once when closing the app loses nothing, else once
// the user presses action, knowing what it loses.
func AskToClose(ui *shell.UI, action string, then func()) {
	title, what := lostByClosing(ui)
	if what == "" {
		then()
		return
	}
	message := widget.NewLabel(what)
	message.Wrapping = fyne.TextWrapWord
	var popup *widget.PopUp
	keep := widget.NewButton("Keep waiting", func() { shell.ClosePopUp(popup) })
	// Closing throws the work away, so it is the red removal pill.
	quit := widget.NewButton(action, func() {
		shell.ClosePopUp(popup)
		then()
	})
	popup = ui.ShowConfirmation(title, message, shell.DialogButtons(keep, shell.DestructiveButton(quit)))
}
