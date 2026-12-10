package notifications

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

func TestDiscordWebhookEntryAllowsPasteWhileKeepingItHidden(t *testing.T) {
	app := test.NewApp()
	t.Cleanup(app.Quit)
	entry := newDiscordWebhookEntry()
	setDiscordWebhookPlaceholder(entry, true)
	entry.Resize(entry.MinSize())
	if entry.Text != "" || entry.PlaceHolder == "" || strings.Trim(entry.PlaceHolder, "•") != "" {
		t.Fatal("a saved webhook must appear as dots with an empty editable field")
	}
	if _, tappable := entry.ActionItem.(fyne.Tappable); !entry.Password || tappable {
		t.Fatal("webhook entry must remain masked without a reveal button")
	}
	clipboard := test.NewClipboard()
	const replacement = "example replacement webhook"
	clipboard.SetContent(replacement)
	entry.TypedShortcut(&fyne.ShortcutPaste{Clipboard: clipboard})
	if entry.Text != replacement {
		t.Fatal("webhook entry should accept a replacement pasted from Discord")
	}
	entry.TypedShortcut(&fyne.ShortcutSelectAll{})
	clipboard.SetContent("unchanged")
	entry.TypedShortcut(&fyne.ShortcutCopy{Clipboard: clipboard})
	if clipboard.Content() != "unchanged" {
		t.Fatal("copy exposed the webhook on the clipboard")
	}
	entry.TypedShortcut(&fyne.ShortcutCut{Clipboard: clipboard})
	if clipboard.Content() != "unchanged" || entry.Text != replacement {
		t.Fatal("cut should be blocked in the webhook field")
	}
}

// The arrows sit right above and below the field, with no gap between, and
// keep their height under the pointer.
func TestReminderTimePartPlacesEntryBetweenArrows(t *testing.T) {
	app := test.NewApp()
	t.Cleanup(app.Quit)
	entry, picker := reminderTimePart(22, 24)
	column := picker.(*fyne.Container)
	column.Resize(column.MinSize())
	// The first object is the gold hover the arrows share.
	up, down := column.Objects[1].(*shell.Tappable), column.Objects[3].(*shell.Tappable)
	upEnd := up.Position().Y + up.Size().Height
	entryEnd := entry.Position().Y + entry.Size().Height
	if column.Objects[2] != entry || upEnd > entry.Position().Y+0.5 || upEnd < entry.Position().Y-0.5 ||
		entryEnd > down.Position().Y+0.5 || entryEnd < down.Position().Y-0.5 {
		t.Fatal("expected the up arrow right above the field and the down arrow right below it")
	}
	if up.MinSize().Height >= entry.MinSize().Height {
		t.Fatalf("arrow is %v tall, field %v: the arrows should be trimmed to their icons", up.MinSize().Height, entry.MinSize().Height)
	}
	before := column.MinSize()
	up.MouseIn(&desktop.MouseEvent{})
	if column.MinSize() != before {
		t.Fatal("pointing at an arrow should not change the picker's size")
	}
	up.MouseOut()
	test.Tap(down)
	if entry.Text != "21" {
		t.Fatalf("down gave %q, want 21", entry.Text)
	}
	for range 3 {
		test.Tap(up)
	}
	if entry.Text != "00" {
		t.Fatalf("up past 23 gave %q, want 00", entry.Text)
	}
}

func TestReminderTime(t *testing.T) {
	for _, tt := range []struct{ hour, minute, want string }{
		{"0", "5", "00:05"}, {"23", "59", "23:59"},
		{"24", "00", ""}, {"10", "60", ""}, {"", "00", ""},
	} {
		got, err := reminderTime(tt.hour, tt.minute)
		if got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("reminderTime(%q, %q) = %q, %v; want %q", tt.hour, tt.minute, got, err, tt.want)
		}
	}
}

func TestDiscordWebhookValidation(t *testing.T) {
	const path = "/api/webhooks/123/example-token"
	if !discordWebhookURL.MatchString("https://discord.com" + path) {
		t.Fatal("official Discord webhook URL rejected")
	}
	for _, host := range []string{"http://discord.com", "https://discord.com.example.com", "https://discord.com@other.example.com"} {
		if discordWebhookURL.MatchString(host + path) {
			t.Errorf("accepted untrusted webhook origin %q", host)
		}
	}
}

// Discord's Copy Webhook URL can come from its ptb or canary builds, or carry
// the older discordapp.com host or an API version: all are Discord's own.
func TestDiscordWebhookAcceptsDiscordHostForms(t *testing.T) {
	for _, url := range []string{
		"https://discord.com/api/webhooks/123/tok_en-1",
		"https://ptb.discord.com/api/webhooks/123/token",
		"https://canary.discord.com/api/webhooks/123/token",
		"https://discordapp.com/api/webhooks/123/token",
		"https://discord.com/api/v10/webhooks/123/token",
	} {
		if !discordWebhookURL.MatchString(url) {
			t.Errorf("rejected Discord webhook %q", url)
		}
	}
	for _, url := range []string{
		"https://evil.discord.com.example.com/api/webhooks/123/token",
		"https://xdiscord.com/api/webhooks/123/token",
		"https://discord.com/api/webhooks/123/token/extra",
		"https://discord.com/api/webhooks/abc/token",
	} {
		if discordWebhookURL.MatchString(url) {
			t.Errorf("accepted %q", url)
		}
	}
}

