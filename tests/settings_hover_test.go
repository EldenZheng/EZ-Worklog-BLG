//go:build cursors

package tests

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/settings"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

func TestSettingsOrgMenuGoldChasesHoveredControl(t *testing.T) {
	ui, _ := storageSettingsFixture(t)
	base := fyne.CurrentApp()
	ui.Cfg.Repos = []string{"exampleorg", "Example-Support"}
	view := settings.BuildSettingsTab(ui)
	ui.Win.SetContent(view)
	ui.Win.Resize(fyne.NewSize(1500, 1000))
	var buttons []*widget.Button
	walk(view, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == "..." {
			buttons = append(buttons, b)
		}
	})
	if len(buttons) < 2 {
		t.Fatal("need two org colour controls")
	}
	driver := collectMotion(t)
	at := func(b *widget.Button) fyne.Position {
		return base.Driver().AbsolutePositionForObject(b).Add(fyne.NewPos(b.Size().Width/2, b.Size().Height/2))
	}
	test.MoveMouse(ui.Win.Canvas(), at(buttons[0]))
	if len(driver.anims) == 0 {
		t.Fatal("org menu has no shared gold hover")
	}
	enter := driver.anims[len(driver.anims)-1]
	if enter.Duration != widgets.HoverDuration {
		t.Fatal("org hover must use the shared timing")
	}
	enter.Tick(1)
	var pill *canvas.Rectangle
	walkRendered(view, func(o fyne.CanvasObject) {
		if rect, ok := o.(*canvas.Rectangle); ok && sameColor(rect.FillColor, widgets.WithAlpha(widgets.LogoGold, .42)) && rect.StrokeWidth == 1 {
			pill = rect
		}
	})
	if pill == nil {
		t.Fatal("gold hover pill missing")
	}
	if !sameColor(pill.StrokeColor, widgets.WithAlpha(widgets.LogoGold, .95)) {
		t.Fatal("org menu highlight must have a strong gold edge")
	}
	start := pill.Position()
	test.MoveMouse(ui.Win.Canvas(), at(buttons[1]))
	slide := driver.anims[len(driver.anims)-1]
	if slide == enter || slide.Duration != widgets.HoverDuration {
		t.Fatal("moving between menu controls must move one shared gold pill")
	}
	slide.Tick(.5)
	middle := pill.Position()
	enter.Tick(1)
	if pill.Position() != middle {
		t.Fatal("a stale hover frame interrupted the chase")
	}
	slide.Tick(1)
	if middle == start || middle == pill.Position() || pill.Position().Y == start.Y {
		t.Fatal("gold must travel between org menu controls instead of independently fading")
	}
	for _, b := range buttons {
		background := test.WidgetRenderer(b).Objects()[0].(*canvas.Rectangle)
		if _, _, _, a := background.FillColor.RGBA(); a != 0 {
			t.Fatal("the button's stock wash must stay clear under the shared gold pill")
		}
	}
	test.MoveMouse(ui.Win.Canvas(), fyne.NewPos(0, 0))
	driver.anims[len(driver.anims)-1].Tick(1)
	if _, _, _, a := pill.FillColor.RGBA(); a != 0 {
		t.Fatal("leaving org controls must fade the shared gold out")
	}
	buttons[1].OnTapped()
	if ui.Win.Canvas().Overlays().Top() == nil || waitForButton(t, ui.Win, "Confirm") == nil {
		t.Fatal("org menu no longer opens the colour picker")
	}
}

func TestNewSettingsButtonsFadeHoverInAndOut(t *testing.T) {
	for _, group := range []string{"sidebar", "menu", "reallocate", "clear"} {
		t.Run(group, func(t *testing.T) {
			ui, view := storageSettingsFixture(t)
			root := view
			names := []string{"Back up from GitHub", "Check for updates", "Update"}
			ui.Update.InstallView.Show()
			ui.Update.Frame.Refresh()
			switch group {
			case "menu":
				tapButton(t, view, "…")
				root = ui.Win.Canvas().Overlays().Top()
				names = []string{"Reallocate backup", "Clear backup"}
			case "reallocate":
				openStorageAction(t, ui, view, "Reallocate backup")
				root = ui.Win.Canvas().Overlays().Top()
				names = []string{"Choose folder", "Cancel", "Reallocate"}
			case "clear":
				openStorageAction(t, ui, view, "Clear backup")
				root = ui.Win.Canvas().Overlays().Top()
				names = []string{"Cancel", "Clear backup"}
			}
			driver := collectMotion(t)
			for _, name := range names {
				var button *widget.Button
				walkRendered(root, func(o fyne.CanvasObject) {
					if b, ok := o.(*widget.Button); ok && b.Text == name {
						button = b
					}
				})
				if button == nil {
					t.Fatalf("button %q missing", name)
				}
				button.Refresh()
				background := test.WidgetRenderer(button).Objects()[0].(*canvas.Rectangle)
				rest := background.FillColor
				driver.anims = nil
				button.MouseIn(&desktop.MouseEvent{})
				if len(driver.anims) != 1 || driver.anims[0].Duration != 600*time.Millisecond {
					t.Fatalf("%q must fade on hover", name)
				}
				enter := driver.anims[0]
				if !sameColor(background.FillColor, rest) {
					t.Fatalf("%q hover snapped before its first frame", name)
				}
				enter.Tick(.5)
				if sameColor(background.FillColor, rest) {
					t.Fatalf("%q hover did not interpolate", name)
				}
				enter.Tick(1)
				hover := background.FillColor
				button.MouseOut()
				if !sameColor(background.FillColor, hover) || len(driver.anims) != 2 {
					t.Fatalf("%q must fade out from its current colour", name)
				}
				driver.anims[1].Tick(1)
				if !sameColor(background.FillColor, rest) {
					t.Fatalf("%q did not retain its button role", name)
				}
				button.MouseIn(nil)
				pending := driver.anims[len(driver.anims)-1]
				button.Disable()
				disabled := background.FillColor
				pending.Tick(1)
				if !sameColor(background.FillColor, disabled) {
					t.Fatalf("%q stale hover repainted a disabled button", name)
				}
			}
		})
	}
}

