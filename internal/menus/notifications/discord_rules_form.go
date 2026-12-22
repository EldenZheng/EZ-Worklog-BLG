package notifications

import (
	"fmt"
	"image/color"
	"strings"
	"unicode"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// rulesForm is the page's rules in their groups (ruleGroups), a card each,
// in the order they post. relayout makes room on the page as a message grows;
// slide follows a group growing or shrinking frame by frame, its chain the
// containers from the page in.
type rulesForm struct {
	groups   []*ruleGroup
	relayout func()
	slide    func(final bool, chain ...fyne.CanvasObject)
	// send posts the group's ticked rules: for Trigger those that hold now,
	// for real, else every one of them, as a test.
	send func(g *ruleGroup, trigger bool)
	// layer is where a dragged card's ghost and drop line are drawn, over the
	// page; with none, a drag still moves the card, unseen until dropped.
	layer *fyne.Container
}

// ruleGroup is one group's section: its heading, ticked to switch the whole
// group on and off, with its Send test and Trigger, what it does and how the
// last of them went, its cards, and Add rule under them, as Bulk review adds a PR. The
// cards ease open and shut as rules are added and removed.
type ruleGroup struct {
	def       groupDef
	form      *rulesForm
	on        *widget.Check
	test      *shell.BusyButton
	trigger   *shell.BusyButton
	outcome   *widget.RichText
	rows      []*ruleRow
	list      *fyne.Container
	morph     *shell.Morph
	addButton *widget.Button
	View      *fyne.Container
}

// ruleRow is one rule's card. Down its left side, the grip that drags it to
// another place in its group and the arrows that move it one place; across
// its head its tick (named for its place in its group), a Weekly rule's day,
// a Daily or Weekly rule's time, and its condition; then its message, what is
// wrong with it if anything, and a sample of what it posts.
type ruleRow struct {
	group     *ruleGroup
	on        *widget.Check
	day, at   *shell.GoldSelect // nil where the group has no such choice
	cond      *widget.Entry
	message   *widget.Entry
	note      *widget.RichText
	sample    *widget.Label
	sampleBox *fyne.Container
	// tools is the grip and the arrows, which share the filters' gold hover.
	tools    *fyne.Container
	up, down arrowTool
	frame    *canvas.Rectangle
	level    *easedLevel
	view     fyne.CanvasObject
	drag     cardDrag
}

func newRulesForm(rules []discordRule, off []string, relayout func(), slide func(final bool, chain ...fyne.CanvasObject)) *rulesForm {
	if relayout == nil {
		relayout = func() {}
	}
	f := &rulesForm{relayout: relayout, slide: slide}
	for _, def := range ruleGroups {
		f.groups = append(f.groups, f.newGroup(def, !contains(off, def.moment)))
	}
	for _, r := range rules {
		if g := groupOf(r.When); g >= 0 {
			f.groups[g].add(r)
		}
	}
	for _, g := range f.groups {
		g.restack()
	}
	return f
}

func (f *rulesForm) newGroup(def groupDef, on bool) *ruleGroup {
	g := &ruleGroup{def: def, form: f, list: container.NewVBox()}
	g.morph = shell.NewMorph(g.list)
	g.addButton = widget.NewButtonWithIcon("Add rule", theme.ContentAddIcon(), func() {
		g.grow(func() { g.add(g.newRule()) })
	})
	// The heading's tick switches the group: off, none of its rules posts,
	// each keeping its own tick for when the group is switched on again. The
	// heading's name ticks it too, as a check box's label does.
	g.on = widget.NewCheck("", func(bool) { g.switched() })
	g.on.Checked = on
	title := canvas.NewText(def.title, widgets.LogoGold)
	title.TextSize = theme.TextSize() + 4
	title.TextStyle = fyne.TextStyle{Bold: true}
	name := shell.NewTappable(container.NewVBox(layout.NewSpacer(), title, layout.NewSpacer()), func() {
		g.on.SetChecked(!g.on.Checked)
	})
	sender := func(label string, trigger bool) *shell.BusyButton {
		b := shell.NewBusyButton(label)
		b.OnTapped = func() {
			if f.send != nil {
				f.send(g, trigger)
			}
		}
		return b
	}
	g.test, g.trigger = sender("Send test", false), sender("Trigger", true)
	head := container.NewBorder(nil, nil, container.NewHBox(shell.GoldTickChoice(g.on), name), container.NewHBox(g.test.View, g.trigger.View))
	g.outcome = widget.NewRichText(&widget.TextSegment{Style: widget.RichTextStyle{
		SizeName: theme.SizeNameCaptionText, TextStyle: fyne.TextStyle{Italic: true}}})
	g.outcome.Wrapping = fyne.TextWrapWord
	g.outcome.Hide()
	g.View = container.NewVBox(head, widget.NewSeparator(), fillInNote(def.about), g.outcome, g.morph, container.NewHBox(g.addButton))
	return g
}

// switched lights the group's cards for the group's switch, and lets their
// ticks be changed only while it is on.
func (g *ruleGroup) switched() {
	for _, r := range g.rows {
		setEnabled(r.on, g.on.Checked)
		r.light()
	}
}

// sending shows Trigger or Send test working, the other held until it is
// done, or puts both back.
func (g *ruleGroup) sending(on, trigger bool) {
	pressed, other := g.test, g.trigger
	if trigger {
		pressed, other = other, pressed
	}
	pressed.Busy(on, pressed.Label())
	setEnabled(other, !on)
}

// tell says how the group's last Send test or Trigger went, under its heading: in red
// when it could not send. Empty text takes the line away.
func (g *ruleGroup) tell(text string, failed bool) {
	seg := g.outcome.Segments[0].(*widget.TextSegment)
	seg.Text = text
	seg.Style.ColorName = theme.ColorNameForeground
	if failed {
		seg.Style.ColorName = theme.ColorNameError
	}
	shown := !g.outcome.Hidden
	g.outcome.Hidden = text == ""
	g.outcome.Refresh()
	if shown || text != "" {
		g.form.relayout()
	}
}

// newRule is a rule as Add rule starts it: on, at the reminder time, a
// Weekly one on the week's last day of work.
func (g *ruleGroup) newRule() discordRule {
	r := discordRule{On: true, When: g.def.moment}
	if r.When == momentWeekly {
		r.Day = lastWorkDay
	}
	return r
}

// grow makes change to the group's cards, easing the group to its new
// height.
func (g *ruleGroup) grow(change func()) {
	g.morph.Snapshot()
	change()
	g.restack()
	g.morph.Change(0, func(final bool) {
		if g.form.slide != nil {
			g.form.slide(final, g.View)
		} else if final {
			g.form.relayout()
		}
	})
}

// disableAdding stops rules being added, when the page cannot save them.
func (f *rulesForm) disableAdding() {
	for _, g := range f.groups {
		g.addButton.Disable()
	}
}

// read is the rules as the cards hold them, group by group.
func (f *rulesForm) read() []discordRule {
	var rules []discordRule
	for _, g := range f.groups {
		for _, r := range g.rows {
			rules = append(rules, r.read())
		}
	}
	if rules == nil {
		rules = []discordRule{}
	}
	return rules
}

// off is the groups switched off, by moment.
func (f *rulesForm) off() []string {
	var off []string
	for _, g := range f.groups {
		if !g.on.Checked {
			off = append(off, g.def.moment)
		}
	}
	return off
}

func (r *ruleRow) read() discordRule {
	rule := discordRule{On: r.on.Checked, When: r.group.def.moment, If: strings.TrimSpace(r.cond.Text), Message: strings.TrimSpace(r.message.Text)}
	if r.day != nil {
		rule.Day = dayOf(r.day.Selected)
	}
	if r.at != nil {
		rule.At = timeOf(r.at.Selected)
	}
	return rule
}

// name is the rule as the page names it: "Weekly rule 2".
func (r *ruleRow) name() string {
	return fmt.Sprintf("%s %d", r.group.def.rule, r.group.index(r)+1)
}

// add puts rule's card at the foot of the group.
func (g *ruleGroup) add(rule discordRule) *ruleRow {
	f := g.form
	r := &ruleRow{group: g, level: newEasedLevel(shell.SlowFade, onLevel(rule.On && g.on.Checked))}
	r.frame = canvas.NewRectangle(color.Transparent)
	r.frame.CornerRadius = shell.CellCornerRadius
	paintCard(r.frame, r.level.now)
	r.on = widget.NewCheck("", nil)
	r.on.Checked = rule.On
	r.on.OnChanged = func(bool) { r.light() }
	setEnabled(r.on, g.on.Checked)

	lead := []fyne.CanvasObject{shell.GoldTickChoice(r.on)}
	if g.def.moment == momentWeekly {
		var names []string
		for _, d := range ruleDays {
			names = append(names, dayName(d))
		}
		var view fyne.CanvasObject
		r.day, view = choice(names, dayName(rule.Day), func() { r.refresh() })
		lead = append(lead, view)
	}
	if timed(g.def.moment) {
		var names []string
		for _, t := range ruleTimes {
			names = append(names, t.name)
		}
		var view fyne.CanvasObject
		r.at, view = choice(names, timeName(rule.At), func() { r.refresh() })
		lead = append(lead, view)
	}
	lead = append(lead, widget.NewLabelWithStyle("when", fyne.TextAlignLeading, fyne.TextStyle{Italic: true}))

	r.cond = widget.NewEntry()
	r.cond.SetPlaceHolder("always, or e.g. {logged} >= 480")
	r.cond.SetText(rule.If)
	r.cond.OnChanged = func(string) { r.refresh() }

	r.message = widget.NewMultiLineEntry()
	r.message.Wrapping = fyne.TextWrapWord
	r.message.SetMinRowsVisible(1)
	r.message.SetPlaceHolder("What it posts, e.g. Congrats! {date} is fully logged.")
	r.message.SetText(rule.Message)
	grow := shell.AutoGrow(r.message, 1, 6, f.relayout)
	r.message.OnChanged = func(string) {
		r.refresh()
		grow()
	}

	r.note = widget.NewRichText(&widget.TextSegment{Style: widget.RichTextStyle{
		ColorName: theme.ColorNameError, SizeName: theme.SizeNameCaptionText, TextStyle: fyne.TextStyle{Italic: true}}})
	r.note.Wrapping = fyne.TextWrapWord
	r.sample = widget.NewLabel("")
	r.sample.Wrapping = fyne.TextWrapWord
	r.sampleBox = previewBubble(r.sample, "Sample")
	remove := shell.FadeDeleteIcon(func() { g.remove(r) })

	head := container.NewBorder(nil, nil, container.NewHBox(lead...), container.NewCenter(remove), r.cond)
	// The message counts its rows again once laid out: how it wraps depends
	// on the width it is given.
	body := beside(container.NewVBox(container.New(regrow{grow}, r.message), r.note), r.sampleBox)
	r.tools = r.newTools()
	inset := theme.InnerPadding()
	main := container.NewBorder(nil, nil, container.NewVBox(r.tools), nil, container.NewVBox(head, body))
	r.view = container.NewStack(r.frame, container.New(layout.NewCustomPaddedLayout(inset, inset, inset, inset*1.5), main))
	g.rows = append(g.rows, r)
	r.refresh()
	return r
}

// choice is a gold select of names, wide enough for the longest with room to
// spare: the select measures itself with the app's padding, and the page's
// roomier fields would otherwise cut its words short.
func choice(names []string, selected string, changed func()) (*shell.GoldSelect, fyne.CanvasObject) {
	s := shell.NewGoldSelect(names, nil)
	s.Selected = selected
	s.OnChanged = func(string) { changed() }
	widest := float32(0)
	for _, name := range names {
		widest = max(widest, fyne.MeasureText(name, theme.TextSize(), fyne.TextStyle{Bold: true}).Width)
	}
	room := canvas.NewRectangle(color.Transparent)
	room.SetMinSize(fyne.NewSize(widest+6*theme.InnerPadding()+theme.IconInlineSize(), 0))
	return s, container.NewStack(room, s)
}

func (r *ruleRow) paint(level float32) { paintCard(r.frame, level) }

// light eases the card lit while it will post: ticked, in a group switched
// on.
func (r *ruleRow) light() { r.level.to(onLevel(r.on.Checked && r.group.on.Checked), r.paint) }

// refresh says what is wrong with the rule, if anything, and redraws its
// sample from the moment's made-up figures. An edit leaves the group's last
// test behind, so what it said goes.
func (r *ruleRow) refresh() {
	if g := r.group; g.outcome != nil && !g.outcome.Hidden {
		g.tell("", false)
	}
	rule := r.read()
	seg := r.note.Segments[0].(*widget.TextSegment)
	seg.Text = ""
	if err := rule.check(); err != nil {
		seg.Text = sentence(err)
	}
	if hidden := seg.Text == ""; r.note.Hidden != hidden {
		r.note.Hidden = hidden
	}
	r.note.Refresh()
	post := render(rule.Message, sampleValues(rule.When))
	r.sample.SetText(post)
	if hidden := post == ""; r.sampleBox.Hidden != hidden {
		r.sampleBox.Hidden = hidden
		r.sampleBox.Refresh()
	}
}

// sentence is err as a sentence: capitalised, with a full stop.
func sentence(err error) string {
	text := strings.TrimSuffix(err.Error(), ".")
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:] + "."
}

