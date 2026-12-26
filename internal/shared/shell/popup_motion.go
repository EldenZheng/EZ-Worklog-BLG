package shell

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"reflect"
	"slices"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/widgets"
)

// A popup grows out of the control that opened it while the backdrop dims, and
// closing shrinks it back into that control while the backdrop clears (see
// popup_opening.go).
//
// Closing works on a picture of the popup: the popup is hidden at once, and the
// picture shrinks over the window's content or the popup underneath it.
// Hiding at once matters: Fyne hides a popup by dropping it and everything
// opened above it, so a popup kept on screen to animate would take with it
// whatever opened next, such as the editor a list popup opens.
//
// Open popups with ShowDialog (or ShowStockDialog, ShowInformation, ShowError),
// close them with CloseDialog or ClosePopUp, and call AnimateOpening straight
// after showing and placing a widget.PopUp. tests/popup_motion_test.go fails on
// code that opens or closes one some other way.

// Opening and closing each take one transition. Keyboard dismissal uses its
// first part for the button press.
const (
	popupOpenTime  = widgets.MotionTime
	popupCloseTime = widgets.MotionTime
	popupGrowth    = 0.8 // the rest of opening fades the picture into the live popup
	// popupPressHold is how long a popup closed by its own button stands
	// before it goes: the time a pressed button takes to shrink.
	popupPressHold = time.Duration(float64(widgets.ButtonPressDuration) * widgets.ButtonPressCompression)
)

// closeCurve paces a closing popup: it leaves gently and speeds up into the
// control, never crawling at the small end the way an ease-out would.
func closeCurve(p float32) float32 { return p * (0.35 + 0.65*p) }

// closingOpacity is how solid a closing popup is, fade of the way closed:
// solid as it leaves, then dissolving as it nears the control, gone just
// before it gets there.
func closingOpacity(fade float32) float32 {
	const from, to = 0.35, 0.9
	switch {
	case fade <= from:
		return 1
	case fade >= to:
		return 0
	}
	x := (fade - from) / (to - from)
	return 1 - x*x*(3-2*x)
}

// easeOutCubic slows into place more gently than Fyne's own ease-out.
func easeOutCubic(p float32) float32 {
	q := 1 - p
	return 1 - q*q*q
}

// EaseInOutCubic starts and ends gently, fastest in the middle.
func EaseInOutCubic(p float32) float32 {
	if p < 0.5 {
		return 4 * p * p * p
	}
	q := -2*p + 2
	return 1 - q*q*q/2
}

// popupMotion is what an open popup's closing needs from its opening: the
// backdrop at full strength, the opening, if it is still running, and how far
// it has got.
type popupMotion struct {
	blurRadius     float32
	shade          color.NRGBA
	modal          bool
	opening        *fyne.Animation
	grow           *popupOpening
	share          float32
	pressed        fyne.CanvasObject
	restorePresses func()
}

var (
	motions      = map[*widget.PopUp]*popupMotion{}
	dialogPopups = map[dialog.Dialog]*widget.PopUp{}
)

func animationsOn() bool { return fyne.CurrentApp().Settings().ShowAnimations() }

// ShowDialog shows d over win and animates it in. Close it with CloseDialog.
func ShowDialog(d dialog.Dialog, win fyne.Window) {
	FinishDropdownClosings()
	d.Show()
	if popup := topPopUp(win.Canvas()); popup != nil && AnimateOpening(win.Canvas()) != nil {
		dialogPopups[d] = popup
	}
}

// ShowStockDialog is ShowDialog for a dialog Fyne builds whole, whose own
// buttons close it. dismiss names those buttons, so they close it with the
// motion too.
func ShowStockDialog(d dialog.Dialog, win fyne.Window, dismiss ...string) {
	FinishDropdownClosings()
	d.Show()
	AnimateStockDialog(win, dismiss...)
}

// AnimateStockDialog animates in the stock dialog just shown on win, as
// ShowStockDialog does, for one that has to be shown some other way.
func AnimateStockDialog(win fyne.Window, dismiss ...string) {
	c := win.Canvas()
	popup := topPopUp(c)
	if popup == nil {
		return
	}
	names := map[string]bool{}
	for _, name := range dismiss {
		names[name] = true
	}
	eachButton(popup, func(b *widget.Button) {
		if !names[b.Text] || b.OnTapped == nil {
			return
		}
		press := b.OnTapped
		b.OnTapped = func() { closeAround(c, popup, press) }
	})
	AnimateOpening(c)
}