// The last check is kept and read back, and Settings words each outcome: a
// quiet channel has to read as nothing to send, not a reminder that never ran.
func TestReminderCheckIsKeptAndDescribed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "EZ-Worklog", "discord-reminder-last.json")
	old := reminderCheckPath
	reminderCheckPath = func() string { return path }
	t.Cleanup(func() { reminderCheckPath = old })
	if _, ok := loadReminderCheck(); ok {
		t.Fatal("no check has run yet")
	}
	at := time.Date(2026, 12, 4, 22, 0, 0, 0, time.Local)
	saveReminderCheck(reminderCheck{At: at, Day: "2026-12-04"})
	got, ok := loadReminderCheck()
	if !ok || !got.At.Equal(at) || got.Day != "2026-12-04" {
		t.Fatalf("loaded %+v, %v", got, ok)
	}
	for _, tt := range []struct {
		check reminderCheck
		want  string
	}{
		{reminderCheck{At: at, Day: "2026-12-04"}, "Last check Fri 4 Dec, 22:00: nothing to post."},
		{reminderCheck{At: at, Day: "2026-12-04", Sent: true}, "Last check Fri 4 Dec, 22:00: nothing pending, so the all-clear was sent."},
		{reminderCheck{At: at, Pending: backend.PendingWork{Commits: 1}, Sent: true}, "Last check Fri 4 Dec, 22:00: sent 1 unlogged commit."},
		{reminderCheck{At: at, Pending: backend.PendingWork{Minutes: 300, Short: true, Commits: 2, Entries: 3}, Sent: true},
			"Last check Fri 4 Dec, 22:00: sent 300 of 480 min logged today, 3 entries waiting to push and 2 unlogged commits."},
		{reminderCheck{At: at, Error: "the commit scan was incomplete", Sent: true}, "Last check Fri 4 Dec, 22:00: could not read the commits (the commit scan was incomplete). Discord was told."},
		{reminderCheck{At: at, Error: "could not reach Discord"}, "Last check Fri 4 Dec, 22:00 failed: could not reach Discord."},
		{reminderCheck{At: at, Pending: backend.PendingWork{Entries: 1, Unexported: true}, Sent: true},
			"Last check Fri 4 Dec, 22:00: sent 1 entry waiting to push and the week not exported."},
		{reminderCheck{At: at, Export: true}, "Last check Fri 4 Dec, 22:00: the week is exported, so no message."},
	} {
		if got := tt.check.describe(); got != tt.want {
			t.Errorf("describe() = %q\nwant %q", got, tt.want)
		}
	}
}

// dayValues are a daily rule's fill-ins for p on day, the commits read, the
// week exported and day not its last day of work.
func dayValues(day string, p backend.PendingWork) ruleValues {
	v := commonValues(day)
	v.addDay(p)
	v["commits"], v["weekexported"], v["lastworkday"] = strconv.Itoa(p.Commits), "yes", "no"
	return v
}

// Conditions compare fill-ins and values, as numbers when both are, and
// join them with and, or, not and brackets; a blank one always holds.
func TestConditions(t *testing.T) {
	v := ruleValues{"logged": "480", "entries": "0", "weekday": "Sun", "weekend": "yes", "date": "2026-12-06", "today": "2026-12-06", "target": "480"}
	for _, tt := range []struct {
		cond  string
		holds bool
	}{
		{"", true},
		{"{logged} >= 480", true},
		{"{{logged}} == 480", true},
		{"logged = 480", true},
		{"{logged} > 480", false},
		{"{logged} >= {target} and {entries} == 0", true},
		{"{logged} < 480 or {entries} > 0", false},
		{"{logged} < 480 || {weekday} == sun", true},
		{"not ({logged} < 480) && !{entries}", true},
		{"{weekend}", true},
		{"{entries}", false},
		{"{date} == {today}", true},
		{"{date} < 2026-12-07", true},
		{"{weekday} != 'Sun'", false},
		{"{logged} <> 9", true},
		// A fill-in this moment does not know never holds.
		{"{commits} == 0", false},
		{"not {commits} > 0", true},
		// and binds tighter than or.
		{"{logged} < 1 and {entries} == 0 or {weekend} == yes", true},
		{"{logged} < 1 and ({entries} == 0 or {weekend} == yes)", false},
	} {
		c, err := parseCondition(tt.cond)
		if err != nil {
			t.Errorf("parseCondition(%q): %v", tt.cond, err)
			continue
		}
		if got := c.holds(v); got != tt.holds {
			t.Errorf("%q holds = %v, want %v", tt.cond, got, tt.holds)
		}
	}
	for cond, want := range map[string]string{
		"{logged} >=":           "put a fill-in or a value after >=",
		"{logged} 480":          "put ==, <, > or and / or before 480",
		"({logged} > 1":         "close the bracket with )",
		"{logged} > 1)":         "a ) has no ( before it",
		"{loged} > 1":           "there is no fill-in {loged}",
		"{logged > 1":           "close {logged > 1 with }",
		"{logged} & 1":          "write and or or, not & alone",
		"{logged} > 1 and":      "the condition stops too soon",
		"{weekday} == \"Sun":    "close the text \"Sun with \"",
		"{logged} > 1 and or 2": "or is out of place",
	} {
		if _, err := parseCondition(cond); err == nil || err.Error() != want {
			t.Errorf("parseCondition(%q) error = %v, want %q", cond, err, want)
		}
	}
}

// A message fills in what its moment knows, {{name}} as well as {name}; what
// is not known this time reads ?, a brace that is no fill-in is left alone,
// and a line a blank fill-in empties goes.
func TestRender(t *testing.T) {
	v := ruleValues{"logged": "300", "title": "", "issue": "acme/app#7"}
	for message, want := range map[string]string{
		"{{logged}} min, {pushed} pushed":     "300 min, 300 pushed",
		"Pushed {issue} {title}\n{title}\nok": "Pushed acme/app#7\nok",
		"{commits} commits, {not a fill-in}":  "? commits, {not a fill-in}",
		"{LOGGED}":                            "300",
	} {
		if got := render(message, v); got != want {
			t.Errorf("render(%q) = %q, want %q", message, got, want)
		}
	}
}

