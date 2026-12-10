package tests

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/kanban"
	"worklog/internal/menus/sprintcalendar"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

type refreshAnimationDriver struct {
	fyne.Driver
	animations []*fyne.Animation
}

func (d *refreshAnimationDriver) StartAnimation(a *fyne.Animation) {
	d.animations = append(d.animations, a)
}
func (*refreshAnimationDriver) StopAnimation(*fyne.Animation) {}

func TestSprintRefreshSpinsOnClickWithoutHoverAndSurvivesRedraw(t *testing.T) {
	for _, noSprint := range []bool{false, true} {
		for _, offline := range []bool{false, true} {
			t.Run(map[bool]string{false: "sprint", true: "no sprint"}[noSprint]+map[bool]string{false: "/success", true: "/error"}[offline], func(t *testing.T) {
				ui, w, _ := plannerFixture(t)
				k := ui.Kanban
				if noSprint {
					k.Filter = "none"
					k.Plan.Boards[0].Items = append(k.Plan.Boards[0].Items, backend.SprintItem{ID: "unscheduled", Title: "Unscheduled"})
				}
				ui.Cfg.KanbanBoards = []backend.KanbanSource{{URL: k.Plan.Boards[0].URL, Filter: backend.SprintProjectFilter}}
				w.SetContent(k.Root)
				kanban.Draw(k)
				base := fyne.CurrentApp()
				driver := &refreshAnimationDriver{Driver: base.Driver()}
				fyne.SetCurrentApp(&motionTestApp{App: base, driver: driver})
				defer fyne.SetCurrentApp(base)

				oldGh, oldInline := backend.Gh, shell.RunAsyncInline
				defer func() { backend.Gh, shell.RunAsyncInline = oldGh, oldInline }()
				calls := 0
				var spin *fyne.Animation
				var lastIcon string
				var button fyne.CanvasObject
				icon := func() string {
					var content string
					for _, o := range test.WidgetRenderer(button.(fyne.Widget)).Objects() {
						if image, ok := o.(*canvas.Image); ok && image.Resource != nil {
							content = string(image.Resource.Content())
						}
					}
					return content
				}
				backend.Gh = func([]string, ...string) (string, error) {
					calls++
					if !k.Loading {
						t.Fatal("refresh must stay loading until the request completes")
					}
					for _, animation := range driver.animations {
						if animation.Duration == 600*time.Millisecond && animation.RepeatCount == fyne.AnimationRepeatForever {
							spin = animation
						}
					}
					if spin == nil {
						t.Fatal("click must start a looping rotation")
					}
					spin.Tick(.25)
					if !strings.Contains(icon(), `rotate(90 12 12)`) {
						t.Fatal("a quarter turn must rotate the refresh glyph clockwise")
					}
					spin.Tick(1)
					spin.Tick(.6)
					lastIcon = icon()
					if !strings.Contains(lastIcon, `rotate(216 12 12)`) {
						t.Fatal("refresh must keep turning after a full loop")
					}
					kanban.Draw(k)
					if k.SprintRefresh != button || icon() != lastIcon {
						t.Fatal("redraw while loading must retain the same angle and control")
					}
					before := calls
					button.(fyne.Tappable).Tapped(nil)
					if calls != before {
						t.Fatal("an active load must not start another refresh")
					}
					if offline {
						return "", errors.New("offline")
					}
					return `{"data":{"node":{"items":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}}`, nil
				}
				shell.RunAsyncInline = true
				button = k.SprintRefresh
				if button == nil {
					t.Fatal("selected sprint needs its refresh icon")
				}
				hover := button.(desktop.Hoverable)
				hover.MouseIn(nil)
				hover.MouseOut()
				if calls != 0 || len(driver.animations) != 0 {
					t.Fatal("hover must neither animate nor fetch")
				}
				button.(fyne.Tappable).Tapped(nil)
				if calls == 0 || k.SprintRefresh != button {
					t.Fatalf("click must fetch and keep the spinning control through the completed refresh: calls=%d same=%v loading=%v busy=%v", calls, k.SprintRefresh == button, k.Loading, k.Busy)
				}
				var settle *fyne.Animation
				for _, animation := range driver.animations {
					if animation.Duration > 450*time.Millisecond && animation.Duration < 500*time.Millisecond && animation.Curve(.5) == .75 {
						settle = animation
					}
				}
				if settle == nil || settle.RepeatCount == fyne.AnimationRepeatForever || !strings.Contains(icon(), `rotate(216 12 12)`) || k.Loading {
					t.Fatal("completion must ease out from the loop's last angle")
				}
				lastIcon = icon()
				spin.Tick(.9)
				if icon() != lastIcon {
					t.Fatal("a stale loop frame must not interrupt the smooth stop")
				}
				if first, last := settle.Curve(.1)-settle.Curve(0), settle.Curve(1)-settle.Curve(.9); first <= last || last > .02 {
					t.Fatal("the final turn must slow down near rest")
				}
				settle.Tick(settle.Curve(.5))
				if icon() == lastIcon {
					t.Fatal("completion must keep moving before it comes to rest")
				}
				settle.Tick(1)
				if strings.Contains(icon(), "rotate(") {
					t.Fatal("rotation must restore the original refresh glyph")
				}
				before := calls
				k.Loading = true
				button.(fyne.Tappable).Tapped(nil)
				k.Loading = false
				if calls != before {
					t.Fatal("an active load must not start another refresh")
				}
			})
		}
	}
}