// A dismissal runs immediately, before the native button animation paints its
// first frame. Remember which action was pressed so the closing picture can
// finish that button's feedback without delaying writes or the next popup.
func (m *popupMotion) trackPresses(content fyne.CanvasObject) {
	if m.restorePresses != nil {
		m.restorePresses()
	}
	var restores []func()
	eachPopupButton(content, func(button *widget.Button, control fyne.CanvasObject) {
		if button.OnTapped == nil {
			return
		}
		action := button.OnTapped
		restores = append(restores, func() { button.OnTapped = action })
		button.OnTapped = func() {
			m.pressed = control
			defer func() { m.pressed = nil }()
			action()
		}
	})
	m.restorePresses = func() {
		for _, restore := range restores {
			restore()
		}
		m.restorePresses = nil
	}
}

// ShowInformation is dialog.ShowInformation with the motion.
func ShowInformation(title, message string, win fyne.Window) {
	ShowStockDialog(dialog.NewInformation(title, message, win), win, "OK")
}

// ShowError is dialog.ShowError with the motion.
func ShowError(err error, win fyne.Window) {
	ShowStockDialog(dialog.NewError(err, win), win, "OK")
}

// CloseDialog hides d, shown with ShowDialog, and plays the closing motion. It
// returns the closing animation, or nil when there is none.
func CloseDialog(d dialog.Dialog, win fyne.Window) *fyne.Animation {
	popup := dialogPopups[d]
	delete(dialogPopups, d)
	if popup == nil {
		d.Hide()
		return nil
	}
	return closeAround(win.Canvas(), popup, d.Hide)
}

// ClosePopUp hides p and plays the closing motion.
func ClosePopUp(p *widget.PopUp) *fyne.Animation {
	return closeAround(p.Canvas, p, p.Hide)
}

// AnimateOpening plays the opening motion on the popup shown last on c, ending
// where it stands now. It returns the animation, already started, or nil when
// there is no popup or animations are switched off. Fyne's test driver runs an
// animation straight to its end, so tests see the popup in place.
func AnimateOpening(c fyne.Canvas) *fyne.Animation {
	if c == nil {
		return nil
	}
	top := c.Overlays().Top()
	popup := topPopUp(c)
	if popup == nil {
		return nil
	}
	// Edged in gold before its picture is painted, so the picture has it.
	outlinePopUp(popup)
	if !animationsOn() {
		return nil
	}
	if old := motions[popup]; old != nil {
		if old.opening != nil {
			old.opening.Stop()
		}
		old.restorePresses()
		old.grow.finish()
	}
	blur, shade := overlayBackdrop(top)
	m := &popupMotion{grow: newPopupOpening(c, popup)}
	m.trackPresses(popup)
	if blur != nil {
		m.blurRadius, m.modal = blur.Radius, true
	}
	if shade != nil {
		m.shade, m.modal = color.NRGBAModel.Convert(shade.FillColor).(color.NRGBA), true
	}
	// The blur keeps its radius and fades in from sharp (see setBlurClear).
	// Ramping the radius instead stepped between kernels of 1, 3 and 5
	// samples, and the page behind seemed to pulse as the popup opened.
	step := func(progress float32) {
		p := min(1, progress/popupGrowth)
		fade := max(0, (progress-popupGrowth)/(1-popupGrowth))
		if progress >= 1 {
			fade = 1
			m.opening = nil
		}
		previous := m.share
		m.share = p
		if blur != nil && (previous != p || progress == 0) {
			setBlurClear(blur, 1-p)
		}
		if shade != nil && (previous != p || progress == 0) {
			shade.FillColor = fadeTo(m.shade, p)
			shade.Refresh()
		}
		m.grow.show(p, fade)
	}
	// The first frame is the start, not the popup already in place.
	step(0)
	opening := fyne.NewAnimation(popupOpenTime, step)
	opening.Curve = func(p float32) float32 {
		if p < popupGrowth {
			return popupGrowth * easeOutCubic(p/popupGrowth)
		}
		return p
	}
	m.opening = opening
	motions[popup] = m
	opening.Start()
	return opening
}

