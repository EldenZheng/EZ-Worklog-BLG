package settings

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/shell"
)

// windowSection saves the surface to use when the app next opens.
func windowSection(ui *shell.UI, toast *shell.Toast, h *hovers) fyne.CanvasObject {
	black := widget.NewCheck("Black", nil)
	black.Checked = ui.Cfg.BlackTheme
	mica := widget.NewCheck("Transparent background", nil)
	mica.Checked = ui.Cfg.Mica && !black.Checked
	var syncing bool
	save := func(blackOn, micaOn bool) {
		if syncing {
			return
		}
		cfg := ui.Cfg
		cfg.BlackTheme, cfg.Mica = blackOn, micaOn
		if err := ui.Store.SaveConfig(cfg); err != nil {
			ui.Errf(err)
		} else {
			ui.Cfg = cfg
			toast.Show("Saved for the next time the app opens")
		}
		syncing = true
		black.SetChecked(ui.Cfg.BlackTheme)
		mica.SetChecked(ui.Cfg.Mica && !ui.Cfg.BlackTheme)
		syncing = false
	}
	black.OnChanged = func(on bool) { save(on, !on && mica.Checked) }
	mica.OnChanged = func(on bool) { save(!on && black.Checked, on) }
	rows := []fyne.CanvasObject{
		shell.LabeledHint("Window background", "A solid black background with near-black panels. Untick it for the app's regular colours, which follow Windows' light or dark mode. Applies the next time the app opens.", h.lit.Tick(black)),
	}
	if shell.HasMica(ui.Win) {
		rows = append(rows, shell.LabeledHint("Wallpaper tint", "Windows tints the gaps between panels using your static wallpaper. Live wallpapers and other windows stay hidden. Applies the next time the app opens.", h.lit.Tick(mica)))
	}
	section := container.NewVBox(settingsTitle("Window"))
	for _, row := range pairRows(rows) {
		section.Add(row)
	}
	return section
}
