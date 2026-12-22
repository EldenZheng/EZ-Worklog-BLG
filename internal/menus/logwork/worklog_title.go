package logwork

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// worklogTitleField is the title the entry's Worklog takes on GitHub, with a
// Suggest button when Settings names an AI CLI. A code review's title goes
// after "Name - Code Review:"; a blank one falls back to the date.
type worklogTitleField struct {
	entry   *widget.Entry
	View    fyne.CanvasObject
	changed func() // if set, runs as the title changes
}

// newWorklogTitleField builds the field. kind, issueTitle and text are read
// when Suggest is pressed; say asks for remarks when there are none yet. A
// request that fails says why in a popup.
func newWorklogTitleField(ui *shell.UI, title string, kind func() string, issueTitle func() string,
	text func() string, say func(string)) *worklogTitleField {
	return newTitleField(ui, "Worklog title", title, kind, issueTitle, text, say)
}

func newTitleField(ui *shell.UI, label, title string, kind func() string, issueTitle func() string,
	text func() string, say func(string)) *worklogTitleField {
	f := &worklogTitleField{entry: widget.NewEntry()}
	f.entry.SetText(title)
	keepTitlePlain(f.entry, func() {
		if f.changed != nil {
			f.changed()
		}
	})
	f.setKind(kind())
	if strings.TrimSpace(ui.Cfg.TitleCLI) == "" {
		f.View = shell.Labeled(label, f.entry)
		return f
	}
	suggest := shell.AIButton(widget.NewButton("Suggest", func() {
		from := text()
		if strings.TrimSpace(from) == "" {
			say("Write the remarks first; the title is made from them.")
			return
		}
		suggestWithProgress(ui, kind(), issueTitle(), from, func(got string, err error) {
			if err != nil {
				ui.Errf(err)
				return
			}
			f.entry.SetText(got)
		})
	}))
	f.View = shell.Labeled(label, container.NewBorder(nil, nil, nil, suggest, f.entry))
	return f
}

// setKind words the placeholder for what the title will be pushed as.
func (f *worklogTitleField) setKind(kind string) {
	if kind == backend.KindCodeReview {
		f.entry.SetPlaceHolder("What was reviewed; pushed after \"Name - Code Review:\"")
		return
	}
	f.entry.SetPlaceHolder("What you worked on, in one short sentence (blank: Worklog: <date>)")
}

// Text is the title as typed, trimmed.
func (f *worklogTitleField) Text() string { return strings.TrimSpace(f.entry.Text) }

// textForTitle is what Suggest reads: the issue description when it is kept
// apart from the remarks, since it says more, else the remarks.
func textForTitle(t *commitText) string {
	remarks, body := strings.TrimSpace(t.desc.Text), ""
	if t.Split() {
		body = remarks
		remarks = strings.TrimSpace(t.Remarks.Text)
	}
	return backend.OrDefault(body, remarks)
}

// titleTag marks an entry waiting to push with no Worklog title. With an AI
// CLI set in Settings, tapping the tag asks it for one and saves it; without
// one, the tile's own tap opens the editor, where the title is typed.
func titleTag(ui *shell.UI, r backend.Row, refresh func()) fyne.CanvasObject {
	if !backend.RowNeedsWorklogTitle(r) {
		return nil
	}
	tag := shell.TitleNotSetTag()
	if strings.TrimSpace(ui.Cfg.TitleCLI) == "" {
		return tag
	}
	return shell.NewTappable(tag, func() {
		suggestWithProgress(ui, r["type"], RowTitle(ui, r), backend.OrDefault(r["issue_body"], r["remarks"]),
			func(got string, err error) {
				if err == nil {
					err = ui.Store.UpdateRow(r["id"], backend.Row{"worklog_title": got})
				}
				if err != nil {
					ui.Errf(err)
					return
				}
				refresh()
			})
	})
}

// askAI runs work off the UI thread under a progress popup that says what the
// AI is doing and for how long, as work reports it, with a Cancel button.
// done runs once, on the UI thread: when work ends, or as soon as
// Cancel is pressed. Cancel ends work's ctx but does not wait for work to
// return, so after it done must not read what work writes without a lock.
func askAI(ui *shell.UI, label string, work func(context.Context, func(backend.FetchProgress)), done func(cancelled bool)) {
	ctx, cancel := context.WithCancel(context.Background())
	var show func(backend.FetchProgress)
	var stop func()
	finished := false
	finish := func(cancelled bool) {
		if finished {
			return
		}
		finished = true
		cancel()
		stop()
		done(cancelled)
	}
	show, stop = ui.CancelSpinner(label, func() { finish(true) })

	start := time.Now()
	var mu sync.Mutex
	var now backend.FetchProgress
	redraw := func() { // with mu held, so the lines show in order
		p := now
		p.Stage = elapsed(time.Since(start)) + " · " + p.Stage
		show(p)
	}
	report := func(p backend.FetchProgress) {
		mu.Lock()
		defer mu.Unlock()
		now = p
		redraw()
	}
	// The seconds keep counting while the AI says nothing new. Tests that run
	// the work inline have no second goroutine to draw from.
	if !shell.RunAsyncInline {
		go func() {
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					mu.Lock()
					if now.Stage != "" {
						redraw()
					}
					mu.Unlock()
				}
			}
		}()
	}
	ui.Async(func() error {
		work(ctx, report)
		return nil
	}, func() { finish(false) })
}

