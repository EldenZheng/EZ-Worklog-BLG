package canvas

import "fyne.io/fyne/v2"

// WorklogResizeOnGPU sets the image's size without refreshing it, for a
// picture that only moves and scales, such as a popup growing as it opens.
// The graphics card stretches the texture it already has; Resize would drop
// it, so the whole picture was scaled and sent again on every frame.
//
// From then on the picture is drawn exactly where it is, between pixels too
// (see internal/painter/gl/worklog_moving_picture.go).
func (i *Image) WorklogResizeOnGPU(s fyne.Size) {
	i.worklogMoves = true
	i.baseObject.Resize(s)
}

// WorklogMoves says the image is a picture that moves and scales.
func (i *Image) WorklogMoves() bool { return i.worklogMoves }
