package shell

import (
	"image"
	"image/color"
	"image/draw"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/software"
	"fyne.io/fyne/v2/widget"
)

// A popup grows out of the control that opened it: as a picture of itself,
// painted before it is ever shown, scaled up evenly from the size of that
// control while its centre travels from the control's to the popup's; the live
// popup takes over at full size, where the two are the same. The graphics card
// paints it, gold edge and all, in a frame read and never shown. Painting it
// off screen instead costs about a fifth of a microsecond a pixel, a quarter of
// a second for the Log Work editor, so only a popup the card cannot paint
// whole, part of it off the window, is painted that way.
//
// Closing is the same motion backwards: a picture of the popup shrinks into
// that control, read from the window as it shows, which costs a copy and not a
// painting.

type popupBounds struct {
	pos  fyne.Position
	size fyne.Size
}

func (b popupBounds) centre() fyne.Position {
	return b.pos.AddXY(b.size.Width/2, b.size.Height/2)
}

// grow is b with room more on every side.
func (b popupBounds) grow(room float32) popupBounds {
	return popupBounds{b.pos.SubtractXY(room, room), b.size.AddWidthHeight(2*room, 2*room)}
}

// popupShadowRoom is the margin a popup's picture keeps round it, so the
// popup's shadow grows with it.
const popupShadowRoom = float32(16)

// popupPictureBudget is the most pixels a closing popup's picture is painted
// off screen: about 22 ms of painting.
const popupPictureBudget = 120_000

// The share of its full size a popup's picture starts from: the size of the
// control that opened it, held between popupMinStart and popupMaxStart. A
// popup nothing opened (a startup notice, a background result) grows from
// popupNoticeStart about its own centre.
const (
	popupMinStart    = float32(0.12)
	popupMaxStart    = float32(0.6)
	popupNoticeStart = float32(0.6)
)

// popupFadeIn is the share of the opening over which the picture fades in.
// The live controls take clicks from then on, under the picture.
const popupFadeIn = float32(0.25)

// originTracker is a canvas that knows the control behind the input event
// being handled, and where a control shows (tools/patchfyne).
type originTracker interface {
	WorklogPopupOriginObject() fyne.CanvasObject
	WorklogShowing(fyne.CanvasObject) (fyne.Position, fyne.Size, bool)
}

// openingOrigin is the control that opened the popup ending at end, the
// control itself when the canvas can follow it, and whether there was one.
// Without one, or when the control went with the click that opened the popup
// (a Save that closed its own form), it is a dot at the popup's centre.
func openingOrigin(c fyne.Canvas, end popupBounds) (popupBounds, fyne.CanvasObject, bool) {
	if input, ok := c.(interface {
		WorklogPopupOrigin() (fyne.Position, fyne.Size)
	}); ok {
		pos, size := input.WorklogPopupOrigin()
		var control fyne.CanvasObject
		if tracker, ok := c.(originTracker); ok {
			control = tracker.WorklogPopupOriginObject()
			if control != nil {
				if _, _, showing := tracker.WorklogShowing(control); !showing {
					return centreDot(end), nil, false
				}
			}
		}
		if at, ok := inWindow(c, pos, size); ok {
			return at, control, true
		}
	}
	return centreDot(end), nil, false
}

// inWindow is the part of the area at pos and size inside c, and whether any
// is: a button or a tile can be partially outside the window.
func inWindow(c fyne.Canvas, pos fyne.Position, size fyne.Size) (popupBounds, bool) {
	left, top := max(0, pos.X), max(0, pos.Y)
	right := min(c.Size().Width, pos.X+size.Width)
	bottom := min(c.Size().Height, pos.Y+size.Height)
	if right <= left || bottom <= top {
		return popupBounds{}, false
	}
	return popupBounds{fyne.NewPos(left, top), fyne.NewSize(right-left, bottom-top)}, true
}

// centreDot is a dot at end's centre, where a popup no control opened grows
// from and shrinks to.
func centreDot(end popupBounds) popupBounds {
	dot := min(float32(16), end.size.Width, end.size.Height)
	return popupBounds{end.pos.AddXY((end.size.Width-dot)/2, (end.size.Height-dot)/2), fyne.NewSquareSize(dot)}
}

// startScale is the share of its full size end's picture starts from.
func startScale(origin, end popupBounds, fromControl bool) float32 {
	if !fromControl || end.size.Width <= 0 || end.size.Height <= 0 {
		return popupNoticeStart
	}
	k := max(origin.size.Width/end.size.Width, origin.size.Height/end.size.Height)
	return min(popupMaxStart, max(popupMinStart, k))
}

