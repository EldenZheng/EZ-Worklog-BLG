package report

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

var (
	ReportSupportSurface          = shell.WeekendSupportSurface
	ReportSupportConversionAccent = color.NRGBA{R: 0x68, G: 0xd3, B: 0x91, A: 0xff}
)

func reportText(text string) *widget.Label {
	label := widget.NewLabel(text)
	label.Wrapping = fyne.TextWrapWord
	return label
}

// reportCaption is a footnote line: caption size, muted, wrapping.
func reportCaption(text string) fyne.CanvasObject {
	note := widget.NewRichText(&widget.TextSegment{Text: text, Style: widget.RichTextStyle{
		ColorName: theme.ColorNamePlaceHolder, SizeName: theme.SizeNameCaptionText,
	}})
	note.Wrapping = fyne.TextWrapWord
	return note
}

func reportWarning(text string) fyne.CanvasObject {
	note := widget.NewRichText(&widget.TextSegment{Text: text, Style: widget.RichTextStyle{
		ColorName: theme.ColorNameWarning, SizeName: theme.SizeNameText,
	}})
	note.Wrapping = fyne.TextWrapWord
	return note
}

func reportMetric(value, label, note string) fyne.CanvasObject {
	return reportPanel(label, reportMetricContent(value, note, "", "", theme.Color(theme.ColorNameForeground), nil))
}

func reportMetricWithAside(value, label, note, aside, conversion string) fyne.CanvasObject {
	return reportPanel(label, reportMetricContent(value, note, aside, conversion,
		theme.Color(theme.ColorNameForeground), ReportConversionAccent()))
}

// metricFigures collects the tiles' big figures as DrawReport builds them, so
// they can count up when the period arrives.
var metricFigures []*canvas.Text

// reportFigure is a tile's big figure, inset to share the labels' left edge.
func reportFigure(value string, c color.Color) fyne.CanvasObject {
	amount := canvas.NewText(value, c)
	metricFigures = append(metricFigures, amount)
	amount.TextSize = theme.Size(theme.SizeNameHeadingText)
	amount.TextStyle = fyne.TextStyle{Bold: true}
	return container.New(layout.NewCustomPaddedLayout(0, 0, theme.InnerPadding(), theme.InnerPadding()), amount)
}

// reportFigureWithFacts is a big figure with its note and conversion on the
// left, and facts beside it on the right: a label and a value each.
func reportFigureWithFacts(value, note, conversion string, facts [][2]string) fyne.CanvasObject {
	left := []fyne.CanvasObject{reportFigure(value, theme.Color(theme.ColorNameForeground)), reportText(note)}
	if conversion != "" {
		converted := canvas.NewText(conversion, ReportConversionAccent())
		metricFigures = append(metricFigures, converted)
		converted.TextSize = theme.Size(theme.SizeNameSubHeadingText)
		converted.TextStyle = fyne.TextStyle{Bold: true}
		left = append(left, container.New(layout.NewCustomPaddedLayout(0, 0, theme.InnerPadding(), theme.InnerPadding()), converted))
	}
	grid := container.New(layout.NewFormLayout())
	for _, f := range facts {
		grid.Add(widget.NewLabel(f[0]))
		grid.Add(widget.NewLabelWithStyle(f[1], fyne.TextAlignTrailing, fyne.TextStyle{Bold: true, Monospace: true}))
	}
	return container.NewBorder(nil, nil, nil, container.NewVBox(layout.NewSpacer(), grid, layout.NewSpacer()),
		container.NewVBox(left...))
}

func reportMetricContent(value, note, aside, conversion string, amountColor, conversionColor color.Color) fyne.CanvasObject {
	figure := reportFigure(value, amountColor)
	if aside != "" {
		bonus := canvas.NewText(aside, ReportSupportAccent())
		bonus.TextSize = theme.TextSize()
		bonus.TextStyle = fyne.TextStyle{Bold: true}
		bonus.Alignment = fyne.TextAlignTrailing
		figure = container.NewBorder(nil, nil, nil, container.NewCenter(bonus), figure)
	}
	content := []fyne.CanvasObject{figure}
	if conversion != "" {
		converted := canvas.NewText(conversion, conversionColor)
		metricFigures = append(metricFigures, converted)
		converted.TextSize = theme.Size(theme.SizeNameSubHeadingText)
		converted.TextStyle = fyne.TextStyle{Bold: true}
		converted.Alignment = fyne.TextAlignTrailing
		content = append(content, container.NewBorder(nil, nil, nil,
			container.NewCenter(converted), reportText(note)))
	} else {
		content = append(content, reportText(note))
	}
	return container.NewVBox(content...)
}

// reportMetricTinted is reportMetric on a panel painted with the given tint —
// used to mark the projected receivable in draft yellow, so the "once every
// draft is pushed" figure reads as provisional beside the settled one.
func reportMetricTinted(value, label, note string, surface, header, border color.NRGBA) fyne.CanvasObject {
	return reportPanelTinted(label,
		reportMetricContent(value, note, "", "", theme.Color(theme.ColorNameForeground), nil), surface, header, border)
}

