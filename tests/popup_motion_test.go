package tests

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/shell"
)

// overlayField reads an exported field of Fyne's internal overlay container.
func overlayField(o fyne.CanvasObject, name string) any {
	return reflect.ValueOf(o).Elem().FieldByName(name).Interface()
}

type popupOriginCanvas struct {
	fyne.Canvas
	pos  fyne.Position
	size fyne.Size
}

func (c popupOriginCanvas) WorklogPopupOrigin() (fyne.Position, fyne.Size) {
	return c.pos, c.size
}

func TestPopupsExpandFromTheOpeningControl(t *testing.T) {
	a, driver := pressTestApp(t)
	w := a.NewWindow("t")
	defer w.Close()
	w.SetContent(widget.NewLabel("behind"))
	w.Resize(fyne.NewSize(900, 700))
	shell.ShowDialog(dialog.NewInformation("Saved", "Done.", w), w)
	driver.anims[len(driver.anims)-1].Tick(1)

	top := w.Canvas().Overlays().Top()
	popup := overlayField(top, "Content").(*widget.PopUp)
	backdrop := overlayField(top, "Background").(*fyne.Container)
	var shade *canvas.Rectangle
	var blur *canvas.Blur
	for _, o := range backdrop.Objects {
		switch x := o.(type) {
		case *canvas.Rectangle:
			shade = x
		case *canvas.Blur:
			blur = x
		}
	}
	final, full := popup.Position(), shade.FillColor
	radius := blur.Radius
	// The app's Fyne lets a blur fade (tools/patchfyne); its radius never
	// moves, since stepping it made the page behind pulse.
	clear := reflect.ValueOf(blur).Elem().FieldByName("Clear")
	if !clear.IsValid() {
		t.Fatal("the blur has no Clear: build against the patched Fyne")
	}
	if _, _, _, alpha := full.RGBA(); alpha == 0 {
		t.Fatal("the backdrop should end visible")
	}

	source := popupOriginCanvas{w.Canvas(), fyne.NewPos(29, 59), fyne.NewSize(64, 32)}
	contentSize := popup.Content.Size()
	anim := shell.AnimateOpening(source)
	if anim == nil || anim.Duration != 600*time.Millisecond {
		t.Fatal("a shown popup should expand over 600 ms")
	}
	// The picture is the popup with room for its shadow round it, and grows
	// evenly: its shape never changes, only its size and where its centre is.
	const room = 16
	whole := popup.Size().AddWidthHeight(2*room, 2*room)
	finalCentre := final.AddXY(popup.Size().Width/2, popup.Size().Height/2)
	sourceCentre := source.pos.AddXY(source.size.Width/2, source.size.Height/2)
	start := max(source.size.Width/popup.Size().Width, source.size.Height/popup.Size().Height)
	start = min(0.6, max(0.12, start))
	anim.Tick(0)
	painted := test.WidgetRenderer(popup).Objects()[0].(*fyne.Container)
	live, ghost := painted.Objects[0], painted.Objects[1].(*canvas.Image)
	frameAt := func(k float32, centre fyne.Position) {
		t.Helper()
		size := fyne.NewSize(whole.Width*k, whole.Height*k)
		at := final.Add(ghost.Position())
		if !near(ghost.Size().Width, size.Width) || !near(ghost.Size().Height, size.Height) ||
			!near(at.X+ghost.Size().Width/2, centre.X) || !near(at.Y+ghost.Size().Height/2, centre.Y) {
			t.Fatalf("picture at %v, size %v; want size %v centred on %v", at, ghost.Size(), size, centre)
		}
	}
	frameAt(start, sourceCentre)
	if ghost.Translucency != 1 || live.Visible() {
		t.Fatal("the picture should start see-through, with the live controls not yet under it")
	}
	if _, _, _, alpha := shade.FillColor.RGBA(); alpha != 0 {
		t.Fatal("the backdrop should start clear")
	}
	if clear.Float() != 1 || blur.Radius != radius {
		t.Fatalf("the blur should start faded out at its own radius: clear %v, radius %v of %v", clear.Float(), blur.Radius, radius)
	}
	anim.Tick(0.4) // half the growth phase
	frameAt(start+(1-start)*0.5, fyne.NewPos((sourceCentre.X+finalCentre.X)/2, (sourceCentre.Y+finalCentre.Y)/2))
	if ghost.Translucency != 0 || !live.Visible() {
		t.Fatal("half way, the picture should be solid, with the live controls under it taking clicks")
	}
	if popup.Content.Size() != contentSize || a.Driver().AbsolutePositionForObject(popup.Content) != final {
		t.Fatal("the live controls should keep their final size and place while the picture grows")
	}
	if c := clear.Float(); c <= 0 || c >= 1 || blur.Radius != radius {
		t.Fatalf("half way, the blur should be part faded at the same radius: clear %v, radius %v", c, blur.Radius)
	}
	// The gold edge is in the picture and scales with it. A line drawn round
	// the picture stepped by whole pixels on its own, and was seen to jerk.
	if edges := goldEdges(painted); edges != 0 {
		t.Fatalf("while it grows, no gold edge should be drawn round the one in the picture: %d are", edges)
	}
	if !edgedPicture(ghost.Image, room) {
		t.Fatal("the picture should carry the popup's gold edge")
	}
	// The live popup takes over while the picture fades off in place.
	anim.Tick(0.9)
	handoff := test.WidgetRenderer(popup).Objects()[0].(*fyne.Container)
	if len(handoff.Objects) != 4 || handoff.Objects[1] != popup.Content || !goldEdge(handoff.Objects[2]) || ghost.Translucency <= 0 || ghost.Translucency >= 1 {
		t.Fatal("the live popup should draw under the fading picture and its own gold edge")
	}
	anim.Tick(1)
	if clear.Float() != 0 {
		t.Fatal("the blur should end at full strength")
	}
	if popup.Position() != final || color.NRGBAModel.Convert(shade.FillColor) != color.NRGBAModel.Convert(full) {
		t.Fatal("the popup should end in place over the full backdrop")
	}
	if got := test.WidgetRenderer(popup).Objects(); len(got) != 3 || got[1] != popup.Content || !goldEdge(got[2]) {
		t.Fatal("the live content should be back in the popup's own renderer, under its gold edge")
	}

	// A notice opened after the event has no remaining input origin: it
	// grows from part size about its own centre.
	notice := shell.AnimateOpening(w.Canvas())
	notice.Tick(0)
	ghost = test.WidgetRenderer(popup).Objects()[0].(*fyne.Container).Objects[1].(*canvas.Image)
	frameAt(0.6, finalCentre)
	notice.Tick(1)
}

