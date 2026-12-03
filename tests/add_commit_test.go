package tests

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/logwork"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// The commits an entry can take in: unlogged ones on the same issue from the
// same day. Logged, ignored, other-issue and other-day commits are left out.
func TestJoinableCommitsAreSameIssueSameDay(t *testing.T) {
	p := backend.PendingResult{Groups: []backend.Group{
		{Date: "2026-12-03", Issue: "exampleorg/tracker#6688", Commits: []backend.Commit{
			{Repo: "exampleorg/applet", Sha: "84eab50", Message: "Replace the fallback"}}},
		{Date: "2026-12-03", Issue: "exampleorg/tracker#6688", Commits: []backend.Commit{
			{Repo: "exampleorg/applet", Sha: "1b2dbd2", Message: "Already in the entry"}}},
		{Date: "2026-12-03", Issue: "exampleorg/tracker#6688", Commits: []backend.Commit{
			{Repo: "exampleorg/lib", Sha: "aaaa111", Message: "Same issue, other repo"}}},
		{Date: "2026-12-02", Issue: "exampleorg/tracker#6688", Commits: []backend.Commit{
			{Repo: "exampleorg/applet", Sha: "eeee555", Message: "Same issue, day before"}}},
		{Date: "2026-12-03", Issue: "exampleorg/tracker#9", Commits: []backend.Commit{
			{Repo: "exampleorg/applet", Sha: "bbbb222", Message: "Same repo, other issue"}}},
		{Date: "2026-12-03", Issue: "exampleorg/tracker#6688", Ignored: true, Commits: []backend.Commit{
			{Repo: "exampleorg/applet", Sha: "dddd444", Message: "Ignored"}}},
	}}
	have := []backend.CommitRef{{Repo: "exampleorg/applet", Sha: "1b2dbd2"}}
	var got []string
	for _, j := range logwork.JoinableCommits(p, "exampleorg/tracker#6688", "2026-12-03", have) {
		got = append(got, j.Commit.Sha)
	}
	if strings.Join(got, ",") != "84eab50,aaaa111" {
		t.Fatalf("joinable commits = %v", got)
	}
	if logwork.JoinableCommits(p, "", "2026-12-03", nil) != nil {
		t.Fatal("an entry with no issue takes in nothing")
	}
}

// Joining reopens the entry's references so the new commit gets the Worklog's
// too, and keeps the commit time at the earliest commit.
func TestJoinCommitsPatchReopensTheReferences(t *testing.T) {
	r := backend.Row{"refs": "o/r@1b2dbd2", "commit_time": "2026-12-03T03:10:52Z",
		"ref_state": backend.RefIncomplete, "ref_note": "has a merge commit"}
	patch := logwork.JoinCommitsPatch(r, []backend.Commit{{Repo: "o/r", Sha: "84eab50", Time: "2026-12-03T04:12:46Z"}})
	if patch["refs"] != "o/r@1b2dbd2,o/r@84eab50" || patch["commit_time"] != "2026-12-03T03:10:52Z" {
		t.Fatalf("patch = %v", patch)
	}
	if v, ok := patch["ref_state"]; !ok || v != "" || patch["ref_note"] != "" {
		t.Fatalf("the reference state should reopen: %v", patch)
	}
	r["ref_state"] = backend.RefLocalSync
	if _, ok := logwork.JoinCommitsPatch(r, []backend.Commit{{Repo: "o/r", Sha: "84eab50"}})["ref_state"]; ok {
		t.Fatal("an entry waiting on its local branch keeps that state")
	}
	if earlier := logwork.JoinCommitsPatch(r, []backend.Commit{{Repo: "o/r", Sha: "0000aaa", Time: "2026-12-02T01:00:00Z"}}); earlier["commit_time"] != "2026-12-02T01:00:00Z" {
		t.Fatalf("an older commit moves the commit time back: %v", earlier)
	}
	if logwork.JoinCommitsPatch(r, nil) != nil {
		t.Fatal("nothing added, nothing written")
	}
}

func goldSelectIn(o fyne.CanvasObject) *shell.GoldSelect {
	var found *shell.GoldSelect
	walk(o, func(c fyne.CanvasObject) {
		if s, ok := c.(*shell.GoldSelect); ok && found == nil {
			found = s
		}
	})
	return found
}