// A rule cannot be saved with a condition that does not read, a fill-in its
// moment does not know, or no message; a rule that is off is not held up.
func TestRuleCheck(t *testing.T) {
	for _, tt := range []struct {
		rule discordRule
		want string
	}{
		{discordRule{When: momentDaily, If: "{logged} >= 480", Message: "Done, {logged} min"}, ""},
		{discordRule{When: momentPush, If: "{date} == {today}", Message: "{issue} {minutes}m"}, ""},
		{discordRule{When: momentDaily, If: "{issue} != ''", Message: "x"}, "{issue} is only known after a push"},
		{discordRule{When: momentPush, Message: "{commits}"}, "{commits} is only known in Daily and Weekly rules"},
		{discordRule{When: momentWeekly, Day: "Fri", At: "17:00", If: "{commits} > 0 and {lastworkday} == yes", Message: "{logged}"}, ""},
		{discordRule{When: momentWeekly, Message: "x"}, "pick the day it posts"},
		{discordRule{When: momentDaily, At: "07:00", Message: "x"}, "pick the time it posts"},
		{discordRule{When: momentDaily, Message: "{logd} min"}, "there is no fill-in {logd}"},
		{discordRule{When: momentDaily, If: "{logged} >"}, "put a fill-in or a value after >"},
		{discordRule{When: momentDaily, Message: "  "}, "write the message it posts"},
	} {
		err := tt.rule.check()
		if got := ""; err != nil {
			got = err.Error()
			if got != tt.want {
				t.Errorf("check(%+v) = %q, want %q", tt.rule, got, tt.want)
			}
		} else if tt.want != "" {
			t.Errorf("check(%+v) passed, want %q", tt.rule, tt.want)
		}
	}
	bad := discordRule{When: momentDaily, If: "{issue} != ''", Message: "x"}
	if err := (discordReminder{Rules: []discordRule{{On: true, When: momentDaily, Message: "ok"}, bad}}).validate(); err != nil {
		t.Errorf("a broken rule that is off held up saving: %v", err)
	}
	bad.On = true
	if err := (discordReminder{Rules: []discordRule{bad}, Off: []string{momentDaily}}).validate(); err != nil {
		t.Errorf("a broken rule in a group switched off held up saving: %v", err)
	}
	err := (discordReminder{Rules: []discordRule{{On: true, When: momentDaily, Message: "ok"}, bad}}).validate()
	if err == nil || err.Error() != "Daily rule 2: {issue} is only known after a push." {
		t.Errorf("validate() = %v", err)
	}
}

// Rules on at a moment whose conditions hold go out as one post, in order;
// the others, and rules for other moments, stay out.
func TestComposePost(t *testing.T) {
	rules := []discordRule{
		{On: true, When: momentPush, If: "{logged} >= 480", Message: "Congrats!"},
		{On: true, When: momentPush, Message: "Pushed {issue}"},
		{On: false, When: momentPush, Message: "Off"},
		{On: true, When: momentDaily, Message: "Daily"},
		{On: true, When: momentPush, If: "{logged} >", Message: "Broken"},
	}
	v := ruleValues{"logged": "480", "issue": "acme/app#7"}
	if got, want := composePost(rules, momentPush, v), joinPost("Congrats!", "Pushed acme/app#7"); got != want {
		t.Errorf("composePost = %q, want %q", got, want)
	}
	v["logged"] = "300"
	if got, want := composePost(rules, momentPush, v), "Pushed acme/app#7"; got != want {
		t.Errorf("composePost short of 480 = %q, want %q", got, want)
	}
	// A Weekly rule posts on its day: a day of the week, or the week's last
	// day of work.
	weekly := []discordRule{{On: true, When: momentWeekly, Day: "Fri", Message: "Friday"},
		{On: true, When: momentWeekly, Day: lastWorkDay, Message: "Last"}}
	if got := composePost(weekly, momentWeekly, ruleValues{"weekday": "Fri", "lastworkday": "no"}); got != "Friday" {
		t.Errorf("a Friday that is not the last day of work = %q", got)
	}
	if got := composePost(weekly, momentWeekly, ruleValues{"weekday": "Sat", "lastworkday": "yes"}); got != "Last" {
		t.Errorf("a Saturday worked last = %q", got)
	}
	long := []discordRule{{On: true, When: momentDaily, Message: strings.Repeat("x", 2500)}}
	if got := closePost(composePost(long, momentDaily, v)); utf8.RuneCountInString(got) != maxPost || !strings.HasSuffix(got, "…\n"+postDivider) {
		t.Errorf("an over-long post should be cut to Discord's %d, its divider kept", maxPost)
	}
	// Each message has a divider under it, the last one too, so it stands
	// apart from the next post.
	if got, want := closePost(joinPost("One", "Two")), "One\n"+postDivider+"\nTwo\n"+postDivider; got != want {
		t.Errorf("a post of two messages = %q, want %q", got, want)
	}
	if !uses(rules, momentPush, "logged") || uses(rules, momentDaily, "logged") || uses(rules, momentPush, "commits") {
		t.Error("uses should find the fill-ins of the rules on at a moment")
	}
	if !uses([]discordRule{{On: true, When: momentDaily, If: "commits > 0", Message: "x"}}, momentDaily, "commits") {
		t.Error("a bare fill-in name in a condition is used")
	}
}