func TestSprintSidebarMergesBoardsAndHidesZeroCounts(t *testing.T) {
	ui, _, c := plannerFixture(t)
	k := ui.Kanban
	b := k.Plan.Boards[0]
	other := b
	other.ID = "other"
	other.URL = backend.SprintBoardURLs[1]
	other.Fields = append([]backend.SprintField{}, b.Fields...)
	iteration := c.Sprint
	iteration.ID = "other-sprint"
	other.Fields[0].Configuration.Iterations = []backend.SprintIteration{iteration, {ID: "empty", StartDate: backend.AddDays(iteration.StartDate, 28), Duration: 14}}
	other.Items = []backend.SprintItem{{ID: "j", Title: "Other issue", SprintID: "other-sprint"}}
	k.Plan.Boards = append(k.Plan.Boards, other)
	groups := k.CombinedSprints()
	if len(groups) != 1 || groups[0].Count != 2 {
		t.Fatalf("merged groups: %v", groups)
	}
	if b.SprintByKey(groups[0].Key).ID != "s" || other.SprintByKey(groups[0].Key).ID != "other-sprint" {
		t.Fatal("source IDs not resolved independently")
	}
	kanban.Draw(k)
	targets := 0
	for _, target := range k.Targets {
		if target.Kind == "sprint" {
			targets++
			if target.Board != "" {
				t.Fatal("sidebar still separates projects")
			}
		}
	}
	if targets != 1 {
		t.Fatalf("expected one nonempty sprint target, got %d", targets)
	}
	k.ProjectOff = map[string]bool{"other": true}
	if k.CombinedSprints()[0].Count != 1 {
		t.Fatal("legend did not filter merged counts")
	}
	if len(k.CalendarItems()) != 1 || kanban.Matches(k, other, other.Items[0]) {
		t.Fatal("project filter did not apply to both menus")
	}
}

