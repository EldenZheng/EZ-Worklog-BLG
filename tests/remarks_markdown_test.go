package tests

import (
	"fmt"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/logwork"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

func TestMarkdownRemarkFormattingPreviewAndSave(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	rows, err := ui.Store.AppendRows([]backend.Row{{
		"date": shell.Today(), "type": backend.KindOther, "issue": "o/r#7", "remarks": "Café ☕",
	}})
	if err != nil {
		t.Fatal(err)
	}
	form := logwork.RowEditor(ui, rows[0], func() {}, nil).All()
	ui.Win.SetContent(form)
	var field fyne.CanvasObject
	walk(form, func(o fyne.CanvasObject) {
		if pane, ok := o.(*logwork.CommitTextPane); ok {
			field = pane.Description
		}
	})
	if field == nil {
		t.Fatal("missing remarks field")
	}
	entry := multiLineEntry(field)
	var tabs *shell.UnderlineTabs
	tools := map[string]fyne.Tappable{}
	walk(field, func(o fyne.CanvasObject) {
		if s, ok := o.(*shell.UnderlineTabs); ok {
			tabs = s
		}
		if b, ok := o.(*shell.TipCaption); ok {
			tools[b.Text] = b
		}
	})
	if tabs == nil || tabs.Selected != "Write" || entry == nil || tools["Bold"] == nil || tools["Italic"] == nil || tools["Numbered list"] == nil {
		t.Fatal("missing remarks formatting controls")
	}
	var header *fyne.Container
	walk(field, func(o fyne.CanvasObject) {
		if box, ok := o.(*fyne.Container); ok && len(box.Objects) > 0 && box.Objects[0] == tabs {
			header = box
		}
	})
	if header == nil {
		t.Fatal("Write and Preview must lead the formatting toolbar")
	}
	field.Resize(fyne.NewSize(300, 350))
	last := header.Objects[len(header.Objects)-1]
	if last.Position().Y == 0 || last.Position().Y+last.Size().Height > header.Size().Height ||
		entry.Position().Y < header.Size().Height {
		t.Fatal("the narrow editor must place its entry below the wrapped toolbar")
	}
	var writer *logwork.RemarkEntry
	walk(field, func(o fyne.CanvasObject) {
		if e, ok := o.(*logwork.RemarkEntry); ok {
			writer = e
		}
	})
	for _, tc := range []struct{ start, want string }{
		{"- one", "- one\n- "}, {"- one\n- ", "- one\n"}, {"  9. nine", "  9. nine\n  10. "},
		{"- [x] sent", "- [x] sent\n- [ ] "}, {"plain", "plain\n"}, {"~~~\n- sample", "~~~\n- sample\n"},
	} {
		writer.SetText("")
		writer.TypedShortcut(&fyne.ShortcutPaste{Clipboard: testClipboard(tc.start)})
		writer.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
		if writer.Text != tc.want {
			t.Fatalf("Enter after %q gave %q, want %q", tc.start, writer.Text, tc.want)
		}
	}
	entry.SetText("First\nSecond")
	entry.TypedShortcut(&fyne.ShortcutSelectAll{})
	tools["Numbered list"].Tapped(nil)
	if entry.Text != "1. First\n2. Second" {
		t.Fatalf("formatting selected lines produced %q", entry.Text)
	}
	entry.SetText("Café ☕")
	entry.TypedShortcut(&fyne.ShortcutSelectAll{})
	tools["Bold"].Tapped(nil)
	const formatted = "**Café ☕**"
	if entry.Text != formatted {
		t.Fatalf("formatting selection produced %q", entry.Text)
	}
	tabs.SetSelected("Preview")
	if len(header.Objects) != 1 || header.Objects[0] != tabs {
		t.Fatal("preview must keep both tabs and hide the editing tools")
	}
	var preview *widget.RichText
	walk(field, func(o fyne.CanvasObject) {
		if r, ok := o.(*widget.RichText); ok {
			preview = r
		}
	})
	if preview == nil || preview.String() != "Café ☕" || !preview.Segments[0].(*widget.TextSegment).Style.TextStyle.Bold {
		t.Fatal("preview did not show the formatted selection")
	}
	tabs.SetSelected("Write")
	if multiLineEntry(field) != entry || entry.Text != formatted {
		t.Fatal("returning to edit lost the original entry")
	}
	entry.SetText("")
	tools["Italic"].Tapped(nil)
	entry.TypedRune('é')
	if entry.Text != "*é*" {
		t.Fatalf("caret did not land inside the markers: %q", entry.Text)
	}
	tabs.SetSelected("Preview")
	tapButton(t, form, "Save")
	saved, err := ui.Store.ReadRows()
	if err != nil || len(saved) != 1 || saved[0]["remarks"] != "*é*" {
		t.Fatalf("saving from preview lost Markdown: %v, %v", saved, err)
	}
}

func TestSavedAndDayCardsHaveNoRemarksDisclosure(t *testing.T) {
	ui := weekUI(t)
	defer fyne.CurrentApp().Quit()
	row := backend.Row{"id": "image-row", "type": backend.KindOther, "remarks": "**Notes**", "issue_body": "![Screenshot](https://github.com/user-attachments/assets/example)"}
	for _, card := range []fyne.CanvasObject{logwork.RowTile(ui, row, func() {}), logwork.DayRowCard(ui, row, func() {})} {
		walk(card, func(o fyne.CanvasObject) {
			if _, ok := o.(*shell.Fold); ok {
				t.Fatal("compact saved and calendar cards should not have a remarks disclosure")
			}
		})
	}
}

func TestMarkdownRemarksThroughGitHubAndGeneratedBullets(t *testing.T) {
	raw := "    indented code\n\nLine one  \nLine **two**"
	row := backend.Row{"id": "id", "date": "2026-11-24", "mode": "subissue", "remarks": raw}
	for _, value := range []string{
		backend.WorklogRemarks(backend.WorklogIssueBody(row, raw)),
		backend.CapRemarks(raw),
	} {
		if value != raw {
			t.Fatalf("Markdown indentation or hard break lost: %q", value)
		}
	}
	const points = "**Bold**\n- *Italic*\n* `code`\n--flag"
	want := "- **Bold**\n- *Italic*\n- `code`\n- --flag"
	if got := backend.BuildRemarks([]backend.Commit{{Full: points}}); got != want {
		t.Fatalf("commit remarks = %q", got)
	}
	if got := backend.FitRemarks(backend.CleanBullets(want)); got != want {
		t.Fatalf("suggested remarks = %q", got)
	}
	items := []backend.CodeReviewItem{{URL: "https://github.com/o/r/pull/7", Minutes: 20, Notes: backend.ReviewNotes(points)}}
	body := backend.CodeReviewBody(items)
	got, err := backend.ParseCodeReviewItems(body)
	if err != nil || !strings.HasSuffix(body, "\n"+want) || backend.CodeReviewBody(got) != body {
		t.Fatalf("bulk review changed its notes: %q, %v", body, err)
	}
	const note = "[Earlier review](https://github.com/o/r/pull/9)"
	pasted := items[0].URL + " (20m)\n- " + note
	for _, input := range []string{pasted, strings.ReplaceAll(pasted, "\n", " ")} {
		if result := backend.ParsePastedReviews(input); len(result) != 1 || backend.CodeReviewBody(result) != pasted {
			t.Fatalf("pasted Markdown link became a separate PR: %+v", result)
		}
	}
}

func TestMarkdownRemarkBlocksAndCompactTitle(t *testing.T) {
	raw := "## **Release** review\n\n1. Check [build](https://example.org/build)\n2. ~~Retired~~\n\n> Next step\n\n```go\nfunc run() {}\n```"
	if got := logwork.RowTitle(&shell.UI{}, backend.Row{"remarks": raw}); got != "Release review" {
		t.Fatalf("compact remark title = %q", got)
	}
	var heading, list, link, strike, code bool
	var quote strings.Builder
	for _, s := range shell.RemarkSegments(raw) {
		switch v := s.(type) {
		case *widget.TextSegment:
			heading = heading || v.Text == "Release" && v.Style.TextStyle.Bold
			list = list || v.Text == "2. "
			strike = strike || v.Text == "Retired" && v.Style.TextStyle.Strikethrough
			if v.Style.QuotingDepth == 1 {
				quote.WriteString(v.Text)
			}
		case *widget.HyperlinkSegment:
			link = v.Text == "build" && v.URL.String() == "https://example.org/build"
		case *widget.CodeBlockSegment:
			code = v.Text == "func run() {}"
		}
	}
	if !heading || !list || !link || !strike || quote.String() != "Next step" || !code {
		t.Fatalf("heading %t, list %t, link %t, strike %t, quote %q, code %t", heading, list, link, strike, quote.String(), code)
	}
	if got := widget.NewRichText(shell.RemarkSegments("Line one\nLine two")...).String(); got != "Line one\nLine two" {
		t.Fatalf("legacy line breaks collapsed: %q", got)
	}
}

// The preview must show every block, at the width it is given. A RichText
// that scrolls itself kept the row pieces of its first layout, made before
// it had a width: past the first wrap, lines vanished and blocks landed below
// the field.
func TestMarkdownPreviewShowsEveryBlock(t *testing.T) {
	for _, width := range []float32{420, 900} {
		t.Run(fmt.Sprint(width), func(t *testing.T) { checkPreviewBlocks(t, width) })
	}
}

func checkPreviewBlocks(t *testing.T, width float32) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	raw := "### Review\nPlain **bold** text that runs on long enough to wrap in the field.\nSecond line.\n\n" +
		"- one\n- two\n  - nested\n- [x] done\n\n1. first\n2. second\n\n> quoted\n\n```\ncode()\n```\n\nAfter the code."
	rows, err := ui.Store.AppendRows([]backend.Row{{
		"date": shell.Today(), "type": backend.KindOther, "issue": "o/r#7", "remarks": raw,
	}})
	if err != nil {
		t.Fatal(err)
	}
	form := logwork.RowEditor(ui, rows[0], func() {}, nil).All()
	ui.Win.SetContent(form)
	ui.Win.Resize(fyne.NewSize(width, 900))
	var tabs *shell.UnderlineTabs
	walk(form, func(o fyne.CanvasObject) {
		if s, ok := o.(*shell.UnderlineTabs); ok && tabs == nil {
			tabs = s
		}
	})
	tabs.SetSelected("Preview")
	var preview *widget.RichText
	walk(form, func(o fyne.CanvasObject) {
		if r, ok := o.(*widget.RichText); ok && preview == nil && len(r.Segments) > 10 {
			preview = r
		}
	})
	if preview == nil {
		t.Fatal("missing remarks preview")
	}
	var drawn strings.Builder
	var visit func(o fyne.CanvasObject, at fyne.Position)
	visit = func(o fyne.CanvasObject, at fyne.Position) {
		at = at.Add(o.Position())
		switch v := o.(type) {
		case *canvas.Text:
			if v.Text != "" {
				drawn.WriteString(v.Text + "|")
				if at.Y+v.Size().Height > preview.Size().Height+1 {
					t.Errorf("%q drawn at %v, below the preview's %v", v.Text, at, preview.Size())
				}
			}
		case *fyne.Container:
			for _, c := range v.Objects {
				visit(c, at)
			}
		case fyne.Widget:
			for _, c := range test.WidgetRenderer(v).Objects() {
				visit(c, at)
			}
		}
	}
	for _, o := range test.WidgetRenderer(preview).Objects() {
		visit(o, fyne.Position{})
	}
	for _, want := range []string{"Review", "Second", "nested", "☑ ", "second", "quoted", "code()", "After"} {
		if !strings.Contains(drawn.String(), want) {
			t.Errorf("preview did not draw %q; drew %s", want, drawn.String())
		}
	}
	if strings.Contains(drawn.String(), "• |☑") {
		t.Error("a task should show its box in place of a bullet")
	}
}