// grownFrame is where the picture of a popup filling end stands at share p of
// its opening: scaled evenly from start to full size, about a centre that
// travels from origin's to end's.
func grownFrame(origin, end popupBounds, start, p float32) popupBounds {
	k := start + (1-start)*p
	from, to := origin.centre(), end.centre()
	centre := fyne.NewPos(from.X+(to.X-from.X)*p, from.Y+(to.Y-from.Y)*p)
	size := fyne.NewSize(end.size.Width*k, end.size.Height*k)
	return popupBounds{centre.SubtractXY(size.Width/2, size.Height/2), size}
}

// grownTranslucency is how see-through the picture is at share p.
func grownTranslucency(p float32) float64 {
	return float64(max(0, 1-p/popupFadeIn))
}

// pixelScale is how many of c's pixels make a unit.
func pixelScale(c fyne.Canvas) float32 {
	if x, _ := c.PixelCoordinateForPosition(fyne.NewPos(10000, 0)); x > 0 {
		return float32(x) / 10000
	}
	return c.Scale()
}

// affordable reports whether a picture of size, with its shadow room, can be
// painted off screen on c within popupPictureBudget.
func affordable(c fyne.Canvas, size fyne.Size) bool {
	s := pixelScale(c)
	return (size.Width+2*popupShadowRoom)*s*(size.Height+2*popupShadowRoom)*s <= popupPictureBudget
}

// renderPopUp paints popup as it stands, at c's pixel size, with
// popupShadowRoom round it, off screen: ready before the popup is drawn. Only
// containers made here hold it, so it stays where it is, in its own window.
//
// The window skips a shape a layout has squeezed below nothing; the off-screen
// painter fails on one. Those it can reach are hidden for the picture, and any
// it still fails on leave no picture.
func renderPopUp(c fyne.Canvas, popup *widget.PopUp) (picture *image.RGBA) {
	size := popup.Size()
	if c == nil || size.Width <= 0 || size.Height <= 0 {
		return nil
	}
	defer hideSqueezed(popup.Content)()
	defer func() {
		if recover() != nil {
			picture = nil
		}
	}()
	place := container.NewWithoutLayout(popup)
	place.Move(fyne.NewPos(popupShadowRoom, popupShadowRoom).Subtract(popup.Position()))
	surface := software.NewTransparentCanvas()
	surface.SetPadded(false)
	surface.SetScale(pixelScale(c))
	surface.SetContent(container.NewWithoutLayout(place))
	surface.Resize(size.AddWidthHeight(2*popupShadowRoom, 2*popupShadowRoom))
	shot := surface.Capture()
	// The graphics card takes this form as it stands; any other it converts,
	// a whole copy of the picture, each time it is sent.
	picture = image.NewRGBA(image.Rect(0, 0, shot.Bounds().Dx(), shot.Bounds().Dy()))
	draw.Draw(picture, picture.Rect, shot, shot.Bounds().Min, draw.Src)
	return picture
}

// hideSqueezed hides the shapes in o, through its containers, that are smaller
// than nothing, and returns what shows them again.
func hideSqueezed(o fyne.CanvasObject) (restore func()) {
	var hidden []fyne.CanvasObject
	var walk func(fyne.CanvasObject)
	walk = func(o fyne.CanvasObject) {
		if o == nil || !o.Visible() {
			return
		}
		switch x := o.(type) {
		case *fyne.Container:
			for _, child := range x.Objects {
				walk(child)
			}
		case *container.ThemeOverride:
			walk(x.Content)
		case *container.Scroll:
			walk(x.Content)
		case fyne.Widget:
		default:
			if size := o.Size(); !(size.Width >= 0 && size.Height >= 0) {
				o.Hide()
				hidden = append(hidden, o)
			}
		}
	}
	walk(o)
	return func() {
		for _, o := range hidden {
			o.Show()
		}
	}
}

// newPopupPicture is a canvas.Image of picture, scaled by the graphics card
// alone as it moves and grows.
func newPopupPicture(picture image.Image) *canvas.Image {
	ghost := canvas.NewImageFromImage(picture)
	ghost.FillMode = canvas.ImageFillStretch
	ghost.ScaleMode = canvas.ImageScaleFastest // filtered on the card, not first by the processor
	return ghost
}