// A reminder saved as cards of lines reads as rules that post what the cards
// did: the heading, then a line for each ticked check that found something,
// or the all-clear when nothing is pending.
func TestLegacyRulesPostAsTheCardsDid(t *testing.T) {
	const day = "2026-12-04" // a Friday
	lines := reminderMessages{NoSummary: true}
	custom := reminderMessages{
		Heading: "Worklog reminder {date}",
		Summary: "{logged}m logged, {pushed}m pushed, {drafts} drafts ({draftmins}m) pending.",
		Short:   "Today {logged}m have been logged, please log {left}m more.",
		Entries: "{entries} is pending to be logged.",
	}
	for _, tt := range []struct {
		messages reminderMessages
		pending  backend.PendingWork
		want     string
	}{
		{reminderMessages{}, backend.PendingWork{Minutes: 480}, "All caught up for 2026-12-04, well done!\nLogged: 480 min, nothing pending."},
		{reminderMessages{NoAllClear: true}, backend.PendingWork{Minutes: 480}, ""},
		{reminderMessages{AllClear: "Congrats, no pending worklog. {logged}m have been logged."}, backend.PendingWork{Minutes: 510},
			"Congrats, no pending worklog. 510m have been logged."},
		{lines, backend.PendingWork{Minutes: 480, Entries: 3}, joinPost("Worklog reminder for 2026-12-04:", "Saved entries waiting to push: 3")},
		{lines, backend.PendingWork{Minutes: 300, Entries: 1, Commits: 2},
			joinPost("Worklog reminder for 2026-12-04:", "Today is under 480 min.", "Saved entries waiting to push: 1", "Unlogged commits: 2")},
		{reminderMessages{}, backend.PendingWork{Minutes: 300, Drafts: 2, DraftMinutes: 120, Entries: 2},
			joinPost("Worklog reminder for 2026-12-04:\nLogged: 180 min\nTo go: 300 min\nDraft logs pending: 2 (120 min)\nLeft once they are pushed: 180 min",
				"Today is under 480 min.", "Saved entries waiting to push: 2")},
		{custom, backend.PendingWork{Minutes: 300, Drafts: 2, DraftMinutes: 120, Entries: 6},
			joinPost("Worklog reminder 2026-12-04\n180m logged, 180m pushed, 2 drafts (120m) pending.",
				"Today 180m have been logged, please log 300m more.", "6 is pending to be logged.")},
		// A check that is off neither shows its line nor counts as pending.
		{reminderMessages{NoShort: true, NoSummary: true}, backend.PendingWork{Minutes: 300},
			"All caught up for 2026-12-04, well done!\nLogged: 300 min, nothing pending."},
		{reminderMessages{NoSummary: true, NoEntries: true}, backend.PendingWork{Minutes: 300, Entries: 4},
			joinPost("Worklog reminder for 2026-12-04:", "Today is under 480 min.")},
	} {
		rules := legacyRules(discordReminder{Enabled: true, Version: 2, Messages: tt.messages})
		if got := composePost(rules, momentDaily, dayValues(day, tt.pending)); got != tt.want {
			t.Errorf("cards %+v, day %+v\n got %q\nwant %q", tt.messages, tt.pending, got, tt.want)
		}
	}
	// Commits that could not be read: neither the commits line nor the
	// all-clear goes out.
	rules := legacyRules(discordReminder{Enabled: true, Version: 2, Messages: lines})
	v := dayValues(day, backend.PendingWork{Minutes: 480})
	delete(v, "commits")
	if got := composePost(rules, momentDaily, v); got != "" {
		t.Errorf("unread commits posted %q", got)
	}
	// A quiet weekend day is not short.
	if got := composePost(rules, momentDaily, dayValues("2026-12-05", backend.PendingWork{})); !strings.HasPrefix(got, "All caught up") {
		t.Errorf("an empty Saturday = %q, want the all-clear", got)
	}
}

// The week's export reminder is a Weekly rule on the week's last day of work,
// in a post of its own, until the week is exported.
func TestLegacyExportRules(t *testing.T) {
	rules := legacyRules(discordReminder{Weekly: true, Version: 2})
	v := dayValues("2026-12-04", backend.PendingWork{Minutes: 480})
	v["lastworkday"] = "yes"
	if got := composePost(rules, momentWeekly, v); got != "" {
		t.Errorf("last day of work, exported: %q", got)
	}
	v["weekexported"] = "no"
	if got := composePost(rules, momentDaily, v); got != "" {
		t.Errorf("the week's reminder joined the day's post: %q", got)
	}
	if got, want := composePost(rules, momentWeekly, v),
		"This week, 2026-11-30 to 2026-12-06, is not exported yet.\nExport it on Log List and send the email."; got != want {
		t.Errorf("last day of work\n got %q\nwant %q", got, want)
	}
	v["lastworkday"] = "no"
	if got := composePost(rules, momentWeekly, v); got != "" {
		t.Errorf("not the last day of work: %q", got)
	}
	off := legacyRules(discordReminder{Weekly: true, Version: 2, Messages: reminderMessages{NoExport: true}})
	if (discordReminder{Rules: off}).anyOn() {
		t.Error("the export line off should leave every rule off")
	}
}

// Each push posts its one entry; a title that is only the issue's ref is
// left out without leaving a gap, and remarks keep to one line. The push
// that brings today to 480 min, or any after it, opens with congratulations.
func TestLegacyPushRules(t *testing.T) {
	const day = "2026-12-05"
	push := func(m reminderMessages, e pushedEntry, p backend.PendingWork) string {
		v := commonValues(day)
		v.addDay(p)
		v.addEntry(e)
		return composePost(legacyRules(discordReminder{Pushes: true, Version: 2, Messages: m}), momentPush, v)
	}
	left := backend.PendingWork{Minutes: 300, Entries: 2, EntryMinutes: 95}
	m := reminderMessages{}
	const url = "https://github.com/acme/app/issues/129"
	entry := pushedEntryOf(backend.Row{"date": "2026-12-04", "issue": "acme/app#128", "issue_url": url, "minutes": "180"}, "Sign-in page")
	if got, want := push(m, entry, left), "Pushed acme/app#128 Sign-in page\n180 min for 2026-12-04\n"+url; got != want {
		t.Errorf("push\n got %q\nwant %q", got, want)
	}
	bare := pushedEntryOf(backend.Row{"date": "2026-12-05", "issue": "acme/app#7", "minutes": "45"}, "acme/app#7")
	if got, want := push(m, bare, left), "Pushed acme/app#7\n45 min for 2026-12-05"; got != want {
		t.Errorf("push without a title\n got %q\nwant %q", got, want)
	}
	custom := reminderMessages{PushLine: "{issue}: {minutes}m {remarks}"}
	bare.Remarks = "Fixed\nthe   form"
	if got, want := push(custom, bare, left), "acme/app#7: 45m Fixed the form"; got != want {
		t.Errorf("custom push = %q, want %q", got, want)
	}
	both := reminderMessages{WithPushEntries: true, WithPushLeft: true}
	if got, want := push(both, bare, left), joinPost("Pushed acme/app#7\n45 min for 2026-12-05", "Still to push: 2 saved entries (95 min pending)", "Left to log today: 180 min"); got != want {
		t.Errorf("push with what is left\n got %q\nwant %q", got, want)
	}
	done := backend.PendingWork{Minutes: 510, Drafts: 1, DraftMinutes: 30}
	if got, want := push(m, bare, done), joinPost("Congrats! 2026-12-05 is fully logged: 480 min.", "Pushed acme/app#7\n45 min for 2026-12-05"); got != want {
		t.Errorf("push completing the day\n got %q\nwant %q", got, want)
	}
	for name, post := range map[string]string{
		"short of 480 with the drafts left out": push(m, bare, backend.PendingWork{Minutes: 480, DraftMinutes: 30}),
		"an earlier day's entry":                push(m, pushedEntry{Date: "2026-12-04", Issue: "acme/app#7", Minutes: 45}, done),
		"the line ticked off":                   push(reminderMessages{NoPushDone: true}, bare, done),
	} {
		if strings.HasPrefix(post, "Congrats") {
			t.Errorf("%s should not congratulate: %q", name, post)
		}
	}
}