// A commit picked in the editor is linked at once, written to the entry on
// save, and leaves the pending list.
func TestRowEditorAddsAPendingCommit(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	made, err := ui.Store.AppendRows([]backend.Row{{
		"date": shell.Today(), "minutes": "90", "type": backend.KindCommit, "issue": "exampleorg/tracker#6688",
		"refs": "exampleorg/applet@1b2dbd2", "remarks": "- review fixes", "mode": "subissue",
	}})
	if err != nil {
		t.Fatal(err)
	}
	group := backend.Group{Date: shell.Today(), Issue: "exampleorg/tracker#6688", Commits: []backend.Commit{
		{Repo: "exampleorg/applet", Sha: "84eab50", Message: "Replace the fallback with a console warning",
			Full: "Replace the fallback with a console warning", Date: shell.Today()}}}
	ui.Pending = backend.PendingResult{Groups: []backend.Group{group}, Count: 1}
	ui.PendingLoaded = true

	editor := logwork.RowEditor(ui, made[0], func() {}, func() {})
	form := editor.All()
	sel := goldSelectIn(editor.Body)
	if sel == nil || len(sel.Options) != 1 || !strings.HasPrefix(sel.Options[0], "84eab50") {
		t.Fatalf("the editor should offer the pending commit, got %+v", sel)
	}
	header := editor.Body.(*fyne.Container).Objects[0].(*fyne.Container)
	links := len(header.Objects)
	sel.SetSelected(sel.Options[0])
	if len(header.Objects) != links+1 {
		t.Fatal("the picked commit should be linked beside the entry's own")
	}
	if len(sel.Options) != 0 || sel.Selected != "" {
		t.Fatalf("a picked commit leaves the list: %v %q", sel.Options, sel.Selected)
	}
	tapButton(t, form, "Save")
	rows, _ := ui.Store.ReadRows()
	if len(rows) != 1 || rows[0]["refs"] != "exampleorg/applet@1b2dbd2,exampleorg/applet@84eab50" {
		t.Fatalf("the entry should now cover both commits: %v", rows)
	}
	if rows[0]["remarks"] != "- review fixes\n- Replace the fallback with a console warning" {
		t.Fatalf("the joined commit's message goes under the remarks, keeping them: %q", rows[0]["remarks"])
	}
	if len(ui.Pending.Groups) != 0 || ui.Pending.Count != 0 {
		t.Fatalf("the commit is logged now and leaves the pending list: %+v", ui.Pending)
	}
}

// After a rewrite, a pending commit later on the branch has a new ID. The
// pending list follows it, so logging it saves the commit the branch holds.
func TestPendingFollowsARewrite(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	ui.Pending = backend.PendingResult{
		Groups: []backend.Group{{Date: "2026-12-03", Issue: "o/t#1", Commits: []backend.Commit{
			{Repo: "o/app", Sha: "84eab50"}, {Repo: "o/other", Sha: "84eab50"}}}},
		Times: map[string]string{backend.CommitTimeKey("o/app", "84eab50"): "2026-12-03T04:12:46Z"},
		Local: map[string]bool{backend.CommitRef{Repo: "o/app", Sha: "84eab50"}.Key(): true},
	}
	ui.PendingLoaded = true
	logwork.RemapPending(ui, backend.RewriteBatch{Repo: "o/app", Commits: []backend.RewriteCommit{
		{Old: "1b2dbd204a861f583e64b6823b7c2fba334d8fd9", New: "b0d089dca3539b7e6da53e900ea652e5b5bfa835"},
		{Old: "84eab505c6d6a8d945c4c8167e994a70632f0a0b", New: "2dc5fe8946baf8b29f0832b5ccaf95832f339342"},
	}})
	got := ui.Pending.Groups[0].Commits
	if got[0].Sha != "2dc5fe8" || got[1].Sha != "84eab50" {
		t.Fatalf("only the rewritten repository's commit moves: %+v", got)
	}
	if ui.Pending.Times[backend.CommitTimeKey("o/app", "2dc5fe8")] == "" || !ui.Pending.Local[backend.CommitRef{Repo: "o/app", Sha: "2dc5fe8"}.Key()] {
		t.Fatalf("its time and local mark follow it: %v %v", ui.Pending.Times, ui.Pending.Local)
	}
}