func reportMetricTintedWithAside(value, label, note, aside, conversion string, surface, header, border color.NRGBA) fyne.CanvasObject {
	return reportPanelTinted(label,
		reportMetricContent(value, note, aside, conversion,
			theme.Color(theme.ColorNameForeground), ReportConversionAccent()), surface, header, border)
}

// reportMetricDarkBlue keeps the support bonus visually distinct from both
// ordinary payable work and the yellow draft projection. action, if set, sits at
// the right end of its heading.
func reportMetricDarkBlue(value, label, note, conversion string, action fyne.CanvasObject) fyne.CanvasObject {
	return shell.WeekendSupportPanel(label, action,
		reportMetricContent(value, note, "", conversion, color.White, ReportSupportConversionAccent))
}

func ReportSupportAccent() color.NRGBA { return shell.SupportAccent() }

func ReportConversionAccent() color.NRGBA {
	r, g, b, _ := theme.Color(theme.ColorNameBackground).RGBA()
	if r+g+b < 3*0x8000 {
		return color.NRGBA{R: 0x68, G: 0xd3, B: 0x91, A: 0xff}
	}
	return color.NRGBA{R: 0x16, G: 0x83, B: 0x4f, A: 0xff}
}

func reportFact(label, value string) fyne.CanvasObject {
	amount := widget.NewLabelWithStyle(value, fyne.TextAlignTrailing, fyne.TextStyle{Bold: true, Monospace: true})
	return container.NewBorder(nil, nil, nil, amount, reportText(label))
}

// reportFactColored is reportFact with the value drawn in a specific colour —
// used to highlight the converted receivable in gold, so a glance at the panel
// picks up the display-currency total without reading each row.
func reportFactColored(label, value string, c color.Color) fyne.CanvasObject {
	text := canvas.NewText(value, c)
	metricFigures = append(metricFigures, text) // the converted receivable counts up too
	text.TextSize = theme.TextSize()
	text.TextStyle = fyne.TextStyle{Bold: true, Monospace: true}
	text.Alignment = fyne.TextAlignTrailing
	return container.NewBorder(nil, nil, nil, container.NewHBox(layout.NewSpacer(), text), reportText(label))
}

func reportSection(title string, content ...fyne.CanvasObject) fyne.CanvasObject {
	return reportPanel(title, container.NewVBox(content...))
}

// Report panels need a visible surface and edge: Fyne's default dark cards
// blend into the window, leaving unrelated figures looking like one block.
func reportPanel(title string, content fyne.CanvasObject) fyne.CanvasObject {
	surface := color.NRGBA{R: 0xed, G: 0xf3, B: 0xef, A: 0xff}
	header := color.NRGBA{R: 0xda, G: 0xe7, B: 0xdf, A: 0xff}
	border := color.NRGBA{R: 0xa3, G: 0xbc, B: 0xae, A: 0xff}
	r, g, b, _ := theme.Color(theme.ColorNameBackground).RGBA()
	if r+g+b < 3*0x8000 {
		surface = color.NRGBA{R: 0x12, G: 0x24, B: 0x1d, A: 0xff}
		header = color.NRGBA{R: 0x1b, G: 0x32, B: 0x27, A: 0xff}
		border = color.NRGBA{R: 0x32, G: 0x50, B: 0x40, A: 0xff}
	}
	return reportPanelTinted(title, content, surface, header, border)
}

// reportPanelTinted is reportPanel painted with the three explicit tones — the
// projected-receivable card uses the draft yellow so it reads as provisional
// against the settled green panels beside it.
func reportPanelTinted(title string, content fyne.CanvasObject, surface, header, border color.NRGBA) fyne.CanvasObject {
	return shell.BandedPanel(title, nil, content, surface, header, border)
}

// draftPanelTones is the yellow tinting used for the projected receivable
// card — surface pale, header a touch stronger, border strong enough to read
// on both light and dark backgrounds.
func draftPanelTones() (surface, header, border color.NRGBA) {
	r, g, b, _ := theme.Color(theme.ColorNameBackground).RGBA()
	if r+g+b < 3*0x8000 {
		return color.NRGBA{R: 0x2a, G: 0x24, B: 0x0f, A: 0xff},
			color.NRGBA{R: 0x3d, G: 0x33, B: 0x12, A: 0xff},
			color.NRGBA{R: 0x8a, G: 0x6f, B: 0x2a, A: 0xff}
	}
	return color.NRGBA{R: 0xff, G: 0xf6, B: 0xd6, A: 0xff},
		color.NRGBA{R: 0xff, G: 0xe8, B: 0xa0, A: 0xff},
		color.NRGBA{R: 0xc9, G: 0xa5, B: 0x3a, A: 0xff}
}