// A reminder saved with the one switch keeps the week's export checks it ran
// with; cards switched off leave their rules off; a new reminder lists every
// rule, all off.
func TestLegacyRulesUpgrade(t *testing.T) {
	on := func(r discordReminder) (daily, weekly, push int) {
		got, err := r.withRules(t.TempDir())
		if err != nil || got.Version != reminderVersion || got.Enabled || got.Weekly || got.Pushes {
			t.Fatalf("withRules(%+v) = %+v, %v", r, got, err)
		}
		last := 0
		for _, rule := range got.Rules {
			if rule.check() != nil {
				t.Errorf("legacy rule does not read: %+v: %v", rule, rule.check())
			}
			// Kept group by group, as the page lists them.
			if g := groupOf(rule.When); g < last {
				t.Errorf("rule out of its group's order: %+v", rule)
			} else {
				last = g
			}
			if !rule.On {
				continue
			}
			switch groupOf(rule.When) {
			case 0:
				daily++
			case 1:
				weekly++
			default:
				push++
			}
		}
		return
	}
	if d, w, p := on(discordReminder{}); d+w+p != 0 {
		t.Errorf("a new reminder should start with every rule off: %d %d %d", d, w, p)
	}
	if d, w, p := on(discordReminder{Enabled: true}); d != 5 || w != 1 || p != 0 {
		t.Errorf("one switch on: %d daily, %d weekly, %d push; want 5, 1, 0", d, w, p)
	}
	if d, w, p := on(discordReminder{Enabled: true, Messages: reminderMessages{NoExport: true, NoExported: true}}); d != 5 || w+p != 0 {
		t.Errorf("one switch on, export lines off: %d %d %d", d, w, p)
	}
	if d, w, p := on(discordReminder{Pushes: true, Version: 2}); d+w != 0 || p != 2 {
		t.Errorf("pushes alone: %d %d %d; want the congratulations and the push line", d, w, p)
	}
	if got := legacyRules(discordReminder{}); len(got) != 10 || got[6].Message != defaultPushDone || got[7].Message != defaultPushLine {
		t.Errorf("the congratulations should open a push's post: %+v", got)
	}
	// Saved before the page had groups, the week's reminder was a daily rule;
	// before Weekly rules had a day, they posted when their conditions held.
	// The week-exported posts are gone.
	dir := t.TempDir()
	if err := writeRules(dir, discordReminder{Rules: []discordRule{
		{On: true, When: momentDaily, If: oldExportIf, Message: "x"},
		{When: "exported", Message: "y"},
		{On: true, When: momentWeekly, If: "{weekday} == Fri", Message: "z"},
	}}); err != nil {
		t.Fatal(err)
	}
	got, err := (discordReminder{Version: reminderVersion}).withRules(dir)
	want := []discordRule{
		{On: true, When: momentWeekly, Day: lastWorkDay, If: exportIf, Message: "x"},
		{On: true, When: momentWeekly, Day: lastWorkDay, If: "{weekday} == Fri", Message: "z"},
	}
	if err != nil || !reflect.DeepEqual(got.Rules, want) {
		t.Errorf("older rules read as\n%+v, %v\nwant %+v", got.Rules, err, want)
	}
}

func TestSavedDefaultPushRuleGetsWorklogURL(t *testing.T) {
	dir := t.TempDir()
	rules := []discordRule{
		{On: true, When: momentPush, Message: "Pushed {issue} {title}\n{minutes} min for {date}"},
		{On: true, When: momentPush, Message: "Logged {minutes}m on {issue}"},
	}
	if err := writeRules(dir, discordReminder{Rules: rules}); err != nil {
		t.Fatal(err)
	}
	got, err := (discordReminder{Version: reminderVersion}).withRules(dir)
	if err != nil {
		t.Fatal(err)
	}
	rules[0].Message += "\n{url}"
	if !reflect.DeepEqual(got.Rules, rules) {
		t.Errorf("read rules %+v, want %+v", got.Rules, rules)
	}
	if sample := sampleValues(momentPush)["url"]; sample == "" {
		t.Error("the push-rule preview has no sample URL")
	}
}

