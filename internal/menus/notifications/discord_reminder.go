package notifications

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

const DiscordReminderArg = "--discord-reminder"

// DiscordExportReminderArg runs Sunday evening's check that the week was
// exported, at exportReminderTime.
const (
	DiscordExportReminderArg = "--discord-export-reminder"
	exportReminderTime       = "20:00"
)

const defaultReminderTime = "22:00"

// discordWebhookURL is a webhook on Discord's own hosts, as its Copy Webhook
// URL gives it: discord.com, its ptb and canary builds, or the older
// discordapp.com, with or without an API version.
var discordWebhookURL = regexp.MustCompile(`^https://(?:(?:ptb|canary)\.)?discord(?:app)?\.com/api/(?:v[0-9]+/)?webhooks/[0-9]+/[A-Za-z0-9_-]+$`)

// discordReminder is the Discord posts: the reminder time rules can post at,
// the webhook they post to, the rules, and the groups switched off as a
// whole, by moment. Credential Manager keeps the reminder less its rules and
// groups, which are kept in the data folder (rulesFile).
type discordReminder struct {
	Version int           `json:"version,omitempty"`
	Time    string        `json:"time"`
	Webhook string        `json:"webhook"`
	Rules   []discordRule `json:"-"`
	Off     []string      `json:"-"`
	// Before rules (version 3), three cards said what posted: Enabled the day
	// summary's switch, Weekly the week export's, Pushes the push posts', and
	// Messages their lines. They are read only to make the rules.
	Enabled  bool             `json:"enabled,omitempty"`
	Weekly   bool             `json:"weekly,omitempty"`
	Pushes   bool             `json:"pushes,omitempty"`
	Messages reminderMessages `json:"messages"`
}

// reminderVersion is the shape a reminder is saved in. Before 2 there was one
// switch, and the daily reminder ran the week's export checks with it; before
// 3 there were cards of lines rather than rules.
const reminderVersion = 3

// upgrade brings a reminder saved with one switch to cards.
func (r *discordReminder) upgrade() {
	if r.Version < 2 {
		r.Weekly = r.Enabled && !(r.Messages.NoExport && r.Messages.NoExported)
		r.Version = 2
	}
}

// groupOn says the group of moment is switched on.
func (r discordReminder) groupOn(moment string) bool { return !contains(r.Off, moment) }

// live is the rules that can post: ticked on, in a group switched on. A group
// switched off keeps its rules' ticks for when it is switched on again.
func (r discordReminder) live() []discordRule {
	var rules []discordRule
	for _, rule := range r.Rules {
		if rule.On && r.groupOn(rule.When) {
			rules = append(rules, rule)
		}
	}
	return rules
}

// on says a rule is live for moment.
func (r discordReminder) on(moment string) bool {
	for _, rule := range r.live() {
		if rule.When == moment {
			return true
		}
	}
	return false
}

// dailyTask says the scheduled task has something to do: a Daily or Weekly
// rule is live.
func (r discordReminder) dailyTask() bool { return r.on(momentDaily) || r.on(momentWeekly) }

// anyOn says any rule is live.
func (r discordReminder) anyOn() bool { return len(r.live()) > 0 }

// times are the times of day the live Daily and Weekly rules post at, in
// order, once each: when the task runs.
func (r discordReminder) times() []string {
	seen := map[string]bool{}
	var times []string
	for _, rule := range r.live() {
		if at := rule.time(r.Time); timed(rule.When) && !seen[at] {
			seen[at] = true
			times = append(times, at)
		}
	}
	sort.Strings(times)
	return times
}

// slotAt is the time a run at now is for: the latest of times not after now,
// with half a minute's grace for a task that starts a moment early. False
// before the first.
func (r discordReminder) slotAt(now time.Time) (string, bool) {
	clock := now.Add(30 * time.Second).Format("15:04")
	slot := ""
	for _, at := range r.times() {
		if at <= clock {
			slot = at
		}
	}
	return slot, slot != ""
}

// dueAt is the live Daily and Weekly rules that post at slot.
func (r discordReminder) dueAt(slot string) []discordRule {
	var rules []discordRule
	for _, rule := range r.live() {
		if timed(rule.When) && rule.time(r.Time) == slot {
			rules = append(rules, rule)
		}
	}
	return rules
}

