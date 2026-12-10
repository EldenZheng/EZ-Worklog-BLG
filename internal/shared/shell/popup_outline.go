package shell

import (
	"image/color"

	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/widgets"
)

// Every popup is edged in gold. The edge is drawn over the popup's content,
// which may paint a background of its own (a dialog's), so it shows whole;
// the card, that background and the edge share one corner radius, so the
// edge follows one rounded outline. While the popup grows or shrinks the edge
// is part of its picture. A line drawn round the picture instead was seen to
// jerk: a line is drawn a whole number of pixels wide, so it thickened all at
// once, and rounded to whole pixels apart from the picture under it.

// popupOutlineWidth is how wide a popup's gold edge is drawn at full size.
const popupOutlineWidth = float32(1.5)

// popupOutlineAlpha is how solid a popup's gold edge is.
const popupOutlineAlpha = float32(0.9)

// popupCorner is how round a popup's corners are: a dialog's, so the card,
// the dialog's own background and the gold edge share one outline.
func popupCorner() float32 { return theme.Size(theme.SizeNameDialogRadius) }

// outlinePopUp edges popup in gold and rounds its card to match, where the
// app's Fyne can (tools/patchfyne).
func outlinePopUp(popup *widget.PopUp) {
	if edged, ok := any(popup).(interface {
		WorklogSetOutline(color.Color, float32, float32)
	}); ok {
		edged.WorklogSetOutline(widgets.WithAlpha(widgets.LogoGold, popupOutlineAlpha), popupOutlineWidth, popupCorner())
	}
}

// popupCard is popup's card and the gold edge over it, where the app's Fyne
// has them (tools/patchfyne), nil otherwise; the edge is nil before
// outlinePopUp.
func popupCard(popup *widget.PopUp) (card, edge *canvas.Rectangle) {
	if c, ok := any(popup).(interface {
		WorklogCard() (*canvas.Rectangle, *canvas.Rectangle)
	}); ok {
		return c.WorklogCard()
	}
	return nil, nil
}