// Rules are kept in the data folder, read back as saved, an empty list too.
func TestRulesFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	rules := []discordRule{{On: true, When: momentPush, If: "{logged} >= 480", Message: "Congrats!\nDay done."},
		{On: true, When: momentWeekly, Day: "Fri", At: "17:00", Message: "Weekend!"}}
	if err := writeRules(dir, discordReminder{Rules: rules, Off: []string{momentWeekly}}); err != nil {
		t.Fatal(err)
	}
	got, err := discordReminder{Version: reminderVersion}.withRules(dir)
	if err != nil || !reflect.DeepEqual(got.Rules, rules) || !reflect.DeepEqual(got.Off, []string{momentWeekly}) {
		t.Fatalf("read back %+v off %v, %v", got.Rules, got.Off, err)
	}
	if live := got.live(); len(live) != 1 || live[0] != rules[0] {
		t.Fatalf("a group switched off should keep its rules from posting: %+v", live)
	}
	if err := writeRules(dir, discordReminder{}); err != nil {
		t.Fatal(err)
	}
	if got, err := (discordReminder{Version: reminderVersion}).withRules(dir); err != nil || got.Rules == nil || len(got.Rules) != 0 {
		t.Fatalf("an empty list read back as %+v, %v", got.Rules, err)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(matches) != 0 {
		t.Errorf("left %v behind", matches)
	}
	if err := os.WriteFile(rulesFile(dir), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (discordReminder{Version: reminderVersion}).withRules(dir); err == nil {
		t.Error("a broken rules file should not read as no rules")
	}
}

// The cards sit in their groups and read back group by group; moving,
// dragging and removing reorders a group and renames its cards for their
// place; a broken rule says what is wrong under its message, and the sample
// fills in made-up figures. Daily and Weekly rules choose their time, Weekly
// rules their day. A group's switch keeps its rules from posting without
// unticking them.
func TestRulesForm(t *testing.T) {
	app := test.NewApp()
	t.Cleanup(app.Quit)
	rules := []discordRule{
		{On: true, When: momentDaily, If: "{logged} < 480", Message: "Only {logged} min"},
		{On: false, When: momentPush, Message: "Pushed {issue}"},
		{On: true, When: momentWeekly, Day: "Fri", At: "17:00", Message: "Weekend"},
		{On: true, When: momentDaily, At: "09:00", Message: "Second"},
	}
	f := newRulesForm(rules, []string{momentPush}, nil, nil)
	var views []fyne.CanvasObject
	for _, g := range f.groups {
		views = append(views, g.View)
	}
	w := test.NewWindow(container.NewVBox(views...))
	t.Cleanup(w.Close)
	w.Resize(fyne.NewSize(1100, 1400))
	daily, weekly, push := f.groups[0], f.groups[1], f.groups[2]
	if got, want := f.read(), []discordRule{rules[0], rules[3], rules[2], rules[1]}; !reflect.DeepEqual(got, want) {
		t.Fatalf("read back %+v", got)
	}
	if got := f.off(); !reflect.DeepEqual(got, []string{momentPush}) || push.on.Checked || !daily.on.Checked {
		t.Fatalf("groups switched off = %v", got)
	}
	if daily.rows[1].name() != "Daily rule 2" || weekly.rows[0].name() != "Weekly rule 1" || push.rows[0].on.Text != "Rule 1" {
		t.Fatal("each card is named for its place in its group")
	}
	if daily.rows[0].day != nil || daily.rows[0].at == nil || weekly.rows[0].day == nil || weekly.rows[0].at == nil ||
		push.rows[0].day != nil || push.rows[0].at != nil {
		t.Fatal("Daily and Weekly rules choose their time, and Weekly rules their day")
	}
	if weekly.rows[0].day.Selected != "Fri" || weekly.rows[0].at.Selected != "17:00 · End of day" || daily.rows[0].at.Selected != "Reminder time" {
		t.Fatalf("choices %q %q %q", weekly.rows[0].day.Selected, weekly.rows[0].at.Selected, daily.rows[0].at.Selected)
	}
	first, second := daily.rows[0], daily.rows[1]
	if first.tools.Objects[2] != first.up.dim || first.tools.Objects[3] != first.down.live ||
		second.tools.Objects[2] != second.up.live || second.tools.Objects[3] != second.down.dim {
		t.Fatal("the first rule cannot move up, the last cannot move down")
	}
	if first.sample.Text != "Only 180 min" || weekly.rows[0].sample.Text != "Weekend" {
		t.Fatalf("samples %q, %q", first.sample.Text, weekly.rows[0].sample.Text)
	}
	var sent []bool
	f.send = func(g *ruleGroup, trigger bool) {
		if g == daily {
			sent = append(sent, trigger)
		}
	}
	test.Tap(daily.test)
	test.Tap(daily.trigger)
	if !reflect.DeepEqual(sent, []bool{false, true}) || daily.test.Text != "Send test" || daily.trigger.Text != "Trigger" {
		t.Fatalf("Send test is the test, Trigger the real post: %v", sent)
	}
	// A group's test outcome stands under its heading until a rule changes.
	daily.tell("Test sent. Rule 1 holds now.", false)
	if daily.outcome.Hidden || daily.outcome.String() != "Test sent. Rule 1 holds now." {
		t.Fatalf("a Send test says how it went under the group's heading: %q", daily.outcome.String())
	}
	first.message.SetText(rules[0].Message + "!")
	first.message.SetText(rules[0].Message)
	if !daily.outcome.Hidden {
		t.Fatal("an edit clears the last test's outcome")
	}
	test.Tap(second.up.live)
	if got := f.read(); got[0] != rules[3] || got[1] != rules[0] || daily.rows[1].on.Text != "Rule 2" {
		t.Fatalf("after moving up: %+v", got)
	}
	// Dragged by its grip below the card after it, a card lands after it.
	grip := daily.rows[0].tools.Objects[1].(*shell.DragHandle)
	if _, hovers := any(grip).(desktop.Hoverable); hovers || grip.Cursor() != (widgets.GrabCursor{}) {
		t.Fatal("the grip shows the grab hand and has no hover")
	}
	below := fyne.CurrentApp().Driver().AbsolutePositionForObject(daily.rows[1].view).Y + daily.rows[1].view.Size().Height - 2
	grip.Dragged(&fyne.DragEvent{PointEvent: fyne.PointEvent{AbsolutePosition: fyne.NewPos(10, below)}})
	grip.DragEnd()
	if got := f.read(); got[0] != rules[0] || got[1] != rules[3] {
		t.Fatalf("after dragging down: %+v", got)
	}
	daily.remove(daily.rows[0])
	if got := f.read(); len(got) != 3 || got[0] != rules[3] || daily.rows[0].on.Text != "Rule 1" {
		t.Fatalf("after removing: %+v", got)
	}
	test.Tap(weekly.addButton)
	row := weekly.rows[1]
	if got := row.read(); got.When != momentWeekly || got.Day != lastWorkDay || got.At != "" || got.If != "" || !got.On {
		t.Fatalf("a new Weekly rule = %+v", got)
	}
	row.message.SetText("Pushed {issue}")
	if row.note.Hidden || !strings.Contains(row.note.String(), "{issue} is only known after a push") {
		t.Fatalf("note = %q", row.note.String())
	}
	row.day.SetSelected("Last working day")
	row.at.SetSelected("8:00 · Start of work")
	row.message.SetText("Week done: {logged} min")
	if !row.note.Hidden || row.read().At != "08:00" || row.read().Day != lastWorkDay {
		t.Fatalf("a Weekly rule at 8:00: note %q, %+v", row.note.String(), row.read())
	}
	row.on.SetChecked(false)
	if f.read()[2].On {
		t.Fatal("unticking should turn the rule off")
	}
	// Switching a group off keeps its rules' ticks; switching it on brings
	// back only the rules that were ticked.
	if !push.rows[0].on.Disabled() {
		t.Fatal("a group switched off should hold its rules' ticks")
	}
	weekly.on.SetChecked(false)
	if !weekly.rows[0].on.Checked || !weekly.rows[0].on.Disabled() || f.read()[1] != rules[2] {
		t.Fatal("switching a group off should leave its rules ticked as they were")
	}
	weekly.on.SetChecked(true)
	if !weekly.rows[0].on.Checked || weekly.rows[1].on.Checked || weekly.rows[1].on.Disabled() {
		t.Fatal("switching a group on should not tick the rules that were off")
	}
	test.Tap(push.addButton)
	if got := push.rows[1].read(); got.When != momentPush || got.If != "" || got.Day != "" || got.At != "" {
		t.Fatalf("a new push rule = %+v", got)
	}
	f.disableAdding()
	if !daily.addButton.Disabled() || !push.addButton.Disabled() {
		t.Fatal("rules cannot be added when the page cannot save them")
	}
}

// A card dropped at a height lands before the first card whose middle is
// below it.
func TestReorder(t *testing.T) {
	tops, bottoms := []float32{0, 110, 220}, []float32{100, 210, 320}
	for _, tt := range []struct {
		y    float32
		from int
		want []string
	}{
		{20, 2, []string{"c", "a", "b"}},
		{180, 0, []string{"b", "a", "c"}},
		{300, 0, []string{"b", "c", "a"}},
		{500, 1, []string{"a", "c", "b"}},
		{120, 1, []string{"a", "b", "c"}},
	} {
		at := dropSlot(tops, bottoms, tt.y)
		if got := reorder([]string{"a", "b", "c"}, tt.from, at); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("drop %d at %v = %v, want %v", tt.from, tt.y, got, tt.want)
		}
	}
}

