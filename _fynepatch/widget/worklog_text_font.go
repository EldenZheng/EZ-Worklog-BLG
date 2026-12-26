package widget

// Worklog patch, copied into the private Fyne build by tools/patchfyne. The go tool
// skips folders that start with "_", so this file only builds there.

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// worklogFontSource is the font a RichText's text is set in when its theme
// names one of its own with a WorklogTextFont method, as the chat's messages
// do; nil, Fyne's own choice, for any other theme. Fyne draws an override's
// font but measures text in the app's, so wrapped lines came out too long or
// too short. Giving the font as each text's source makes both use it.
func worklogFontSource(t *RichText, style fyne.TextStyle) fyne.Resource {
	if t == nil {
		return nil
	}
	if own, ok := worklogTheme(t.Theme()).(interface {
		WorklogTextFont(fyne.TextStyle) fyne.Resource
	}); ok {
		return own.WorklogTextFont(style)
	}
	return nil
}

// worklogMeasure is how big text is in t's font.
func worklogMeasure(t *RichText, text string, size float32, style fyne.TextStyle) fyne.Size {
	s, _ := fyne.CurrentApp().Driver().RenderedTextSize(text, size, style, worklogFontSource(t, style))
	return s
}

// worklogMeasurer measures runs of one segment's text in t's font, looking the
// font up once rather than for every guess at where a line breaks.
func worklogMeasurer(t *RichText, size float32, style fyne.TextStyle) func([]rune) fyne.Size {
	source := worklogFontSource(t, style)
	driver := fyne.CurrentApp().Driver()
	return func(text []rune) fyne.Size {
		s, _ := driver.RenderedTextSize(string(text), size, style, source)
		return s
	}
}

// WorklogTextWidth is how wide text is as the entry sets it, for growing a
// message box by its rows (see internal/shared/shell/autogrow.go).
func (e *Entry) WorklogTextWidth(text string) float32 {
	return worklogMeasure(e.textProvider(), text, e.Theme().Size(theme.SizeNameText), e.TextStyle).Width
}