// validate says what stops r from being saved: a live rule that does not
// read, or uses what its moment does not know.
// Rules are named as the page names them, by group: "Weekly rule 2".
func (r discordReminder) validate() error {
	counts := make([]int, len(ruleGroups))
	for _, rule := range r.Rules {
		g := groupOf(rule.When)
		if g < 0 {
			return fmt.Errorf("a rule has no group (%q)", rule.When)
		}
		counts[g]++
		if !rule.On || !r.groupOn(rule.When) {
			continue
		}
		if err := rule.check(); err != nil {
			return fmt.Errorf("%s %d: %s", ruleGroups[g].rule, counts[g], sentence(err))
		}
	}
	return nil
}

// BuildNotificationsTab is the Notifications page, behind the bell left of
// the Settings gear: the Discord posts the app makes. As in Settings, the
// heading and Save stay put across the top while only the panel's content
// scrolls under them, and a save that goes through says so in a green toast.
func BuildNotificationsTab(ui *shell.UI) fyne.CanvasObject {
	var scroll *container.Scroll
	toast := shell.NewToast()
	// A dragged rule's ghost and drop line, over the page.
	drag := container.NewWithoutLayout()
	section, save := discordReminderSection(ui, toast, drag, func(final bool, chain ...fyne.CanvasObject) {
		switch {
		case scroll == nil:
		case len(chain) == 0:
			scroll.Refresh()
		default:
			shell.Reflow(final, append([]fyne.CanvasObject{scroll, scroll.Content}, chain...)...)
		}
	}, func() {
		if scroll != nil {
			scroll.ScrollToTop()
		}
	})
	panel, s := shell.ScrollPanel(container.NewThemeOverride(section, pageTheme{Theme: theme.Current()}))
	scroll = s
	// Save sits at the top right beside the heading, at its own height, as
	// Settings' does.
	header := container.NewBorder(nil, nil, nil, container.NewVBox(save), notificationsHeading())
	page := container.NewBorder(container.NewPadded(header), nil, nil, nil, container.NewPadded(panel))
	return container.NewStack(page, drag, toast.Layer)
}

// notificationsHeading is the page's title, as Settings words its own.
func notificationsHeading() fyne.CanvasObject {
	name := canvas.NewText("Worklog", widgets.LogoGold)
	name.TextSize = 26
	name.TextStyle.Bold = true
	page := canvas.NewText("Notifications", widgets.LogoGold)
	page.TextSize = 22
	page.TextStyle.Bold = true
	return container.NewPadded(container.NewHBox(shell.AppLogo(68), container.NewVBox(name, page)))
}

// pageTheme is Settings' look for the page: roomier fields, gold lines.
type pageTheme struct{ fyne.Theme }

func (t pageTheme) Size(name fyne.ThemeSizeName) float32 {
	if name == theme.SizeNameInnerPadding {
		return 10
	}
	return t.Theme.Size(name)
}

func (t pageTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	if name == theme.ColorNameSeparator {
		return widgets.LogoGold
	}
	return t.Theme.Color(name, variant)
}

