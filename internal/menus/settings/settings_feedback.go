package settings

import (
	"image/color"
	"strings"

	"fyne.io/fyne/v2/dialog"

	"worklog/internal/shared/shell"
)

func OrgColorPicker(ui *shell.UI, org string, initial color.Color, onSaved func()) *dialog.ColorPickerDialog {
	picker := dialog.NewColorPicker("Project color", org, func(picked color.Color) {
		if picked == nil {
			return
		}
		r, g, b, _ := picked.RGBA()
		chosen := color.NRGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 255}
		if err := SaveOrgColor(ui, org, chosen); err != nil {
			ui.Errf(err)
			return
		}
		if onSaved != nil {
			onSaved()
		}
		refreshColors(ui)
	}, ui.Win)
	picker.Advanced = true
	picker.Show()
	picker.SetColor(initial)
	// Fyne builds the picker's buttons itself and paints Confirm its default
	// blue; give it the app's green instead.
	shell.RestyleStockDialog(ui.Win)
	styleOrgColorPicker(picker, ui.Win)
	shell.AnimateStockDialog(ui.Win, "Cancel", "Confirm")
	return picker
}

func SaveOrgColor(ui *shell.UI, org string, chosen color.NRGBA) error {
	cfg := ui.Cfg
	cfg.OrgColors = map[string]string{}
	for key, value := range ui.Cfg.OrgColors {
		cfg.OrgColors[key] = value
	}
	cfg.OrgColors[strings.ToLower(org)] = shell.HexColor(chosen)
	if err := ui.Store.SaveConfig(cfg); err != nil {
		return err
	}
	ui.Cfg = cfg
	return nil
}

func refreshColors(ui *shell.UI) {
	if ui.CalBox != nil {
		shell.Hooks.DrawCalendar(ui)
	}
	if ui.RepBox != nil {
		shell.Hooks.DrawReport(ui)
	}
	if ui.PendingBox != nil && ui.PendingLoaded {
		shell.Hooks.RenderPending(ui)
	}
	if ui.RecentBox != nil {
		shell.Hooks.DrawRecent(ui)
	}
	if ui.Kanban != nil {
		shell.Hooks.KanbanUIDraw(ui.Kanban)
	}
}