// dropTime is how long a drop-down takes to unfold or fold.
const dropTime = widgets.MotionTime

var dropdownOpening = map[*widget.PopUp]*fyne.Animation{}
var dropdownClosing = map[*widget.PopUp]*fyne.Animation{}

// dropdownBottoms holds the bottom edge of each drop-down that opens upward,
// above what opened it: such a drop-down grows and shrinks from that edge.
var dropdownBottoms = map[*widget.PopUp]float32{}

// OpenUpward pins p's bottom edge at bottom while it unfolds and folds, for a
// drop-down with no room below what opened it.
func OpenUpward(p *widget.PopUp, bottom float32) { dropdownBottoms[p] = bottom }

// keepBottom moves an upward drop-down so its bottom edge stays put as its
// height changes.
func keepBottom(p *widget.PopUp) {
	if bottom, ok := dropdownBottoms[p]; ok {
		p.Move(fyne.NewPos(p.Position().X, bottom-p.Size().Height))
	}
}

// Complete old folds before adding an overlay: hiding an old Fyne popup later
// would also remove any new overlay opened above it.
func FinishDropdownClosings() {
	for p, a := range dropdownClosing {
		a.Stop()
		delete(dropdownClosing, p)
		delete(dropdownBottoms, p)
		p.Hide()
	}
}

// UnfoldPopUp opens p, a drop-down already shown at its place, down from its top
// edge to size, uncovering r, its content, as it goes. r must have Fold set.
func UnfoldPopUp(p *widget.PopUp, r *Reveal, size fyne.Size) *fyne.Animation {
	step := func(share float32) {
		r.SetShare(share)
		p.Resize(fyne.NewSize(size.Width, size.Height*share))
		keepBottom(p)
	}
	if !animationsOn() {
		step(1)
		return nil
	}
	step(0)
	var anim *fyne.Animation
	anim = fyne.NewAnimation(dropTime, func(share float32) {
		if dropdownOpening[p] != anim {
			return
		}
		step(share)
		if share >= 1 {
			delete(dropdownOpening, p)
		}
	})
	anim.Curve = easeOutQuart
	dropdownOpening[p] = anim
	anim.Start()
	return anim
}

// FoldPopUp folds a drop-down opened by UnfoldPopUp back up into its top edge
// and hides it.
func FoldPopUp(p *widget.PopUp, r *Reveal) *fyne.Animation {
	if a := dropdownOpening[p]; a != nil {
		a.Stop()
		delete(dropdownOpening, p)
	}
	size := p.Size()
	if r == nil || !animationsOn() {
		delete(dropdownBottoms, p)
		p.Hide()
		return nil
	}
	startShare := r.Share()
	var anim *fyne.Animation
	anim = fyne.NewAnimation(dropTime, func(done float32) {
		if dropdownClosing[p] != anim {
			return
		}
		share := 1 - done
		r.SetShare(startShare * share)
		p.Resize(fyne.NewSize(size.Width, size.Height*share))
		keepBottom(p)
		if done >= 1 {
			delete(dropdownClosing, p)
			delete(dropdownBottoms, p)
			p.Hide()
		}
	})
	anim.Curve = easeOutQuart
	dropdownClosing[p] = anim
	anim.Start()
	return anim
}