// discordReminderSection is the page's content: the time and webhook every
// rule shares, the fill-ins, then a card for each rule, ticked on and off at
// its head. It hands back Save for the page's header. reflow lays the page
// out again: in full when a line grows (no chain), or for one frame of a
// slide through chain, the page's containers from the outside in. toTop
// scrolls the page back to its top, where what stopped a save is said. A
// dragged rule is drawn on drag, over the page.
func discordReminderSection(ui *shell.UI, toast *shell.Toast, drag *fyne.Container, reflow func(final bool, chain ...fyne.CanvasObject), toTop func()) (fyne.CanvasObject, fyne.CanvasObject) {
	relayout := func() { reflow(true) }
	state, err := loadDiscordReminder(ui.Store.Dir)
	timeOfDay, errTime := time.Parse("15:04", state.Time)
	if errTime != nil {
		timeOfDay, _ = time.Parse("15:04", defaultReminderTime)
	}
	hour, hourPicker := reminderTimePart(timeOfDay.Hour(), 24)
	minute, minutePicker := reminderTimePart(timeOfDay.Minute(), 60)
	colon := widget.NewLabelWithStyle(":", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	picker := container.New(layout.NewCustomPaddedHBoxLayout(0), hourPicker, container.NewCenter(colon), minutePicker)
	webhook := newDiscordWebhookEntry()
	webhookStatus := canvas.NewText("", theme.Color(theme.ColorNameForeground))
	webhookStatus.TextStyle = fyne.TextStyle{Bold: true}
	refreshWebhookStatus := func(input string) {
		input = strings.TrimSpace(input)
		webhookStatus.Color = theme.Color(theme.ColorNamePrimary)
		switch {
		case err != nil:
			webhookStatus.Text = "Webhook status unavailable"
			webhookStatus.Color = theme.Color(theme.ColorNameForeground)
		case discordWebhookURL.MatchString(input):
			webhookStatus.Text = "Webhook ready to save"
		case input != "":
			webhookStatus.Text = "Enter a valid Discord webhook URL"
			webhookStatus.Color = theme.Color(theme.ColorNameError)
		case state.Webhook != "":
			webhookStatus.Text = "Webhook saved"
		default:
			webhookStatus.Text = "No webhook saved"
			webhookStatus.Color = theme.Color(theme.ColorNameForeground)
		}
		webhookStatus.Refresh()
	}
	webhook.OnChanged = refreshWebhookStatus
	setDiscordWebhookPlaceholder(webhook, state.Webhook != "")
	refreshWebhookStatus("")
	// The page, for a slide to lay out again frame by frame.
	var page *fyne.Container
	form := newRulesForm(state.Rules, state.Off, relayout, func(final bool, chain ...fyne.CanvasObject) {
		reflow(final, append([]fyne.CanvasObject{page}, chain...)...)
	})
	form.layer = drag
	// What stops a save, or the page from loading, is said at the top of the
	// page, in red, and takes no room until there is something to say. A save
	// that goes through says so in the toast instead.
	status := widget.NewRichText(&widget.TextSegment{Style: widget.RichTextStyle{
		ColorName: theme.ColorNameError, TextStyle: fyne.TextStyle{Bold: true}}})
	status.Wrapping = fyne.TextWrapWord
	status.Hide()
	say := func(text string) {
		status.Segments[0].(*widget.TextSegment).Text = text
		status.Hidden = text == ""
		status.Refresh()
		relayout()
		if text != "" {
			toTop()
		}
	}

	// A group's Trigger posts now what its ticked rules would post when their
	// time or a push comes, as one post and for real: only the rules that
	// hold, nothing made up, and nothing when none holds. Send test posts
	// every ticked rule's message, whatever its day and condition, marked as a
	// test. Both go to the webhook typed in or the saved one, and say under
	// the group's heading which rules hold now. The button keeps its words
	// while it works.
	form.send = func(g *ruleGroup, trigger bool) {
		if err != nil {
			g.tell(err.Error(), true)
			return
		}
		url := strings.TrimSpace(webhook.Text)
		if url == "" {
			url = state.Webhook
		}
		if !discordWebhookURL.MatchString(url) {
			g.tell("Paste the webhook URL from Discord.", true)
			return
		}
		var rules []discordRule
		var numbers []int
		for i, row := range g.rows {
			rule := row.read()
			if !rule.On {
				continue
			}
			if ruleErr := rule.check(); ruleErr != nil {
				g.tell(fmt.Sprintf("Rule %d: %s", i+1, sentence(ruleErr)), true)
				return
			}
			rules, numbers = append(rules, rule), append(numbers, i+1)
		}
		if len(rules) == 0 {
			g.tell("Tick a rule to send it.", true)
			return
		}
		if trigger && !g.on.Checked {
			g.tell("Nothing sent. "+g.def.title+" is switched off.", false)
			return
		}
		if trigger && g.def.moment == momentPush {
			if _, pushed := lastPushedOn(ui, time.Now().Format(time.DateOnly)); !pushed {
				g.tell("Nothing sent. Nothing is pushed today yet.", false)
				return
			}
		}
		mark, sent := "(Test) ", "Test sent. "
		if trigger {
			mark, sent = "", "Sent. "
		}
		g.sending(true, trigger)
		g.tell("", false)
		gather := liveValues(ui, g.def.moment, rules)
		var sendErr error
		var post, note string
		var holds []bool
		ui.Async(func() error {
			var values ruleValues
			values, note = gather()
			if post, holds = groupPost(rules, values, !trigger); post != "" {
				sendErr = sendDiscordReminder(url, mark+post)
			}
			return nil
		}, func() {
			g.sending(false, trigger)
			switch {
			case sendErr != nil:
				g.tell(sendErr.Error(), true)
			case post == "" && trigger && !slices.Contains(holds, true):
				g.tell(strings.TrimSpace("Nothing sent. "+holdsSummary(numbers, holds)+" "+note), false)
			case post == "":
				g.tell("Nothing to send: the messages come out blank.", true)
			default:
				g.tell(strings.TrimSpace(sent+holdsSummary(numbers, holds)+" "+note), false)
			}
		})
	}

	// Save keeps its words while it works, so it holds its size and place;
	// the bar along its foot shows the work.
	const saveLabel = "Save notifications"
	save := shell.NewBusyButton(saveLabel)
	save.OnTapped = func() {
		selected, timeErr := reminderTime(hour.Text, minute.Text)
		if timeErr != nil {
			say(timeErr.Error())
			return
		}
		input := webhook.Text
		next := discordReminder{Version: reminderVersion, Time: selected, Webhook: strings.TrimSpace(input), Rules: form.read(), Off: form.off()}
		if msgErr := next.validate(); msgErr != nil {
			say(msgErr.Error())
			return
		}
		if usesCommits(next.live()) && len(ui.Cfg.Repos) == 0 {
			say("Save Repos and orgs in Settings before a rule uses {commits}.")
			return
		}
		if next.Webhook == "" {
			next.Webhook = state.Webhook
		}
		if (next.anyOn() || next.Webhook != "") && !discordWebhookURL.MatchString(next.Webhook) {
			say("Paste the webhook URL from Discord.")
			return
		}
		save.Busy(true, saveLabel)
		var saveErr error
		ui.Async(func() error {
			saveErr = saveDiscordReminder(ui.Store.Dir, next)
			return nil
		}, func() {
			save.Busy(false, "")
			if saveErr != nil {
				say(saveErr.Error())
				return
			}
			say("")
			state = next
			if webhook.Text == input {
				webhook.SetText("")
			}
			setDiscordWebhookPlaceholder(webhook, state.Webhook != "")
			refreshWebhookStatus(webhook.Text)
			toast.Show("Notifications saved")
		})
	}
	if err != nil {
		say(err.Error())
		save.Disable()
		form.disableAdding()
	}
	// What stopped a save leads; the time and the webhook every rule shares
	// follow side by side, then the fill-ins and the rules.
	gap := theme.Padding() * 3
	labeled := func(name string, obj fyne.CanvasObject) fyne.CanvasObject {
		return container.NewVBox(widget.NewLabelWithStyle(name, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), obj)
	}
	fields := container.New(widgets.NewFluidRow(0.5, 0.5),
		container.New(layout.NewCustomPaddedLayout(0, 0, 0, gap), labeled("Reminder time", picker)),
		container.New(layout.NewCustomPaddedLayout(0, 0, gap, 0),
			labeled("Discord webhook", container.NewVBox(webhook, webhookStatus))))
	// The fill-ins fold away under their heading, folded at first: they are
	// for looking up, and the rules are what the page is for. A gap sets each
	// section apart: the shared fields, the fill-ins, then each group of rules.
	fillInsHead, fillIns := fillInFold(func(final bool) { reflow(final, page) })
	sectionGap := theme.Padding() * 5
	rows := []fyne.CanvasObject{shell.SectionTitle("Discord posts"), status, fields,
		shell.VGap(sectionGap), fillInsHead, fillIns}
	for _, g := range form.groups {
		rows = append(rows, shell.VGap(sectionGap), g.View)
	}
	// The last scheduled check, so a quiet channel reads as nothing to send,
	// not as a reminder that never ran.
	if check, ok := loadReminderCheck(); ok {
		last := widget.NewLabelWithStyle(check.describe(), fyne.TextAlignLeading, fyne.TextStyle{Italic: true})
		last.Wrapping = fyne.TextWrapWord
		rows = append(rows, last)
	}
	page = container.NewVBox(rows...)
	return page, save.View
}

// fetchedCommits is every commit in the list Log Work fetched, the ignored
// ones left out.
func fetchedCommits(p backend.PendingResult) []backend.Commit {
	var out []backend.Commit
	for _, g := range p.Groups {
		if !g.Ignored {
			out = append(out, g.Commits...)
		}
	}
	return out
}

// unloggedOf counts the commits in seen, dated from..to, that are still not
// logged or ignored, as the scheduled check counts them.
func unloggedOf(store *backend.Store, seen []backend.Commit, from, to string) (int, error) {
	done, err := store.LoggedShas()
	if err != nil {
		return 0, err
	}
	ignored, err := store.IgnoredShas()
	if err != nil {
		return 0, err
	}
	count := 0
	for _, g := range backend.GroupPending(seen, done, ignored) {
		if g.Date >= from && g.Date <= to && !g.Ignored {
			count += len(g.Commits)
		}
	}
	return count, nil
}

// lookbackFrom is the first day the commit check looks at, for day.
func lookbackFrom(cfg backend.Config, day string) string {
	days := cfg.LookbackDays
	if days < 1 {
		days = 7
	}
	return backend.AddDays(day, -(days - 1))
}

// lastPushedOn is the entry pushed last on day, as its push post words it,
// and whether any was.
func lastPushedOn(ui *shell.UI, day string) (pushedEntry, bool) {
	rows, _ := ui.Store.ReadRows()
	var last backend.Row
	for _, r := range rows {
		if strings.HasPrefix(r["pushed_at"], day) && (last == nil || r["pushed_at"] > last["pushed_at"]) {
			last = r
		}
	}
	if last == nil {
		return pushedEntry{}, false
	}
	return pushedEntryOf(last, ui.IssueInfo[last["issue"]].Title), true
}

// pushedEntryOf is row r, its issue titled title, as a push post words it. A
// title that is only the issue's ref is left out, as the ref is in the line.
func pushedEntryOf(r backend.Row, title string) pushedEntry {
	if strings.TrimSpace(title) == strings.TrimSpace(r["issue"]) {
		title = ""
	}
	return pushedEntry{Date: r["date"], Issue: r["issue"], Title: title, Remarks: r["remarks"], URL: r["issue_url"], Minutes: r.Minutes()}
}

func newDiscordWebhookEntry() *widget.Entry {
	entry := widget.NewPasswordEntry()
	// A nil ActionItem makes Fyne add the reveal button back when rendering.
	entry.ActionItem = layout.NewSpacer()
	return entry
}

func setDiscordWebhookPlaceholder(entry *widget.Entry, saved bool) {
	if saved {
		// The fixed mask makes the field look filled without loading the URL into it.
		entry.SetPlaceHolder("••••••••••••••••••••••••")
		return
	}
	entry.SetPlaceHolder("Paste a Discord webhook URL")
}

func reminderTimePart(value, limit int) (*widget.Entry, fyne.CanvasObject) {
	entry := widget.NewEntry()
	entry.SetText(fmt.Sprintf("%02d", value))
	step := func(delta int) func() {
		return func() {
			value, _ := strconv.Atoi(entry.Text)
			entry.SetText(fmt.Sprintf("%02d", (value%limit+delta+2*limit)%limit))
		}
	}
	// Each arrow is its icon alone, as wide as the field, a fixed height
	// whatever the pointer does: the gold hover the filters share slides
	// between the two, and a tap ripples.
	arrow := func(icon fyne.Resource, delta int) *shell.Tappable {
		image := canvas.NewImageFromResource(theme.NewColoredResource(icon, theme.ColorNameForeground))
		image.FillMode = canvas.ImageFillContain
		image.SetMinSize(fyne.NewSquareSize(theme.IconInlineSize()))
		pad := theme.Padding() / 2
		t := shell.NewTappable(container.New(layout.NewCustomPaddedLayout(pad, pad, 0, 0), container.NewCenter(image)), step(delta))
		t.Ripple = true
		return t
	}
	// The arrows hug the field, above and below it, with no gap between.
	return entry, shell.FilterGroup(layout.NewCustomPaddedVBoxLayout(0),
		arrow(theme.MoveUpIcon(), 1), entry, arrow(theme.MoveDownIcon(), -1))
}

func reminderTime(hourText, minuteText string) (string, error) {
	hour, hourErr := strconv.Atoi(strings.TrimSpace(hourText))
	minute, minuteErr := strconv.Atoi(strings.TrimSpace(minuteText))
	if hourErr != nil || minuteErr != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return "", errors.New("Enter an hour from 00 to 23 and a minute from 00 to 59.")
	}
	return fmt.Sprintf("%02d:%02d", hour, minute), nil
}

