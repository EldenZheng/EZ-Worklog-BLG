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

func TestSavedCardMultipleHashLinks(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	tile := logwork.DayRowCard(ui, backend.Row{
		"id": "1", "date": shell.Today(), "minutes": "90", "type": backend.KindCommit,
		"issue": "exampleorg/repo#12", "refs": "exampleorg/applet@1b2dbd2,exampleorg/library@84eab50",
	}, func() {})
	var trigger *shell.HoverLink
	walk(tile, func(o fyne.CanvasObject) {
		if l, ok := o.(*shell.HoverLink); ok && l.Text == "Multiple Hash" {
			trigger = l
		}
	})
	if trigger == nil {
		t.Fatal("day card is missing its Multiple Hash link")
	}
	ui.Win.SetContent(tile)
	ui.Win.Resize(fyne.NewSize(600, 400))
	window := ui.Win.Canvas()
	point := func(o fyne.CanvasObject) fyne.Position {
		return fyne.CurrentApp().Driver().AbsolutePositionForObject(o).Add(fyne.NewPos(12, 12))
	}
	test.MoveMouse(window, point(trigger))
	preview := window.Overlays().Top()
	defer shell.DismissSummaryTooltip()
	linksIn := func(o fyne.CanvasObject) map[string]*shell.HoverLink {
		links := map[string]*shell.HoverLink{}
		if o != nil {
			walkRendered(o, func(c fyne.CanvasObject) {
				if l, ok := c.(*shell.HoverLink); ok {
					links[l.Text] = l
				}
			})
		}
		return links
	}
	links := linksIn(preview)
	for hash, repo := range map[string]string{"1b2dbd2": "applet", "84eab50": "library"} {
		if l := links[hash]; l == nil || l.URL.String() != "https://github.com/exampleorg/"+repo+"/commit/"+hash {
			t.Fatalf("missing GitHub link for %s: %v", hash, l)
		}
	}
	opened := false
	links["84eab50"].OnTapped = func() { opened = true }
	linkPoint := point(links["84eab50"])
	test.MoveMouse(window, linkPoint)
	test.TapCanvas(window, linkPoint)
	if !opened || window.Overlays().Top() != preview {
		t.Fatal("moving from the trigger to a tooltip hash should let its link be clicked")
	}
	test.TapCanvas(window, point(trigger))
	if popup := window.Overlays().Top(); popup == preview || len(linksIn(popup)) != 2 {
		t.Fatal("clicking Multiple Hash should open a persistent list of both links")
	}
}

