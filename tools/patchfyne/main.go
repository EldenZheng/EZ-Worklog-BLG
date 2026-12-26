// Command patchfyne prepares the private copy of Fyne the app is built against,
// on any platform. build.ps1 and build.sh both run it, so a Windows and a Mac
// build carry the same cursors, button colours and mouse wheel.
//
// It never touches the shared module cache or the project's own go.mod: the copy
// and a go.mod pointing at it go in the stage folder, and the build is run with
// -modfile <stage>/worklog.mod.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// pinnedFyne is the version these patches were written against.
const pinnedFyne = "v2.8.0"

type control struct {
	file, typeName, disabled string
	existing                 bool // Fyne already has a Cursor method to replace
}

// The hand-cursor policy: a pointer over anything that can be pressed, and the
// plain arrow once it is disabled.
var controls = []control{
	{"widget/button.go", "Button", "c.Disabled()", true},
	{"widget/check.go", "Check", "c.Disabled()", false},
	{"widget/select.go", "Select", "c.Disabled()", false},
	{"widget/radio_item.go", "radioItem", "c.Disabled()", false},
	{"widget/menu_item.go", "menuItem", "c.Item.Disabled || c.Item.IsSeparator", false},
	{"container/tabs.go", "tabButton", "c.Disabled()", false},
}

// replacement is one exact change to a Fyne source file. If the text is not
// found the version has moved on, and the patch needs a person to look at it.
type replacement struct{ original, replaced, review string }

var buttonChanges = []replacement{
	{"\"image/color\"", "\"image/color\"\n\t\"time\"", "the button hover duration type"},
	// Button geometry is animated inside its renderer, keeping the widget's
	// layout and hit area fixed for every role, native dialog and extended button.
	{"b.tapAnim = newButtonTapAnimation(tapBG, b, th)\n\tb.tapAnim.Curve = fyne.AnimationEaseOut",
		"// The shared press animation is attached after the renderer is ready.",
		"the button press animation setup"},
	{"r.applyTheme()\n\treturn r",
		"r.applyTheme()\n\tb.tapAnim = newWorklogButtonPressAnimation(r)\n\treturn r",
		"the button press renderer"},
	{"func (b *Button) tapAnimation() {",
		"func (b *Button) worklogStockTapAnimation() {",
		"the button press animation entry point"},
	{"layout     fyne.Layout\n}",
		"layout     fyne.Layout\n\tpress worklogPress\n\thover worklogHover\n}",
		"the button press state"},
	{"hovered, focused bool", "hovered, focused bool\n\tworklogHoverFade time.Duration", "the optional button hover fade"},
	{"bg.FillColor = bgColor", "r.worklogSetBackground(bgColor)", "the button hover paint"},
	// An icon that turns up later resets the renderer's objects; the press
	// picture stays on top of them.
	{"r.SetObjects([]fyne.CanvasObject{r.background, r.tapBG, r.label, r.icon})",
		"r.SetObjects(r.press.over([]fyne.CanvasObject{r.background, r.tapBG, r.label, r.icon}))",
		"the button press picture"},
	{"func (r *buttonRenderer) Layout(size fyne.Size) {",
		"func (r *buttonRenderer) worklogUnscaledLayout(size fyne.Size) {",
		"the button press layout"},
	{"if !r.button.isAnimating {\n\t\t// if we are animating let the animation control the tapBG size\n\t\tr.tapBG.Resize(size)\n\t}",
		"r.tapBG.Resize(size)",
		"the button press surface geometry"},
	// Standard gold buttons need dark labels and icons; primary blue actions and
	// low-importance icon controls keep their own colours.
	{"default:\n\t\t\tbackground = theme.ColorNameButton",
		"default:\n\t\t\tforeground = theme.ColorNameForegroundOnWarning\n\t\t\tbackground = theme.ColorNameButton",
		"the standard button foreground policy"},
	{"r.button.Importance != MediumImportance && r.button.Importance != LowImportance",
		"r.button.Importance != LowImportance",
		"the button icon foreground policy"},
	// The press flash takes the button's rounded corners; stock Fyne draws it
	// square over the rounded hover background.
	{"tapBG := canvas.NewRectangle(color.Transparent)",
		"tapBG := canvas.NewRectangle(color.Transparent)\n\ttapBG.CornerRadius = background.CornerRadius",
		"the button press flash"},
	{"bg.CornerRadius = th.Size(theme.SizeNameButtonRadius)\n\t\tbg.Refresh()",
		"bg.CornerRadius = th.Size(theme.SizeNameButtonRadius)\n\t\tbg.Refresh()\n\t\tr.tapBG.CornerRadius = bg.CornerRadius",
		"the button press flash theme update"},
}

