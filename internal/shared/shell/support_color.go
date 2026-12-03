package shell

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"worklog/internal/shared/backend"
)

// SupportPendingKey gives weekday support its own turquoise meter segment.
const SupportPendingKey = "@support"

func DraftMeterKey(r backend.Row) string {
	if r["type"] == backend.KindWeekdaySupport {
		return SupportPendingKey
	}
	return RowOrg(r)
}

// WeekdaySupportColor identifies the weekday shift throughout the app.
func WeekdaySupportColor() color.NRGBA {
	if DarkSurface(theme.Current(), fyne.CurrentApp().Settings().ThemeVariant()) {
		return color.NRGBA{R: 0x42, G: 0xd6, B: 0xc4, A: 0xff}
	}
	return color.NRGBA{R: 0x00, G: 0x80, B: 0x76, A: 0xff}
}

func SupportFill(tint float32) color.NRGBA {
	return BlendColor(theme.Color(theme.ColorNameBackground), WeekdaySupportColor(), tint)
}
