package painter

// Worklog patch, copied into the private Fyne build by tools/patchfyne. The go tool
// skips folders that start with "_", so this file only builds there.

import (
	"fyne.io/fyne/v2"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
)

// worklogWeighted sets a variable font, whose one file holds every weight, to
// the weight its resource asks for with a WorklogWeight method: Cascadia Mono
// comes with no file of its own for bold. Fyne always draws the default weight.
func worklogWeighted(face *font.Face, source fyne.Resource) *font.Face {
	if own, ok := source.(interface{ WorklogWeight() float32 }); ok {
		face.SetVariations([]font.Variation{{Tag: opentype.MustNewTag("wght"), Value: own.WorklogWeight()}})
	}
	return face
}