// With nothing pending to add, the editor shows no dropdown.
func TestRowEditorHidesAddCommitWithNothingToAdd(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	made, err := ui.Store.AppendRows([]backend.Row{{
		"date": shell.Today(), "minutes": "90", "type": backend.KindCommit, "issue": "exampleorg/tracker#6688",
		"refs": "exampleorg/applet@1b2dbd2", "remarks": "- review fixes", "mode": "subissue",
	}})
	if err != nil {
		t.Fatal(err)
	}
	ui.PendingLoaded = true
	editor := logwork.RowEditor(ui, made[0], func() {}, func() {})
	found := false
	walk(editor.Body, func(c fyne.CanvasObject) {
		if l, ok := c.(*widget.Label); ok && l.Text == "Add a commit from the same day" {
			found = true
		}
	})
	if found || goldSelectIn(editor.Body) != nil {
		t.Fatal("no pending commit can join, so there is no dropdown")
	}
}

// A commit's log form warns of other unlogged commits on its issue from the
// same day, and can take them in: each is ticked under the first, its message
// goes under the remarks, and the entry covers them all.
func TestGroupEditorLogsSameDayCommitsAsOneEntry(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	day := shell.Today()
	first := backend.Group{Date: day, Issue: "exampleorg/tracker#6688", Commits: []backend.Commit{
		{Repo: "exampleorg/applet", Sha: "1b2dbd2", Message: "Review fixes", Full: "Review fixes", Date: day}}}
	first.Remarks = backend.BuildRemarks(first.Commits)
	second := backend.Group{Date: day, Issue: "exampleorg/tracker#6688", Commits: []backend.Commit{
		{Repo: "exampleorg/applet", Sha: "84eab50", Message: "Console warning", Full: "Console warning", Date: day}}}
	ui.Pending = backend.PendingResult{Groups: []backend.Group{first, second}, Count: 2}
	ui.PendingLoaded = true

	var logged []string
	editor := logwork.GroupEditor(ui, first, func(cs []backend.Commit) {
		for _, c := range cs {
			logged = append(logged, c.Sha)
		}
	}, func() {})
	form := editor.All()
	warned := false
	walk(editor.Body, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok && strings.Contains(l.Text, "84eab50") && strings.Contains(l.Text, "pushed first") {
			warned = true
		}
	})
	if !warned {
		t.Fatal("the form should warn of the same-day commit and the push order")
	}
	rem := multiLineEntry(form)
	rem.SetText(rem.Text + "\n- typed by hand")
	sel := goldSelectIn(editor.Body)
	if sel == nil || len(sel.Options) != 1 {
		t.Fatalf("the same-day commit should be offered: %+v", sel)
	}
	sel.SetSelected(sel.Options[0])
	if rem.Text != "- Review fixes\n- typed by hand\n- Console warning" {
		t.Fatalf("the added commit's message goes at the bottom, keeping the edit: %q", rem.Text)
	}
	entryByPlaceholder(form, "480").SetText("60")
	tapButton(t, form, "Save only")
	rows, _ := ui.Store.ReadRows()
	if len(rows) != 1 || rows[0]["refs"] != "exampleorg/applet@1b2dbd2,exampleorg/applet@84eab50" {
		t.Fatalf("one entry covering both commits: %v", rows)
	}
	if strings.Join(logged, ",") != "1b2dbd2,84eab50" {
		t.Fatalf("both commits leave the pending list: %v", logged)
	}
}

// A card with several commits lists them on one line, "a, b".
func TestSavedCardListsItsCommitsInline(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	tile := logwork.RowTile(ui, backend.Row{
		"id": "1", "date": shell.Today(), "minutes": "90", "type": backend.KindCommit,
		"issue": "exampleorg/repo#12", "refs": "exampleorg/applet@1b2dbd2,exampleorg/applet@84eab50",
	}, func() {})
	var links []*shell.HoverLink
	walk(tile, func(o fyne.CanvasObject) {
		if l, ok := o.(*shell.HoverLink); ok && (strings.HasPrefix(l.Text, "1b2dbd2") || strings.HasPrefix(l.Text, "84eab50")) {
			links = append(links, l)
		}
	})
	if len(links) != 2 || links[0].Text != "1b2dbd2," || links[1].Text != "84eab50" {
		t.Fatalf("commits should read as a list: %v", links)
	}
	w := test.NewWindow(tile)
	defer w.Close()
	w.Resize(fyne.NewSize(600, 200))
	if links[0].Position().Y != links[1].Position().Y {
		t.Fatal("with room for both, they share one line")
	}
}