// index is row's place in the group, from 0, or -1.
func (g *ruleGroup) index(row *ruleRow) int {
	for i, r := range g.rows {
		if r == row {
			return i
		}
	}
	return -1
}

// move moves row by delta places in its group.
func (g *ruleGroup) move(row *ruleRow, delta int) {
	i := g.index(row)
	j := i + delta
	if i < 0 || j < 0 || j >= len(g.rows) {
		return
	}
	g.rows[i], g.rows[j] = g.rows[j], g.rows[i]
	g.restack()
}

// remove takes row out of its group. Nothing is lost until Save.
func (g *ruleGroup) remove(row *ruleRow) {
	if i := g.index(row); i >= 0 {
		g.grow(func() { g.rows = append(g.rows[:i], g.rows[i+1:]...) })
	}
}

// restack lays the group's cards out in their order, each named for its
// place, the first unable to move up and the last down.
func (g *ruleGroup) restack() {
	var views []fyne.CanvasObject
	for i, r := range g.rows {
		if i > 0 {
			views = append(views, shell.VGap(theme.Padding()))
		}
		views = append(views, r.view)
		r.on.Text = fmt.Sprintf("Rule %d", i+1)
		r.on.Refresh()
		r.setArrows(i > 0, i < len(g.rows)-1)
	}
	if len(views) == 0 {
		views = append(views, fillInNote("No rules here: nothing posts."))
	}
	g.list.Objects = views
	g.list.Refresh()
	g.form.relayout()
}