func main() {
	stage := flag.String("stage", filepath.Join(".build", "cursors"), "folder for the patched copy and its go.mod")
	flag.Parse()
	if err := run(*stage); err != nil {
		fmt.Fprintln(os.Stderr, "patchfyne:", err)
		os.Exit(1)
	}
}

func run(stage string) error {
	stage, err := filepath.Abs(stage)
	if err != nil {
		return err
	}
	// Download, not list: on a fresh machine (a GitHub runner) nothing is in the
	// module cache yet, and go list leaves Dir empty rather than fetching it.
	out, err := exec.Command("go", "mod", "download", "-json", "fyne.io/fyne/v2").Output()
	if err != nil {
		return fmt.Errorf("cannot download Fyne: %w", err)
	}
	var module struct{ Version, Dir string }
	if err := json.Unmarshal(out, &module); err != nil {
		return fmt.Errorf("cannot read the Fyne module: %w", err)
	}
	if module.Dir == "" {
		return fmt.Errorf("the Fyne module has no folder in the module cache")
	}
	if module.Version != pinnedFyne {
		return fmt.Errorf("review the patches for Fyne %s, they were written for %s", module.Version, pinnedFyne)
	}
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return err
	}
	dependency := filepath.Join(stage, "fyne-"+pinnedFyne)
	if err := copyModuleOnce(module.Dir, dependency); err != nil {
		return err
	}
	for _, c := range controls {
		if err := patchControl(module.Dir, dependency, c); err != nil {
			return err
		}
	}
	if err := patchPopupDismiss(module.Dir, dependency); err != nil {
		return err
	}
	if err := patchWindowInput(module.Dir, dependency); err != nil {
		return err
	}
	if err := patchScrollBarInset(module.Dir, dependency); err != nil {
		return err
	}
	if err := patchPainter(module.Dir, dependency); err != nil {
		return err
	}
	if err := patchWindow(module.Dir, dependency); err != nil {
		return err
	}
	if err := patchAnimationClock(module.Dir, dependency); err != nil {
		return err
	}
	if err := patchFonts(module.Dir, dependency); err != nil {
		return err
	}
	if err := patchEntry(module.Dir, dependency); err != nil {
		return err
	}
	if err := patchOverridePrune(module.Dir, dependency); err != nil {
		return err
	}
	if err := patchRichText(module.Dir, dependency); err != nil {
		return err
	}
	if err := copyPatchFiles("_fynepatch", dependency); err != nil {
		return err
	}
	return writeBuildMod(stage, dependency)
}

// readSource reads a file from the module cache, with LF line endings whatever
// the checkout used, so the exact-text changes below match on every platform.
func readSource(dir, file string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(string(raw), "\r\n", "\n"), nil
}

func writePatched(dependency, file, code string) error {
	return writeFile(filepath.Join(dependency, filepath.FromSlash(file)), []byte(code))
}

// writeFile replaces path. Files copied out of the module cache can be read-only.
func writeFile(path string, data []byte) error {
	_ = os.Chmod(path, 0o644)
	return os.WriteFile(path, data, 0o644)
}

