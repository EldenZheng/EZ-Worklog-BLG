package shell

import (
	"net/url"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// externalLinkIcon is the "opens in the browser" arrow out of a box, in the
// app's gold.
var externalLinkIcon = fyne.NewStaticResource("external-link.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16"><path fill="#cda236" d="M3.75 2h3.5a.75.75 0 0 1 0 1.5h-3.5a.25.25 0 0 0-.25.25v8.5c0 .138.112.25.25.25h8.5a.25.25 0 0 0 .25-.25v-3.5a.75.75 0 0 1 1.5 0v3.5A1.75 1.75 0 0 1 12.25 14h-8.5A1.75 1.75 0 0 1 2 12.25v-8.5C2 2.784 2.784 2 3.75 2Zm6.854-1h4.146a.25.25 0 0 1 .25.25v4.146a.25.25 0 0 1-.427.177L13.03 4.03 9.28 7.78a.751.751 0 0 1-1.042-.018.751.751 0 0 1-.018-1.042l3.75-3.75-1.543-1.543A.25.25 0 0 1 10.604 1Z"/></svg>`))

// ExternalLinkIcon is the icon that sits beside a link to GitHub.
func ExternalLinkIcon() fyne.Resource { return externalLinkIcon }

// linkIcon is the icon beside a hyperlink; tapping it opens the same page.
type linkIcon struct {
	widget.Icon
	u *url.URL
}

func newLinkIcon(u *url.URL) *linkIcon {
	i := &linkIcon{u: u}
	i.Resource = externalLinkIcon
	i.ExtendBaseWidget(i)
	return i
}

func (i *linkIcon) MinSize() fyne.Size {
	s := theme.TextSize()
	return fyne.NewSize(s, s)
}

func (i *linkIcon) Tapped(*fyne.PointEvent) { _ = fyne.CurrentApp().OpenURL(i.u) }

func (*linkIcon) Cursor() desktop.Cursor { return desktop.PointerCursor }

// HyperlinkWithIcon is a link and, beside it, the external-link icon.
func HyperlinkWithIcon(label string, u *url.URL) fyne.CanvasObject {
	return container.NewHBox(widget.NewHyperlink(label, u), container.NewCenter(newLinkIcon(u)))
}

// bellIcon is the Notifications tab's bell, drawn as Fyne draws its own
// icons (Material's), so the tab bar recolours it as it does the gear.
var bellIcon = fyne.NewStaticResource("bell.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path fill="#000000" d="M12 22c1.1 0 2-.9 2-2h-4c0 1.1.89 2 2 2zm6-6v-5c0-3.07-1.64-5.64-4.5-6.32V4c0-.83-.67-1.5-1.5-1.5s-1.5.67-1.5 1.5v.68C7.63 5.36 6 7.92 6 11v5l-2 2v1h16v-1l-2-2z"/></svg>`))

// BellIcon is the Notifications tab's icon.
func BellIcon() fyne.Resource { return bellIcon }