// setEnabled turns w on or off.
func setEnabled(w fyne.Disableable, on bool) {
	if on {
		w.Enable()
	} else {
		w.Disable()
	}
}

// fillInLegend lists every fill-in, grouped by the moments that know it, and
// how a condition is written.
func fillInLegend() fyne.CanvasObject {
	parts := []fyne.CanvasObject{fillInNote("Put a fill-in in a message, or test it in a condition: " +
		"{logged} >= 480 and {entries} == 0. Compare with == != < <= > >=, join with and, or, not and brackets. " +
		"Words such as yes, no or Sun need no quotes. A blank condition always holds.")}
	var rows []fyne.CanvasObject
	group := ""
	flush := func() {
		if len(rows) > 0 {
			parts = append(parts, subhead(group), container.NewGridWithColumns(2, rows...))
		}
		rows = nil
	}
	for _, f := range fillIns {
		if name := legendGroup(f.at); name != group {
			flush()
			group = name
		}
		text := widget.NewRichText(
			&widget.TextSegment{Text: "{" + f.name + "}", Style: widget.RichTextStyle{Inline: true, ColorName: theme.ColorNamePrimary, TextStyle: fyne.TextStyle{Bold: true}}},
			&widget.TextSegment{Text: "  " + f.about, Style: widget.RichTextStyle{Inline: true}},
		)
		// One line each: a wrapping cell would be measured before the
		// grid gives it its width, and stand far too tall.
		rows = append(rows, text)
	}
	flush()
	return container.NewVBox(parts...)
}

// legendGroup names the moments in at, as the legend heads its groups.
func legendGroup(at []string) string {
	switch {
	case len(at) == len(everyMoment):
		return "Every rule"
	case at[0] == momentPush:
		return "After a push"
	}
	return "Daily and Weekly rules"
}

// fillInNote is help in small print.
func fillInNote(text string) fyne.CanvasObject {
	note := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Italic: true})
	note.Wrapping = fyne.TextWrapWord
	note.SizeName = theme.SizeNameCaptionText
	return note
}

// fillInFold is the Fill-ins heading, gold with its line below and the
// disclosure arrow right beside its name, and the legend it slides open and
// shut. It starts shut. reflow follows the slide frame by frame.
func fillInFold(reflow func(final bool)) (head, area fyne.CanvasObject) {
	toggle, area := shell.CollapsibleTitle("Fill-ins", fillInLegend(), false, nil, reflow)
	if row, ok := toggle.(*fyne.Container); ok && len(row.Objects) == 1 {
		if tap, ok := row.Objects[0].(*shell.Tappable); ok {
			tap.Ripple = true
		}
	}
	return container.NewVBox(toggle, widget.NewSeparator()), area
}