func patchControl(source, dependency string, c control) error {
	path := filepath.Join(source, filepath.FromSlash(c.file))
	code, err := readSource(source, c.file)
	if err != nil {
		return err
	}
	method := fmt.Sprintf("func (c *%s) Cursor() desktop.Cursor {\n    if %s {\n        return desktop.DefaultCursor\n    }\n    return desktop.PointerCursor\n}",
		c.typeName, c.disabled)
	if c.existing {
		original := "func (b *Button) Cursor() desktop.Cursor {\n\treturn desktop.DefaultCursor\n}"
		if !strings.Contains(code, original) {
			return fmt.Errorf("unexpected cursor implementation in %s", path)
		}
		code = strings.Replace(code, original, method, 1)
	} else {
		pattern := regexp.MustCompile(`func \([^)]*\*` + c.typeName + `\) Cursor\(`)
		if pattern.MatchString(code) {
			return fmt.Errorf("Fyne now supplies a cursor for %s; review the local policy", c.typeName)
		}
		code += "\n" + method + "\n"
	}
	if c.typeName == "Button" {
		for _, change := range buttonChanges {
			if !strings.Contains(code, change.original) {
				return fmt.Errorf("review %s for this Fyne version", change.review)
			}
			code = strings.ReplaceAll(code, change.original, change.replaced)
		}
	}
	return writePatched(dependency, c.file, code)
}

// patchAnimationClock times every animation by the frames drawn rather than
// the clock, so one is still seen after a click that drew a heavy page (see
// _fynepatch/internal/animation/worklog_steady.go).
func patchAnimationClock(source, dependency string) error {
	for _, f := range []struct {
		file    string
		changes []replacement
	}{
		{"internal/animation/animation.go", []replacement{
			{"\tstopped      bool\n}", "\tstopped      bool\n\n\tworklogLast  time.Time\n\tworklogHolds int\n}", "the animation's frame clock fields"},
			{"\t\tpinTime:      now,\n\t}", "\t\tpinTime:      now,\n\t\tworklogLast:  now,\n\t}", "the animation's first frame time"},
			{"\ta.start = now\n\ta.pinTime = now", "\ta.start = now\n\ta.pinTime = now\n\ta.worklogLast = now", "the animation's repeat"},
		}},
		{"internal/animation/runner.go", []replacement{
			{"\tduration := a.a.Duration\n\tnow := time.Now()\n", "\tduration := a.a.Duration\n\tnow := time.Now()\n\ta.worklogSteady(now)\n", "the animation tick"},
		}},
	} {
		code, err := readSource(source, f.file)
		if err != nil {
			return err
		}
		for _, change := range f.changes {
			if strings.Count(code, change.original) != 1 {
				return fmt.Errorf("review %s for this Fyne version", change.review)
			}
			code = strings.Replace(code, change.original, change.replaced, 1)
		}
		if err := writePatched(dependency, f.file, code); err != nil {
			return err
		}
	}
	return nil
}

// patchFile makes changes to one file, each to text found in it once.
func patchFile(source, dependency, file string, changes []replacement) error {
	code, err := readSource(source, file)
	if err != nil {
		return err
	}
	for _, change := range changes {
		if strings.Count(code, change.original) != 1 {
			return fmt.Errorf("review %s for this Fyne version", change.review)
		}
		code = strings.Replace(code, change.original, change.replaced, 1)
	}
	return writePatched(dependency, file, code)
}

// patchFonts keys the font cache by the font in use rather than by the theme
// override around the text (see _fynepatch/internal/painter/worklog_font_scope.go),
// and draws a variable font in the weight asked for (worklog_font_weight.go).
func patchFonts(source, dependency string) error {
	return patchFile(source, dependency, "internal/painter/font.go", []replacement{
		{"var shaper = &shaping.HarfbuzzShaper{}", "var shaper = &worklogShaper{}", "the shared text shaper"},
		{"\tscope := \"\"\n\tif o != nil { // for overridden themes get the cache key right\n\t\tscope = cache.WidgetScopeID(o)\n\t}\n",
			"\tscope := worklogFontScope(style, o)\n", "the font cache"},
		{"\treturn loaded\n", "\treturn worklogWeighted(loaded, data)\n", "the font's weight"},
	})
}

