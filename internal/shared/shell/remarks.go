package shell

import (
	"html"
	"net/url"
	"os"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	gfm "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	xhtml "golang.org/x/net/html"

	"worklog/internal/shared/backend"
)

// Keep the whole screenshot visible in a narrow or split editor.
type remarkScreenshot struct {
	widget.ImageSegment
	path string
	ui   *UI
}

func (s *remarkScreenshot) Visual() fyne.CanvasObject {
	image := canvas.NewImageFromFile(s.path)
	image.FillMode = canvas.ImageFillContain
	image.SetMinSize(fyne.NewSize(1, 160))
	if s.ui != nil {
		return s.ui.ImageButton(image, backend.ChatPictureAt(s.path))
	}
	return image
}

// A new preview creates a new segment for each attachment.
func (*remarkScreenshot) Update(fyne.CanvasObject) {}

type hostedScreenshot struct {
	widget.ImageSegment
	store *backend.Store
	url   *url.URL
	ui    *UI
}

func (s *hostedScreenshot) Visual() fyne.CanvasObject {
	fallback := widget.NewHyperlink(backend.OrDefault(s.Title, "Open image on GitHub"), s.url)
	fallback.Truncation = fyne.TextTruncateEllipsis
	box := container.NewStack(VGap(160), container.NewCenter(fallback))
	// The fixed preview height keeps the bubble still when its image arrives.
	go func() {
		path, err := s.store.LoadRemarkImage(s.url.String())
		if err != nil {
			return
		}
		fyne.Do(func() {
			image := (&remarkScreenshot{path: path, ui: s.ui}).Visual()
			box.Objects = []fyne.CanvasObject{image}
			box.Refresh()
		})
	}()
	return box
}

// Each segment owns its visual and fills it when the download finishes.
func (*hostedScreenshot) Update(fyne.CanvasObject) {}

// GitHub's browser editor can insert an HTML img instead of Markdown.
func remarkHTMLImage(raw string) (src, alt string) {
	z := xhtml.NewTokenizer(strings.NewReader(strings.TrimSpace(raw)))
	kind := z.Next()
	if kind != xhtml.StartTagToken && kind != xhtml.SelfClosingTagToken {
		return "", ""
	}
	t := z.Token()
	if t.Data != "img" || z.Next() != xhtml.ErrorToken {
		return "", ""
	}
	for _, a := range t.Attr {
		switch a.Key {
		case "alt":
			alt = a.Val
		case "src":
			src = a.Val
		}
	}
	return src, alt
}

func RemarkBody(markdown string, store *backend.Store) *widget.RichText {
	body := widget.NewRichText(RemarkPreview(markdown, store)...)
	body.Wrapping = fyne.TextWrapWord
	return body
}

var remarkMarkdown = goldmark.New(goldmark.WithExtensions(extension.Strikethrough, extension.Linkify, extension.TaskList, extension.Table))

// RemarkSegments is shared by the editor preview and the Status day panel.
// Old notes use single newlines to separate points, so keep soft breaks too.
func RemarkSegments(markdown string) []widget.RichTextSegment { return RemarkPreview(markdown, nil) }

func RemarkPreview(markdown string, store *backend.Store) []widget.RichTextSegment {
	return remarkPreview(markdown, store, nil)
}

// PreviewRemarks lets the editor open both local and downloaded screenshots.
func (ui *UI) PreviewRemarks(markdown string) []widget.RichTextSegment {
	return remarkPreview(markdown, ui.Store, ui)
}

func remarkPreview(markdown string, store *backend.Store, ui *UI) []widget.RichTextSegment {
	if markdown == "" {
		return nil
	}
	source := []byte(strings.ReplaceAll(markdown, "\r\n", "\n"))
	doc := remarkMarkdown.Parser().Parse(text.NewReader(source))
	return renderRemarks(doc, source, store, ui)
}

// Status keeps the worklog text compact. Strip image nodes before creating
// any visuals so opening the panel never reads or downloads an attachment.
func StatusRemarks(markdown, issueBody, issueURL string) *widget.RichText {
	source := []byte(strings.ReplaceAll(markdown, "\r\n", "\n"))
	doc := remarkMarkdown.Parser().Parse(text.NewReader(source))
	found := stripStatusImages(doc, source)
	if !found && issueBody != "" {
		body := backend.WorklogRemarks(issueBody)
		if body != markdown && (strings.Contains(body, "![") || strings.Contains(strings.ToLower(body), "<img")) {
			raw := []byte(body)
			found = stripStatusImages(remarkMarkdown.Parser().Parse(text.NewReader(raw)), raw)
		}
	}
	segments := renderRemarks(doc, source, nil, nil)
	if found {
		if len(segments) > 0 && segments[len(segments)-1].Inline() {
			segments = append(segments, &widget.TextSegment{Style: widget.RichTextStyleParagraph})
		}
		u, err := url.Parse(issueURL)
		if err == nil && u.Scheme == "https" && u.Hostname() == "github.com" {
			segments = append(segments, &widget.HyperlinkSegment{Text: "View attached image on GitHub", URL: u})
		} else {
			segments = append(segments, &widget.TextSegment{Text: "Image attached", Style: widget.RichTextStyleParagraph})
		}
	}
	body := widget.NewRichText(segments...)
	body.Wrapping = fyne.TextWrapWord
	return body
}

