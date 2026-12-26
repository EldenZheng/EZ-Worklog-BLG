package settings

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// tempShown is how many temp items get a line of their own, the largest first.
// The old ones past it share one line: a temp folder holds thousands.
const tempShown = 120

func wrapLabel(text string) *widget.Label {
	l := widget.NewLabel(text)
	l.Wrapping = fyne.TextWrapWord
	return l
}

// tempFold is the sidebar's section that clears out the system's temp folder.
func tempFold(ui *shell.UI, rows *storageRows, reflow func(bool)) *fyne.Container {
	about := wrapLabel("What programs leave behind in this computer's temp folder. You see each item and its size before anything goes. Saved Claude and Codex chats are kept elsewhere and are not touched.")
	where := wrapLabel(backend.TempFolder())
	where.Wrapping = fyne.TextWrapBreak
	return storageFold(rows, "Space Management", container.NewVBox(about, where, settingsButton("Find temp files", func() { showTempFiles(ui) })), false, nil, reflow)
}

// tempChoice is a line of the list: one item, or the small old ones together.
type tempChoice struct {
	items []backend.TempItem
	check *widget.Check
	view  fyne.CanvasObject
}

func (c tempChoice) bytes() (n int64) {
	for _, it := range c.items {
		n += it.Bytes
	}
	return n
}

// tempCleaner is the popup that lists the temp folder and clears what is ticked.
type tempCleaner struct {
	ui      *shell.UI
	popup   *widget.PopUp
	body    *fyne.Container
	state   *widget.Label
	total   *widget.Label
	list    *fyne.Container
	hover   *shell.HoverTrack
	choices []tempChoice
	cancel  *widget.Button
	remove  *widget.Button
	stop    context.CancelFunc
	busy    bool
}

func showTempFiles(ui *shell.UI) {
	t := &tempCleaner{ui: ui, state: wrapLabel("Measuring the temp folder…"), total: wrapLabel(""), list: container.NewVBox(), hover: shell.NewHoverTrack()}
	t.total.Hide()
	t.body = container.NewVBox(gold(t.total), t.state, t.hover.Layer(t.list))
	t.cancel = settingsButton("Close", func() {
		if t.stop != nil {
			t.stop()
		}
		shell.ClosePopUp(t.popup)
	})
	t.remove = settingsButton("Delete", t.confirm)
	t.remove.Disable()
	t.popup = ui.ShowLongNotice("Clear temp files", t.body, shell.RemovalButtons(t.cancel, t.remove))
	t.scan("")
}

// onUI runs f on the UI thread; under the tests' RunAsyncInline work is
// already there.
func onUI(f func()) {
	defer func() { _ = recover() }() // the app may be closing
	fyne.Do(f)
}

// scan lists the folder again. result, from a clearing just done, stays above it.
func (t *tempCleaner) scan(result string) {
	ctx, cancel := context.WithCancel(context.Background())
	t.stop, t.busy = cancel, true
	t.remove.Disable()
	var items []backend.TempItem
	var err error
	t.ui.Async(func() error {
		items, err = backend.ScanTemp(ctx, func(done, total int) {
			onUI(func() {
				if t.busy && ctx.Err() == nil {
					t.state.SetText(strings.TrimSpace(result + fmt.Sprintf("\n\nMeasuring %d of %d items…", done, total)))
				}
			})
		})
		return nil
	}, func() {
		stopped := ctx.Err() != nil
		cancel()
		t.busy = false
		if stopped {
			return
		}
		if err != nil {
			t.state.SetText(err.Error())
			return
		}
		t.show(items, result)
	})
}

func (t *tempCleaner) show(items []backend.TempItem, result string) {
	now := time.Now()
	for _, c := range t.choices {
		t.hover.Drop(c.view)
	}
	t.choices, t.list.Objects = nil, nil
	var all int64
	var small tempChoice
	for i, it := range items {
		all += it.Bytes
		if i < tempShown {
			t.add(tempChoice{items: []backend.TempItem{it}}, it.Name, tempNote(it, now), it.Old(now))
		} else if it.Old(now) {
			small.items = append(small.items, it)
		}
	}
	if len(small.items) > 0 {
		t.add(small, fmt.Sprintf("%d smaller old items", len(small.items)), backend.FormatBytes(uint64(small.bytes())), true)
	}
	about := fmt.Sprintf("%d items, %s in all. Ticked: untouched for a week. Not ticked: used lately, or with a git repository inside, which can hold work saved nowhere else. What a program has open is skipped.",
		len(items), backend.FormatBytes(uint64(all)))
	if len(items) == 0 {
		about = "The temp folder is empty."
	}
	t.state.SetText(strings.TrimSpace(result + "\n\n" + about))
	t.count()
	t.body.Refresh()
}