// patchEntry lets an entry's theme ask for a terminal's block cursor (see
// _fynepatch/widget/worklog_block_cursor.go), and finds the letter under the
// pointer in the font the text is drawn in.
func patchEntry(source, dependency string) error {
	if err := patchFile(source, dependency, "widget/selectable.go", []replacement{
		{"fyne.MeasureText(str, textSize, s.style)", "worklogMeasure(s.provider, str, textSize, s.style)", "the width up to the pointer"},
		{"fyne.MeasureText(string(text[i]), textSize, s.style)", "worklogMeasure(s.provider, string(text[i]), textSize, s.style)", "the width of the letter under the pointer"},
	}); err != nil {
		return err
	}
	return patchFile(source, dependency, "widget/entry.go", []replacement{
		{"\tprovider, placeholder *RichText\n\tcontent               *entryContent\n}",
			"\tprovider, placeholder *RichText\n\tcontent               *entryContent\n\n\tworklogLetter *canvas.Text // the one under a block cursor\n}", "the entry's fields"},
		{"\t\tprovider, placeholder, e,\n\t}", "\t\tprovider, placeholder, e, nil,\n\t}", "the entry's renderer"},
		{"\t\tif settings.ShowAnimations() {\n\t\t\tr.content.entry.cursorAnim.start()\n\t\t} else {\n",
			"\t\tif settings.ShowAnimations() && !worklogBlock(th) {\n\t\t\tr.content.entry.cursorAnim.start()\n\t\t} else {\n\t\t\tr.content.entry.cursorAnim.stop()\n", "the entry's blinking cursor"},
		{"\tr.cursor.Move(r.content.entry.CursorPosition())\n",
			"\tr.cursor.Move(r.content.entry.CursorPosition())\n\tr.worklogBlockCursor()\n", "the entry's cursor"},
	})
}

// patchRichText leaves room between the rows a RichText paragraph wraps onto,
// and those a line break starts within it, when its theme asks for some (see
// _fynepatch/widget/worklog_wrap_spacing.go). Fyne leaves none there, only
// LineSpacing between paragraphs, so long text sat its lines close together.
// It also sets and measures the text in its theme's own font when the theme
// names one (_fynepatch/widget/worklog_text_font.go).
func patchRichText(source, dependency string) error {
	return patchFile(source, dependency, "widget/richtext.go", []replacement{
		{"\t\t\tyPos += lineSpacing\n\t\t}\n",
			"\t\t\tyPos += lineSpacing\n\t\t} else if row < len(bounds)-1 { // Worklog: a paragraph's own rows\n\t\t\tyPos += worklogWrapSpacing(th)\n\t\t}\n", "the rich text's row spacing"},
		{"\t\t\theight += lineSpacing\n\t\t}\n",
			"\t\t\theight += lineSpacing\n\t\t} else if row < len(bounds)-1 { // Worklog: a paragraph's own rows\n\t\t\theight += worklogWrapSpacing(th)\n\t\t}\n", "the rich text's height"},
		// Text is measured in the font it is drawn in, a theme's own when it
		// names one (see _fynepatch/widget/worklog_text_font.go).
		{"\treturn fyne.MeasureText(defaultChar, textSize, style)\n",
			"\treturn worklogMeasure(t, defaultChar, textSize, style)\n", "the rich text's character size"},
		{"func(text []rune) fyne.Size {\n\t\t\t\treturn fyne.MeasureText(string(text), textSize, textStyle)\n\t\t\t})",
			"worklogMeasurer(t, textSize, textStyle))", "the rich text's line breaking"},
		{"measured := fyne.MeasureText(text, textSize, textStyle)",
			"measured := worklogMeasure(t, text, textSize, textStyle)", "the rich text's inline widths"},
		{"s, base := driver.RenderedTextSize(link.Text, textSize, link.TextStyle, nil)",
			"s, base := driver.RenderedTextSize(link.Text, textSize, link.TextStyle, worklogFontSource(r.obj, link.TextStyle))", "the rich text's link widths"},
		// A segment learns its RichText only when that is refreshed, so the
		// font is set where the renderer, which always knows it, fills the text.
		{"\t\t\t\tto, _ := codeInlineText(obj)\n\t\t\t\tto.Text = txt\n",
			"\t\t\t\tto, _ := codeInlineText(obj)\n\t\t\t\tto.Text = txt\n\t\t\t\tto.FontSource = worklogFontSource(r.obj, to.TextStyle)\n", "the rich text's text objects"},
		{"size, _ = fyne.CurrentApp().Driver().RenderedTextSize(string(measureText), text.size(), text.Style.TextStyle, nil)",
			"size = worklogMeasure(t, string(measureText), text.size(), text.Style.TextStyle)", "the rich text's width up to a column"},
	})
}

