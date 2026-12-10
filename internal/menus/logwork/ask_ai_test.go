package logwork

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// walk calls f on every object under o.
func walk(o fyne.CanvasObject, f func(fyne.CanvasObject)) {
	f(o)
	switch v := o.(type) {
	case *fyne.Container:
		for _, k := range v.Objects {
			walk(k, f)
		}
	case fyne.Widget:
		for _, k := range test.WidgetRenderer(v).Objects() {
			walk(k, f)
		}
	}
}

// The popup says what the AI is doing as it happens, with the time it has
// taken, and how many are done when there are several.
func TestAskAISaysWhatTheAIIsDoing(t *testing.T) {
	shell.RunAsyncInline = true
	defer func() { shell.RunAsyncInline = false }()
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	defer w.Close()
	w.SetContent(widget.NewLabel("behind"))
	w.Resize(fyne.NewSize(600, 400))
	ui := &shell.UI{Win: w}
	shows := func(want string) {
		t.Helper()
		var labels []string
		walk(w.Canvas().Overlays().Top(), func(o fyne.CanvasObject) {
			if l, ok := o.(*widget.Label); ok {
				labels = append(labels, l.Text)
			}
		})
		if !slices.ContainsFunc(labels, func(l string) bool { return strings.Contains(l, want) }) {
			t.Fatalf("popup says %q, want %q", labels, want)
		}
	}
	finished := false
	askAI(ui, "Asking…", func(_ context.Context, progress func(backend.FetchProgress)) {
		aiStatus(progress)("Opus 5.5: overloaded (529), retry 2 of 10")
		shows("0s · Opus 5.5: overloaded (529), retry 2 of 10")
		status, step := aiCount(progress, 3, "PRs")
		shows("0 of 3 PRs")
		status("Opus 5.5 is writing")
		step()
		shows("1 of 3 PRs · Opus 5.5 is writing")
	}, func(cancelled bool) { finished = !cancelled })
	if !finished || w.Canvas().Overlays().Top() != nil {
		t.Fatal("the popup should come down when the work ends")
	}
}

func TestElapsed(t *testing.T) {
	for d, want := range map[time.Duration]string{8 * time.Second: "8s", 65 * time.Second: "1m 05s"} {
		if got := elapsed(d); got != want {
			t.Errorf("elapsed(%s) = %q, want %q", d, got, want)
		}
	}
}

// Cancel takes the popup down at once and ends the request; the work coming
// back afterwards changes nothing.
func TestCancelGivesUpOnTheAI(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	defer w.Close()
	w.SetContent(widget.NewLabel("behind"))
	w.Resize(fyne.NewSize(600, 400))
	ui := &shell.UI{Win: w}

	returned := make(chan struct{})
	var calls []bool
	askAI(ui, "Asking…", func(ctx context.Context, _ func(backend.FetchProgress)) {
		<-ctx.Done()
		close(returned)
	}, func(cancelled bool) { calls = append(calls, cancelled) })

	top := w.Canvas().Overlays().Top()
	if top == nil {
		t.Fatal("no progress popup while the AI is asked")
	}
	var cancel *widget.Button
	walk(top, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == "Cancel" {
			cancel = b
		}
	})
	if cancel == nil {
		t.Fatal("the progress popup has no Cancel")
	}
	test.Tap(cancel)
	if w.Canvas().Overlays().Top() != nil {
		t.Fatal("Cancel should take the popup down at once")
	}
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("Cancel did not end the request")
	}
	time.Sleep(50 * time.Millisecond) // the work's own finish, which must do nothing
	if len(calls) != 1 || !calls[0] {
		t.Fatalf("done calls = %v, want one, cancelled", calls)
	}
}