// closeAround runs hide, which takes popup off c, with the closing motion: a
// picture of the popup as it looks now shrinks back into the control that
// opened it.
//
// A popup closing under another (an editor whose push result shows over it)
// goes without the motion: a picture read from the window would show the one
// on top. Fyne takes every overlay above the one it removes; the modal
// popups among them are put back.
func closeAround(c fyne.Canvas, popup *widget.PopUp, hide func()) *fyne.Animation {
	m := motions[popup]
	delete(motions, popup)
	layer := motionLayer(c)
	if m != nil {
		if m.opening != nil {
			m.opening.Stop()
		}
		m.restorePresses()
	}
	if above := modalPopupsAbove(c, popup); len(above) > 0 {
		if m != nil {
			m.grow.finish()
		}
		hide()
		for _, o := range above {
			c.Overlays().Add(o)
		}
		return nil
	}
	if m == nil || layer == nil || !animationsOn() || !popup.Visible() {
		if m != nil {
			m.grow.finish() // a reusable popup draws itself next time
		}
		hide()
		return nil
	}
	backdropShare := m.share
	// What shows now, read before it goes: a picture still growing shrinks
	// back from where it got to.
	shot, share, start := m.grow.closing(c, m.share)
	picture, end := shot.image, shot.frame
	var press *closingButtonPress
	if share == 1 {
		press = captureClosingPress(c, end.pos, picture, m.pressed)
	}
	m.grow.finish()
	hide()
	if picture == nil || popup.Visible() {
		return nil // nothing to show, or it did not close after all
	}
	// A nested popup must shrink above the editor that opened it. Keep the
	// picture on that overlay so the editor stays the active input surface.
	if parent, ok := c.Overlays().Top().(interface{ WorklogClosingLayer() *fyne.Container }); ok {
		layer = parent.WorklogClosingLayer()
	}
	ghost := newPopupPicture(picture)
	shadow := newPopupShadow(popup, shot)
	// A picture caught still fading in starts as see-through as it was.
	solid := 1 - float32(grownTranslucency(share))
	parts := []fyne.CanvasObject{ghost}
	if shadow != nil {
		parts = []fyne.CanvasObject{shadow.rect, ghost}
	}
	if press != nil {
		parts = append(parts, press.image)
	}
	var blur *canvas.Blur
	var shade *canvas.Rectangle
	if m.modal {
		blur = canvas.NewBlur(max(0.5, m.blurRadius))
		setBlurClear(blur, 1-backdropShare)
		shade = canvas.NewRectangle(fadeTo(m.shade, backdropShare))
		blur.Resize(layer.Size())
		shade.Resize(layer.Size())
		parts = append([]fyne.CanvasObject{blur, shade}, parts...)
	}
	// frame places the picture fade of the way closed, 0 to 1, and returns
	// where its top left is with the share of full size it is drawn at.
	frame := func(fade float32) (fyne.Position, float32) {
		s := share * (1 - fade)
		f := grownFrame(m.grow.origin, end, start, s)
		ghost.Move(f.pos)
		resizeOnGPU(ghost, f.size)
		shown := solid * closingOpacity(fade)
		ghost.Translucency = float64(1 - shown)
		k := f.size.Width / end.size.Width
		shadow.fit(f, fyne.Position{}, k, shown)
		return f.pos, k
	}
	frame(0)
	layer.Objects = append(layer.Objects, parts...)
	layer.Refresh()
	step := func(fade float32) (fyne.Position, float32) {
		at, k := frame(fade)
		repaint(c, ghost)
		if blur != nil {
			// The same radius throughout, fading back to sharp, as on opening.
			setBlurClear(blur, 1-backdropShare*(1-fade))
			shade.FillColor = fadeTo(m.shade, backdropShare*(1-fade))
			shade.Refresh()
		}
		if fade == 1 {
			layer.Objects = slices.DeleteFunc(layer.Objects, func(o fyne.CanvasObject) bool { return slices.Contains(parts, o) })
			layer.Refresh()
		}
		return at, k
	}
	if press != nil && press.shrunk < 1 {
		// The button shrank under the pointer before the click was let go, so
		// the press has been seen: the popup goes at once, as it always does,
		// and the button springs back on the way. Steady, because closing
		// usually redraws the page behind and holds up the first frames.
		feedback := widgets.NewSteady(popupCloseTime, func(p float32) {
			fade, q := closeCurve(p), 1-p
			back := press.shrunk + (1-press.shrunk)*(1-q*q*q)
			at, k := step(fade)
			press.paint(at, k, back/press.shrunk, ghost.Translucency)
		})
		feedback.Start()
		return feedback.Animation()
	}
	if press != nil {
		// Closed from the keyboard, the button has not moved yet. The popup
		// holds, solid, for as long as a button takes to shrink, so the press
		// is seen; then it shrinks away, the button's return riding with it.
		hold := float32(popupPressHold) / float32(popupCloseTime)
		feedback := widgets.NewSteady(popupCloseTime, func(p float32) {
			if p < hold {
				press.paint(end.pos, 1, widgets.ButtonPressScale(1, widgets.ButtonPressCompression*p/hold), 0)
				return
			}
			out := (p - hold) / (1 - hold)
			fade := closeCurve(out)
			scale := widgets.ButtonPressScale(1, widgets.ButtonPressCompression+(1-widgets.ButtonPressCompression)*out)
			at, k := step(fade)
			press.paint(at, k, scale, ghost.Translucency)
		})
		feedback.Start()
		return feedback.Animation()
	}
	anim := fyne.NewAnimation(popupCloseTime, func(p float32) { step(p) })
	anim.Curve = closeCurve
	anim.Start()
	return anim
}