// patchOverridePrune lets the cache forget the theme records of overrides no
// longer drawn, and has an override apply its theme again, refreshing what
// it holds, when it is drawn anew (see
// _fynepatch/internal/cache/worklog_override_prune.go).
func patchOverridePrune(source, dependency string) error {
	for _, f := range []struct {
		file    string
		changes []replacement
	}{
		{"internal/cache/base.go", []replacement{
			{"\t\tdestroyExpiredCanvases(now)\n\t}", "\t\tdestroyExpiredCanvases(now)\n\t\tworklogPruneOverrides()\n\t}", "the cache clean"},
		}},
		{"container/theme.go", []replacement{
			{"\tholder *fyne.Container\n\n\tmobile bool\n}", "\tholder *fyne.Container\n\n\tmobile bool\n\n\tworklogPruned bool\n}", "the theme override's fields"},
			{"\treturn &overrideRenderer{parent: t, objs: []fyne.CanvasObject{t.holder}}",
				"\tfresh := t.worklogPruned\n\tt.worklogPruned = false\n\treturn &overrideRenderer{parent: t, objs: []fyne.CanvasObject{t.holder}, worklogFresh: fresh}", "the theme override's renderer"},
			{"\tobjs []fyne.CanvasObject\n}", "\tobjs []fyne.CanvasObject\n\n\tworklogFresh bool\n}", "the theme override renderer's fields"},
			{"func (r *overrideRenderer) Objects() []fyne.CanvasObject {\n", "func (r *overrideRenderer) Objects() []fyne.CanvasObject {\n\tr.worklogRestyle()\n", "the theme override renderer's objects"},
		}},
	} {
		code, err := readSource(source, f.file)
		if err != nil {
			return err
		}
		for _, change := range f.changes {
			if strings.Count(code, change.original) != 1 {
				return fmt.Errorf("review %s for this Fyne version", change.review)
			}
			code = strings.Replace(code, change.original, change.replaced, 1)
		}
		if err := writePatched(dependency, f.file, code); err != nil {
			return err
		}
	}
	return nil
}

// patchScrollBarInset lets a floating header or footer cover a scroll's content
// while its native scrollbar runs between them
// (_fynepatch/internal/widget/worklog_scrollbar_inset.go), and keeps a scroll's
// edge shades in the scroll's theme when they show again
// (_fynepatch/internal/widget/worklog_scroll_shadow.go).
func patchScrollBarInset(source, dependency string) error {
	const file = "internal/widget/scroller.go"
	code, err := readSource(source, file)
	if err != nil {
		return err
	}
	for _, change := range []replacement{
		{"scrollEndTimer *time.Timer", "scrollEndTimer *time.Timer\n\tworklogScrollBarTop, worklogScrollBarBottom float32", "the scroll inset fields"},
		{"r.vertArea.Resize(fyne.NewSize(r.vertArea.MinSize().Width, size.Height))\n\t\tr.vertArea.Move(fyne.NewPos(scrollerSize.Width-r.vertArea.Size().Width, 0))",
			"barTop, barHeight := r.scroll.worklogBarSpan(size.Height, r.vertArea.MinSize().Height)\n\t\tr.vertArea.Resize(fyne.NewSize(r.vertArea.MinSize().Width, barHeight))\n\t\tr.vertArea.Move(fyne.NewPos(scrollerSize.Width-r.vertArea.Size().Width, barTop))", "the inset scrollbar layout"},
		{"cache.Renderer(r.vertArea).Layout(scrollSize)", "cache.Renderer(r.vertArea).Layout(r.vertArea.Size())", "the scrollbar area refresh"},
		{"scrollBarSize := th.Size(theme.SizeNameScrollBar)\n\tif scrollLength < contentLength {",
			"scrollBarSize := th.Size(theme.SizeNameScrollBar)\n\ttrackLength := scrollLength\n\tif r.area.orientation == scrollBarOrientationVertical {\n\t\ttrackLength = r.area.Size().Height\n\t}\n\tif scrollLength < contentLength {", "the inset thumb track"},
		{"length = float32(int(scrollLength)) * portion\n\t\tlength = fyne.Max(length, scrollBarSize)\n\t} else {\n\t\tlength = scrollLength",
			"length = float32(int(trackLength)) * portion\n\t\tlength = min(trackLength, fyne.Max(length, scrollBarSize))\n\t} else {\n\t\tlength = trackLength", "the inset thumb height"},
		{"lengthOffset = (scrollLength - length) *", "lengthOffset = (trackLength - length) *", "the inset thumb travel"},
		{"\t\tshadowStart.Show()\n", "\t\tr.worklogShowShadow(shadowStart)\n", "the scroll's start shade"},
		{"\t\tshadowEnd.Show()\n", "\t\tr.worklogShowShadow(shadowEnd)\n", "the scroll's end shade"},
		{"maxOffset := scrollLength - length\n\tif offset < 0 {",
			"trackLength := scrollLength\n\tif a.orientation == scrollBarOrientationVertical {\n\t\ttrackLength = a.Size().Height\n\t}\n\tmaxOffset := trackLength - length\n\tif maxOffset <= 0 {\n\t\treturn 0\n\t}\n\tif offset < 0 {", "the inset thumb drag mapping"},
	} {
		if strings.Count(code, change.original) != 1 {
			return fmt.Errorf("review %s for this Fyne version", change.review)
		}
		code = strings.Replace(code, change.original, change.replaced, 1)
	}
	return writePatched(dependency, file, code)
}