func near(a, b float32) bool { return a-b < 0.01 && b-a < 0.01 }

// goldEdge reports whether o is a popup's gold edge: an outline, no fill.
func goldEdge(o fyne.CanvasObject) bool {
	r, ok := o.(*canvas.Rectangle)
	if !ok || r.StrokeWidth <= 0 {
		return false
	}
	_, _, _, fill := r.FillColor.RGBA()
	return fill == 0
}

// goldish reports whether c leans gold: far more red than blue, as no grey
// does.
func goldish(c color.Color) bool {
	r, _, b, a := c.RGBA()
	return a > 0 && int(r>>8)-int(b>>8) > 40
}

// edgedPicture reports whether a popup's picture has its gold edge half way
// along the top, where the popup starts margin pixels in.
func edgedPicture(picture image.Image, margin int) bool {
	mid := picture.Bounds().Dx() / 2
	return goldish(picture.At(mid, margin)) || goldish(picture.At(mid, margin+1))
}

// pictureMargin is the clear margin, in pixels, round a picture copied from
// the window.
const pictureMargin = 2

// goldEdges counts the gold edges showing in o, through its containers.
func goldEdges(o fyne.CanvasObject) int {
	if o == nil || !o.Visible() {
		return 0
	}
	if c, ok := o.(*fyne.Container); ok {
		n := 0
		for _, child := range c.Objects {
			n += goldEdges(child)
		}
		return n
	}
	if goldEdge(o) {
		return 1
	}
	return 0
}