// elapsed words how long a request has run: "8s", "1m 05s".
func elapsed(d time.Duration) string {
	s := int(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm %02ds", s/60, s%60)
}

// aiStatus is a single request's status lines as progress, with no count.
func aiStatus(progress func(backend.FetchProgress)) func(string) {
	return func(line string) { progress(backend.FetchProgress{Stage: line}) }
}

// aiCount puts several requests under one bar: status is what the AI last
// said on any of them, and step counts one off. counted is what they are
// ("titled", "PRs").
func aiCount(progress func(backend.FetchProgress), total int, counted string) (status func(string), step func()) {
	var mu sync.Mutex
	done, line := 0, ""
	show := func() {
		stage := fmt.Sprintf("%d of %d %s", done, total, counted)
		if line != "" {
			stage += " · " + line
		}
		progress(backend.FetchProgress{Done: done, Total: total, Stage: stage})
	}
	show()
	return func(l string) {
			mu.Lock()
			defer mu.Unlock()
			line = l
			show()
		}, func() {
			mu.Lock()
			defer mu.Unlock()
			done++
			show()
		}
}

// suggestWithProgress asks the AI for one title under a progress bar, then
// hands the answer to done on the UI thread. A cancelled one never calls done.
func suggestWithProgress(ui *shell.UI, kind, parent, text string, done func(string, error)) {
	cli := ui.Cfg.TitleCLI
	var got string
	var err error
	askAI(ui, "Asking "+titleCLILabel(cli)+" for a Worklog title…", func(ctx context.Context, progress func(backend.FetchProgress)) {
		got, err = backend.SuggestWorklogTitle(ctx, cli, kind, parent, text, aiStatus(progress))
	}, func(cancelled bool) {
		if !cancelled {
			done(got, err)
		}
	})
}

// titleCLILabel names the AI Settings picked, for progress text.
func titleCLILabel(command string) string {
	if c, ok := backend.TitleCLIByCommand(command); ok {
		return c.Label
	}
	return "the AI"
}

// suggestingTitles is set while Suggest titles runs, so a second press does
// not start another.
var suggestingTitles struct {
	sync.Mutex
	running bool
}

// titleWorkers is how many AI requests Suggest titles keeps going at once.
const titleWorkers = 3

// suggestTitlesButton asks the AI for a title for every entry waiting to push
// without one, a few at a time, and saves each as it comes. Nil when no AI is
// set in Settings or no entry needs a title.
func suggestTitlesButton(ui *shell.UI, rows []backend.Row) fyne.CanvasObject {
	if strings.TrimSpace(ui.Cfg.TitleCLI) == "" {
		return nil
	}
	var need []backend.Row
	for _, r := range rows {
		if backend.RowNeedsWorklogTitle(r) {
			need = append(need, r)
		}
	}
	if len(need) == 0 {
		return nil
	}
	return shell.AIButton(widget.NewButton(fmt.Sprintf("Suggest titles (%d)", len(need)), func() {
		suggestTitles(ui, need)
	}))
}

// suggestTitles runs the AI over rows off the UI thread under a progress bar
// counting them off, then redraws and says which could not be done. Cancel
// keeps the titles already saved.
func suggestTitles(ui *shell.UI, rows []backend.Row) {
	suggestingTitles.Lock()
	if suggestingTitles.running {
		suggestingTitles.Unlock()
		return
	}
	suggestingTitles.running = true
	suggestingTitles.Unlock()

	cli := ui.Cfg.TitleCLI
	parents := make([]string, len(rows))
	for i, r := range rows {
		parents[i] = RowTitle(ui, r)
	}
	total := len(rows)
	var failed []string
	var mu sync.Mutex // over failed
	askAI(ui, "Asking "+titleCLILabel(cli)+" for Worklog titles…", func(ctx context.Context, progress func(backend.FetchProgress)) {
		status, step := aiCount(progress, total, "titled")
		jobs := make(chan int)
		var wg sync.WaitGroup
		for w := 0; w < titleWorkers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					if ctx.Err() != nil {
						continue
					}
					r := rows[i]
					got, err := backend.SuggestWorklogTitle(ctx, cli, r["type"], parents[i],
						backend.OrDefault(r["issue_body"], r["remarks"]), status)
					if ctx.Err() != nil {
						continue
					}
					if err == nil {
						err = ui.Store.UpdateRow(r["id"], backend.Row{"worklog_title": got})
					}
					if err != nil {
						mu.Lock()
						failed = append(failed, shell.Truncate(parents[i], 60)+": "+err.Error())
						mu.Unlock()
					}
					step()
				}
			}()
		}
		for i := range rows {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
	}, func(bool) {
		suggestingTitles.Lock()
		suggestingTitles.running = false
		suggestingTitles.Unlock()
		DrawRecent(ui)
		mu.Lock()
		defer mu.Unlock()
		if len(failed) > 0 {
			shell.ShowInformation("Some titles were not suggested",
				strings.Join(failed, "\n")+"\n\nTap Title not yet set on an entry to try it again, or type it in the editor.", ui.Win)
		}
	})
}

// aiRemarks uses the AI named in Settings, or copies the description when
// none is set.
func aiRemarks(ui *shell.UI) func(string, func(string)) {
	return func(text string, done func(string)) {
		cli := ui.Cfg.TitleCLI
		if strings.TrimSpace(cli) == "" {
			done(text)
			return
		}
		var short string
		var err error
		askAI(ui, "Asking "+titleCLILabel(cli)+" to fit the remarks…", func(ctx context.Context, progress func(backend.FetchProgress)) {
			short, err = backend.SummarizeRemarks(ctx, cli, text, aiStatus(progress))
		}, func(cancelled bool) {
			if cancelled {
				done("")
				return
			}
			if err != nil {
				ui.Errf(err)
			}
			done(short)
		})
	}
}