// overTargetPanel is a report section tinted with the beige of a day past
// the payable 480, blended into the window's own background.
func overTargetPanel(title string, content fyne.CanvasObject) fyne.CanvasObject {
	ink := shell.OverTargetColor()
	bg := theme.Color(theme.ColorNameBackground)
	return reportPanelTinted(title, content,
		shell.BlendColor(bg, ink, 0.10), shell.BlendColor(bg, ink, 0.22), shell.BlendColor(bg, ink, 0.70))
}

// periodProjection is one of the period's two "if every day left is worked"
// figures. On the left its name, the days left in bold gold, a gold bar of the
// days gone out of all of them and the count under it; on the right, side by
// side with a gap, worklog pay alone and with the support bonus, each amount
// over its conversion in green. Every number counts up with the tiles when the
// period arrives.
func periodProjection(title, left, gone string, done, total int, pay [2][2]string) fyne.CanvasObject {
	text := func(s string, c color.Color, size float32, bold bool, align fyne.TextAlign) *canvas.Text {
		t := canvas.NewText(s, c)
		t.TextSize, t.TextStyle, t.Alignment = size, fyne.TextStyle{Bold: bold}, align
		metricFigures = append(metricFigures, t)
		return t
	}
	inset := func(o fyne.CanvasObject) fyne.CanvasObject {
		return container.New(layout.NewCustomPaddedLayout(0, 0, theme.InnerPadding(), theme.InnerPadding()), o)
	}
	fg, muted := theme.Color(theme.ColorNameForeground), theme.Color(theme.ColorNamePlaceHolder)
	sub := theme.Size(theme.SizeNameSubHeadingText)
	name := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	days := container.NewVBox(name, inset(container.NewVBox(
		text(left, widgets.LogoGold, sub, true, fyne.TextAlignLeading),
		daysGoneBar(done, total),
		text(gone, muted, theme.CaptionTextSize(), false, fyne.TextAlignLeading))))

	column := func(heading string, amounts [2]string) fyne.CanvasObject {
		h := canvas.NewText(heading, muted)
		h.TextSize, h.Alignment = theme.CaptionTextSize(), fyne.TextAlignTrailing
		cells := []fyne.CanvasObject{h, text(amounts[0], fg, sub, true, fyne.TextAlignTrailing)}
		if amounts[1] != "" {
			cells = append(cells, text(amounts[1], ReportConversionAccent(), theme.TextSize(), true, fyne.TextAlignTrailing))
		}
		return container.NewVBox(cells...)
	}
	gap := canvas.NewRectangle(color.Transparent)
	gap.SetMinSize(fyne.NewSize(theme.Padding()*6, 0))
	money := inset(container.NewHBox(column("Worklog", pay[0]), gap, column("+ support", pay[1])))
	row := container.NewBorder(nil, nil, nil, container.NewVBox(layout.NewSpacer(), money, layout.NewSpacer()), days)
	// A gap under each projection, so the divider and the footnote do not sit
	// on its figures.
	return container.New(layout.NewCustomPaddedLayout(0, theme.Padding()*3, 0, 0), row)
}

// daysGoneBar is the days gone out of all of them, in gold. Its track is a
// gold wash rather than the input colour, which vanishes on the green panel.
func daysGoneBar(done, total int) fyne.CanvasObject {
	const height = 8
	track := canvas.NewRectangle(shell.BlendColor(theme.Color(theme.ColorNameBackground), widgets.LogoGold, 0.3))
	track.CornerRadius = height / 2
	track.SetMinSize(fyne.NewSize(0, height))
	if total <= 0 || done <= 0 {
		return track
	}
	part := min(float32(done)/float32(total), 1)
	fill := canvas.NewRectangle(widgets.LogoGold)
	fill.CornerRadius = height / 2
	fill.SetMinSize(fyne.NewSize(0, height))
	weights, parts := []float32{part}, []fyne.CanvasObject{fill}
	if rest := 1 - part; rest > 0.001 {
		weights, parts = append(weights, rest), append(parts, canvas.NewRectangle(color.Transparent))
	}
	return container.NewStack(track, container.New(widgets.NewTightRow(weights...), parts...))
}

// refreshRateIcon is a banknote, for the Report's "Refresh rate": the button
// is about money, not about GitHub.
var refreshRateIcon = theme.NewThemedResource(fyne.NewStaticResource("banknote.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path fill="#000" fill-rule="evenodd" d="M3 5.5h18a1.5 1.5 0 0 1 1.5 1.5v10a1.5 1.5 0 0 1-1.5 1.5H3A1.5 1.5 0 0 1 1.5 17V7A1.5 1.5 0 0 1 3 5.5Zm.5 2v9h17v-9ZM12 8.75a3.25 3.25 0 1 1 0 6.5a3.25 3.25 0 0 1 0-6.5ZM5 9.25a1 1 0 1 1 0 2a1 1 0 0 1 0-2Zm14 3.5a1 1 0 1 1 0 2a1 1 0 0 1 0-2Z"/></svg>`)))