// patchWindowInput connects the desktop input handlers to Worklog's wheel,
// button release and popup opening behaviour.
func patchWindowInput(source, dependency string) error {
	const file = "internal/driver/glfw/window.go"
	code, err := readSource(source, file)
	if err != nil {
		return err
	}
	original := "func (w *window) processMouseScrolled(xoff float64, yoff float64) {"
	if !strings.Contains(code, original) {
		return fmt.Errorf("review the mouse wheel patch for this Fyne version")
	}
	code = strings.ReplaceAll(code, original, "func (w *window) fyneProcessMouseScrolled(xoff float64, yoff float64) {")
	// A control that shrinks while the pointer is held on it is told when the
	// pointer is let go somewhere else: Fyne sends the release only to whatever
	// is under the pointer then, and the control would stay shrunk.
	const release = "\tcase release:\n\t\tw.mouseButton &= ^button\n\t}"
	if strings.Count(code, release) != 1 {
		return fmt.Errorf("review the press release patch for this Fyne version")
	}
	code = strings.Replace(code, release, "\tcase release:\n\t\tw.mouseButton &= ^button\n"+
		"\t\tif held, ok := w.mousePressed.(interface{ PressReleased() }); ok && w.mousePressed != co {\n"+
		"\t\t\theld.PressReleased()\n\t\t}\n\t}", 1)
	for _, change := range []replacement{
		{"\tcoMouse := co\n", "\tdefer w.canvas.worklogOriginDuring(co, mousePos.Subtract(pos))()\n\tcoMouse := co\n", "the mouse target"},
		{"\t\t\t\t\t\tsec2.TappedSecondary(ev2)", "\t\t\t\t\t\tdefer w.canvas.worklogOriginDuring(co2, mousePos.Subtract(pos2))()\n\t\t\t\t\t\tsec2.TappedSecondary(ev2)", "the forwarded secondary tap"},
		{"func (w *window) waitForDoubleTapEnded(co fyne.CanvasObject, ev *fyne.PointEvent) {", "func (w *window) waitForDoubleTapEnded(co fyne.CanvasObject, ev *fyne.PointEvent) {\n\tdefer w.canvas.worklogOriginDuring(co, ev.AbsolutePosition.Subtract(ev.Position))()", "the deferred tap target"},
		{"\t\tfocused.TypedKey(keyEvent)", "\t\tw.worklogFocusedKey(focused, keyEvent)", "the focused key target"},
	} {
		if strings.Count(code, change.original) != 1 {
			return fmt.Errorf("review %s for this Fyne version", change.review)
		}
		code = strings.Replace(code, change.original, change.replaced, 1)
	}
	return writePatched(dependency, file, code)
}