// resizeOnGPU resizes i, a picture that only moves and scales, without
// sending it to the graphics card again. Only the app's own Fyne can
// (tools/patchfyne); elsewhere it is Resize.
func resizeOnGPU(i *canvas.Image, size fyne.Size) {
	if gpu, ok := any(i).(interface{ WorklogResizeOnGPU(fyne.Size) }); ok {
		gpu.WorklogResizeOnGPU(size)
		return
	}
	i.Resize(size)
}

// repaint redraws c after o moved, resized or changed translucency. Marking
// the window dirty is enough for that; refreshing a picture would send the
// whole of it to the graphics card again, every frame.
func repaint(c fyne.Canvas, o fyne.CanvasObject) {
	if dirty, ok := c.(interface{ SetDirty() }); ok {
		dirty.SetDirty()
		return
	}
	canvas.Refresh(o)
}

// popupOpening grows a popup in its place while it opens.
type popupOpening struct {
	popup       *widget.PopUp
	origin      popupBounds
	fromControl bool
	// control opened the popup, nil when the canvas cannot follow it.
	control fyne.CanvasObject
	start   float32
	// draw puts a surface in place of what the popup draws, nil putting its
	// own back. It is nil when the app's Fyne cannot (tools/patchfyne): the
	// popup then simply appears.
	draw func(fyne.CanvasObject)
	// picture is the popup painted at full size.
	picture popupPicture
	ghost   *canvas.Image
	// shadow is cast under a picture that has none of its own, nil otherwise.
	shadow  *popupShadow
	clip    *clipBox
	content *fyne.Container
	surface *fyne.Container
	// drawn is what the popup draws in place of its own drawing, nil when it
	// draws itself.
	drawn *fyne.Container
	// settling fades the picture off the live popup once it has landed.
	settling *fyne.Animation
	// waiting runs once the popup draws itself (see WhenOpen).
	waiting []func()
}

func newPopupOpening(c fyne.Canvas, popup *widget.PopUp) *popupOpening {
	swap, drawable := any(popup).(interface{ WorklogSetOpeningSurface(fyne.CanvasObject) })
	// Painted first: painting a frame settles the popup's layout.
	var picture popupPicture
	if drawable {
		picture = openingPicture(c, popup)
	}
	end := popupBounds{popup.Position(), popup.Size()}
	origin, control, fromControl := openingOrigin(c, end)
	o := &popupOpening{popup: popup, origin: origin, fromControl: fromControl, control: control, start: startScale(origin, end, fromControl)}
	if picture.image == nil {
		return o
	}
	o.draw, o.picture = swap.WorklogSetOpeningSurface, picture
	// The live controls stay in the popup, cut to the part of it that shows,
	// so a click meant for a button that shows reaches it.
	o.content = container.NewWithoutLayout(popup.Content)
	o.clip = newClipBox(o.content)
	o.ghost = newPopupPicture(picture.image)
	o.surface = container.NewWithoutLayout(o.clip, o.ghost)
	if o.shadow = newPopupShadow(popup, picture); o.shadow != nil {
		o.surface.Objects = append([]fyne.CanvasObject{o.shadow.rect}, o.surface.Objects...)
	}
	return o
}

// popupPicture is a popup painted at full size, gold edge and all.
type popupPicture struct {
	image *image.RGBA
	// frame is what it fills in the window when the popup is in its place.
	frame popupBounds
	// room is the margin it keeps round the popup's card.
	room float32
	// shadowed says the popup's shadow is in that margin.
	shadowed bool
}

// openingPicture is popup painted before it is shown: by the graphics card, or
// off screen when part of the popup is off the window.
func openingPicture(c fyne.Canvas, popup *widget.PopUp) popupPicture {
	at := popupBounds{popup.Position(), popup.Size()}
	if ahead, ok := c.(interface{ WorklogPaintAhead() image.Image }); ok && whole(c, at.pos, at.size) {
		shot := ahead.WorklogPaintAhead()
		// Painting settles the layout, which may move the popup.
		at = popupBounds{popup.Position(), popup.Size()}
		if picture := pictureFrom(c, shot, at, popupCorner()); picture.image != nil {
			return picture
		}
	}
	return paintedPicture(c, popup)
}

// paintedPicture is popup painted off screen, with its shadow.
func paintedPicture(c fyne.Canvas, popup *widget.PopUp) popupPicture {
	at := popupBounds{popup.Position(), popup.Size()}
	return popupPicture{renderPopUp(c, popup), at.grow(popupShadowRoom), popupShadowRoom, true}
}