// The task runs at each time a live Daily or Weekly rule posts at, and a run
// posts the rules due at the latest of them not after it.
func TestRuleTimes(t *testing.T) {
	r := discordReminder{Time: "22:00", Rules: []discordRule{
		{On: true, When: momentDaily, Message: "a"},
		{On: true, When: momentDaily, At: "09:00", Message: "b"},
		{On: true, When: momentWeekly, Day: "Fri", At: "17:00", Message: "c"},
		{On: false, When: momentDaily, At: "13:00", Message: "off"},
		{On: true, When: momentPush, Message: "push"},
		{On: true, When: momentWeekly, Day: "Mon", At: "09:00", Message: "d"},
	}}
	if got := r.times(); !reflect.DeepEqual(got, []string{"09:00", "17:00", "22:00"}) {
		t.Fatalf("times = %v", got)
	}
	at := func(clock string) time.Time {
		t, _ := time.ParseInLocation("2006-01-02 15:04:05", "2026-12-04 "+clock, time.Local)
		return t
	}
	for clock, want := range map[string]string{"08:59:45": "09:00", "09:00:03": "09:00", "16:00:00": "09:00", "23:10:00": "22:00", "08:00:00": ""} {
		if got, _ := r.slotAt(at(clock)); got != want {
			t.Errorf("slotAt(%s) = %q, want %q", clock, got, want)
		}
	}
	var got []string
	for _, rule := range r.dueAt("09:00") {
		got = append(got, rule.Message)
	}
	if !reflect.DeepEqual(got, []string{"b", "d"}) {
		t.Errorf("due at 09:00 = %v", got)
	}
	r.Off = []string{momentDaily}
	if got := r.times(); !reflect.DeepEqual(got, []string{"09:00", "17:00"}) {
		t.Errorf("with Daily off, times = %v", got)
	}
	r.Off = []string{momentDaily, momentWeekly}
	if r.dailyTask() || !r.anyOn() {
		t.Error("with Daily and Weekly off only the push rules are live")
	}
}