func (t *tempCleaner) add(c tempChoice, name, note string, on bool) {
	c.check = widget.NewCheck(shorten(name, 52), func(bool) { t.count() })
	c.check.Checked = on
	c.view = t.hover.Tick(c.check)
	t.choices = append(t.choices, c)
	right := widget.NewLabel(note)
	right.Alignment = fyne.TextAlignTrailing
	right.Truncation = fyne.TextTruncateEllipsis
	t.list.Add(container.NewBorder(nil, nil, c.view, nil, right))
}

func shorten(name string, most int) string {
	if r := []rune(name); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return name
}

func tempNote(it backend.TempItem, now time.Time) string {
	parts := []string{backend.FormatBytes(uint64(it.Bytes))}
	if it.Git {
		parts = append(parts, "git repository inside")
	}
	if it.Partial {
		parts = append(parts, "not all readable")
	}
	switch days := int(now.Sub(it.Newest).Hours() / 24); {
	case days < 1:
		parts = append(parts, "used today")
	case days == 1:
		parts = append(parts, "used yesterday")
	default:
		parts = append(parts, fmt.Sprintf("%d days old", days))
	}
	return strings.Join(parts, " · ")
}

func (t *tempCleaner) ticked() (items []backend.TempItem, bytes int64) {
	for _, c := range t.choices {
		if c.check.Checked {
			items = append(items, c.items...)
			bytes += c.bytes()
		}
	}
	return items, bytes
}

func (t *tempCleaner) count() {
	items, bytes := t.ticked()
	t.total.SetText(fmt.Sprintf("%d item%s ticked · %s", len(items), shell.Plural(len(items)), backend.FormatBytes(uint64(bytes))))
	t.total.Show()
	if len(items) == 0 || t.busy {
		t.remove.Disable()
	} else {
		t.remove.Enable()
	}
}

func (t *tempCleaner) confirm() {
	items, bytes := t.ticked()
	message := fmt.Sprintf("Delete %d item%s (%s) from the temp folder for good? They do not go to the Recycle Bin.", len(items), shell.Plural(len(items)), backend.FormatBytes(uint64(bytes)))
	if n := len(slices.DeleteFunc(slices.Clone(items), func(it backend.TempItem) bool { return !it.Git })); n > 0 {
		message += fmt.Sprintf("\n\n%d of them hold%s a git repository. Commits not pushed and unsaved changes in there are lost.", n, map[bool]string{true: "s"}[n == 1])
	}
	t.ui.ConfirmRemoval("Delete temp files?", message, "Delete", func() { t.clear(items) })
}

func (t *tempCleaner) clear(items []backend.TempItem) {
	ctx, cancel := context.WithCancel(context.Background())
	t.stop, t.busy = cancel, true
	t.remove.Disable()
	t.list.Objects = nil
	t.list.Refresh()
	t.total.Hide()
	var result backend.TempResult
	t.ui.Async(func() error {
		last := time.Time{}
		result = backend.ClearTemp(ctx, items, func(done, total int) {
			if time.Since(last) < 100*time.Millisecond {
				return
			}
			last = time.Now()
			onUI(func() {
				if t.busy {
					t.state.SetText(fmt.Sprintf("Deleting %d of %d items…", done, total))
				}
			})
		})
		return nil
	}, func() {
		stopped := ctx.Err() != nil
		cancel()
		t.busy = false
		if !stopped {
			t.scan(clearedText(result))
		}
	})
}

func clearedText(r backend.TempResult) string {
	text := fmt.Sprintf("Deleted %d item%s, %s.", r.Cleared, shell.Plural(r.Cleared), backend.FormatBytes(uint64(r.Bytes)))
	if n := len(r.InUse); n > 0 {
		text += fmt.Sprintf(" %d in use, left alone.", n)
	}
	if len(r.Failed) > 0 {
		text += " Only partly deleted: " + strings.Join(r.Failed, ", ") + "."
	}
	return text
}
