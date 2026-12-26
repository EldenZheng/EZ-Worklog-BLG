package settings

import (
	"slices"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// menusSection is Settings for the bar: which menus are on it, and which the
// app opens on. Each change is saved as it is made and reaches the bar at once.
func menusSection(ui *shell.UI, toast *shell.Toast, h *hovers) fyne.CanvasObject {
	_, source := backend.FindAppSource()
	var names []string
	for _, name := range shell.Menus {
		if name != shell.EnhancementTabName || source {
			names = append(names, name)
		}
	}
	start := shell.NewGoldSelect(nil, nil)
	save := func(change func(*backend.Config)) {
		cfg := ui.Cfg
		change(&cfg)
		if err := ui.Store.SaveConfig(cfg); err != nil {
			ui.Errf(err)
			return
		}
		ui.Cfg = cfg
		toast.Show("Settings saved")
		ui.ShowMenus()
		if shell.Hooks.AgentSettingsChanged != nil {
			shell.Hooks.AgentSettingsChanged(ui) // Close and rebuild goes with its menu
		}
	}
	// The menus the app can open on are those on the bar.
	drawStart := func() {
		start.OnChanged = nil
		start.Options = nil
		for _, name := range names {
			if ui.MenuShown(name) {
				start.Options = append(start.Options, name)
			}
		}
		start.Options = append(start.Options, shell.SettingsTabName)
		picked := backend.OrDefault(ui.Cfg.StartMenu, shell.LogWorkTabName)
		if !slices.Contains(start.Options, picked) {
			picked = start.Options[0]
		}
		start.Selected = picked
		start.Refresh()
		start.OnChanged = func(name string) {
			if name == shell.LogWorkTabName {
				name = ""
			}
			save(func(c *backend.Config) { c.StartMenu = name })
		}
	}
	ticks := container.NewGridWithColumns(3)
	for _, name := range names {
		tick := widget.NewCheck(name, nil)
		tick.Checked = ui.MenuShown(name)
		tick.OnChanged = func(on bool) {
			save(func(c *backend.Config) {
				if name == shell.EnhancementTabName {
					c.EnhancementOff = !on
					return
				}
				c.HiddenMenus = slices.DeleteFunc(slices.Clone(c.HiddenMenus), func(n string) bool { return n == name })
				if !on {
					c.HiddenMenus = append(c.HiddenMenus, name)
				}
			})
			drawStart()
		}
		ticks.Add(h.lit.Tick(tick))
	}
	drawStart()
	section := container.NewVBox(settingsTitle("Menus"))
	for _, row := range pairRows([]fyne.CanvasObject{
		shell.LabeledHint("On the bar", "Unticked menus leave the bar; the gear always stays. One opened from elsewhere, such as a card's chat icon opening EZ Chats, comes back while it is open.", ticks),
		shell.LabeledHint("Opens on", "The menu shown when the app starts.", h.lit.Select(start)),
	}) {
		section.Add(row)
	}
	return section
}