// pictureMargin is the clear margin, in pixels, round a picture copied from
// the window. As the picture moves between pixels, the graphics card blends
// its outermost line into that margin rather than cutting it off.
const pictureMargin = 2

// pictureFrom copies the card at at, its corners rounded to radius, out of
// shot, a picture of the whole of c.
func pictureFrom(c fyne.Canvas, shot image.Image, at popupBounds, radius float32) popupPicture {
	// The pixels the card fills, as the window rounds them: where it starts,
	// and its size.
	x, y := c.PixelCoordinateForPosition(at.pos)
	w, h := c.PixelCoordinateForPosition(fyne.NewPos(at.size.Width, at.size.Height))
	picture := copyPixels(shot, image.Rect(x, y, x+w, y+h), pictureMargin)
	if picture == nil {
		return popupPicture{}
	}
	s := pixelScale(c)
	clearCorners(picture.SubImage(picture.Rect.Inset(pictureMargin)).(*image.RGBA), int(radius*s+0.5))
	// Where those pixels are, not where the card asked to be: drawn there,
	// the picture is the window's own, pixel for pixel.
	frame := popupBounds{fyne.NewPos(float32(x-pictureMargin)/s, float32(y-pictureMargin)/s),
		fyne.NewSize(float32(w+2*pictureMargin)/s, float32(h+2*pictureMargin)/s)}
	return popupPicture{picture, frame, pictureMargin / s, false}
}

// popupShadow is the shadow a popup casts, drawn round a moving picture of it
// that has none, so it never goes or comes all at once.
type popupShadow struct {
	rect *canvas.Rectangle
	full canvas.Shadow
	room float32
}

func newPopupShadow(popup *widget.PopUp, picture popupPicture) *popupShadow {
	card, _ := popupCard(popup)
	if card == nil || card.Shadow.Color == nil || picture.shadowed {
		return nil
	}
	return &popupShadow{canvas.NewRectangle(color.Transparent), card.Shadow, picture.room}
}

// fit casts the shadow round the picture filling f, k of its full size and
// shown of its strength. at is where the shadow's container stands.
func (s *popupShadow) fit(f popupBounds, at fyne.Position, k, shown float32) {
	if s == nil {
		return
	}
	card := f.grow(-s.room * k)
	s.rect.Move(card.pos.Subtract(at))
	s.rect.Resize(card.size)
	s.rect.CornerRadius = popupCorner() * k
	s.rect.Shadow = s.full
	s.rect.Shadow.BlurRadius *= k
	s.rect.Shadow.Spread *= k
	s.rect.Shadow.Offset = fyne.NewPos(s.full.Offset.X*k, s.full.Offset.Y*k)
	s.rect.Shadow.Color = fadeTo(color.NRGBAModel.Convert(s.full.Color).(color.NRGBA), shown)
	s.rect.Refresh()
}

// landed says the popup at share p of its opening stands within a quarter of a
// pixel of its place, where the live popup takes over: there the swap cannot be
// seen to jump, and the picture, scaled a hair short of its size and so a
// little soft, gives way to the sharp popup sooner.
func (o *popupOpening) landed(p float32) bool {
	end := o.end()
	f := grownFrame(o.origin, end, o.start, p)
	off := max(abs32(f.pos.X-end.pos.X), abs32(f.pos.Y-end.pos.Y),
		abs32(f.size.Width-end.size.Width), abs32(f.size.Height-end.size.Height))
	return off*pixelScale(o.popup.Canvas) < 0.25
}

// end is the picture's frame at full size, in the window.
func (o *popupOpening) end() popupBounds {
	return o.picture.frame
}

// show draws the popup at share p of its opening, and once it has landed the
// popup itself.
func (o *popupOpening) show(p float32) {
	if o.draw == nil {
		return
	}
	if p >= 1 || o.landed(p) {
		o.land()
		return
	}
	o.stopSettling()
	o.showPicture(p)
	if o.drawn != o.surface {
		o.put(o.surface)
		return
	}
	repaint(o.popup.Canvas, o.surface)
}

// put draws surface in place of what the popup draws, nil putting its own
// back.
func (o *popupOpening) put(surface *fyne.Container) {
	if o.drawn == surface {
		return
	}
	o.drawn = surface
	if surface == nil {
		o.draw(nil)
		waiting := o.waiting
		o.waiting = nil
		for _, then := range waiting {
			then()
		}
		return
	}
	o.draw(surface)
}