type closingButtonPress struct {
	image *canvas.Image
	pos   fyne.Position // relative to the popup's picture
	size  fyne.Size
	// shrunk is how far the button was already shrunk in the picture: under 1
	// when the pointer went down on it, 1 when it was pressed from the keyboard.
	shrunk float32
}

// Copy just the clicked button out of the closing picture, whose top left is
// at picturePos, then fill its place with the surrounding surface. It can now
// compress as a separate painted layer while the real popup has already
// closed safely.
func captureClosingPress(c fyne.Canvas, picturePos fyne.Position, picture *image.RGBA, control fyne.CanvasObject) *closingButtonPress {
	if picture == nil || control == nil {
		return nil
	}
	pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(control)
	size := control.Size()
	pixels := pixelScale(c)
	at := pos.Subtract(picturePos)
	area := image.Rect(int(at.X*pixels+0.5), int(at.Y*pixels+0.5), int((at.X+size.Width)*pixels+0.5), int((at.Y+size.Height)*pixels+0.5))
	if area.Empty() || !area.In(picture.Bounds()) {
		return nil
	}
	part := image.NewRGBA(image.Rect(0, 0, area.Dx(), area.Dy()))
	draw.Draw(part, part.Bounds(), picture, area.Min, draw.Src)
	surface := picture.At(area.Min.X, area.Min.Y)
	draw.Draw(picture, area, image.NewUniform(surface), image.Point{}, draw.Src)
	// Only the button shrinks, not the square of popup round it: cut the
	// picture to the button's rounded shape, or its corners showed as a
	// square box sinking inside the popup.
	if button := popupButton(control); button != nil {
		radius := min(button.Theme().Size(theme.SizeNameButtonRadius), min(size.Width, size.Height)/2)
		clearCorners(part, int(radius*pixels+0.5))
	}
	paint := newPopupPicture(part)
	press := &closingButtonPress{image: paint, pos: at, size: size, shrunk: 1}
	// Only the app's own build of Fyne shrinks a button under the pointer and
	// can say how far.
	if button := popupButton(control); button != nil {
		if pressed, ok := any(button).(interface{ WorklogPressScale() float32 }); ok {
			if s := pressed.WorklogPressScale(); s > 0.5 && s < 0.995 {
				press.shrunk = s
			}
		}
	}
	press.paint(picturePos, 1, 1, 0)
	return press
}

// paint draws the button's picture at scale about its centre, in a popup
// picture whose top left stands at picturePos, drawn at k of its full size,
// with the picture's translucency.
func (b *closingButtonPress) paint(picturePos fyne.Position, k, scale float32, translucency float64) {
	size := fyne.NewSize(b.size.Width*k*scale, b.size.Height*k*scale)
	centre := picturePos.AddXY((b.pos.X+b.size.Width/2)*k, (b.pos.Y+b.size.Height/2)*k)
	resizeOnGPU(b.image, size)
	b.image.Move(centre.SubtractXY(size.Width/2, size.Height/2))
	b.image.Translucency = translucency
	b.image.Refresh()
}

// clearCorners makes the pixels outside a rounded rectangle's corners of the
// given radius transparent: they are the backdrop, not the popup. Those the
// rounding crosses are left part see-through.
func clearCorners(img draw.Image, radius int) {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	r := float64(radius)
	for y := 0; y < radius && y < h; y++ {
		for x := 0; x < radius && x < w; x++ {
			dx, dy := r-float64(x)-0.5, r-float64(y)-0.5
			inside := r + 0.5 - math.Sqrt(dx*dx+dy*dy)
			if inside >= 1 {
				continue
			}
			for _, p := range [][2]int{{x, y}, {w - 1 - x, y}, {x, h - 1 - y}, {w - 1 - x, h - 1 - y}} {
				at := bounds.Min.Add(image.Pt(p[0], p[1]))
				c := color.NRGBAModel.Convert(img.At(at.X, at.Y)).(color.NRGBA)
				img.Set(at.X, at.Y, fadeTo(c, float32(max(0, inside))))
			}
		}
	}
}