// The open popup's gold edge is drawn over its content, which brings its own
// rounded background (a dialog's), and the card, that background and the
// edge share one corner radius, so the edge reads as one rounded outline.
func TestPopupEdgeFollowsItsRoundedCard(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	defer w.Close()
	shell.FitScreen(w, widget.NewLabel("behind"))
	w.Resize(fyne.NewSize(900, 700))
	d := dialog.NewCustomWithoutButtons("Notice", widget.NewLabel("body"), w)
	shell.ShowDialog(d, w)
	popup := overlayField(w.Canvas().Overlays().Top(), "Content").(*widget.PopUp)
	popup.Refresh()
	got := test.WidgetRenderer(popup).Objects()
	if len(got) != 3 || !goldEdge(got[2]) {
		t.Fatalf("the popup should draw a gold edge over its content: %v", got)
	}
	card, edge := got[0].(*canvas.Rectangle), got[2].(*canvas.Rectangle)
	want := a.Settings().Theme().Size("dialogRadius")
	if card.CornerRadius != want || edge.CornerRadius != want {
		t.Fatalf("card corners %v and edge corners %v, want both %v, a dialog's", card.CornerRadius, edge.CornerRadius, want)
	}
	if edge.Position() != card.Position() || edge.Size() != card.Size() || card.StrokeWidth != 0 {
		t.Fatal("the edge should lie exactly over the card, which draws no stroke of its own")
	}
}

// Closing, the picture is read from the window with the popup's gold edge in
// it, which shrinks and fades with it: no second line is drawn over it to
// drift apart, and none is left standing on the control.
func TestClosingEdgeFadesWithThePicture(t *testing.T) {
	a, driver := pressTestApp(t)
	w := a.NewWindow("closing")
	defer w.Close()
	w.Resize(fyne.NewSize(900, 700))
	shell.FitScreen(w, widget.NewLabel("behind"))
	layer := w.Content().(*fyne.Container).Objects[1].(*fyne.Container)
	d := dialog.NewCustomWithoutButtons("Progress", widget.NewLabel("Loading"), w)
	shell.ShowDialog(d, w)
	driver.anims[len(driver.anims)-1].Tick(1)
	closing := shell.CloseDialog(d, w)
	if closing == nil {
		t.Fatal("closing should animate")
	}
	parts := func() (*canvas.Image, *canvas.Rectangle) {
		var ghost *canvas.Image
		var edge *canvas.Rectangle
		for _, o := range layer.Objects {
			switch x := o.(type) {
			case *canvas.Image:
				ghost = x
			case *canvas.Rectangle:
				if x.StrokeWidth > 0 {
					edge = x
				}
			}
		}
		return ghost, edge
	}
	closing.Tick(0.1)
	ghost, edge := parts()
	if ghost == nil || ghost.Translucency != 0 {
		t.Fatal("leaving, the picture should be solid")
	}
	if edge != nil {
		t.Fatal("no second gold edge should be drawn over the one in the picture")
	}
	if !edgedPicture(ghost.Image, pictureMargin) {
		t.Fatal("the picture should carry the popup's gold edge")
	}
	// Clear all round, so the edge blends into the page as the picture moves
	// between pixels rather than being cut off a pixel at a time.
	if _, _, _, alpha := ghost.Image.At(ghost.Image.Bounds().Dx()/2, 0).RGBA(); alpha != 0 {
		t.Fatal("the picture should keep a clear margin round the popup")
	}
	closing.Tick(0.85)
	if ghost, _ = parts(); ghost.Translucency <= 0.3 {
		t.Fatalf("near the control the picture, edge and all, should be fading: %v see-through", ghost.Translucency)
	}
	closing.Tick(0.98)
	if ghost, _ = parts(); ghost.Translucency != 1 {
		t.Fatal("the picture and its edge should be gone before the popup reaches the control")
	}
	closing.Tick(1)
	if len(layer.Objects) != 0 {
		t.Fatal("closing should leave nothing behind")
	}
}

// aheadCanvas is a canvas that can paint its next frame before showing it, as
// the app's Fyne does on the graphics card (tools/patchfyne).
type aheadCanvas struct {
	popupOriginCanvas
	painted *int
}

func (c aheadCanvas) WorklogPaintAhead() image.Image {
	*c.painted++
	return c.Capture()
}