// WhenOpen runs then once the popup shown last on c has opened and its picture
// is gone, or now if it already has. Call it straight after showing the popup,
// for anything that moves inside it: the popup opens as a still picture, and
// what moves behind that is never seen. A popup closed first never runs it.
func WhenOpen(c fyne.Canvas, then func()) {
	whenPopupOpen(topPopUp(c), then)
}

func whenPopupOpen(popup *widget.PopUp, then func()) {
	if m := motions[popup]; m != nil && m.grow.drawn != nil {
		m.grow.waiting = append(m.grow.waiting, then)
		return
	}
	then()
}

// popupSettleTime is how long a popup's picture takes to fade off the live
// popup once it has landed.
const popupSettleTime = 180 * time.Millisecond

// popupHandoverTime is popupSettleTime for a popup whose contents wait for it
// (WhenOpen): nothing in it has changed since its picture was painted, so the
// picture need only hide its own softness, and the wait is kept short.
const popupHandoverTime = 80 * time.Millisecond

// land hands the popup over to itself once it stands in its place. The picture
// fades off the live popup instead of vanishing in one frame: it was painted
// before the popup was first shown, and since then a caption may
// have come in or a field taken the focus, all of which would show as a jump.
// Both carry the gold edge, the popup's own under the picture's, so the outline
// holds still throughout; over it, the two would add up to a brighter line.
func (o *popupOpening) land() {
	if o.settling != nil || o.drawn == nil {
		return
	}
	card, edge := popupCard(o.popup)
	if o.ghost == nil || card == nil || edge == nil || !animationsOn() {
		o.put(nil)
		return
	}
	at, end := o.popup.Position(), o.end()
	o.ghost.Move(end.pos.Subtract(at))
	resizeOnGPU(o.ghost, end.size)
	o.put(container.NewWithoutLayout(card, o.popup.Content, edge, o.ghost))
	from := o.ghost.Translucency
	fade := popupSettleTime
	if len(o.waiting) > 0 {
		fade = popupHandoverTime
	}
	var settle *fyne.Animation
	settle = fyne.NewAnimation(fade, func(f float32) {
		if o.settling != settle {
			return
		}
		o.ghost.Translucency = from + (1-from)*float64(f)
		repaint(o.popup.Canvas, o.ghost)
		if f >= 1 {
			o.settling = nil
			o.put(nil)
		}
	})
	o.settling = settle
	settle.Start()
}

// stopSettling stops a picture fading off the live popup.
func (o *popupOpening) stopSettling() {
	if o.settling != nil {
		o.settling.Stop()
		o.settling = nil
	}
}

// finish puts the popup's own drawing back at once: for a popup closing, or
// one shown again later.
func (o *popupOpening) finish() {
	if o.draw == nil {
		return
	}
	o.stopSettling()
	o.waiting = nil
	o.put(nil)
}

// showPicture grows the picture, the live controls under it keeping their
// final place, cut to the popup's part of the picture.
func (o *popupOpening) showPicture(p float32) {
	at := o.popup.Position()
	f := grownFrame(o.origin, o.end(), o.start, p)
	o.ghost.Move(f.pos.Subtract(at))
	resizeOnGPU(o.ghost, f.size)
	o.ghost.Translucency = grownTranslucency(p)
	k := f.size.Width / o.end().size.Width
	o.shadow.fit(f, at, k, 1-float32(o.ghost.Translucency))
	o.cut(f.grow(-o.picture.room * k))
	// Seen through the picture as it fades in, the controls would show at
	// their full size: they join once it is solid.
	o.clip.Hidden = p < popupFadeIn
}

// cut shows the live controls, in their own place, through the window area f,
// no further than the popup reaches.
func (o *popupOpening) cut(f popupBounds) {
	at, full := o.popup.Position(), o.popup.Size()
	left, top := max(f.pos.X, at.X), max(f.pos.Y, at.Y)
	right, bottom := min(f.pos.X+f.size.Width, at.X+full.Width), min(f.pos.Y+f.size.Height, at.Y+full.Height)
	clipAt := fyne.NewPos(left, top).Subtract(at)
	o.clip.Move(clipAt)
	o.clip.Resize(fyne.NewSize(max(0, right-left), max(0, bottom-top)))
	o.content.Move(fyne.Position{}.Subtract(clipAt))
}

