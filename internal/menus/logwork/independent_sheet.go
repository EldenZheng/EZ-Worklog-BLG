package logwork

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

const independentPrefixLabel = "Add Elden: <date> - Ad Hocs: prefix"

// Keep the lookup, GitHub creation and local recording of a parent together.
var independentParentMu sync.Mutex

func independentParentPatch(ui *shell.UI, row backend.Row) (backend.Row, error) {
	if row["issue"] == "" {
		rows, err := ui.Store.ReadRows()
		if err != nil {
			return nil, err
		}
		for _, sibling := range rows {
			if sibling["independent_batch"] == row["independent_batch"] && sibling["issue"] != "" {
				return backend.Row{"issue": sibling["issue"], "mode": "subissue"}, nil
			}
		}
	}
	return backend.EnsureIssueRef(ui.Cfg, row)
}

type independentInput struct {
	title  *worklogTitleField
	mins   *widget.Entry
	text   *commitText
	prefix *widget.Check
	number *widget.Label
	view   fyne.CanvasObject
}

type independentSheet struct {
	ui           *shell.UI
	view         fyne.CanvasObject
	parent       *worklogTitleField
	parentPrefix *widget.Check
	repo         func() string
	rows         *fyne.Container
	morph        *shell.Morph
	total        *widget.Label
	inputs       []*independentInput
	relayout     func()
	onTotal      func(int)
	say          func(string)
}

func newIndependentSheet(ui *shell.UI, relayout func(), onTotal func(int), say func(string)) *independentSheet {
	pick := ui.NewRepoPicker()
	s := &independentSheet{ui: ui, repo: pick.Value, rows: container.NewVBox(), relayout: relayout, onTotal: onTotal, say: say}
	s.morph = shell.NewMorph(s.rows)
	s.parent = newTitleField(ui, "Combined parent title", "", independentKind, func() string { return "" }, func() string {
		var details []string
		for _, in := range s.inputs {
			if detail := backend.OrDefault(textForTitle(in.text), in.title.Text()); detail != "" {
				details = append(details, detail)
			}
		}
		return strings.Join(details, "\n\n")
	}, say)
	s.parent.entry.SetPlaceHolder("Leave blank to combine the worklog titles")
	s.parentPrefix = widget.NewCheck(independentPrefixLabel, nil)
	s.parentPrefix.SetChecked(true)
	s.total = widget.NewLabelWithStyle("Total: 0 min", fyne.TextAlignTrailing, fyne.TextStyle{Bold: true})
	add := widget.NewButtonWithIcon("Add worklog", theme.ContentAddIcon(), func() { s.change(s.addRow) })
	s.view = container.NewVBox(shell.Labeled("Repository", pick.Widget()), s.parent.View, shell.GoldTickChoice(s.parentPrefix), s.morph,
		container.NewBorder(nil, nil, add, nil, s.total))
	s.addRow()
	return s
}

func independentKind() string { return backend.KindIndependent }

func (s *independentSheet) change(edit func()) {
	s.morph.Snapshot()
	edit()
	for i, in := range s.inputs {
		in.number.SetText(fmt.Sprintf("Ad Hoc %d", i+1))
	}
	s.updateTotal()
	s.morph.Change(0, func(bool) { s.relayout() })
}

