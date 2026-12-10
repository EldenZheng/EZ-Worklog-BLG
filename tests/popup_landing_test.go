package tests

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/projects"
	"worklog/internal/shared/shell"
)

// A drop-down's gold outline wraps the part of it that shows as it unfolds,
// its foot moving down with the menu, rather than being cut away with the
// options and appearing whole at the end.
func TestDropdownOutlineFollowsTheUnfold(t *testing.T) {
	a, driver := pressTestApp(t)
	w := a.NewWindow("drop-down")
	defer w.Close()
	w.Resize(fyne.NewSize(800, 600))
	pick := shell.NewGoldSelect([]string{"Week", "Sprint", "Month"}, func(string) {})
	pick.SetSelected("Sprint")
	shell.FitScreen(w, container.NewVBox(container.NewHBox(pick), widget.NewLabel("behind")))
	test.Tap(pick)
	defer shell.FinishDropdownClosings()
	if len(driver.anims) == 0 {
		t.Fatal("the menu should unfold")
	}
	unfold := driver.anims[len(driver.anims)-1]
	reveal, ok := pick.Popup.Content.(*shell.Reveal)
	if !ok || reveal.Frame == nil {
		t.Fatal("the menu should be a reveal framed by its outline")
	}
	outline := reveal.Frame.(*canvas.Rectangle)
	if outline.StrokeWidth <= 0 {
		t.Fatal("the frame should be the gold outline")
	}
	for _, share := range []float32{0.3, 0.6, 0.9} {
		unfold.Tick(share)
		shown := pick.Popup.Size().Height
		if !near(outline.Size().Height, shown) || outline.Position().Y != 0 {
			t.Fatalf("at %v the outline should wrap the %v that shows, not %v", share, shown, outline.Size().Height)
		}
		if objs := test.WidgetRenderer(reveal).Objects(); len(objs) != 2 || objs[0] != outline {
			t.Fatalf("at %v the outline should be drawn under the options, uncut: %v", share, objs)
		}
	}
	unfold.Tick(1)
	if !near(outline.Size().Height, pick.Popup.Size().Height) {
		t.Fatal("unfolded, the outline should wrap the whole menu")
	}
}

// A popup's picture fades off the live popup once it lands rather than
// vanishing in one frame: whatever changed since it was painted (a caption that
// came in, a field that took the focus) then eases in instead of jumping. The
// popup's own gold edge is under the picture's: over it, the line would brighten
// as the popup landed.
func TestPopupPictureFadesOffTheLivePopup(t *testing.T) {
	a, driver := pressTestApp(t)
	w := a.NewWindow("landing")
	defer w.Close()
	w.Resize(fyne.NewSize(900, 700))
	shell.FitScreen(w, widget.NewLabel("behind"))
	d := dialog.NewCustomWithoutButtons("Progress", widget.NewLabel("Loading"), w)
	shell.ShowDialog(d, w)
	popup := overlayField(w.Canvas().Overlays().Top(), "Content").(*widget.PopUp)
	opening := driver.anims[len(driver.anims)-1]
	opening.Tick(0.5)
	if _, ok := test.WidgetRenderer(popup).Objects()[0].(*fyne.Container).Objects[1].(*canvas.Image); !ok {
		t.Fatal("a small popup should grow as its picture")
	}
	opening.Tick(1)
	if len(driver.anims) < 2 || driver.anims[len(driver.anims)-1] == opening {
		t.Fatal("landing should start the picture fading off")
	}
	settle := driver.anims[len(driver.anims)-1]
	parts := test.WidgetRenderer(popup).Objects()[0].(*fyne.Container).Objects
	if len(parts) != 4 || parts[1] != popup.Content || !goldEdge(parts[2]) {
		t.Fatalf("landed, the live popup and its edge should be drawn under the picture: %v", parts)
	}
	ghost := parts[3].(*canvas.Image)
	if ghost.Translucency != 0 || ghost.Size() != popup.Size().AddWidthHeight(32, 32) {
		t.Fatal("the picture should start solid, exactly over the popup")
	}
	settle.Tick(0.5)
	if ghost.Translucency <= 0.3 || ghost.Translucency >= 0.7 {
		t.Fatalf("half way, the picture should be half faded: %v", ghost.Translucency)
	}
	settle.Tick(1)
	if got := test.WidgetRenderer(popup).Objects(); len(got) != 3 || got[1] != popup.Content || !goldEdge(got[2]) {
		t.Fatal("faded, the popup should draw itself")
	}
}

