//go:build !no_glfw && !mobile

package glfw

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// worklogTip stands in for a tooltip: an overlay that says when the pointer
// left the window.
type worklogTip struct {
	*canvas.Rectangle
	gone int
}

func (t *worklogTip) PointerGone() { t.gone++ }

// What the pointer was on goes dark as it leaves the window, and is lit again
// as it comes back, wherever it does.
func TestWorklogHoverEndsWithThePointer(t *testing.T) {
	w := createWindow("Worklog pointer")
	h := &hoverableObject{Rectangle: canvas.NewRectangle(color.White)}
	h.SetMinSize(fyne.NewSize(20, 20))
	w.SetContent(container.NewHBox(h))
	w.Resize(fyne.NewSize(60, 40))
	repaintWindow(w)
	runOnMain(func() {
		w.moveMouse(9, 9)
		require.NotNil(t, h.popMouseInEvent())

		// It leaves in the same breath as its last move inside.
		w.mouseMoved(w.viewport, 10, 9)
		w.worklogPointer(w.viewport, false)
		assert.NotNil(t, h.popMouseOutEvent(), "still lit with the pointer gone")
		assert.True(t, w.mousePosUpdateProcessed, "the move it left on would light it again")
		w.worklogPointer(w.viewport, false)
		assert.Nil(t, h.popMouseOutEvent(), "told twice")

		w.worklogPointer(w.viewport, true)
		assert.False(t, w.mousePosUpdateProcessed, "a pointer that is back is not looked for")
		w.moveMouse(9, 9)
		assert.NotNil(t, h.popMouseInEvent(), "not lit again")
	})
}

// A drag is followed outside the window, so leaving it ends nothing.
func TestWorklogDragGoesOnOutsideTheWindow(t *testing.T) {
	w := createWindow("Worklog drag")
	d := &draggableObject{Rectangle: canvas.NewRectangle(color.White)}
	d.SetMinSize(fyne.NewSize(20, 20))
	h := &hoverableObject{Rectangle: canvas.NewRectangle(color.Black)}
	h.SetMinSize(fyne.NewSize(20, 20))
	w.SetContent(container.NewHBox(d, h))
	w.Resize(fyne.NewSize(80, 40))
	repaintWindow(w)
	runOnMain(func() {
		w.mouseDragged = d
		w.moveMouse(float64(h.Position().X+10), 9)
		require.NotNil(t, h.popMouseInEvent())
		w.mouseMoved(w.viewport, 200, 9)
		w.worklogPointer(w.viewport, false)
		assert.False(t, w.mousePosUpdateProcessed, "the drag lost a move")
		w.mouseDragged = nil
		w.worklogPointer(w.viewport, false)
		assert.NotNil(t, h.popMouseOutEvent())
	})
}

// A tooltip is told too, whether or not the pointer had got to it.
func TestWorklogTooltipHearsThePointerGo(t *testing.T) {
	w := createWindow("Worklog tooltip")
	h := &hoverableObject{Rectangle: canvas.NewRectangle(color.White)}
	h.SetMinSize(fyne.NewSize(20, 20))
	w.SetContent(container.NewHBox(h))
	w.Resize(fyne.NewSize(60, 40))
	repaintWindow(w)
	runOnMain(func() {
		w.moveMouse(9, 9)
		tip := &worklogTip{Rectangle: canvas.NewRectangle(color.Black)}
		w.canvas.Overlays().Add(tip)
		w.worklogPointer(w.viewport, false)
		assert.Equal(t, 1, tip.gone)
		assert.NotNil(t, h.popMouseOutEvent())
		w.canvas.Overlays().Remove(tip)
	})
}