func stripStatusImages(parent ast.Node, source []byte) bool {
	found := false
	for child := parent.FirstChild(); child != nil; {
		next := child.NextSibling()
		switch child.(type) {
		case *ast.Image:
			parent.RemoveChild(parent, child)
			found = true
		case *ast.RawHTML, *ast.HTMLBlock:
			raw := string(child.Text(source))
			if strings.Contains(strings.ToLower(raw), "<img") {
				tokens := xhtml.NewTokenizer(strings.NewReader(raw))
				var rest strings.Builder
				removed := false
				for kind := tokens.Next(); kind != xhtml.ErrorToken; kind = tokens.Next() {
					if kind == xhtml.StartTagToken || kind == xhtml.SelfClosingTagToken {
						name, _ := tokens.TagName()
						if strings.EqualFold(string(name), "img") {
							removed = true
							continue
						}
					}
					rest.Write(tokens.Raw())
				}
				if removed {
					if text := strings.TrimSpace(rest.String()); text != "" {
						parent.InsertBefore(parent, child, ast.NewString([]byte(text)))
					}
					parent.RemoveChild(parent, child)
					found = true
				}
			}
		default:
			if stripStatusImages(child, source) {
				found = true
				if !child.HasChildren() {
					parent.RemoveChild(parent, child)
				}
			}
		}
		child = next
	}
	return found
}