func TestSprintCalendarDropdownSelectsFutureSprint(t *testing.T) {
	ui, _, c := plannerFixture(t)
	k := ui.Kanban
	b := k.Plan.Boards[0]
	future := backend.SprintIteration{ID: "future", Title: "Future sprint", StartDate: backend.AddDays(c.Sprint.StartDate, 14), Duration: 14}
	b.Fields[0].Configuration.Iterations = append(b.Fields[0].Configuration.Iterations, future)
	b.Items = append(b.Items, backend.SprintItem{ID: "future-issue", Title: "Future", SprintID: future.ID, Effort: 60})
	k.Plan.Boards[0] = b
	kanban.Draw(k)
	var selector *widget.Select
	walkCanvas(k.CalendarBody, func(o fyne.CanvasObject) {
		if s, ok := o.(*widget.Select); ok && len(s.Options) > 0 && s.Options[0] == sprintcalendar.CalendarSprintLabel(c.Sprint) {
			selector = s
		}
	})
	if selector == nil {
		t.Fatal("sprint dropdown missing")
	}
	selector.SetSelected("Future sprint | " + shell.SprintDateLabel(future))
	items := k.CalendarItems()
	if len(items) != 1 || items[0].Item.ID != "future-issue" || k.Week != backend.WeekStartOf(future.StartDate) {
		t.Fatal("future sprint selection did not switch issues and dates")
	}
	// Remembered for the session, across redraws, but never saved.
	kanban.Draw(k)
	if k.CalendarSprint != backend.SprintKey(future) || len(k.CalendarItems()) != 1 || k.CalendarItems()[0].Item.ID != "future-issue" {
		t.Fatal("sprint selection was not kept across a redraw")
	}
	// Any save, such as a block dropped later, leaves the sprint out too.
	if !k.Save(k.Plan) {
		t.Fatal("plan did not save")
	}
	raw, err := os.ReadFile(filepath.Join(ui.Store.Dir, "sprint-planner.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "CalendarSprint") {
		t.Fatal("sprint selection was saved for the next session")
	}
	kanban.BuildKanbanTab(ui)
	if ui.Kanban.CalendarSprint != "" {
		t.Fatal("a new session did not start on the running sprint")
	}
}

func TestSprintResizeGripChangesOnlyLocalDuration(t *testing.T) {
	ui, _, c := plannerFixture(t)
	k := ui.Kanban
	k.Plan.Tasks[c.Key] = backend.SprintTask{Blocks: []backend.PlanBlock{{Date: c.Sprint.StartDate, Start: 540, Minutes: 90}}}
	kanban.Draw(k)
	card := sprintcalendar.PlannerCard(k, c, 0).(*shell.PlannerDragCard)
	var grip *sprintcalendar.PlannerResizeGrip
	walkCanvas(card.Content, func(o fyne.CanvasObject) {
		if g, ok := o.(*sprintcalendar.PlannerResizeGrip); ok {
			grip = g
		}
	})
	if grip == nil {
		t.Fatal("resize grip missing")
	}
	before := card.Content.MinSize().Height
	grip.Dragged(&fyne.DragEvent{Dragged: fyne.Delta{DY: 30 * sprintcalendar.PlannerPixelsPerMinute}})
	if grip.Preview != 120 || card.Content.MinSize().Height <= before {
		t.Fatal("vertical resize did not preview 30 more minutes")
	}
	grip.DragEnd()
	p, err := ui.Store.LoadSprintPlan()
	if err != nil || p.Tasks[c.Key].Blocks[0].Minutes != 120 {
		t.Fatal("resized duration not saved")
	}
	if k.Plan.Boards[0].Items[0].Effort != 90 || k.Busy {
		t.Fatal("resize changed GitHub estimate")
	}
	p.Tasks["busy"] = backend.SprintTask{Blocks: []backend.PlanBlock{{Date: c.Sprint.StartDate, Minutes: 60, Pos: 1}}}
	// Growing a block changes only its own minutes: the others keep theirs
	// and their places.
	grown, err := backend.ResizePlannerBlock(p, c.Key, 0, 240)
	if err != nil || grown.Tasks[c.Key].Blocks[0].Minutes != 240 || grown.Tasks["busy"].Blocks[0] != p.Tasks["busy"].Blocks[0] {
		t.Fatal("growing a block changed another", err, grown.Tasks)
	}
	if p.Tasks[c.Key].Blocks[0].Minutes != 120 {
		t.Fatal("resize changed the original plan")
	}
	// A day cannot hold more than 24 hours.
	p.Tasks["busy"] = backend.SprintTask{Blocks: []backend.PlanBlock{{Date: c.Sprint.StartDate, Minutes: 1380, Pos: 1}}}
	if _, err = backend.ResizePlannerBlock(p, c.Key, 0, 105); err == nil {
		t.Fatal("a resize past a full day was accepted")
	}
}

func TestSprintKanbanConfigurationPersistsAndValidates(t *testing.T) {
	sources := []backend.KanbanSource{{URL: "https://github.com/orgs/example/projects/3/views/4", Filter: `assignee:@me is:open status:"In Progress"`}}
	if err := backend.ValidateKanbanSources(sources); err != nil {
		t.Fatal(err)
	}
	store := backend.NewStore(tempDir(t))
	cfg := backend.Config{KanbanBoards: sources}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	loaded, _ := store.LoadConfig()
	if !reflect.DeepEqual(backend.KanbanSources(loaded), sources) {
		t.Fatal("board URL/filter not preserved")
	}
	if len(backend.KanbanSources(backend.Config{KanbanBoards: []backend.KanbanSource{}, ProjectURL: backend.SprintBoardURLs[0]})) != 0 {
		t.Fatal("empty configuration did not disable sources")
	}
	if backend.ValidateKanbanSources(append(sources, sources[0])) == nil || backend.ValidateKanbanSources([]backend.KanbanSource{{URL: "https://example.com/orgs/example/projects/3"}}) == nil {
		t.Fatal("invalid board sources accepted")
	}
	if strings.Contains(backend.SprintMetadataQuery, "view(") {
		t.Fatal("view dependency returned")
	}
}

func walkCanvas(o fyne.CanvasObject, visit func(fyne.CanvasObject)) {
	visit(o)
	switch x := o.(type) {
	case *fyne.Container:
		for _, child := range x.Objects {
			walkCanvas(child, visit)
		}
	case *container.Scroll:
		walkCanvas(x.Content, visit)
	case *shell.PlannerFastScroll:
		walkCanvas(x.Content, visit)
	case *shell.PlannerDayHover:
		walkCanvas(x.Body, visit)
	case *shell.PlannerDayClearButton:
		visit(&x.Button)
	case *container.ThemeOverride:
		walkCanvas(x.Content, visit)
	case *widget.PopUp:
		walkCanvas(x.Content, visit)
	case *widgets.ChoiceFeedback:
		walkCanvas(x.Content, visit)
	case *shell.GoldSelect:
		visit(&x.Select)
	case *widgets.CompactCheckGroup:
		visit(&x.CheckGroup)
	case *shell.Tappable:
		walkCanvas(x.Content, visit)
	case *shell.Fold:
		walkCanvas(x.Content, visit)
	case *shell.StripeBubble:
		walkCanvas(x.Body, visit)
	case *shell.HoverArea:
		walkCanvas(x.Content, visit)
	case *shell.HoverRegion:
		walkCanvas(x.Content, visit)
	case *shell.Wipe:
		walkCanvas(x.Content, visit)
	case *shell.Reveal:
		walkCanvas(x.Content, visit)
	case *shell.Morph:
		walkCanvas(x.Content, visit)
	case *shell.SprintDragCard:
		walkCanvas(x.Content, visit)
	case *shell.ProjectChip:
		walkCanvas(x.Chip, visit)
	case *shell.PlannerDragCard:
		walkCanvas(x.Content, visit)
	case *sprintcalendar.DurationRuler:
		for _, child := range test.WidgetRenderer(x).Objects() {
			walkCanvas(child, visit)
		}
	case *sprintcalendar.PlannerTimedFace:
		for _, child := range test.WidgetRenderer(x).Objects() {
			walkCanvas(child, visit)
		}
	case *sprintcalendar.PlannerIssueLink:
		visit(&x.Hyperlink)
	case *sprintcalendar.PlannerBlockDelete:
		visit(&x.Button)
	}
}

func TestLiveSprintConfiguredFilterReadOnly(t *testing.T) {
	if os.Getenv("WORKLOG_KANBAN_LIVE") != "1" {
		t.Skip("opt-in GitHub read")
	}
	filter := `assignee:@me is:open -status:Done`
	b, err := backend.FetchSprintBoardWithFilter(backend.SprintBoardURLs[1], filter)
	if err != nil {
		t.Fatal(err)
	}
	if b.Filter != filter {
		t.Fatal("custom filter replaced")
	}
	current := b.Current(shell.Today()).ID
	for _, it := range b.Items {
		if it.Status == "Done" && it.SprintID != current {
			t.Fatalf("Done item outside the current sprint: %s", it.Title)
		}
	}
	t.Logf("Custom project filter returned %d issues", len(b.Items))
}

func TestHiddenDoneKeepsCurrentAndPreviousSprintDone(t *testing.T) {
	f := backend.SprintField{Name: "Sprint"}
	f.Configuration.CompletedIterations = []backend.SprintIteration{{ID: "older", StartDate: "2026-10-05", Duration: 14}, {ID: "old", StartDate: "2026-10-19", Duration: 14}}
	f.Configuration.Iterations = []backend.SprintIteration{{ID: "now", StartDate: "2026-11-02", Duration: 14}, {ID: "next", StartDate: "2026-11-16", Duration: 14}}
	b := backend.SprintBoard{Fields: []backend.SprintField{f}}
	cases := []struct {
		it   backend.SprintItem
		want bool
	}{
		{backend.SprintItem{Status: "Done", SprintID: "now"}, false},
		{backend.SprintItem{Status: " done ", SprintID: "now"}, false},
		{backend.SprintItem{Status: "Done", SprintID: "old"}, false},
		{backend.SprintItem{Status: "Done", SprintID: "older"}, true},
		{backend.SprintItem{Status: "In Progress", SprintID: "older"}, false},
		{backend.SprintItem{Status: "Done", SprintID: "next"}, true},
		{backend.SprintItem{Status: "Done"}, true},
		{backend.SprintItem{Status: "Done", SprintID: "unknown"}, true},
		{backend.SprintItem{Status: "In Progress", SprintID: "old"}, false},
		{backend.SprintItem{Status: "Created"}, false},
	}
	for _, c := range cases {
		if got := b.HiddenDone(c.it, "2026-11-05"); got != c.want {
			t.Errorf("HiddenDone(%+v) = %v, want %v", c.it, got, c.want)
		}
	}
	// Between sprints, the one that ended last keeps its Done work; the one
	// before it no longer does.
	if b.HiddenDone(backend.SprintItem{Status: "Done", SprintID: "next"}, "2027-01-01") {
		t.Error("previous Done work should remain available between sprints")
	}
	if !b.HiddenDone(backend.SprintItem{Status: "Done", SprintID: "now"}, "2027-01-01") {
		t.Error("Done work two sprints back should be hidden")
	}
}

func TestCurrentDoneFilterOverridesStatusTerms(t *testing.T) {
	cases := map[string]string{
		"assignee:@me is:open -status:Done": "assignee:@me status:Done sprint:@current",
		"":                                  "status:Done sprint:@current",
		`repo:o/r status:"In Progress",Created label:"a b"`: `repo:o/r label:"a b" status:Done sprint:@current`,
		"assignee:@me sprint:@next -no:sprint has:status":   "assignee:@me status:Done sprint:@current",
	}
	for in, want := range cases {
		if got := backend.CurrentDoneFilter(in); got != want {
			t.Errorf("CurrentDoneFilter(%q) = %q, want %q", in, got, want)
		}
		if got := backend.DoneFilter(in); got != strings.TrimSuffix(want, " sprint:@current") {
			t.Errorf("DoneFilter(%q) = %q", in, got)
		}
	}
}

// The Issues | Pull Request key keeps its icons and gold or grey words, on
// Kanban and the Sprint Calendar alike, and gains the project legend's
// sliding gold highlight and each type's count in Kanban's badge.
func TestItemTypeKeysSlideAndCountOnBothMenus(t *testing.T) {
	ui, w, c := plannerFixture(t)
	k := ui.Kanban
	b := k.Plan.Boards[0]
	b.Items = append(b.Items,
		backend.SprintItem{ID: "pr1", Kind: "PullRequest", Title: "Review one", SprintID: c.Sprint.ID},
		backend.SprintItem{ID: "pr2", Kind: "PullRequest", Title: "Review two", SprintID: c.Sprint.ID})
	k.Plan.Boards[0] = b
	kanban.Draw(k)
	w.Content().Refresh()
	chips := func(root fyne.CanvasObject) map[string]*shell.Tappable {
		found := map[string]*shell.Tappable{}
		walkCanvas(root, func(o fyne.CanvasObject) {
			if chip, ok := o.(*shell.Tappable); ok {
				for _, name := range []string{"Issues", "Pull Request"} {
					if contains(labels(chip.Content), name) && contains(labels(chip.Content), "|") {
						found[name] = chip
					}
				}
			}
		})
		return found
	}
	badge := func(chip *shell.Tappable) string {
		text := ""
		walkCanvas(chip.Content, func(o fyne.CanvasObject) {
			if label, ok := o.(*canvas.Text); ok && label.Text != "|" && label.Text != "Issues" && label.Text != "Pull Request" {
				text = label.Text
			}
		})
		return text
	}
	icons := func(chip *shell.Tappable) int {
		n := 0
		walkCanvas(chip.Content, func(o fyne.CanvasObject) {
			if _, ok := o.(*widget.Icon); ok {
				n++
			}
		})
		return n
	}
	for menu, root := range map[string]fyne.CanvasObject{"Kanban": k.Body, "Sprint Calendar": k.CalendarBody} {
		found := chips(root)
		issues, prs := found["Issues"], found["Pull Request"]
		if issues == nil || prs == nil {
			t.Fatalf("%s: Issues | Pull Request key missing", menu)
		}
		if icons(issues) != 1 || icons(prs) != 1 {
			t.Fatalf("%s: the key lost its icons", menu)
		}
		if badge(issues) != "1" || badge(prs) != "2" {
			t.Fatalf("%s: counts read %q and %q", menu, badge(issues), badge(prs))
		}
		// One highlight for the row, sliding between the two: the chips sit in
		// a filter group, after its highlight.
		var group *fyne.Container
		walkCanvas(root, func(o fyne.CanvasObject) {
			if row, ok := o.(*fyne.Container); ok {
				for _, child := range row.Objects {
					if child == issues {
						group = row
					}
				}
			}
		})
		if group == nil || len(group.Objects) != 3 || group.Objects[1] != issues || group.Objects[2] != prs {
			t.Fatalf("%s: the key is not one sliding filter group", menu)
		}
	}
	// A hidden type stays grey with its count.
	types := []string{backend.KanbanIssues}
	k.Plan.CalendarTypes = &types
	kanban.Draw(k)
	if prs := chips(k.CalendarBody)["Pull Request"]; prs == nil || badge(prs) != "2" {
		t.Fatal("hidden type lost its count")
	}
}