// copyPatchFiles adds the whole files in root to the copy, at the same paths.
func copyPatchFiles(root, dependency string) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) != ".go" {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return writeFile(filepath.Join(dependency, relative), data)
	})
}

// copyModuleOnce copies the module cache's Fyne, unless a copy is already there.
// It builds under another name first, so a copy cut short is not taken for a
// finished one next time.
func copyModuleOnce(source, dependency string) error {
	if _, err := os.Stat(dependency); err == nil {
		return nil
	}
	partial := dependency + ".partial"
	if err := os.RemoveAll(partial); err != nil {
		return err
	}
	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(partial, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm()|0o200)
	})
	if err != nil {
		return err
	}
	return os.Rename(partial, dependency)
}

// writeBuildMod writes the go.mod and go.sum the build runs with: the project's
// own, with Fyne pointed at the copy.
func writeBuildMod(stage, dependency string) error {
	buildMod := filepath.Join(stage, "worklog.mod")
	for from, to := range map[string]string{"go.mod": buildMod, "go.sum": filepath.Join(stage, "worklog.sum")} {
		data, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		if err := writeFile(to, data); err != nil {
			return err
		}
	}
	edit := exec.Command("go", "mod", "edit", "-modfile", buildMod, "-replace=fyne.io/fyne/v2="+dependency)
	if out, err := edit.CombinedOutput(); err != nil {
		return fmt.Errorf("cannot configure the private Fyne build: %w: %s", err, out)
	}
	return nil
}

// blurChanges let a blur fade: Clear blends the blurred picture back toward the
// sharp one, 0 the full blur and 1 none. Fyne's own blur can only change its
// radius, and its kernel changes size with each whole pixel of radius, so a
// popup's backdrop stepped from blurred to sharp instead of easing.
var blurChanges = []struct{ file, original, replaced string }{
	{"canvas/blur.go", "\tCornerRadius float32\n}",
		"\tCornerRadius float32\n\n\t// Clear fades the blur out: 0 is the full blur, 1 none.\n\tClear float32\n}"},
	{"internal/painter/gl/draw.go",
		"\tp.SetUniform1f(p.blurProgram, \"sampleScale\", sampleScale)\n",
		"\tp.SetUniform1f(p.blurProgram, \"sampleScale\", sampleScale)\n" +
			"\tp.SetUniform1f(p.blurProgram, \"clear\", fyne.Min(fyne.Max(b.Clear, 0), 1))\n"},
	{"internal/painter/gl/shaders/blur.frag", "uniform float sampleScale;\n",
		"uniform float sampleScale;\nuniform float clear;\n"},
	{"internal/painter/gl/shaders/blur.frag", "mix(texture2D(tex, fragTexCoord), sum, alpha);",
		"mix(texture2D(tex, fragTexCoord), sum, alpha * (1.0 - clear));"},
	{"internal/painter/gl/shaders/blur_es.frag", "uniform float sampleScale;\n",
		"uniform float sampleScale;\nuniform float clear;\n"},
	{"internal/painter/gl/shaders/blur_es.frag", "mix(texture2D(tex, fragTexCoord), sum, alpha);",
		"mix(texture2D(tex, fragTexCoord), sum, alpha * (1.0 - clear));"},
}

// pictureChanges draw a picture that only moves and scales exactly where it is
// (see _fynepatch/internal/painter/gl/worklog_moving_picture.go).
var pictureChanges = []struct{ file, original, replaced string }{
	{"canvas/image.go", "\tpreviousRender bool //", "\tworklogMoves bool // it only moves and scales\n\tpreviousRender bool //"},
	{"internal/painter/gl/draw.go",
		"\tpoints, insets := p.rectCoords(size, pos, frame, fill, aspect, pad)\n\tinner, _ := rectInnerCoords",
		"\tpoints, insets := p.worklogRectCoords(o, size, pos, frame, fill, aspect, pad)\n\tinner, _ := rectInnerCoords"},
	{"internal/painter/gl/texture.go", "\treturn p.imgToTexture(tex, img.ScaleMode)\n", "\treturn p.worklogImageTexture(img, tex)\n"},
}