func renderRemarks(doc ast.Node, source []byte, store *backend.Store, ui *UI) []widget.RichTextSegment {
	var segments []widget.RichTextSegment
	var render func(ast.Node, widget.RichTextStyle, int)
	render = func(node ast.Node, style widget.RichTextStyle, depth int) {
		write := func(s string) {
			segments = append(segments, &widget.TextSegment{Text: s, Style: style})
		}
		link := func(label, dest string) {
			u, err := url.Parse(dest)
			if err == nil && ((u.Scheme == "http" || u.Scheme == "https") && u.Host != "" || u.Scheme == "mailto") {
				segments = append(segments, &widget.HyperlinkSegment{Text: label, URL: u, TextStyle: style.TextStyle, SizeName: style.SizeName})
			} else {
				write(label)
			}
		}
		imageBlock := func(ref, alt string) {
			var seg widget.RichTextSegment
			if path := store.RemarkImagePath(ref); path != "" {
				if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
					seg = &remarkScreenshot{path: path, ui: ui, ImageSegment: widget.ImageSegment{Title: alt}}
				}
			} else if store != nil && backend.IsHostedRemarkImage(ref) {
				u, _ := url.Parse(ref)
				seg = &hostedScreenshot{ImageSegment: widget.ImageSegment{Title: alt}, store: store, url: u, ui: ui}
			}
			if seg == nil {
				if store != nil {
					if u, err := url.Parse(ref); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
						link(backend.OrDefault(alt, "Open image"), ref)
						return
					}
				}
				write(backend.OrDefault(alt, "Image"))
				return
			}
			if len(segments) > 0 && segments[len(segments)-1].Inline() {
				segments = append(segments, &widget.TextSegment{Style: widget.RichTextStyleParagraph})
			}
			segments = append(segments, seg)
		}
		switch n := node.(type) {
		case *ast.Text:
			s := markdownText(n.Value(source))
			if n.SoftLineBreak() || n.HardLineBreak() {
				s += "\n"
			}
			write(s)
			return
		case *ast.String:
			write(string(n.Value))
			return
		case *ast.Emphasis:
			if n.Level == 2 {
				style.TextStyle.Bold = true
			} else {
				style.TextStyle.Italic = true
			}
		case *gfm.Strikethrough:
			style.TextStyle.Strikethrough = true
		case *ast.Heading:
			style.TextStyle.Bold = true
			style.ColorName = theme.ColorNamePrimary
			style.SizeName = theme.SizeNameSubHeadingText
			if n.Level == 1 {
				style.SizeName = theme.SizeNameHeadingText
			}
		case *ast.Blockquote:
			style.QuotingDepth++
			style.TextStyle.Italic = true
		case *ast.CodeSpan:
			code := widget.RichTextStyleCodeInline
			code.TextStyle = style.TextStyle
			code.TextStyle.Monospace = true
			code.QuotingDepth = style.QuotingDepth
			style = code
			write(strings.ReplaceAll(string(n.Text(source)), "\n", " "))
			return
		case *ast.CodeBlock, *ast.FencedCodeBlock:
			segments = append(segments, &widget.CodeBlockSegment{Text: strings.TrimSuffix(string(node.Lines().Value(source)), "\n")})
			return
		case *ast.AutoLink:
			dest := string(n.URL(source))
			if n.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(dest, "mailto:") {
				dest = "mailto:" + dest
			}
			link(string(n.Label(source)), dest)
			return
		case *ast.Link:
			link(markdownText(n.Text(source)), markdownText(n.Destination))
			return
		case *ast.Image:
			imageBlock(markdownText(n.Destination), markdownText(n.Text(source)))
			return
		case *ast.RawHTML, *ast.HTMLBlock:
			// Worklogs often mention literal tags, such as <input>.
			raw := strings.TrimSuffix(string(node.Text(source)), "\n")
			if src, alt := remarkHTMLImage(raw); src != "" {
				imageBlock(src, alt)
				return
			}
			if strings.HasPrefix(strings.TrimSpace(raw), "<!--") && strings.HasSuffix(strings.TrimSpace(raw), "-->") {
				return
			}
			write(raw)
		case *ast.ThematicBreak:
			segments = append(segments, &widget.SeparatorSegment{})
			return
		case *gfm.Table:
			// Each cell is rendered on its own, then the table is one block.
			outer := segments
			table := &remarkTable{}
			for row := n.FirstChild(); row != nil; row = row.NextSibling() {
				_, head := row.(*gfm.TableHeader)
				var cells [][]widget.RichTextSegment
				for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
					segments = nil
					cellStyle := widget.RichTextStyleInline
					if head {
						cellStyle.TextStyle.Bold = true
						cellStyle.ColorName = theme.ColorNamePrimary
					}
					for c := cell.FirstChild(); c != nil; c = c.NextSibling() {
						render(c, cellStyle, 0)
					}
					if tc, ok := cell.(*gfm.TableCell); ok {
						alignCell(segments, cellAlignment(tc.Alignment))
					}
					cells = append(cells, segments)
				}
				table.rows = append(table.rows, cells)
			}
			segments = outer
			if len(segments) > 0 && segments[len(segments)-1].Inline() {
				segments = append(segments, &widget.TextSegment{Style: widget.RichTextStyleParagraph})
			}
			segments = append(segments, table)
			return
		case *ast.List:
			number := n.Start
			for item := n.FirstChild(); item != nil; item = item.NextSibling() {
				marker := "• "
				if n.IsOrdered() {
					marker = strconv.Itoa(number) + ". "
					number++
				} else if block := item.FirstChild(); block != nil {
					// GitHub shows a task's box in place of its bullet.
					if _, task := block.FirstChild().(*gfm.TaskCheckBox); task {
						marker = ""
					}
				}
				write(strings.Repeat("  ", depth) + marker)
				render(item, style, depth+1)
			}
			return
		case *gfm.TaskCheckBox:
			if n.IsChecked {
				write("☑ ")
			} else {
				write("☐ ")
			}
			return
		}
		for c := node.FirstChild(); c != nil; c = c.NextSibling() {
			render(c, style, depth)
		}
		switch node.(type) {
		case *ast.Heading, *ast.Paragraph, *ast.TextBlock, *ast.HTMLBlock:
			segments = append(segments, &widget.TextSegment{Style: widget.RichTextStyleParagraph})
		}
		if h, ok := node.(*ast.Heading); ok && h.Level <= 2 {
			segments = append(segments, &widget.SeparatorSegment{})
		}
	}
	render(doc, widget.RichTextStyleInline, 0)
	return segments
}

func markdownText(value []byte) string {
	return html.UnescapeString(string(util.UnescapePunctuations(value)))
}

// RemarkTitle is the first visible line for compact cards whose only title
// is their remarks. Explicit issue and meeting titles bypass Markdown.
func RemarkTitle(markdown string) string {
	var line strings.Builder
	for _, seg := range RemarkSegments(markdown) {
		first, _, newline := strings.Cut(seg.Textual(), "\n")
		line.WriteString(first)
		if (newline || !seg.Inline()) && strings.TrimSpace(line.String()) != "" {
			break
		}
	}
	return strings.TrimSpace(line.String())
}