// RunDiscordReminder is the scheduled task, run at each time a Daily or Weekly
// rule posts at, without opening the UI or changing worklog data: it fills in
// the day as Log Work shows it (the minutes logged, saved entries not pushed
// yet and, when a rule uses them, the unlogged commits over the look-back
// days) and posts what the rules due at this time that hold say. Commits that
// could not be read are said so in the channel, since a quiet channel would
// read as nothing to do. Either way the outcome is kept for the page.
func RunDiscordReminder(store *backend.Store) error {
	state, err := loadDiscordReminder(store.Dir)
	if err != nil || !state.dailyTask() {
		return err
	}
	now := time.Now()
	slot, ok := state.slotAt(now)
	if !ok {
		return nil
	}
	due := state.dueAt(slot)
	day := backend.WorkDate(now)
	check := reminderCheck{At: now, Day: day}
	defer func() { saveReminderCheck(check) }()
	commits := usesCommits(due)
	pending, scanErr := pendingWork(store, day, commits)
	values := dailyValues(store, day, pending, commits && scanErr == nil)
	check.Pending = pending
	check.Pending.Unexported = values["weekexported"] == "no" && (values["lastworkday"] == "yes" || values["weekday"] == "Sun")
	if scanErr != nil {
		check.Error = scanErr.Error()
	}
	// The Daily rules' post, then the Weekly rules' own; commits that could
	// not be read are said so at the foot of the first.
	var posts []string
	for _, moment := range []string{momentDaily, momentWeekly} {
		if post := composePost(due, moment, values); post != "" {
			posts = append(posts, post)
		}
	}
	if scanErr != nil && commits {
		failure := fmt.Sprintf("Could not read your commits (%s). Open Log Work to check.", strings.TrimSuffix(scanErr.Error(), "."))
		if len(posts) == 0 {
			posts = append(posts, failure)
		} else {
			posts[0] = joinPost(posts[0], failure)
		}
	}
	if len(posts) == 0 {
		return scanErr
	}
	// Settings changed while the commits were read: the new reminder decides.
	current, loadErr := loadDiscordReminder(store.Dir)
	if loadErr != nil || !reflect.DeepEqual(current, state) {
		check.Error = "the reminder was changed while it ran, so nothing was sent"
		return errors.Join(scanErr, loadErr)
	}
	for _, post := range posts {
		if sendErr := sendDiscordReminder(state.Webhook, post); sendErr != nil {
			check.Error = strings.TrimPrefix(check.Error+"; "+sendErr.Error(), "; ")
			return errors.Join(scanErr, sendErr)
		}
	}
	check.Sent = true
	return scanErr
}