func TestSavedDraftAddsChoresFromItsOwnIssueBranch(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	const day, tracker = "2026-12-11", "exampleorg/tracker"
	const applet, library = "exampleorg/applet", "exampleorg/library"
	const sales, shared = tracker + "#6710", tracker + "#6691"
	drafts, err := ui.Store.AppendRows([]backend.Row{
		{"date": "2026-12-12", "commit_date": day, "minutes": "240", "type": backend.KindCommit, "issue": sales,
			"refs": applet + "@1111111", "remarks": "- Upgrade the applet"},
		{"date": day, "commit_date": day, "minutes": "120", "type": backend.KindCommit, "issue": shared,
			"refs": library + "@2222222", "remarks": "- Upgrade shared utilities"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ignored := "fffffff"
	if err := ui.Store.SetIgnored(ignored, true); err != nil {
		t.Fatal(err)
	}
	commits := []backend.Commit{
		{Sha: "aaaaaaa", Repo: applet, Date: day, Issue: sales, Message: "chore(ng21): builders"},
		{Sha: "bbbbbbb", Repo: applet, Date: day, Issue: shared, Branch: tracker + "/issues/6710", Message: "chore: update the shared submodule"},
		{Sha: "ccccccc", Repo: library, Date: day, Issue: shared, Message: "chore(ng21): validators"},
		{Sha: ignored, Repo: library, Date: day, Issue: shared, Message: "chore: manually ignored"},
		{Sha: "ddddddd", Repo: library, Date: "2026-12-10", Issue: shared, Message: "chore: older change"},
	}
	ui.Pending = backend.PendingResult{Groups: backend.GroupPending(commits, nil, map[string]bool{ignored: true})}
	ui.PendingLoaded = true
	for i, label := range []string{"Combine all chore commits (2)", "Combine all chore commits (1)"} {
		form := logwork.RowEditor(ui, drafts[i], func() {}, func() {}).All()
		sel := goldSelectIn(form)
		if sel == nil || len(sel.Options) != 1 || sel.Options[0] != label {
			t.Fatalf("expected %s, got %+v", label, sel)
		}
		sel.SetSelected(label)
		tapButton(t, form, "Save")
	}
	rows, err := ui.Store.ReadRows()
	if err != nil || len(rows) != 2 {
		t.Fatalf("expected two saved rows, got %v, %v", rows, err)
	}
	if got := rows[0]["refs"]; got != applet+"@1111111,"+applet+"@aaaaaaa,"+applet+"@bbbbbbb" &&
		got != applet+"@1111111,"+applet+"@bbbbbbb,"+applet+"@aaaaaaa" {
		t.Errorf("sales invoice should include its own chores: %v", got)
	}
	if got := rows[1]["refs"]; got != library+"@2222222,"+library+"@ccccccc" {
		t.Errorf("shared utilities should include its own chore: %v", got)
	}
	if rows[0]["minutes"] != "240" || rows[1]["minutes"] != "120" || rows[0]["remarks"] != "- Upgrade the applet" || rows[1]["remarks"] != "- Upgrade shared utilities" {
		t.Errorf("adding chores changed the saved worklog text or duration: %v", rows)
	}
	if len(ui.Pending.Groups) != 2 {
		t.Fatalf("only the explicitly ignored chore and other day's chore should remain: %+v", ui.Pending.Groups)
	}
}

func TestOpenEditorFollowsPendingChores(t *testing.T) {
	ui := editorUI(t)
	defer fyne.CurrentApp().Quit()
	ui.Win.Resize(fyne.NewSize(1100, 760))
	day := shell.Today()
	const issue = "exampleorg/tracker#123"
	makeCommit := func(sha, msg string) backend.Commit {
		return backend.Commit{Repo: "exampleorg/app", Sha: sha, Message: msg, Date: day, Issue: issue}
	}
	first := makeCommit("aaaaaaa", "Build fixes")
	logwork.OpenGroupEditor(ui, backend.GroupPending([]backend.Commit{first}, nil, nil)[0])
	back := waitForButton(t, ui.Win, "Back")
	popup := overlayField(ui.Win.Canvas().Overlays().Top(), "Content").(*widget.PopUp)
	rem := multiLineEntry(popup.Content)
	rem.SetText("Edited while fetching")
	if goldSelectIn(popup.Content) != nil {
		t.Fatal("unexpected picker before fetch")
	}
	ui.PendingLoaded = true
	ui.Pending.Groups = backend.GroupPending([]backend.Commit{first, makeCommit("bbbbbbb", "chore: update"), makeCommit("ccccccc", "chore: cleanup"), makeCommit("ddddddd", "| Area | Change |")}, nil, nil)
	logwork.RenderPending(ui)
	sel := goldSelectIn(popup.Content)
	if sel == nil || len(sel.Options) != 2 || sel.Options[0] != "Combine all chore commits (2)" {
		t.Fatalf("picker after fetch: %+v", sel)
	}
	sel.SetSelected(sel.Options[0])
	if rem.Text != "Edited while fetching" || len(sel.Options) != 1 {
		t.Fatal("bulk pick lost edits or remaining choice")
	}
	test.Tap(sel)
	if sel.Scroll == nil || sel.Scroll.Content != sel.Rows {
		t.Fatal("a table header must not add sprint spacing to the commit dropdown")
	}
	sel.Choose(0)
	if goldSelectIn(popup.Content) != nil || rem.Text != "Edited while fetching\n- | Area | Change |" {
		t.Fatalf("picker should collapse after last choice, remarks %q", rem.Text)
	}
	test.Tap(back)
	if len(ui.PendingListeners) != 0 {
		t.Fatal("closed editor still listening")
	}
}