func fadeTo(full color.NRGBA, p float32) color.NRGBA {
	full.A = uint8(float32(full.A) * p)
	return full
}

// topPopUp is the popup on top of c, if the top overlay is one.
// modalPopupsAbove lists, bottom to top, the overlays of modal popups shown
// over popup on c. A drop-down open above it is left to close with it.
func modalPopupsAbove(c fyne.Canvas, popup *widget.PopUp) []fyne.CanvasObject {
	if c == nil {
		return nil
	}
	list := c.Overlays().List()
	for i, o := range list {
		if overlayContent(o) != popup {
			continue
		}
		var above []fyne.CanvasObject
		for _, o := range list[i+1:] {
			if _, ok := overlayContent(o).(*widget.PopUp); ok {
				if blur, shade := overlayBackdrop(o); blur != nil || shade != nil {
					above = append(above, o)
				}
			}
		}
		return above
	}
	return nil
}

func topPopUp(c fyne.Canvas) *widget.PopUp {
	if c == nil {
		return nil
	}
	popup, _ := overlayContent(c.Overlays().Top()).(*widget.PopUp)
	return popup
}

// eachButton visits the buttons in a popup, through the containers, theme
// overrides and popups that hold them.
func eachButton(o fyne.CanvasObject, visit func(*widget.Button)) {
	eachPopupButton(o, func(button *widget.Button, _ fyne.CanvasObject) { visit(button) })
}

func eachPopupButton(o fyne.CanvasObject, visit func(*widget.Button, fyne.CanvasObject)) {
	if b := popupButton(o); b != nil {
		visit(b, o)
		return
	}
	switch x := o.(type) {
	case *fyne.Container:
		for _, child := range x.Objects {
			eachPopupButton(child, visit)
		}
	case *container.ThemeOverride:
		eachPopupButton(x.Content, visit)
	case *container.Scroll:
		// A popup too tall for the window scrolls (FitPopup), buttons and all.
		eachPopupButton(x.Content, visit)
	case *widget.PopUp:
		eachPopupButton(x.Content, visit)
	default:
		if content := overlayContent(o); content != nil {
			eachPopupButton(content, visit)
		}
	}
}

// Extended buttons retain their original handlers while sharing this policy.
func popupButton(o fyne.CanvasObject) *widget.Button {
	if button, ok := o.(*widget.Button); ok {
		return button
	}
	v := reflect.ValueOf(o)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil
	}
	field := v.Elem().FieldByName("Button")
	if field.IsValid() && field.CanAddr() && field.Addr().CanInterface() {
		button, _ := field.Addr().Interface().(*widget.Button)
		return button
	}
	return nil
}

// setBlurClear fades b toward the sharp page: 0 is the full blur, 1 none. The
// app's own build of Fyne adds Clear to the blur (tools/patchfyne); a stock
// Fyne has no such field, and its blur stays as it is.
func setBlurClear(b *canvas.Blur, clear float32) {
	f := reflect.ValueOf(b).Elem().FieldByName("Clear")
	if !f.IsValid() || !f.CanSet() || f.Kind() != reflect.Float32 {
		return
	}
	f.SetFloat(float64(clear))
	b.Refresh()
}

// overlayBackdrop finds the blur and the shade a modal popup lays over the
// window. Fyne keeps them in its OverlayContainer's exported Background field,
// as a blur under a rectangle; anything else is left alone.
func overlayBackdrop(o fyne.CanvasObject) (*canvas.Blur, *canvas.Rectangle) {
	v := reflect.ValueOf(o)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		return nil, nil
	}
	f := v.Elem().FieldByName("Background")
	if !f.IsValid() || !f.CanInterface() {
		return nil, nil
	}
	box, ok := f.Interface().(*fyne.Container)
	if !ok || box == nil {
		return nil, nil
	}
	var blur *canvas.Blur
	var shade *canvas.Rectangle
	for _, child := range box.Objects {
		switch c := child.(type) {
		case *canvas.Blur:
			blur = c
		case *canvas.Rectangle:
			shade = c
		}
	}
	return blur, shade
}