// dailyValues are what a daily rule knows on day, p being its pending work;
// the commits stay unknown unless they were read.
func dailyValues(store *backend.Store, day string, p backend.PendingWork, commitsRead bool) ruleValues {
	v := commonValues(day)
	v.addDay(p)
	if commitsRead {
		v["commits"] = strconv.Itoa(p.Commits)
	}
	monday := backend.WeekStartOf(day)
	v["weekexported"] = yesNo(backend.WeekExported(store.Dir, monday, backend.AddDays(monday, 6)))
	last, err := store.LastWorkDay(day)
	v["lastworkday"] = yesNo(err == nil && last == day)
	return v
}

// RunDiscordExportReminder is the Sunday evening task older versions
// scheduled. Its check is a Weekly rule now, so it takes its task away.
func RunDiscordExportReminder(*backend.Store) error {
	return removeLegacyExportTask()
}

// PostEntryPushed posts what the push rules say of entry r, its issue titled
// title, once it is pushed in full. The day's figures are counted only when a
// rule uses them. A push sends one entry, so each push posts once.
func PostEntryPushed(ui *shell.UI, r backend.Row, title string) {
	entry := pushedEntryOf(r, title)
	cfg := ui.Cfg
	ui.Async(func() error {
		state, err := loadDiscordReminder(ui.Store.Dir)
		if err != nil || !state.on(momentPush) {
			return nil
		}
		rules := state.live()
		day := backend.WorkDate(time.Now())
		values := commonValues(day)
		if uses(rules, momentPush, dayFigures...) {
			left, _ := ui.Store.PendingOn(cfg, day, false)
			if items, read := boardLogged(ui.Store, cfg, day); read {
				left = withLogged(left, items, day)
			}
			values.addDay(left)
		}
		values.addEntry(entry)
		post := composePost(rules, momentPush, values)
		if post == "" {
			return nil
		}
		if err := sendDiscordReminder(state.Webhook, post); err != nil {
			return fmt.Errorf("The entry was pushed, but Discord was not told: %s.", strings.TrimSuffix(err.Error(), "."))
		}
		return nil
	}, func() {})
}