// backdropChanges let a rectangle filled with the window's own background show
// what is behind a window that can be seen through (see
// _fynepatch/internal/painter/gl/worklog_see_through.go).
var backdropChanges = []struct{ file, original, replaced string }{
	{"internal/painter/gl/draw.go", "\tr, g, b, a := getFragmentColor(fill)\n",
		"\tp.worklogUncover(fill)\n\tr, g, b, a := getFragmentColor(fill)\n"},
}

// patchWindow lets a window ask for Mica behind it before it is made, and hear
// the pointer leave it (see worklog_mica_windows.go and worklog_pointer.go in
// _fynepatch/internal/driver/glfw).
func patchWindow(source, dependency string) error {
	return patchFile(source, dependency, "internal/driver/glfw/window_desktop.go", []replacement{
		{"\tlastWalkedTime time.Time\n}", "\tlastWalkedTime time.Time\n\n\tworklogMica bool // it asked for Mica behind it\n}", "the window's fields"},
		{"\tglfw.WindowHint(glfw.AutoIconify, glfw.False)\n\tinitWindowHints()\n",
			"\tglfw.WindowHint(glfw.AutoIconify, glfw.False)\n\tinitWindowHints()\n\tw.worklogAskForMica()\n", "what a window is made with"},
		{"\t\tw.canvas.Painter().Init()\n", "\t\tw.canvas.Painter().Init()\n\t\tw.worklogShowMica()\n", "the window's painter"},
		{"\twin.SetCursorPosCallback(w.mouseMoved)\n", "\twin.SetCursorPosCallback(w.mouseMoved)\n\twin.SetCursorEnterCallback(w.worklogPointer)\n", "what a window hears of the pointer"},
	})
}

// patchPainter makes the blurChanges, the pictureChanges and the
// backdropChanges, which share a file.
func patchPainter(source, dependency string) error {
	files := map[string]string{}
	var order []string
	for _, c := range slices.Concat(blurChanges, pictureChanges, backdropChanges) {
		code, seen := files[c.file]
		if !seen {
			var err error
			if code, err = readSource(source, c.file); err != nil {
				return err
			}
			order = append(order, c.file)
		}
		if strings.Count(code, c.original) != 1 {
			return fmt.Errorf("review the painter patch in %s for this Fyne version", c.file)
		}
		files[c.file] = strings.Replace(code, c.original, c.replaced, 1)
	}
	for _, file := range order {
		if err := writePatched(dependency, file, files[file]); err != nil {
			return err
		}
	}
	return nil
}

func patchPopupDismiss(source, dependency string) error {
	const file = "widget/popup.go"
	code, err := readSource(source, file)
	if err != nil {
		return err
	}
	const original = "dismiss := p.Hide"
	if !strings.Contains(code, original) {
		return fmt.Errorf("review popup dismissal for this Fyne version")
	}
	code = strings.Replace(code, original, `dismiss := func() {
  if h, ok := p.Content.(interface{ DismissPopup() bool }); ok && h.DismissPopup() { return }
  p.Hide()
 }`, 1)
	// The app's gold edge (_fynepatch/widget/worklog_popup_outline.go) is
	// drawn over the content and keeps the card's size and corners.
	for _, c := range []struct{ original, replaced string }{
		{"\tpopUp      *PopUp\n\tbackground *canvas.Rectangle\n}",
			"\tpopUp      *PopUp\n\tbackground *canvas.Rectangle\n\tworklogEdge *canvas.Rectangle\n}"},
		{"\tr.background.Resize(size)\n}",
			"\tr.background.Resize(size)\n\tif r.worklogEdge != nil {\n\t\tr.worklogEdge.Resize(size)\n\t}\n}"},
		{"\tr.background.CornerRadius = th.Size(theme.SizeNamePopupRadius)\n",
			"\tr.background.CornerRadius = th.Size(theme.SizeNamePopupRadius)\n\tif r.worklogEdge != nil {\n\t\tr.background.CornerRadius = r.worklogEdge.CornerRadius\n\t\tr.worklogEdge.Refresh()\n\t}\n"},
	} {
		if strings.Count(code, c.original) != 1 {
			return fmt.Errorf("review the popup outline patch for this Fyne version")
		}
		code = strings.Replace(code, c.original, c.replaced, 1)
	}
	return writePatched(dependency, file, code)
}
