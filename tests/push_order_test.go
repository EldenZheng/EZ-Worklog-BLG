package tests

import (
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

// pendingCommit is one pending tile: a single commit on issue, authored at.
func pendingCommit(sha, issue, at string) backend.Group {
	c := backend.Commit{Sha: sha, Repo: "exampleorg/repo", Date: backend.CommitWorkDate(at), Time: at, Issue: issue}
	return backend.Group{Date: c.Date, Issue: issue, Commits: []backend.Commit{c}}
}

// Four commits on one issue on one day, the first two logged (the second
// logged before the first) and the last two still pending: they are numbered
// by when each commit was made, 1 to 4, whatever order they were logged in,
// and the two pending commits are a place each.
func TestPushOrderFollowsCommitTimeOnOneDay(t *testing.T) {
	const issue = "exampleorg/repo#5"
	rows := []backend.Row{
		{"id": "second", "date": "2026-11-20", "commit_date": "2026-11-20", "refs": "exampleorg/repo@bbbbbbb",
			"logged_at": "2026-11-20T11:00:00", "issue": issue},
		{"id": "first", "date": "2026-11-20", "commit_date": "2026-11-20", "refs": "exampleorg/repo@aaaaaaa",
			"logged_at": "2026-11-20T12:00:00", "issue": issue},
	}
	third := pendingCommit("ccccccc", issue, "2026-11-20T15:00:00+08:00")
	fourth := pendingCommit("ddddddd", issue, "2026-11-20T16:00:00+08:00")
	pending := backend.PendingResult{
		Groups: []backend.Group{fourth, third}, // newest first, as fetched
		Times: map[string]string{
			backend.CommitTimeKey("exampleorg/repo", "aaaaaaa"):          "2026-11-20T09:00:00+08:00",
			backend.CommitTimeKey("exampleorg/repo", "bbbbbbbbbbbbbbbb"): "2026-11-20T10:00:00+08:00",
			backend.CommitTimeKey("exampleorg/repo", "ccccccc"):          third.Commits[0].Time,
			backend.CommitTimeKey("exampleorg/repo", "ddddddd"):          fourth.Commits[0].Time,
		},
	}
	order := logwork.PushOrderOf(rows, pending)
	got := []int{order.Row(rows[1]), order.Row(rows[0]), order.Group(third), order.Group(fourth)}
	if got[0] != 1 || got[1] != 2 || got[2] != 3 || got[3] != 4 {
		t.Fatalf("first, second, third, fourth commit = %v, want [1 2 3 4]", got)
	}
}

// Days go oldest first, and an entry is placed by its commit, not by the
// worklog day it was dragged to. Pushed entries, ones whose Worklog is already
// on GitHub, ignored commits and an issue with one thing outstanding carry no
// number.
func TestPushOrderCountsCommitsNotLoggedYet(t *testing.T) {
	rows := []backend.Row{
		{"id": "newest", "date": "2026-11-17", "commit_date": "2026-11-20", "logged_at": "2026-11-20T09:00:00", "issue": "exampleorg/repo#5"},
		{"id": "pushed", "date": "2026-11-10", "issue": "exampleorg/repo#5", "pushed_at": "2026-11-10T10:00:00"},
		{"id": "partly-sent", "date": "2026-11-11", "issue": "exampleorg/repo#5",
			"issue_url": "https://github.com/exampleorg/repo/issues/99"},
		{"id": "alone", "date": "2026-11-19", "issue": "exampleorg/repo#6"},
		{"id": "no-issue-a", "date": "2026-11-19", "type": backend.KindMeeting},
		{"id": "no-issue-b", "date": "2026-11-20", "type": backend.KindMeeting},
	}
	older := pendingCommit("1111111", "exampleorg/repo#5", "2026-11-18T10:00:00+08:00")
	newer := pendingCommit("2222222", "exampleorg/repo#5", "2026-11-19T10:00:00+08:00")
	ignored := pendingCommit("3333333", "exampleorg/repo#5", "2026-11-12T10:00:00+08:00")
	ignored.Ignored = true
	other := pendingCommit("4444444", "exampleorg/repo#7", "2026-11-12T10:00:00+08:00")
	order := logwork.PushOrderOf(rows, backend.PendingResult{Groups: []backend.Group{newer, older, ignored, other}})
	if order.Group(older) != 1 || order.Group(newer) != 2 || order.Row(rows[0]) != 3 {
		t.Fatalf("want the 18th's commit 1, the 19th's 2, the entry of the 20th's commit 3; got %d %d %d",
			order.Group(older), order.Group(newer), order.Row(rows[0]))
	}
	for _, r := range rows[1:] {
		if n := order.Row(r); n != 0 {
			t.Fatalf("%s should carry no number, got %d", r["id"], n)
		}
	}
	if order.Group(ignored) != 0 || order.Group(other) != 0 {
		t.Fatal("ignored commits and an issue with one thing outstanding carry no number")
	}
}

// hasCanvasText reports whether a canvas.Text reading exactly text is drawn
// anywhere under o.
func hasCanvasText(o fyne.CanvasObject, text string) bool {
	found := false
	walkRendered(o, func(c fyne.CanvasObject) {
		if t, ok := c.(*canvas.Text); ok && t.Text == text {
			found = true
		}
	})
	return found
}

// hasLabel reports whether a label reading exactly text is anywhere under o.
func hasLabel(o fyne.CanvasObject, text string) bool {
	found := false
	walkRendered(o, func(c fyne.CanvasObject) {
		if l, ok := c.(*widget.Label); ok && l.Text == text {
			found = true
		}
	})
	return found
}

// buttonIn finds a button by its label anywhere under o, widgets' own
// renderers included.
func buttonIn(o fyne.CanvasObject, label string) *widget.Button {
	var found *widget.Button
	walkRendered(o, func(c fyne.CanvasObject) {
		if b, ok := c.(*widget.Button); ok && b.Text == label {
			found = b
		}
	})
	return found
}

// The date field says what number the entry being edited is on its issue,
// counting the commits on that issue not logged yet.
func TestDatePickerShowsPushOrderOfEntryBeingEdited(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: a.NewWindow("t"), PendingLoaded: true}
	made, err := ui.Store.AppendRows([]backend.Row{
		{"date": "2026-11-20", "commit_date": "2026-11-20", "minutes": "60", "issue": "exampleorg/repo#5"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ui.Pending.Groups = []backend.Group{
		pendingCommit("2222222", "exampleorg/repo#5", "2026-11-19T10:00:00+08:00"),
		pendingCommit("1111111", "exampleorg/repo#5", "2026-11-18T10:00:00+08:00"),
	}
	picker := logwork.NewWorklogDatePicker(ui, "2026-11-20")
	picker.PushProbe = func() (backend.Row, string) {
		probe := backend.Row{}
		for k, v := range made[0] {
			probe[k] = v
		}
		probe["date"] = picker.ISO()
		return probe, ""
	}
	picker.FollowIssue(widget.NewEntry())
	if !hasCanvasText(picker, "3") {
		t.Fatal("two earlier commits are still unlogged: the saved entry is 3")
	}
}

// Pushing an entry while earlier commits on the same issue are not logged yet
// asks first, and Cancel sends nothing to GitHub.
func TestPushAheadOfEarlierWorkAsksFirst(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("t")
	w.Resize(fyne.NewSize(1200, 900))
	// Settings filled in, so the push order is what asks.
	ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: w,
		Cfg: backend.Config{Repos: []string{"exampleorg"}, WorklogOwner: "team-alex"}}
	made, err := ui.Store.AppendRows([]backend.Row{
		{"date": "2026-11-20", "commit_date": "2026-11-20", "minutes": "60", "issue": "exampleorg/repo#5", "remarks": "third"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ui.Pending.Groups = []backend.Group{
		pendingCommit("2222222", "exampleorg/repo#5", "2026-11-19T10:00:00+08:00"),
		pendingCommit("1111111", "exampleorg/repo#5", "2026-11-18T10:00:00+08:00"),
	}
	oldGh := backend.Gh
	t.Cleanup(func() { backend.Gh = oldGh })
	backend.Gh = func(args []string, _ ...string) (string, error) {
		t.Fatalf("nothing should reach GitHub before the order is confirmed: gh %v", args)
		return "", nil
	}

	refreshed := false
	push := buttonNamed(logwork.RowTile(ui, made[0], func() { refreshed = true }), "Push")
	if push == nil {
		t.Fatal("no push button on the entry")
	}
	test.Tap(push)
	top := w.Canvas().Overlays().Top()
	if top == nil || !hasCanvasText(top, "Push the earlier work first?") && !hasLabel(top, "Push the earlier work first?") {
		t.Fatal("pushing entry 3 while commits 1 and 2 are unlogged should ask first")
	}
	if !hasLabel(top, "2026-11-18 · 1111111 · not logged yet") {
		t.Fatal("the popup should name the unlogged commits")
	}
	cancel := buttonIn(top, "Cancel")
	if cancel == nil || buttonIn(top, "Push anyway") == nil {
		t.Fatal("the popup should offer Cancel and Push anyway")
	}
	test.Tap(cancel)
	if !refreshed {
		t.Fatal("Cancel should leave the entry saved and redraw the list")
	}
}

// In the Commits list an issue's tiles stand in push order, the one to log
// first at the left, though they are fetched newest first.
func TestPendingTilesStandInPushOrder(t *testing.T) {
	ui := pendingUI(t)
	defer fyne.CurrentApp().Quit()

	const issue = "exampleorg/repo#5"
	tile := func(sha, msg, at string) backend.Group {
		g := pendingCommit(sha, issue, at)
		g.Commits[0].Message, g.Commits[0].Full = msg, msg
		return g
	}
	ui.PendingLoaded = true
	ui.Pending = backend.PendingResult{Count: 3, Groups: []backend.Group{
		tile("ccccccc", "third change", "2026-11-20T16:00:00+08:00"),
		tile("bbbbbbb", "second change", "2026-11-20T15:00:00+08:00"),
		tile("aaaaaaa", "first change", "2026-11-19T09:00:00+08:00"),
	}}
	logwork.RenderPending(ui)

	var seen []string
	for _, l := range labels(ui.PendingBox) {
		for _, want := range []string{"first change", "second change", "third change"} {
			if l == want {
				seen = append(seen, l)
			}
		}
	}
	if len(seen) != 3 || seen[0] != "first change" || seen[1] != "second change" || seen[2] != "third change" {
		t.Fatalf("tiles should run oldest commit first: %v", seen)
	}
}

// An entry keeps its commit's time once a fetch has seen it, so it is
// numbered right at start-up, before the next fetch lands. An issue with an
// entry whose time is not saved yet waits for the fetch.
func TestCommitTimeIsKeptOnTheEntry(t *testing.T) {
	store := backend.NewStore(tempDir(t))
	made, err := store.AppendRows([]backend.Row{
		{"date": "2026-11-29", "commit_date": "2026-11-24", "refs": "exampleorg/repo@c0257cc", "issue": "exampleorg/repo#5"},
		{"date": "2026-11-28", "commit_date": "2026-11-24", "refs": "exampleorg/repo@25ff30b", "issue": "exampleorg/repo#5"},
	})
	if err != nil {
		t.Fatal(err)
	}
	filled, err := store.FillCommitTimes(map[string]string{
		backend.CommitTimeKey("exampleorg/repo", "c0257ccc"): "2026-11-24T21:20:49+08:00",
		backend.CommitTimeKey("exampleorg/repo", "25ff30ba"): "2026-11-24T21:18:31+08:00",
	})
	if err != nil || filled != 2 {
		t.Fatalf("filled=%d err=%v", filled, err)
	}
	rows, _ := store.ReadRows()
	var first, second backend.Row
	for _, r := range rows {
		switch r["id"] {
		case made[0]["id"]:
			second = r
		case made[1]["id"]:
			first = r
		}
	}
	// No pending result at all, as at start-up: the saved times decide.
	order := logwork.PushOrderOf(rows, backend.PendingResult{})
	if order.Row(first) != 1 || order.Row(second) != 2 {
		t.Fatalf("25ff30b was committed first: got %d and %d", order.Row(first), order.Row(second))
	}
	if again, _ := store.FillCommitTimes(map[string]string{
		backend.CommitTimeKey("exampleorg/repo", "25ff30b"): "2026-11-30T00:00:00+08:00",
	}); again != 0 {
		t.Fatal("a time already saved is not overwritten")
	}

	a := test.NewApp()
	defer a.Quit()
	ui := &shell.UI{Store: store, Win: a.NewWindow("t")} // nothing fetched yet
	picker := logwork.NewWorklogDatePicker(ui, "2026-11-29")
	picker.PushProbe = func() (backend.Row, string) { return second, "" }
	picker.FollowIssue(widget.NewEntry())
	if !hasCanvasText(picker, "2") {
		t.Fatal("before any fetch, the saved times already make c0257cc's entry 2")
	}

	// A third entry without a saved time: the issue waits for the fetch.
	if _, err := store.AppendRows([]backend.Row{
		{"date": "2026-11-27", "commit_date": "2026-11-24", "refs": "exampleorg/repo@9999999", "issue": "exampleorg/repo#5"},
	}); err != nil {
		t.Fatal(err)
	}
	picker.FollowIssue(widget.NewEntry())
	if hasCanvasText(picker, "2") || hasCanvasText(picker, "3") {
		t.Fatal("an entry without its commit time should hold the issue's numbers back until the fetch")
	}
}

// Remarks past the board's 1024 characters no longer stop a save: the board
// gets the whole lines that fit and the description keeps everything.
func TestLongRemarksDoNotBlockSaving(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	long := strings.Repeat("- a point worth keeping in the worklog\n", 40)
	if why := logwork.CommitTextEditor(long, "").Check(); why != "" {
		t.Fatalf("one long box should save: %s", why)
	}
	if why := logwork.CommitTextEditor(long, long+"more detail").Check(); why != "" {
		t.Fatalf("long separate remarks should save: %s", why)
	}

	capped := backend.CapRemarks(long)
	if len(capped) > backend.RemarkCap || !strings.HasSuffix(capped, "worklog") {
		t.Fatalf("remarks should be cut at a whole line under the cap: %d chars", len(capped))
	}
	if got := backend.CapRemarks(strings.Repeat("y", 2000)); len(got) != backend.RemarkCap {
		t.Fatalf("one line past the cap is cut at it, got %d", len(got))
	}
	if got := backend.CapRemarks("short"); got != "short" {
		t.Fatalf("short remarks are left alone, got %q", got)
	}
}
