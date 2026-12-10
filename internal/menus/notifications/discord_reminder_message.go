package notifications

import (
	"strings"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// reminderMessages is what the Discord posts said before they were rules:
// three cards of lines, each line ticked on or off. A reminder saved that way
// is read into rules (legacyRules), and its lines' defaults are the rules'.
// Blank text is that line's default. The No* switches turn a line off: zero
// is on. The With* switches turn on a line added later, off until ticked.
type reminderMessages struct {
	Heading     string `json:"heading,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Short       string `json:"short,omitempty"`
	Entries     string `json:"entries,omitempty"`
	Commits     string `json:"commits,omitempty"`
	AllClear    string `json:"all_clear,omitempty"`
	Export      string `json:"export,omitempty"`
	PushLine    string `json:"push_line,omitempty"`
	PushEntries string `json:"push_entries,omitempty"`
	PushLeft    string `json:"push_left,omitempty"`
	PushDone    string `json:"push_done,omitempty"`
	NoSummary   bool   `json:"no_summary,omitempty"`
	NoShort     bool   `json:"no_short,omitempty"`
	NoEntries   bool   `json:"no_entries,omitempty"`
	NoCommits   bool   `json:"no_commits,omitempty"`
	NoAllClear  bool   `json:"no_all_clear,omitempty"`
	NoExport    bool   `json:"no_export,omitempty"`
	// NoExported turned off the post made when a week was exported, which
	// is gone; it still says whether the week's card was on.
	NoExported bool `json:"no_exported,omitempty"`
	// NoPushDone turns off the congratulations a push's post opens with once
	// the day it logs reaches the target.
	NoPushDone bool `json:"no_push_done,omitempty"`
	// WithPushEntries and WithPushLeft add what is left to a push's post.
	WithPushEntries bool `json:"with_push_entries,omitempty"`
	WithPushLeft    bool `json:"with_push_left,omitempty"`
}

const (
	defaultReminderHeading = "Worklog reminder for {date}:"
	// The totals keep a figure to a line: what is on GitHub, what is still
	// to go, the drafts saved here, and what is left once they are pushed.
	defaultSummaryLine = "Logged: {logged} min\nTo go: {left} min\nDraft logs pending: {drafts} ({draftmins} min)\nLeft once they are pushed: {leftafter} min"
	// The summary has the figures; the check's own line says which it was.
	defaultShortLine    = "Today is under {target} min."
	defaultEntriesLine  = "Saved entries waiting to push: {entries}"
	defaultCommitsLine  = "Unlogged commits: {commits}"
	defaultAllClearLine = "All caught up for {date}, well done!\nLogged: {logged} min, nothing pending."
	defaultExportLine   = "This week, {weekfrom} to {weekto}, is not exported yet.\nExport it on Log List and send the email."
	oldDefaultPushLine  = "Pushed {issue} {title}\n{minutes} min for {date}"
	defaultPushLine     = oldDefaultPushLine + "\n{url}"
	defaultPushEntries  = "Still to push: {entries} saved entries ({entrymins} min pending)"
	defaultPushLeft     = "Left to log today: {left} min"
	defaultPushDone     = "Congrats! {date} is fully logged: {logged} min."
)

// orDefault is text, or def when text is blank.
func orDefault(text, def string) string {
	if strings.TrimSpace(text) == "" {
		return def
	}
	return text
}

// pushedEntry is an entry pushed to GitHub, as its push post words it.
type pushedEntry struct {
	Date, Issue, Title, Remarks, URL string
	Minutes                          int
}

// clip is text on one line, cut to at most limit characters.
func clip(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:limit-1]) + "…"
}

// sampleValues are a made-up moment, for a rule's sample: a day short of
// its minutes with entries and a commit waiting, or an entry just pushed.
func sampleValues(moment string) ruleValues {
	day := backend.WorkDate(time.Now())
	v := commonValues(day)
	switch moment {
	case momentPush:
		v.addDay(backend.PendingWork{Minutes: 360, Entries: 3, EntryMinutes: 150})
		entry := samplePush
		entry.Date = day
		v.addEntry(entry)
	default:
		v.addDay(backend.PendingWork{Minutes: 300, Short: true, Drafts: 2, DraftMinutes: 120, Entries: 2, EntryMinutes: 120})
		v["commits"], v["weekexported"], v["lastworkday"] = "1", "no", "yes"
	}
	return v
}

// samplePush is the entry used in previews and in test posts before any push today.
var samplePush = pushedEntry{
	Date: "2026-12-04", Issue: "acme/app#128", Title: "Sign-in page", Minutes: 180,
	URL: "https://example.com/worklog/issues/129",
}

// beside puts the fields at the left and the previews of what they post at
// the right, a long line wrapping onto the next rather than widening the
// column.
func beside(fields fyne.CanvasObject, previews ...fyne.CanvasObject) fyne.CanvasObject {
	gap := theme.Padding() * 3
	return container.New(widgets.NewFluidRow(0.6, 0.4),
		container.New(layout.NewCustomPaddedLayout(0, 0, 0, gap), fields),
		container.New(layout.NewCustomPaddedLayout(0, 0, gap, 0), container.NewVBox(previews...)))
}

// subhead names a part of a card in gold.
func subhead(title string) fyne.CanvasObject {
	text := widget.NewRichText(
		&widget.TextSegment{Text: title, Style: widget.RichTextStyle{Inline: true, ColorName: theme.ColorNamePrimary, TextStyle: fyne.TextStyle{Bold: true}}},
	)
	text.Wrapping = fyne.TextWrapWord
	return text
}

// regrow lays its one object out at full size, then has it count its rows
// again for that width.
type regrow struct{ grow func() }

func (r regrow) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objects {
		o.Move(fyne.NewPos(0, 0))
		o.Resize(size)
	}
	r.grow()
}

func (r regrow) MinSize(objects []fyne.CanvasObject) fyne.Size {
	return objects[0].MinSize()
}

// previewBubble sets the preview apart from the fields: a rounded card washed
// and edged in gold, so it reads as a sample post rather than another input.
// Its title is a small tag sitting on its top edge, taking no line of its own.
func previewBubble(content fyne.CanvasObject, title string) *fyne.Container {
	bg, fg := theme.Color(theme.ColorNameBackground), theme.Color(theme.ColorNameForeground)
	wash, edge := shell.BlendColor(bg, widgets.LogoGold, 0.12), shell.BlendColor(bg, widgets.LogoGold, 0.55)
	b := &taggedBubble{frame: canvas.NewRectangle(wash), pill: canvas.NewRectangle(wash),
		tag: canvas.NewText(title, shell.BlendColor(bg, fg, 0.75)), content: content}
	for _, r := range []*canvas.Rectangle{b.frame, b.pill} {
		r.StrokeColor, r.StrokeWidth = edge, 1
	}
	b.frame.CornerRadius = shell.CellCornerRadius
	b.tag.TextStyle = fyne.TextStyle{Italic: true}
	b.tag.TextSize = theme.CaptionTextSize()
	return container.New(b, b.frame, content, b.pill, b.tag)
}

// taggedBubble lays a preview out: its frame, the content inside it, and the
// title's tag across the frame's top edge, half above it.
type taggedBubble struct {
	frame, pill *canvas.Rectangle
	tag         *canvas.Text
	content     fyne.CanvasObject
}

// tagSize is the size of the tag's pill.
func (b *taggedBubble) tagSize() fyne.Size {
	text := b.tag.MinSize()
	return fyne.NewSize(text.Width+2*theme.InnerPadding(), text.Height+theme.Padding())
}

func (b *taggedBubble) Layout(_ []fyne.CanvasObject, size fyne.Size) {
	tag, inset := b.tagSize(), theme.InnerPadding()
	b.frame.Move(fyne.NewPos(0, tag.Height/2))
	// Never below nothing: a bubble just shown, before it is laid out, has
	// no size, and a frame of negative height breaks the painter.
	b.frame.Resize(fyne.NewSize(max(0, size.Width), max(0, size.Height-tag.Height/2)))
	b.pill.CornerRadius = tag.Height / 2
	b.pill.Move(fyne.NewPos(inset, 0))
	b.pill.Resize(tag)
	text := b.tag.MinSize()
	b.tag.Move(fyne.NewPos(inset+(tag.Width-text.Width)/2, (tag.Height-text.Height)/2))
	b.tag.Resize(text)
	b.content.Move(fyne.NewPos(inset, tag.Height))
	b.content.Resize(fyne.NewSize(max(0, size.Width-2*inset), max(0, size.Height-tag.Height-inset/2)))
}

func (b *taggedBubble) MinSize([]fyne.CanvasObject) fyne.Size {
	tag, inset := b.tagSize(), theme.InnerPadding()
	content := b.content.MinSize()
	return fyne.NewSize(max(content.Width, tag.Width+inset)+2*inset, tag.Height+content.Height+inset/2)
}
