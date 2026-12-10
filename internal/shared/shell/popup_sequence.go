package shell

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
)

// PopupSequence is one popup for messages that follow straight on from each
// other: a push's progress, a question it stops to ask, its result. Each
// message keeps the shape it has on its own: Progress is PushSpinner's compact
// box, Show a confirmation, ShowInformation Fyne's information dialog. Going
// from one to the next, the popup eases to the next one's width and height
// while the next slides in, and the backdrop stays.
type PopupSequence struct {
	ui    *UI
	popup *widget.PopUp
	view  *Morph
	// size is the size the popup shows at, eased from one message to the next.
	size   fyne.Size
	resize *fyne.Animation
	// spinner is the progress shown now, nil while another message is.
	spinner *sequenceSpinner
	// title and last are the spinner's heading and the progress reported
	// last, for ResumeProgress; reported says there is any.
	title    string
	last     backend.FetchProgress
	reported bool
	// shown counts the messages asked for, so one waiting for the popup to
	// open gives way to any asked for after it.
	shown int
}

type sequenceSpinner struct {
	title     string
	indicator *loadingIndicator
	view      fyne.CanvasObject
}

func (ui *UI) NewPopupSequence() *PopupSequence { return &PopupSequence{ui: ui} }

// Show turns the popup into a message with ShowConfirmation's shape.
func (p *PopupSequence) Show(title string, body fyne.CanvasObject, buttons *fyne.Container) {
	var footer fyne.CanvasObject
	if buttons != nil {
		buttons.Layout = layout.NewCustomPaddedHBoxLayout(3 * theme.Padding())
		footer = buttons
	}
	content, size := p.ui.confirmationView(title, body, footer, fyne.Size{})
	// The scroll reports only its viewport minimum. Keep the measured room
	// for its message so the popup eases to the fitted size.
	p.present(withMinSize(content, size), nil)
}

// ShowInformation turns the popup into a notice with the shape of Fyne's
// information dialog (ShowInformation); OK runs ok.
func (p *PopupSequence) ShowInformation(title, message string, ok func()) {
	text := &widget.Label{Text: message, Alignment: fyne.TextAlignCenter, Wrapping: fyne.TextWrapWord}
	button := &widget.Button{Text: "OK", OnTapped: ok}
	view := stockDialogView(title, theme.InfoIcon(), text, container.NewGridWithColumns(1, button))
	// As Fyne sizes a text dialog: as wide as the message on one line, up to
	// 600 and nine tenths of the window, and as tall as it then needs.
	noWrap := widget.NewLabel(message).MinSize().Width + dialogPadWidth + theme.Padding()*2
	width := min(noWrap, 600, p.ui.Win.Canvas().Size().Width*0.9)
	view.Resize(fyne.NewSize(width, view.MinSize().Height))
	p.present(withMinSize(view, fyne.NewSize(width, view.MinSize().Height)), nil)
}

// Progress turns the popup into PushSpinner's compact box headed title, its
// bar saying "Starting…", and returns Report. A popup already showing
// progress under the same heading starts it again in place.
func (p *PopupSequence) Progress(title string) func(backend.FetchProgress) {
	p.title, p.reported = title, false
	if s := p.spinner; s != nil && s.title == title {
		s.indicator.SetActive(false)
		startSpinner(s.indicator)
		return p.Report
	}
	p.showSpinner(title)
	return p.Report
}

// ResumeProgress turns the popup back into the progress Progress showed
// last, where Report left it: for a push that stopped to ask something.
func (p *PopupSequence) ResumeProgress() {
	if p.spinner != nil {
		return
	}
	p.showSpinner(p.title)
}

// Report shows progress in the popup's progress box, and keeps it for
// ResumeProgress while another message shows. It is safe to call from any
// goroutine.
func (p *PopupSequence) Report(progress backend.FetchProgress) {
	fyne.Do(func() {
		p.last, p.reported = progress, true
		if p.spinner == nil || p.popup == nil {
			return
		}
		p.spinner.indicator.ShowProgress(true, progress)
		p.growForSpinner()
	})
}

