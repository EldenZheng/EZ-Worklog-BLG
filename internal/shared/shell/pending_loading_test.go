package shell

import (
	"testing"

	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"worklog/internal/shared/backend"
)

func TestPendingCommitsAppearBeforeMissingTitles(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	oldGh, oldInline := backend.Gh, RunAsyncInline
	oldRecent, oldPending := Hooks.DrawRecent, Hooks.RenderPending
	defer func() {
		backend.Gh, RunAsyncInline = oldGh, oldInline
		Hooks.DrawRecent, Hooks.RenderPending = oldRecent, oldPending
	}()
	RunAsyncInline = true
	started := false
	backend.Gh = func([]string, ...string) (string, error) {
		started = true
		return `{"title":"Ready title","url":"https://github.com/startup-probe/app/issues/42"}`, nil
	}
	ui := &UI{Pending: backend.PendingResult{Groups: []backend.Group{{Issue: "startup-probe/app#42"}}}}
	completed := false
	recent, pending := 0, 0
	Hooks.DrawRecent = func(*UI) {
		if !completed {
			t.Error("saved entries redrawn before pending titles finished")
		}
		recent++
	}
	Hooks.RenderPending = func(*UI) {
		if (pending == 0) == completed {
			t.Error("expected one early draw and one after title lookup")
		}
		if pending == 0 && started {
			t.Error("fetch started before the initial draw")
		}
		pending++
	}
	ui.loadIssueInfos(NewProgressComposer(func(backend.FetchProgress) {}), 20, func() {
		completed = true
		Hooks.RenderPending(ui)
		Hooks.DrawRecent(ui)
	})
	if !completed || recent != 1 || pending != 2 {
		t.Fatalf("title completion drew pending=%d, saved=%d; want two pending draws and one saved draw", pending, recent)
	}
	if ui.IssueInfo["startup-probe/app#42"].Title != "Ready title" {
		t.Fatal("combined draw lost the fetched issue title")
	}
	// A warm cache needs only the final draw.
	started = false
	ui.loadIssueInfos(NewProgressComposer(func(backend.FetchProgress) {}), 20, func() { Hooks.RenderPending(ui) })
	if started || pending != 3 {
		t.Fatal("cached title should draw once without a request")
	}
}

func TestCommitBarStartsAtZeroAndResumesWithoutReset(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	bar := NewLoadingIndicator()
	ui := &UI{LogProgress: bar, Tabs: NewPillTabs(
		container.NewTabItem(LogWorkTabName, widget.NewLabel("commits")),
		container.NewTabItem(ReportTabName, widget.NewLabel("report")))}
	progress, finish := ui.BeginCommitFetch("pending")
	check := func(want string) {
		t.Helper()
		if !bar.View.Visible() || !bar.percent.Visible() || bar.Bar.Running() || bar.percentText.Text != want || bar.Caption.Text == "" {
			t.Fatalf("want %s, got %q with caption %q, looping=%t", want, bar.percentText.Text, bar.Caption.Text, bar.Bar.Running())
		}
	}
	check("0%")
	composer := NewProgressComposer(progress)
	scan := composer.Phase(80)
	scan(backend.FetchProgress{Done: 15, Total: 100, Stage: "Discovering repositories and branches"})
	check("12%")
	_, endBoard := ui.BeginFetch("another job", "Loading project boards")
	check("12%")
	endBoard()
	scan(backend.FetchProgress{Done: 70, Total: 100, Stage: "Scanning commits"})
	check("56%")
	ui.Tabs.SelectIndex(1)
	ui.SyncLoading()
	ui.Tabs.SelectIndex(0)
	ui.SyncLoading()
	check("56%")
	if bar.percent.Value != 0.56 {
		t.Fatalf("bar resumed at %v", bar.percent.Value)
	}
	composer.Advance(80)
	check("80%")
	composer.Phase(20)(backend.FetchProgress{Done: 1, Total: 2, Stage: "Loading issue titles"})
	check("90%")
	composer.Advance(20)
	check("100%")
	finish()
	if bar.View.Visible() {
		t.Fatal("completed fetch still visible")
	}
	_, stop := ui.BeginCommitFetch("pending")
	scan(backend.FetchProgress{Done: 100, Total: 100, Stage: "late update from previous fetch"})
	check("0%")
	stop()
}