// liveValues gives, for a group's test of rules (ticked on) at moment, the
// work that fills them in as now would, run off the UI thread, with a note on
// anything made up. What Log Work has loaded is read here, on the UI thread:
// the minutes its board shows today, the commits it fetched less any logged
// or ignored since, and the entry pushed last today (or a sample one before
// any is).
func liveValues(ui *shell.UI, moment string, rules []discordRule) func() (ruleValues, string) {
	day := backend.WorkDate(time.Now())
	cfg := ui.Cfg
	items, cached := cachedLogged(ui, day)
	logged := func(p backend.PendingWork) backend.PendingWork {
		if !cached {
			items, cached = boardLogged(ui.Store, cfg, day)
		}
		if cached {
			p = withLogged(p, items, day)
		}
		return p
	}
	if moment == momentPush {
		// Pushes are stamped in this PC's time.
		entry, pushed := lastPushedOn(ui, time.Now().Format(time.DateOnly))
		note := ""
		if !pushed {
			entry, note = samplePush, "Nothing is pushed today yet, so it used a sample entry."
		}
		needDay := uses(rules, momentPush, dayFigures...)
		return func() (ruleValues, string) {
			v := commonValues(day)
			if needDay {
				left, _ := ui.Store.PendingOn(cfg, day, false)
				v.addDay(logged(left))
			}
			v.addEntry(entry)
			return v, note
		}
	}
	commits := uses(rules, moment, "commits") && len(cfg.Repos) > 0
	fetched, seen := ui.PendingLoaded, fetchedCommits(ui.Pending)
	return func() (ruleValues, string) {
		today, err := ui.Store.PendingOn(cfg, day, commits && !fetched)
		if commits && fetched {
			today.Commits, err = unloggedOf(ui.Store, seen, lookbackFrom(cfg, day), day)
		}
		note := ""
		if commits && err != nil {
			note = fmt.Sprintf("Could not read the commits (%s).", strings.TrimSuffix(err.Error(), "."))
		}
		return dailyValues(ui.Store, day, logged(today), commits && err == nil), note
	}
}