func (p *PopupSequence) showSpinner(title string) {
	indicator := NewLoadingIndicator()
	startSpinner(indicator)
	if p.reported {
		indicator.ShowProgress(true, p.last)
	}
	// PushSpinner's box: a fixed narrow width, a caption too long for it
	// wrapping onto a second line rather than widening the popup.
	body := container.NewPadded(container.New(&fixedWidthLayout{width: 320}, indicator.View))
	view := stockDialogView(title, nil, body, container.NewGridWithColumns(1))
	spinner := &sequenceSpinner{title: title, indicator: indicator, view: view}
	p.present(view, spinner)
}

func startSpinner(indicator *loadingIndicator) {
	indicator.SetActive(true)
	// It opens saying so, not with an empty line the first step's caption
	// then fills, mid-way through the popup growing in.
	indicator.Caption.SetText("Starting…")
	indicator.Caption.Wrapping = fyne.TextWrapWord
}

// growForSpinner eases the popup taller when the progress caption needs
// another line, as PushSpinner does. It never shrinks mid-push.
func (p *PopupSequence) growForSpinner() {
	if p.resize != nil {
		return // easing to a size already
	}
	want := p.spinner.view.MinSize()
	if want.Height <= p.size.Height+0.5 {
		return
	}
	p.easeTo(fyne.NewSize(max(p.size.Width, want.Width), want.Height))
}

// present shows view, opening the popup or sliding view in over what it
// shows. spinner is view's progress, nil for any other message.
func (p *PopupSequence) present(view fyne.CanvasObject, spinner *sequenceSpinner) {
	p.stopSpinner()
	p.spinner = spinner
	p.shown++
	shown := p.shown
	if p.popup == nil {
		p.view = NewMorph(view)
		p.view.OwnWidth = true
		p.size = view.MinSize()
		p.popup = p.ui.showFramedPopup(container.New(&sequenceLayout{p}, p.view), p.size)
		return
	}
	whenPopupOpen(p.popup, func() {
		if p.popup == nil || p.shown != shown {
			return // closed, or another message asked for since
		}
		if topPopUp(p.popup.Canvas) == p.popup {
			p.popup.Canvas.Unfocus()
		}
		eachButton(p.view.Content, func(b *widget.Button) { b.Disable() })
		if !animationsOn() {
			p.view.Content = view
			p.view.Refresh()
			p.place(view.MinSize())
			return
		}
		p.view.Swap(view, 1, nil)
		p.easeTo(view.MinSize())
		trackPopupPresses(p.popup)
	})
}

// easeTo resizes the popup to size, in its window's middle, over the time
// a message takes to slide in.
func (p *PopupSequence) easeTo(size fyne.Size) {
	if p.resize != nil {
		p.resize.Stop()
	}
	if !animationsOn() {
		p.place(size)
		return
	}
	from := p.size
	var resize *fyne.Animation
	resize = fyne.NewAnimation(MorphTime, func(f float32) {
		if p.resize != resize || p.popup == nil {
			return
		}
		p.place(fyne.NewSize(from.Width+(size.Width-from.Width)*f, from.Height+(size.Height-from.Height)*f))
		if f >= 1 {
			p.resize = nil
		}
	})
	resize.Curve = EaseInOutCubic
	p.resize = resize
	resize.Start()
}

func (p *PopupSequence) place(size fyne.Size) {
	window := p.popup.Canvas.Size()
	p.size = size.Min(window)
	p.popup.Resize(p.size)
	p.popup.Move(fyne.NewPos((window.Width-p.size.Width)/2, (window.Height-p.size.Height)/2))
	Repaint(p.popup)
}

// stopSpinner stops the progress shown, if any, as another message takes its
// place: the bar holds still as it slides away.
func (p *PopupSequence) stopSpinner() {
	if p.spinner == nil {
		return
	}
	p.spinner.indicator.Bar.Stop()
	if a := p.spinner.indicator.animRunning; a != nil {
		a.Stop()
		p.spinner.indicator.animRunning = nil
	}
	p.spinner = nil
}