// A popup is painted ahead by the graphics card, however large: a picture of
// the whole of it, gold edge and all, scales up from the control, and closing
// is the same backwards.
func TestLargePopupsScaleUpAsTheyScaleDown(t *testing.T) {
	a, driver := pressTestApp(t)
	w := a.NewWindow("large")
	defer w.Close()
	w.Resize(fyne.NewSize(1600, 1000))
	shell.FitScreen(w, widget.NewLabel("behind"))
	layer := w.Content().(*fyne.Container).Objects[1].(*fyne.Container)
	form := canvas.NewRectangle(color.NRGBA{R: 40, G: 40, B: 40, A: 255})
	form.SetMinSize(fyne.NewSize(1100, 700))
	d := dialog.NewCustomWithoutButtons("Editor", form, w)
	shell.ShowDialog(d, w)
	driver.anims[len(driver.anims)-1].Tick(1)
	popup := overlayField(w.Canvas().Overlays().Top(), "Content").(*widget.PopUp)
	painted := 0
	source := aheadCanvas{popupOriginCanvas{w.Canvas(), fyne.NewPos(40, 30), fyne.NewSize(120, 36)}, &painted}
	opening := shell.AnimateOpening(source)
	if painted != 1 {
		t.Fatalf("a popup should be painted ahead once, not %d times", painted)
	}
	surface := test.WidgetRenderer(popup).Objects()[0].(*fyne.Container)
	cast, ok := surface.Objects[0].(*canvas.Rectangle)
	if !ok || len(surface.Objects) != 3 {
		t.Fatalf("want the popup's shadow, its controls and its picture: %d things, %T first", len(surface.Objects), surface.Objects[0])
	}
	ghost := surface.Objects[2].(*canvas.Image)
	if !edgedPicture(ghost.Image, pictureMargin) {
		t.Fatal("the picture should carry the popup's gold edge")
	}
	final := popup.Position()
	size := popup.Size().AddWidthHeight(2*pictureMargin, 2*pictureMargin)
	opened := map[float32][2]float32{}
	for _, p := range []float32{0.25, 0.5, 0.75} {
		opening.Tick(p * 0.8)
		if !near(ghost.Size().Width/size.Width, ghost.Size().Height/size.Height) {
			t.Fatalf("the picture should keep the popup's shape: %v of %v", ghost.Size(), size)
		}
		margin := pictureMargin * ghost.Size().Width / size.Width
		if !near(cast.Position().X, ghost.Position().X+margin) || !near(cast.Size().Width, ghost.Size().Width-2*margin) || cast.Shadow.BlurRadius <= 0 {
			t.Fatal("the popup's shadow should grow with the card in its picture")
		}
		if edges := goldEdges(surface); edges != 0 {
			t.Fatalf("while it grows, no gold edge should be drawn round the one in the picture: %d are", edges)
		}
		opened[p] = [2]float32{final.X + ghost.Position().X, ghost.Size().Width}
	}
	opening.Tick(1)
	driver.anims[len(driver.anims)-1].Tick(1)
	if got := test.WidgetRenderer(popup).Objects(); len(got) != 3 || got[1] != popup.Content || !goldEdge(got[2]) {
		t.Fatal("the popup should draw itself once open, under its gold edge")
	}

	closing := shell.CloseDialog(d, w)
	if closing == nil || w.Canvas().Overlays().Top() != nil {
		t.Fatal("the popup should be hidden at once and its picture shrink")
	}
	var shrinking *canvas.Image
	for _, o := range layer.Objects {
		if image, ok := o.(*canvas.Image); ok {
			shrinking = image
		}
	}
	for _, p := range []float32{0.75, 0.5, 0.25} {
		closing.Tick(1 - p)
		if got := opened[p]; !near(shrinking.Position().X, got[0]) || !near(shrinking.Size().Width, got[1]) {
			t.Fatalf("closing at %v should stand where opening did: %v %v, want %v", p, shrinking.Position(), shrinking.Size(), got)
		}
	}
	closing.Tick(1)
	if len(layer.Objects) != 0 {
		t.Fatal("closing should leave nothing behind")
	}
	for _, object := range layer.Objects[:cap(layer.Objects)] {
		if object != nil {
			t.Fatal("the closing layer still holds a drawing after the animation")
		}
	}
}