// closing is the picture the closing motion shrinks, how far open it starts,
// and the share of its size it shrinks to. A picture still growing shrinks back
// from where it got to; otherwise the popup is read from the window as it
// shows. There may be none to be had.
func (o *popupOpening) closing(c fyne.Canvas, share float32) (picture popupPicture, from, start float32) {
	if share < 1 && o.picture.image != nil {
		return o.picture, share, o.start
	}
	at := popupBounds{o.popup.Position(), o.popup.Size()}
	o.rehome(c, at)
	if whole(c, at.pos, at.size) {
		picture = pictureFrom(c, c.Capture(), at, popupCorner())
	}
	// Part off the window: painted, if it is small enough.
	if picture.image == nil && share >= 1 && affordable(c, at.size) {
		picture = paintedPicture(c, o.popup)
	}
	return picture, 1, startScale(o.origin, at, o.fromControl)
}

// rehome aims the closing of the popup at end where the control that opened
// it shows now, or, when it is gone (a Save that closed its own form, a row
// the save rebuilt, a page left), at end's centre.
func (o *popupOpening) rehome(c fyne.Canvas, end popupBounds) {
	tracker, ok := c.(originTracker)
	if !ok || o.control == nil {
		return
	}
	if pos, size, showing := tracker.WorklogShowing(o.control); showing {
		if at, ok := inWindow(c, pos, size); ok {
			o.origin = at
			return
		}
	}
	o.origin, o.control, o.fromControl = centreDot(end), nil, false
}

// captureArea copies the area at pos and size out of what c shows now, or nil
// when any of it is off the canvas: a cut-off picture would be stretched.
func captureArea(c fyne.Canvas, pos fyne.Position, size fyne.Size) *image.RGBA {
	if !whole(c, pos, size) {
		return nil
	}
	x0, y0 := c.PixelCoordinateForPosition(pos)
	x1, y1 := c.PixelCoordinateForPosition(pos.Add(size))
	return copyPixels(c.Capture(), image.Rect(x0, y0, x1, y1), 0)
}

// whole says the area at pos and size is all on c.
func whole(c fyne.Canvas, pos fyne.Position, size fyne.Size) bool {
	if c == nil || size.Width <= 0 || size.Height <= 0 {
		return false
	}
	bounds := c.Size()
	return pos.X >= 0 && pos.Y >= 0 && pos.X+size.Width <= bounds.Width && pos.Y+size.Height <= bounds.Height
}

// copyPixels copies area out of shot, a picture of a whole window, with a clear
// margin of so many pixels round it, or nil when shot has not got all of it.
func copyPixels(shot image.Image, area image.Rectangle, margin int) *image.RGBA {
	if shot == nil || area.Empty() || !area.In(shot.Bounds()) {
		return nil
	}
	// What the window shows is solid, whatever alpha the screen's own buffer
	// is left holding: anything drawn part see-through (a hover fill, a soft
	// edge, a shadow) lowers it there. Copied as it stands, those parts of the
	// picture let the page show through, and came out too bright besides.
	picture := image.NewRGBA(image.Rect(0, 0, area.Dx()+2*margin, area.Dy()+2*margin))
	rowBytes := area.Dx() * 4
	rowAt := func(y int) []uint8 {
		start := picture.PixOffset(margin, margin+y)
		return picture.Pix[start : start+rowBytes]
	}
	copyRow := func(y int, from []uint8) {
		row := rowAt(y)
		copy(row, from)
		for x := 3; x < rowBytes; x += 4 {
			row[x] = 0xff
		}
	}
	switch s := shot.(type) {
	case interface{ WorklogRows() ([]uint8, int, int) }:
		// The app's own Fyne hands over the rows as read, bottom up.
		pix, width, height := s.WorklogRows()
		for y := 0; y < area.Dy(); y++ {
			start := ((height-1-(area.Min.Y+y))*width + area.Min.X) * 4
			copyRow(y, pix[start:start+rowBytes])
		}
	case *image.NRGBA:
		for y := 0; y < area.Dy(); y++ {
			start := s.PixOffset(area.Min.X, area.Min.Y+y)
			copyRow(y, s.Pix[start:start+rowBytes])
		}
	default:
		for y := 0; y < area.Dy(); y++ {
			row := rowAt(y)
			for x := 0; x < area.Dx(); x++ {
				r, g, b, _ := shot.At(area.Min.X+x, area.Min.Y+y).RGBA()
				row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = uint8(r>>8), uint8(g>>8), uint8(b>>8), 0xff
			}
		}
	}
	return picture
}