// Closing a popup while its picture fades off puts the popup's own drawing
// back at once, so a popup shown again starts clean.
func TestClosingWhileThePictureFadesOff(t *testing.T) {
	a, driver := pressTestApp(t)
	w := a.NewWindow("landing")
	defer w.Close()
	w.Resize(fyne.NewSize(900, 700))
	shell.FitScreen(w, widget.NewLabel("behind"))
	d := dialog.NewCustomWithoutButtons("Progress", widget.NewLabel("Loading"), w)
	shell.ShowDialog(d, w)
	popup := overlayField(w.Canvas().Overlays().Top(), "Content").(*widget.PopUp)
	driver.anims[len(driver.anims)-1].Tick(1)
	shell.CloseDialog(d, w)
	if got := test.WidgetRenderer(popup).Objects(); len(got) != 3 || got[1] != popup.Content {
		t.Fatal("closing should put the popup's own drawing back")
	}
}

// A Projects popup's issue bubbles arrive once the popup stands in its place
// and its picture is gone. Started any sooner they arrived behind the picture,
// and were seen to skip to the end.
func TestProjectIssueBubblesArriveOnceThePopupIsOpen(t *testing.T) {
	defer stubChildren(t, map[string]string{"": childrenPageOne, "c1": childrenPageTwo})()
	now := time.Date(2026, 11, 12, 15, 0, 0, 0, time.Local)
	projects.Now = func() time.Time { return now }
	defer func() { projects.Now = time.Now }()
	ui := projectsUI(t, projects.Saved{Selected: "b", Projects: []projects.Project{
		{ID: "b", Name: "Checkout", Issues: []string{"exampleorg/shop#1"}},
	}})
	base := fyne.CurrentApp()
	defer base.Quit()
	openProjects(ui)
	tile := tappableWith(projectsPage(ui), "with nobody assigned")

	driver := &collectDriver{Driver: base.Driver()}
	fyne.SetCurrentApp(&motionTestApp{App: base, driver: driver})
	defer fyne.SetCurrentApp(base)
	tile.Tapped(nil)
	var bubble *shell.Reveal
	walkPopup(ui.Win.Canvas().Overlays().Top(), func(o fyne.CanvasObject) {
		if r, ok := o.(*shell.Reveal); ok {
			bubble = r
		}
	})
	if bubble == nil {
		t.Fatal("the popup should hold an issue bubble that arrives")
	}
	if len(driver.anims) != 1 {
		t.Fatalf("only the popup should be moving as it opens, not %d animations", len(driver.anims))
	}
	opening := driver.anims[0]
	for _, p := range []float32{0.3, 0.7, 1} {
		opening.Tick(p)
		if bubble.Share() != 0 {
			t.Fatalf("at %v of the opening the bubble should still be covered: %v", p, bubble.Share())
		}
	}
	if len(driver.anims) != 2 {
		t.Fatalf("landed, only the picture should be fading: %d animations", len(driver.anims))
	}
	settle := driver.anims[1]
	settle.Tick(0.5)
	if bubble.Share() != 0 {
		t.Fatal("the bubble should wait for the picture to go")
	}
	settle.Tick(1)
	if len(driver.anims) != 3 {
		t.Fatalf("the bubble should start to arrive as the picture goes: %d animations", len(driver.anims))
	}
	arriving := driver.anims[2]
	if bubble.Share() != 0 {
		t.Fatalf("the bubble should arrive from the start: %v", bubble.Share())
	}
	arriving.Tick(0.2)
	if got := bubble.Share(); got <= 0 || got >= 1 {
		t.Fatalf("the bubble should be partly uncovered: %v", got)
	}
	arriving.Tick(1)
	if bubble.Share() != 1 {
		t.Fatal("the bubble should end uncovered")
	}
}

// What waits for a popup to open is dropped when it closes first, and runs at
// once when the popup is already open.
func TestWhenOpenFollowsThePopup(t *testing.T) {
	a, driver := pressTestApp(t)
	w := a.NewWindow("waiting")
	defer w.Close()
	w.Resize(fyne.NewSize(900, 700))
	shell.FitScreen(w, widget.NewLabel("behind"))
	ran := 0
	show := func() dialog.Dialog {
		d := dialog.NewCustomWithoutButtons("Progress", widget.NewLabel("Loading"), w)
		shell.ShowDialog(d, w)
		shell.WhenOpen(w.Canvas(), func() { ran++ })
		return d
	}
	d := show()
	opening := driver.anims[len(driver.anims)-1]
	opening.Tick(0.5)
	shell.CloseDialog(d, w)
	if ran != 0 {
		t.Fatal("a popup closed while it opens should drop what waits for it")
	}
	d = show()
	driver.anims[len(driver.anims)-1].Tick(1)
	if ran != 0 {
		t.Fatal("the picture still covers the popup")
	}
	driver.anims[len(driver.anims)-1].Tick(1)
	if ran != 1 {
		t.Fatalf("the open popup should run it once, not %d times", ran)
	}
	shell.WhenOpen(w.Canvas(), func() { ran++ })
	if ran != 2 {
		t.Fatal("an open popup should run it at once")
	}
	shell.CloseDialog(d, w)
}