// reminderRetryDelay is the wait before the commits are read a second time.
var reminderRetryDelay = 30 * time.Second

// pendingWork is day's pending work, the commits read only when commits is
// set, and twice before giving up: the scan makes many requests, and one
// failing on a busy moment would otherwise cost the evening's reminder.
func pendingWork(store *backend.Store, day string, commits bool) (backend.PendingWork, error) {
	cfg, ok := store.LoadConfig()
	var pending backend.PendingWork
	var err error
	if commits && (!ok || len(cfg.Repos) == 0) {
		pending, _ = store.PendingOn(cfg, day, false)
		err = errors.New("no Repos and orgs in Settings")
	} else {
		pending, err = store.PendingOn(cfg, day, commits)
		if err != nil && commits {
			time.Sleep(reminderRetryDelay)
			pending, err = store.PendingOn(cfg, day, commits)
		}
	}
	// Logged is what Log Work shows: the project's worklogs for the day.
	if items, read := boardLogged(store, cfg, day); read {
		pending = withLogged(pending, items, day)
	}
	return pending, err
}

// boardLogged is day's worklogs as Log Work shows them: the project's, read
// from GitHub, with the pushes saved here that it has not caught up with yet.
// False when no project is set or the read failed.
func boardLogged(store *backend.Store, cfg backend.Config, day string) ([]backend.WorklogItem, bool) {
	if len(backend.ProjectURLs(cfg)) == 0 {
		return nil, false
	}
	items, err := backend.FetchWorklogsWithHistory(cfg, day, day)
	if err != nil {
		return nil, false
	}
	if rows, err := store.ReadRows(); err == nil {
		items = backend.MergePushedRows(items, rows, cfg.WorklogOwner, day, day)
	}
	return items, true
}

// cachedLogged is day's worklogs from Log Work's own copy of the month, when
// it has loaded it. Read on the UI thread.
func cachedLogged(ui *shell.UI, day string) ([]backend.WorklogItem, bool) {
	if len(backend.ProjectURLs(ui.Cfg)) == 0 || len(day) < 7 {
		return nil, false
	}
	return ui.ItemsFor(shell.StatusCacheKey(day[:7]))
}

// withLogged is p with logged being what items, the project's worklogs,
// hold for day, the drafts saved here still counted on top.
func withLogged(p backend.PendingWork, items []backend.WorklogItem, day string) backend.PendingWork {
	logged := 0
	for _, it := range items {
		if it.Date == day {
			logged += it.Minutes
		}
	}
	p.Minutes = logged + p.DraftMinutes
	p.Short = p.Minutes < backend.Target && (!backend.IsWeekend(day) || p.Minutes > 0)
	return p
}