// Closing hides the popup at once and fades a picture of it away over the page,
// leaving nothing behind once the motion ends.
func TestPopupsCloseFadingAway(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	shell.FitScreen(w, widget.NewLabel("behind"))
	w.Resize(fyne.NewSize(900, 700))
	layer := w.Content().(*fyne.Container).Objects[1].(*fyne.Container)

	d := dialog.NewCustomWithoutButtons("Editor", widget.NewLabel("Fields"), w)
	shell.ShowDialog(d, w)
	if w.Canvas().Overlays().Top() == nil {
		t.Fatal("the dialog should be open")
	}
	if anim := shell.CloseDialog(d, w); anim == nil {
		t.Fatal("closing a dialog shown with ShowDialog should animate")
	}
	if w.Canvas().Overlays().Top() != nil {
		t.Fatal("the dialog should be hidden at once, not after the motion")
	}
	if len(layer.Objects) != 0 {
		t.Fatal("the fading picture should be gone once the motion ends")
	}

	// A stock dialog's own OK closes it with the motion too.
	shell.ShowInformation("Saved", "Done.", w)
	var ok *widget.Button
	walkPopup(w.Canvas().Overlays().Top(), func(o fyne.CanvasObject) {
		if b, isButton := o.(*widget.Button); isButton && b.Text == "OK" {
			ok = b
		}
	})
	if ok == nil {
		t.Fatal("the information dialog has no OK")
	}
	test.Tap(ok)
	if w.Canvas().Overlays().Top() != nil || len(layer.Objects) != 0 {
		t.Fatal("OK should close the dialog and leave nothing behind")
	}
}

// A popup opened while another closes stays open: closing must not take the
// popups above it down with it, as hiding late would.
func TestClosingAPopupKeepsTheOneOpenedNext(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	shell.FitScreen(w, widget.NewLabel("behind"))
	w.Resize(fyne.NewSize(900, 700))
	list := dialog.NewCustomWithoutButtons("Pending work", widget.NewLabel("choices"), w)
	shell.ShowDialog(list, w)
	shell.CloseDialog(list, w)
	editor := dialog.NewCustomWithoutButtons("Editor", widget.NewLabel("form"), w)
	shell.ShowDialog(editor, w)
	if len(w.Canvas().Overlays().List()) != 1 {
		t.Fatal("the editor opened after the list should stay open")
	}
}

func TestCancelSpinnerClosesOverItsEditor(t *testing.T) {
	a, driver := pressTestApp(t)
	w := a.NewWindow("editor")
	defer w.Close()
	shell.FitScreen(w, widget.NewLabel("behind"))
	w.Resize(fyne.NewSize(900, 700))
	finishOpening := func() {
		driver.anims[len(driver.anims)-1].Tick(1)
		driver.anims[len(driver.anims)-1].Tick(1)
	}
	shell.ShowDialog(dialog.NewCustomWithoutButtons("Editor", widget.NewLabel("Remarks"), w), w)
	finishOpening()
	editor := w.Canvas().Overlays().Top()
	ui := &shell.UI{Win: w}
	_, stop := ui.CancelSpinner("Asking the AI", func() {})
	finishOpening()
	stop()
	if w.Canvas().Overlays().Top() != editor {
		t.Fatal("the editor should be interactive as soon as the spinner closes")
	}
	objects := test.WidgetRenderer(editor.(fyne.Widget)).Objects()
	layer, ok := objects[len(objects)-1].(*fyne.Container)
	if !ok || len(layer.Objects) == 0 {
		t.Fatal("the closing picture should be in front of the editor")
	}
	ghost := layer.Objects[len(layer.Objects)-1].(*canvas.Image)
	full := ghost.Size().Width
	closing := driver.anims[len(driver.anims)-1]
	closing.Tick(.5)
	if ghost.Size().Width >= full {
		t.Fatal("the spinner picture should shrink away")
	}
	closing.Tick(1)
	if len(layer.Objects) != 0 {
		t.Fatal("the closing picture should clear from the editor")
	}
}

