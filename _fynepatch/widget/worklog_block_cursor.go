package widget

// Worklog patch, copied into the private Fyne build by tools/patchfyne. The go tool
// skips folders that start with "_", so this file only builds there.

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/internal/cache"
	"fyne.io/fyne/v2/theme"
)

// worklogBlock says an entry's theme asks for a terminal's cursor with a
// WorklogBlockCursor method: a solid block on the letter it is at, which does
// not blink.
func worklogBlock(th fyne.Theme) bool {
	own, ok := worklogTheme(th).(interface{ WorklogBlockCursor() bool })
	return ok && own.WorklogBlockCursor()
}

// worklogBlockCursor makes that block of the cursor Fyne has just placed. The
// letter under it, the placeholder's first while nothing is written, is drawn
// again over it in the ink of a gold button. After the last letter the block is
// as wide as a space.
func (r *entryContentRenderer) worklogBlockCursor() {
	if r.worklogLetter != nil {
		r.worklogLetter.Hide()
	}
	th := r.content.entry.Theme()
	if !r.cursor.Visible() || !worklogBlock(th) {
		return
	}
	text := r.provider
	if text.len() == 0 {
		text = r.placeholder
	}
	// An entry's text is one segment, so each of its rows is one drawn text.
	rows, at := cache.Renderer(text).Objects(), r.content.entry.CursorRow
	if at >= len(rows) {
		return
	}
	row, ok := rows[at].(*canvas.Text)
	if !ok {
		return
	}
	measure := func(s string) (fyne.Size, float32) {
		return fyne.CurrentApp().Driver().RenderedTextSize(s, row.TextSize, row.TextStyle, row.FontSource)
	}
	letters := []rune(row.Text)
	col := min(r.content.entry.CursorColumn, len(letters))
	before, _ := measure(string(letters[:col]))
	block, _ := measure(" ")
	if col < len(letters) {
		after, _ := measure(string(letters[:col+1]))
		block.Width = after.Width - before.Width
	}
	r.cursor.Move(row.Position().AddXY(before.Width, 0))
	r.cursor.Resize(fyne.NewSize(max(block.Width, r.cursor.Size().Width), max(row.MinSize().Height, r.cursor.Size().Height)))
	if col == len(letters) {
		return
	}

	if r.worklogLetter == nil {
		r.worklogLetter = canvas.NewText("", nil)
		r.objects = append(r.objects, r.worklogLetter)
	}
	letter := r.worklogLetter
	letter.Text, letter.TextSize, letter.TextStyle, letter.FontSource = string(letters[col]), row.TextSize, row.TextStyle, row.FontSource
	letter.Color = th.Color(theme.ColorNameForegroundOnPrimary, fyne.CurrentApp().Settings().ThemeVariant())
	// Another alphabet in the row can be taller than the letter alone.
	_, rowBase := measure(row.Text)
	size, base := measure(letter.Text)
	letter.Move(r.cursor.Position().AddXY(0, rowBase-base))
	letter.Resize(size)
	letter.Show()
	letter.Refresh()
}