// One gold hover runs between all that lights in a part of Settings: ticks,
// dropdowns, headings and rows. A second runs between the icons on the rows.
func TestSettingsShareOneTravellingGoldHover(t *testing.T) {
	ui, _ := storageSettingsFixture(t)
	ui.Cfg.SavedPaths = []backend.SavedPath{{Name: "rules", Path: `D:\notes\rules.md`}, {Name: "plan", Path: `D:\notes\plan.md`}}
	view := settings.BuildSettingsTab(ui)
	ui.Win.SetContent(view)
	ui.Win.Resize(fyne.NewSize(1500, 4200)) // every section on the screen
	ticks, rows := map[string]fyne.CanvasObject{}, map[string]*shell.Tappable{}
	var fields []*shell.GoldSelect
	walkRendered(view, func(o fyne.CanvasObject) {
		switch o := o.(type) {
		case *widgets.ChoiceFeedback:
			if check, ok := o.Content.(*widget.Check); ok {
				ticks[check.Text] = o
			}
		case *shell.GoldSelect:
			if !o.Capsule && o.Size().Height > 0 {
				fields = append(fields, o)
			}
		case *shell.Tappable:
			for _, name := range []string{"rules", "plan"} {
				if o.OnHover != nil && hasRenderedText(o, name) {
					rows[name] = o
				}
			}
		}
	})
	if len(rows) != 2 || len(fields) < 5 {
		t.Fatalf("found %d saved rows and %d dropdowns", len(rows), len(fields))
	}
	hover := func(what string, o fyne.CanvasObject) {
		t.Helper()
		test.MoveMouse(ui.Win.Canvas(), middleOf(o))
		if !goldHoverOn(view, o) {
			t.Errorf("no gold hover on %s", what)
		}
	}
	for _, name := range []string{"Show", "Black", "Kanban", "Log Work", "Remote control", "Skip permission prompts", "Continue once it resets"} {
		if ticks[name] == nil {
			t.Fatalf("no tick called %q", name)
		}
		hover("the tick "+name, ticks[name])
	}
	for _, field := range fields {
		if !field.Disabled() {
			hover("the dropdown on "+field.Selected, field)
		}
	}
	icons := func(row *shell.Tappable) (out []fyne.CanvasObject) {
		walkRendered(row, func(o fyne.CanvasObject) {
			switch o := o.(type) {
			case *widget.Button:
				out = append(out, o)
			case *shell.FadeIconButton:
				out = append(out, o)
			}
		})
		return out
	}
	for name, row := range rows {
		hover("the row "+name, row)
		both := icons(row)
		if len(both) != 2 {
			t.Fatalf("the row %s has %d icons, want Edit and Delete", name, len(both))
		}
		for _, icon := range both {
			hover("an icon of the row "+name, icon)
			if !goldHoverOn(view, row) {
				t.Errorf("the row %s goes out under its icon", name)
			}
		}
	}

	// It slides from one to the next rather than fading in anew.
	driver := collectMotion(t)
	settle := func() {
		for _, anim := range driver.anims {
			anim.Tick(1)
		}
		driver.anims = nil
	}
	test.MoveMouse(ui.Win.Canvas(), middleOf(ticks["Log Work"]))
	settle()
	var pill *canvas.Rectangle
	walkRendered(view, func(o fyne.CanvasObject) {
		if r, ok := o.(*canvas.Rectangle); ok && r.StrokeWidth == 1 && sameColor(r.FillColor, widgets.WithAlpha(widgets.LogoGold, .16)) {
			pill = r
		}
	})
	if pill == nil {
		t.Fatal("no gold hover on the page")
	}
	from := pill.Position()
	test.MoveMouse(ui.Win.Canvas(), middleOf(ticks["Kanban"]))
	for _, anim := range driver.anims {
		anim.Tick(.5)
	}
	half := pill.Position()
	settle()
	if to := pill.Position(); half == from || half == to || to == from {
		t.Errorf("the hover went from %v to %v by way of %v", from, to, half)
	}
	test.MoveMouse(ui.Win.Canvas(), fyne.NewPos(1, 1))
	settle()
	if _, _, _, a := pill.FillColor.RGBA(); a != 0 {
		t.Error("the gold hover stays after the pointer left")
	}
}