func (s *independentSheet) addRow() {
	in := &independentInput{
		mins:   widget.NewEntry(),
		prefix: widget.NewCheck(independentPrefixLabel, nil),
		number: widget.NewLabelWithStyle(fmt.Sprintf("Ad Hoc %d", len(s.inputs)+1), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		text:   commitTextEditor(s.ui, "", ""),
	}
	in.mins.SetPlaceHolder("Worklog minutes")
	in.mins.OnChanged = func(string) { s.updateTotal() }
	in.text.desc.SetPlaceHolder("- what you did on this worklog")
	in.text.growWithText(2, s.relayout)
	in.title = newWorklogTitleField(s.ui, "", independentKind, s.parent.Text,
		func() string { return textForTitle(in.text) }, s.say)
	in.title.entry.SetPlaceHolder("Title for this worklog")
	remove := shell.FadeDeleteIcon(func() {
		s.change(func() {
			for i, row := range s.inputs {
				if row == in {
					s.inputs = append(s.inputs[:i], s.inputs[i+1:]...)
					s.rows.Remove(in.view)
					break
				}
			}
			if len(s.inputs) == 0 {
				s.addRow()
			}
		})
	})
	fields := container.New(widgets.NewRatioRow(0.68, 0.32), in.title.View, shell.Labeled("Minutes", in.mins))
	in.view = container.NewVBox(container.NewBorder(nil, nil, nil, remove, in.number), fields,
		shell.GoldTickChoice(in.prefix), in.text.pane, widget.NewSeparator())
	s.rows.Add(in.view)
	s.inputs = append(s.inputs, in)
}

func (s *independentSheet) updateTotal() {
	total := 0
	for _, in := range s.inputs {
		mins, _ := strconv.Atoi(strings.TrimSpace(in.mins.Text))
		total += max(0, mins)
	}
	s.total.SetText(fmt.Sprintf("Total: %d min", total))
	s.onTotal(total)
}

func (s *independentSheet) reset() {
	s.parent.entry.SetText("")
	s.parentPrefix.SetChecked(true)
	s.rows.RemoveAll()
	s.inputs = nil
	s.addRow()
	s.updateTotal()
}

func (s *independentSheet) drafts(date string) ([]backend.Row, error) {
	repo := s.repo()
	if !backend.ValidRepo(repo) || date == "" {
		return nil, fmt.Errorf("Pick a repository and a worklog date.")
	}
	owner := strings.TrimSpace(s.ui.Cfg.WorklogOwner)
	var rows []backend.Row
	var titles []string
	for i, in := range s.inputs {
		title := in.title.Text()
		mins, _ := strconv.Atoi(strings.TrimSpace(in.mins.Text))
		if title == "" || mins <= 0 {
			return nil, fmt.Errorf("Ad Hoc %d needs a title and minutes.", i+1)
		}
		if why := in.text.Check(); why != "" {
			return nil, fmt.Errorf("Ad Hoc %d: %s", i+1, why)
		}
		remarks, body := in.text.Values()
		if strings.TrimSpace(backend.OrDefault(body, remarks)) == "" {
			return nil, fmt.Errorf("Ad Hoc %d needs worklog remarks.", i+1)
		}
		row := backend.Row{"type": backend.KindIndependent, "mode": "subissue", "parent_repo": repo,
			"date": date, "owner": owner, "minutes": strconv.Itoa(mins), "worklog_title": title,
			"remarks": remarks, "issue_body": body}
		if in.prefix.Checked {
			row["independent_ad_hoc"] = "1"
		}
		row["independent_number"] = strconv.Itoa(i + 1)
		if len(backend.IndependentWorklogTitle(s.ui.Cfg, row)) > 256 {
			return nil, fmt.Errorf("The Ad Hoc %d title must fit in 256 characters, including the prefix.", i+1)
		}
		rows = append(rows, row)
		titles = append(titles, title)
	}
	parent := backend.OrDefault(s.parent.Text(), strings.Join(titles, " / "))
	if s.parentPrefix.Checked {
		parent = backend.IndependentParentTitle(s.ui.Cfg, date, parent)
	}
	if len(parent) > 256 {
		return nil, fmt.Errorf("Enter a shorter combined parent title.")
	}
	for _, row := range rows {
		row["parent_title"] = parent
	}
	return rows, nil
}

// pushIndependentRows keeps the saved rows individually retryable after a partial push.
// One popup carries every row's progress, changing from one row to the next.
func pushIndependentRows(ui *shell.UI, rows []backend.Row, say func(string)) {
	popup := ui.NewPopupSequence()
	var pushNext func(int)
	refresh := func() {
		DrawRecent(ui)
		DrawWeekStrip(ui)
	}
	pushNext = func(i int) {
		if i == len(rows) {
			popup.Close()
			refresh()
			ui.RefreshAfterPush(rows[0]["date"])
			say(fmt.Sprintf("Pushed %d worklogs.", i))
			return
		}
		say(fmt.Sprintf("Pushing worklog %d of %d…", i+1, len(rows)))
		pushSavedEntry(ui, rows[i], popup, func(updated backend.Row, result backend.PushResult, _ []backend.PullRequestPlan, err error) {
			if err != nil {
				popup.Close()
				refresh()
				if i > 0 {
					ui.RefreshAfterPush(rows[0]["date"])
				}
				say(fmt.Sprintf("Pushed %d of %d. The remaining drafts can be retried below. %s", i, len(rows), err))
				return
			}
			summary, complete := applyPushResult(ui, updated["id"], result)
			if !complete {
				popup.Close()
				ui.RefreshAfterPush(updated["date"])
				refresh()
				say(summary)
				return
			}
			pushNext(i + 1)
		})
	}
	pushNext(0)
}