// A group's Trigger posts the ticked rules that hold now, its Send test every
// ticked rule, and both say which hold.
func TestGroupPost(t *testing.T) {
	rules := []discordRule{
		{On: true, When: momentWeekly, Day: "Fri", Message: "Friday {weekday}"},
		{On: true, When: momentWeekly, Day: "Mon", Message: "Monday"},
		{On: true, When: momentWeekly, Day: "Fri", If: "{logged} >= 480", Message: "Done"},
	}
	values := ruleValues{"weekday": "Fri", "logged": "300"}
	if post, holds := groupPost(rules, values, false); post != "Friday Fri" || !reflect.DeepEqual(holds, []bool{true, false, false}) {
		t.Fatalf("Trigger posts = %q, %v", post, holds)
	}
	if post, _ := groupPost(rules[1:], values, false); post != "" {
		t.Fatalf("Trigger with no rule holding = %q, want nothing", post)
	}
	post, holds := groupPost(rules, values, true)
	if post != joinPost("Friday Fri", "Monday", "Done") || !reflect.DeepEqual(holds, []bool{true, false, false}) {
		t.Fatalf("Send test = %q, %v", post, holds)
	}
	for _, tt := range []struct {
		holds []bool
		want  string
	}{
		{[]bool{true, false, false}, "Rule 1 holds now; rules 2 and 4 do not."},
		{[]bool{true, true, true}, "Rules 1, 2 and 4 hold now."},
		{[]bool{false, true, false}, "Rule 2 holds now; rules 1 and 4 do not."},
		{[]bool{false, false, false}, "Rules 1, 2 and 4 do not hold now, so none would post."},
	} {
		if got := holdsSummary([]int{1, 2, 4}, tt.holds); got != tt.want {
			t.Errorf("holdsSummary(%v) = %q, want %q", tt.holds, got, tt.want)
		}
	}
	if got := holdsSummary([]int{3}, []bool{false}); got != "Rule 3 does not hold now, so it would not post." {
		t.Errorf("one rule not holding = %q", got)
	}
}

// The legend lists every fill-in once.
func TestFillInLegend(t *testing.T) {
	app := test.NewApp()
	t.Cleanup(app.Quit)
	seen := map[string]int{}
	var walk func(fyne.CanvasObject)
	walk = func(o fyne.CanvasObject) {
		switch v := o.(type) {
		case *widget.RichText:
			if s := v.String(); strings.HasPrefix(s, "{") {
				seen[s[1:strings.Index(s, "}")]]++
			}
		case *fyne.Container:
			for _, c := range v.Objects {
				walk(c)
			}
		}
	}
	walk(fillInLegend())
	for _, f := range fillIns {
		if seen[f.name] != 1 {
			t.Errorf("{%s} listed %d times", f.name, seen[f.name])
		}
	}
}

// The day summary's test counts commits from the list Log Work fetched, not
// GitHub: an ignored bubble, a commit logged since, and one outside the
// lookback are not counted.
func TestUnloggedOfFetchedList(t *testing.T) {
	store := backend.NewStore(t.TempDir())
	if _, err := store.AppendRows([]backend.Row{{"date": "2026-12-05", "issue": "acme/app#1", "minutes": "30", "refs": "acme/app@aaa"}}); err != nil {
		t.Fatal(err)
	}
	fetched := backend.PendingResult{Groups: []backend.Group{
		{Date: "2026-12-05", Commits: []backend.Commit{{Sha: "aaa", Date: "2026-12-05", Message: "Logged since"}}},
		{Date: "2026-12-05", Commits: []backend.Commit{{Sha: "bbb", Date: "2026-12-05", Message: "Still pending"}}},
		{Date: "2026-12-04", Commits: []backend.Commit{{Sha: "ccc", Date: "2026-12-04", Message: "Ignored"}}, Ignored: true},
		{Date: "2026-11-01", Commits: []backend.Commit{{Sha: "ddd", Date: "2026-11-01", Message: "Too old"}}},
	}}
	from := lookbackFrom(backend.Config{}, "2026-12-05")
	if from != "2026-11-29" {
		t.Fatalf("lookbackFrom = %q, want 2026-11-29", from)
	}
	got, err := unloggedOf(store, fetchedCommits(fetched), from, "2026-12-05")
	if err != nil || got != 1 {
		t.Fatalf("unloggedOf = %d, %v; want 1", got, err)
	}
}

// Logged is what the project's worklogs hold for the day, as Log Work shows
// it; the drafts saved here still count on top of it.
func TestWithLoggedUsesTheBoard(t *testing.T) {
	items := []backend.WorklogItem{{Date: "2026-12-04", Minutes: 120}, {Date: "2026-12-04", Minutes: 60}, {Date: "2026-12-03", Minutes: 300}}
	p := withLogged(backend.PendingWork{Minutes: 90, Drafts: 1, DraftMinutes: 90}, items, "2026-12-04")
	if p.Minutes != 270 || !p.Short {
		t.Fatalf("withLogged = %+v; want 270 min in all, short of 480", p)
	}
	v := commonValues("2026-12-04")
	v.addDay(p)
	if got := render("{logged}/{left}/{leftafter}", v); got != "180/300/210" {
		t.Fatalf("fill-ins = %q, want 180/300/210", got)
	}
}

// The fill-ins fold away under their heading: shut at first, open at a tap.
func TestFillInFold(t *testing.T) {
	app := test.NewApp()
	t.Cleanup(app.Quit)
	slid := false
	head, area := fillInFold(func(bool) { slid = true })
	fold, ok := area.(*shell.Fold)
	if !ok || fold.Open() {
		t.Fatalf("the fill-ins should start folded: %T", area)
	}
	row := head.(*fyne.Container).Objects[0].(*fyne.Container)
	line, ok := row.Objects[0].(*shell.Tappable)
	if !ok {
		t.Fatal("the heading should be tappable")
	}
	// The arrow sits right after the name, not at the far end of the line.
	name := line.Content.(*fyne.Container)
	if len(name.Objects) != 2 {
		t.Fatalf("the heading should be the name and its arrow: %d objects", len(name.Objects))
	}
	test.NewWindow(head).Resize(fyne.NewSize(800, 100))
	if gap := name.Objects[1].Position().X - (name.Objects[0].Position().X + name.Objects[0].Size().Width); gap > 3*theme.Padding() {
		t.Fatalf("the arrow should sit beside the name, %v away", gap)
	}
	test.Tap(line)
	if !fold.Open() || !slid {
		t.Fatal("tapping the heading should slide the fill-ins open")
	}
}