// pendingParts words the pending work for Settings' last check: "300 of 480
// min logged today", "1 entry waiting to push", "2 unlogged commits".
func pendingParts(p backend.PendingWork) []string {
	var parts []string
	if p.Short {
		parts = append(parts, fmt.Sprintf("%d of %d min logged today", p.Minutes, backend.Target))
	}
	switch {
	case p.Entries == 1:
		parts = append(parts, "1 entry waiting to push")
	case p.Entries > 1:
		parts = append(parts, fmt.Sprintf("%d entries waiting to push", p.Entries))
	}
	switch {
	case p.Commits == 1:
		parts = append(parts, "1 unlogged commit")
	case p.Commits > 1:
		parts = append(parts, fmt.Sprintf("%d unlogged commits", p.Commits))
	}
	if p.Unexported {
		parts = append(parts, "the week not exported")
	}
	return parts
}

// holdsSummary words which of a test's rules, numbered numbers, hold now
// (holds): "Rules 1 and 3 hold now; rule 2 does not."
func holdsSummary(numbers []int, holds []bool) string {
	var yes, no []string
	for i, n := range numbers {
		if holds[i] {
			yes = append(yes, strconv.Itoa(n))
		} else {
			no = append(no, strconv.Itoa(n))
		}
	}
	list := func(nums []string) string {
		if len(nums) == 1 {
			return "rule " + nums[0]
		}
		return "rules " + joinParts(nums)
	}
	verb := func(nums []string, one, many string) string {
		if len(nums) == 1 {
			return one
		}
		return many
	}
	switch {
	case len(no) == 0:
		return sentenceCase(list(yes)) + verb(yes, " holds now.", " hold now.")
	case len(yes) == 0:
		return sentenceCase(list(no)) + verb(no, " does not hold now, so it would not post.", " do not hold now, so none would post.")
	}
	return sentenceCase(list(yes)) + verb(yes, " holds now; ", " hold now; ") + list(no) + verb(no, " does not.", " do not.")
}

// sentenceCase is text with its first letter a capital.
func sentenceCase(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// joinParts is parts as a list: "a", "a and b", "a, b and c".
func joinParts(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// reminderCheck is how the last scheduled check went. Export marks Sunday
// evening's check of the week export.
type reminderCheck struct {
	At      time.Time           `json:"at"`
	Day     string              `json:"day"`
	Pending backend.PendingWork `json:"pending"`
	Sent    bool                `json:"sent"`
	Export  bool                `json:"export,omitempty"`
	Error   string              `json:"error,omitempty"`
}

// reminderCheckPath is where the last check is kept: beside the history
// archive, out of the data folder.
var reminderCheckPath = func() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base, _ = os.UserHomeDir()
	}
	return filepath.Join(base, "EZ-Worklog", "discord-reminder-last.json")
}

func saveReminderCheck(c reminderCheck) {
	path := reminderCheckPath()
	data, err := json.Marshal(c)
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}

func loadReminderCheck() (reminderCheck, bool) {
	var c reminderCheck
	data, err := os.ReadFile(reminderCheckPath())
	if err != nil || json.Unmarshal(data, &c) != nil || c.At.IsZero() {
		return reminderCheck{}, false
	}
	return c, true
}

// describe is the check as Settings words it.
func (c reminderCheck) describe() string {
	when := "Last check " + c.At.Local().Format("Mon 2 Jan, 15:04")
	switch {
	case c.Error != "" && c.Sent:
		return fmt.Sprintf("%s: could not read the commits (%s). Discord was told.", when, strings.TrimSuffix(c.Error, "."))
	case c.Error != "":
		return fmt.Sprintf("%s failed: %s.", when, strings.TrimSuffix(c.Error, "."))
	case c.Sent && len(pendingParts(c.Pending)) == 0:
		return when + ": nothing pending, so the all-clear was sent."
	case c.Sent:
		return fmt.Sprintf("%s: sent %s.", when, joinParts(pendingParts(c.Pending)))
	case c.Export:
		return when + ": the week is exported, so no message."
	}
	return when + ": nothing to post."
}

func sendDiscordReminder(webhook, message string) error {
	if !discordWebhookURL.MatchString(webhook) {
		return errors.New("invalid Discord webhook URL")
	}
	body, err := json.Marshal(struct {
		Content string `json:"content"`
	}{closePost(message)})
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Post(webhook+"?wait=true", "application/json", bytes.NewReader(body))
	if err != nil {
		return errors.New("could not reach Discord") // Transport errors can contain the secret URL.
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Discord rejected the reminder (HTTP %d)", resp.StatusCode)
	}
	return nil
}