func TestClosingDuringExpansionUsesTheVisibleSurface(t *testing.T) {
	a, driver := pressTestApp(t)
	w := a.NewWindow("interrupted opening")
	defer w.Close()
	w.Resize(fyne.NewSize(900, 700))
	shell.FitScreen(w, widget.NewLabel("behind"))
	layer := w.Content().(*fyne.Container).Objects[1].(*fyne.Container)
	d := dialog.NewCustomWithoutButtons("Progress", widget.NewLabel("Loading"), w)
	shell.ShowDialog(d, w)
	opening := driver.anims[len(driver.anims)-1]
	opening.Tick(0.4)
	overlay := w.Canvas().Overlays().Top()
	popup := overlayField(overlay, "Content").(*widget.PopUp)
	surface := test.WidgetRenderer(popup).Objects()[0].(*fyne.Container).Objects[1]
	wantPos, wantSize := popup.Position().Add(surface.Position()), surface.Size()
	wantShade := overlayField(overlay, "Background").(*fyne.Container).Objects[1].(*canvas.Rectangle).FillColor
	closing := shell.CloseDialog(d, w)
	if closing == nil || w.Canvas().Overlays().Top() != nil {
		t.Fatal("an interrupted popup should close immediately and animate from its visible bounds")
	}
	// The picture it was growing as, its gold edge in it.
	var ghost *canvas.Image
	var edge *canvas.Rectangle
	for _, o := range layer.Objects {
		switch x := o.(type) {
		case *canvas.Image:
			ghost = x
		case *canvas.Rectangle:
			if x.StrokeWidth > 0 {
				edge = x
			}
		}
	}
	if ghost == nil || ghost.Position() != wantPos || ghost.Size() != wantSize || layer.Objects[1].(*canvas.Rectangle).FillColor != wantShade {
		t.Fatal("the closing frame should match the partially expanded surface and backdrop")
	}
	if edge != nil || !edgedPicture(ghost.Image, 16) {
		t.Fatal("the closing popup should keep the gold edge in its picture, and no other")
	}
	closing.Tick(1)
	if len(layer.Objects) != 0 || test.WidgetRenderer(popup).Objects()[1] != popup.Content {
		t.Fatal("closing should remove the picture and restore the reusable popup")
	}
}

// Every popup goes through the motion: Fyne's dialog.Show functions skip it,
// each popup the code builds is shown by ShowDialog (or the stock variants) or
// followed by AnimateOpening, and dialogs and popups are closed by CloseDialog
// or ClosePopUp rather than their own Hide.
func TestPopupsOpenThroughTheMotion(t *testing.T) {
	stockShow := regexp.MustCompile(`\bdialog\.Show\w*\(`)
	built := regexp.MustCompile(`\bdialog\.New\w*\(|\bwidget\.NewModalPopUp\(`)
	opened := regexp.MustCompile(`\b(ShowDialog|ShowStockDialog|AnimateStockDialog|AnimateOpening)\(`)
	plainHide := regexp.MustCompile(`(^|[^.\w])(d|popup|pop)\.Hide\b`)
	files := []string{filepath.Join("..", "main.go")}
	_ = filepath.WalkDir(filepath.Join("..", "internal"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") {
			files = append(files, path)
		}
		return err
	})
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var code []string
		for _, line := range strings.Split(string(raw), "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "//") {
				code = append(code, line)
			}
		}
		src := strings.Join(code, "\n")
		if stockShow.MatchString(src) {
			t.Errorf("%s opens a popup with Fyne's dialog.Show, which skips the opening motion; use shell.ShowDialog, ShowInformation or ShowError", path)
		}
		if n, m := len(built.FindAllString(src, -1)), len(opened.FindAllString(src, -1)); n > m {
			t.Errorf("%s builds %d popups but opens %d through shell.ShowDialog or shell.AnimateOpening", path, n, m)
		}
		if strings.HasSuffix(filepath.ToSlash(path), "shell/popup_motion.go") {
			continue // where the closing motion calls the real Hide
		}
		for _, line := range code {
			if plainHide.MatchString(line) {
				t.Errorf("%s hides a popup without the closing motion; use shell.CloseDialog or shell.ClosePopUp: %s", path, strings.TrimSpace(line))
			}
		}
	}
}