// Close closes the popup with the usual closing motion.
func (p *PopupSequence) Close() {
	if p.popup == nil {
		return
	}
	p.stopSpinner()
	if p.view.move != nil {
		p.view.move.Stop()
	}
	if p.resize != nil {
		p.resize.Stop()
		p.resize = nil
	}
	ClosePopUp(p.popup)
	p.popup, p.view = nil, nil
}

// sequenceLayout holds the popup's messages at the size the popup is eased
// to, not at the next message's own: that one is laid out at its own width
// (Morph.OwnWidth) and shows as the popup widens.
type sequenceLayout struct{ p *PopupSequence }

func (l *sequenceLayout) MinSize([]fyne.CanvasObject) fyne.Size { return l.p.size }

func (l *sequenceLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objects {
		o.Move(fyne.Position{})
		o.Resize(size)
	}
}

// withMinSize is content, never laid out smaller than size.
func withMinSize(content fyne.CanvasObject, size fyne.Size) fyne.CanvasObject {
	minimum := canvas.NewRectangle(color.Transparent)
	minimum.SetMinSize(size)
	return container.NewStack(minimum, content)
}

// Fyne's dialog padding (dialog.padWidth and padHeight).
const (
	dialogPadWidth  = float32(32)
	dialogPadHeight = float32(16)
)

// stockDialogView lays out a title, content and buttons, with icon at the top
// right if not nil, as Fyne's own dialogs do, so a message in a popup sequence
// keeps the shape it has as a stock dialog.
func stockDialogView(title string, icon fyne.Resource, content, buttons fyne.CanvasObject) fyne.CanvasObject {
	var image fyne.CanvasObject = &layout.Spacer{}
	if icon != nil {
		image = &canvas.Image{Resource: icon}
	}
	// A shade see-through, as Fyne's: the icon, drawn under it, shows faintly.
	surface := color.NRGBAModel.Convert(theme.Color(theme.ColorNameOverlayBackground)).(color.NRGBA)
	surface.A = 230
	background := canvas.NewRectangle(surface)
	background.CornerRadius = theme.Size(theme.SizeNameDialogRadius)
	label := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	return container.New(stockDialogLayout{}, image, background, content, buttons, label)
}

// stockDialogLayout is Fyne's dialogLayout: the icon, the background, the
// content, the buttons and the title, in that order.
type stockDialogLayout struct{}

func (stockDialogLayout) Layout(obj []fyne.CanvasObject, size fyne.Size) {
	btnMin := obj[3].MinSize()
	labelMin := obj[4].MinSize()

	iconHeight := dialogPadHeight*2 + labelMin.Height*2 - theme.Padding()
	obj[0].Resize(fyne.NewSize(iconHeight, iconHeight))
	obj[0].Move(fyne.NewPos(size.Width-iconHeight+theme.Padding(), -theme.Padding()))

	obj[1].Move(fyne.NewPos(0, 0))
	obj[1].Resize(size)

	obj[3].Resize(btnMin)
	obj[3].Move(fyne.NewPos(size.Width/2-(btnMin.Width/2), size.Height-dialogPadHeight-btnMin.Height))

	contentStart := obj[4].Position().Y + labelMin.Height + dialogPadHeight
	contentEnd := obj[3].Position().Y - theme.Padding()
	obj[2].Move(fyne.NewPos(dialogPadWidth/2, labelMin.Height+dialogPadHeight))
	obj[2].Resize(fyne.NewSize(size.Width-dialogPadWidth, contentEnd-contentStart))
}

func (stockDialogLayout) MinSize(obj []fyne.CanvasObject) fyne.Size {
	contentMin := obj[2].MinSize()
	btnMin := obj[3].MinSize()
	labelMin := obj[4].MinSize()
	width := max(contentMin.Width, btnMin.Width, labelMin.Width) + dialogPadWidth
	height := contentMin.Height + btnMin.Height + labelMin.Height + theme.Padding() + dialogPadHeight*2
	return fyne.NewSize(width, height)
}