// A GitHub table in the remarks shows as a grid, its header bold, its cells
// keeping their Markdown, and reaches GitHub unchanged.
func TestMarkdownRemarkTable(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	raw := "Breakdown:\n| Task | Minutes |\n|---|--:|\n| Review the ticket | 15 |\n| **Total** | **~180** |"
	segments := shell.RemarkSegments(raw)
	for _, s := range segments {
		if _, ok := s.Visual().(*shell.RemarkTableView); ok && (s.Inline() || !strings.HasPrefix(s.Textual(), "Task | Minutes\n")) {
			t.Fatalf("the table should be its own block, got %q", s.Textual())
		}
	}
	rich := widget.NewRichText(segments...)
	rich.Wrapping = fyne.TextWrapWord
	w := test.NewWindow(rich)
	defer w.Close()
	w.Resize(fyne.NewSize(500, 300))
	var table *shell.RemarkTableView
	for _, o := range test.WidgetRenderer(rich).Objects() {
		if v, ok := o.(*shell.RemarkTableView); ok {
			table = v
		}
	}
	if table == nil || len(table.Cells) != 3 || len(table.Cells[0]) != 2 {
		t.Fatal("the table did not become a grid")
	}
	cell := func(row, col int) *widget.TextSegment { return table.Cells[row][col].Segments[0].(*widget.TextSegment) }
	if head := cell(0, 0); head.Text != "Task" || !head.Style.TextStyle.Bold {
		t.Fatal("the header row should be bold")
	}
	if total := cell(2, 1); table.Cells[2][1].String() != "~180" || !total.Style.TextStyle.Bold || total.Style.Alignment != fyne.TextAlignTrailing {
		t.Fatalf("a cell lost its Markdown or its column's alignment: %+v", total)
	}
	if first, second := table.Cells[1][0], table.Cells[1][1]; table.Size().Width == 0 || first.Position().X+first.Size().Width > second.Position().X {
		t.Fatal("the columns should sit side by side")
	}
	row := backend.Row{"id": "id", "date": "2026-11-24", "mode": "subissue", "remarks": raw}
	if got := backend.WorklogRemarks(backend.WorklogIssueBody(row, raw)); got != raw {
		t.Fatalf("the table changed on its way through GitHub: %q", got)
	}
}

type testClipboard string

func (c testClipboard) Content() string { return string(c) }
func (testClipboard) SetContent(string) {}
