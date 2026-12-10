package notifications

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"worklog/internal/shared/backend"
)

// The Discord posts are rules. Each says when it is looked at (its moment, and
// for a Daily or Weekly rule its time, and a Weekly rule's day), a condition,
// and a message. When a moment comes, every rule switched on for it whose
// condition holds adds its message, and they go out as one post in the list's
// order. The fill-ins, {logged} and the rest, are what the moment knows, both
// in a condition and in a message. The page groups the rules: Daily, Weekly
// and After a push, each group switched on and off as a whole.

// The moments a rule can be looked at.
const (
	momentDaily = "daily" // every day at the rule's time
	// momentWeekly is a day of the week at the rule's time: the week's
	// checks, posted apart from the day's.
	momentWeekly = "weekly"
	momentPush   = "push" // each time an entry is pushed to GitHub
)

// timed says moment comes at a time of day: a Daily or Weekly rule's.
func timed(moment string) bool { return moment == momentDaily || moment == momentWeekly }

// groupDef is a group of rules on the page: its heading, what a rule in it is
// called, when its rules are looked at, and their moment.
type groupDef struct {
	title, rule, about string
	moment             string
}

// ruleGroups are the page's groups, in its order, which is the order rules
// are kept in.
var ruleGroups = []groupDef{
	{"Daily", "Daily rule", "Every day at its time. The daily rules due at the same time go out together as one post.",
		momentDaily},
	{"Weekly", "Weekly rule", "On its day at its time: a day of the week, or the week's last day of work. " +
		"The weekly rules due together go out as one post of their own.", momentWeekly},
	{"After a push", "Push rule", "Each time an entry is pushed to GitHub. The push rules that hold go out together as one post.",
		momentPush},
}

// groupOf is the place in ruleGroups of the group moment belongs to, or -1.
func groupOf(moment string) int {
	for i, g := range ruleGroups {
		if g.moment == moment {
			return i
		}
	}
	return -1
}

// lastWorkDay is the Weekly day that is the week's last day of work: Friday,
// or the weekend day worked last.
const lastWorkDay = "lastworkday"

// ruleDays are the days a Weekly rule can post on, as {weekday} words them,
// and the week's last day of work.
var ruleDays = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun", lastWorkDay}

// dayName is a Weekly rule's day as its choice words it.
func dayName(day string) string {
	if day == lastWorkDay {
		return "Last working day"
	}
	return day
}

// dayOf is the day a name from dayName stands for.
func dayOf(name string) string {
	for _, d := range ruleDays {
		if dayName(d) == name {
			return d
		}
	}
	return ""
}

// ruleTimes are the times a Daily or Weekly rule can post at: the reminder
// time the page sets, or an hour of the working day. at is "" for the
// reminder time.
var ruleTimes = []struct{ at, name string }{
	{"", "Reminder time"},
	{"08:00", "8:00 · Start of work"},
	{"09:00", "9:00 · Start of work"},
	{"13:00", "13:00 · Lunch"},
	{"16:00", "16:00 · End of day"},
	{"17:00", "17:00 · End of day"},
	{"23:00", "23:00 · Night"},
}

// timeName is a rule's time as its choice words it, or "" for one not offered.
func timeName(at string) string {
	for _, t := range ruleTimes {
		if t.at == at {
			return t.name
		}
	}
	return ""
}

// timeOf is the time a name from timeName stands for.
func timeOf(name string) string {
	for _, t := range ruleTimes {
		if t.name == name {
			return t.at
		}
	}
	return ""
}

// discordRule is one rule: switched on or off, its moment, a Daily or Weekly
// rule's time (blank: the reminder time), a Weekly rule's day, its condition
// (blank: always) and its message.
type discordRule struct {
	On      bool   `json:"on"`
	When    string `json:"when"`
	Day     string `json:"day,omitempty"`
	At      string `json:"at,omitempty"`
	If      string `json:"if,omitempty"`
	Message string `json:"message"`
}

// time is when the rule posts, reminder being the reminder time.
func (r discordRule) time(reminder string) string {
	if r.At != "" {
		return r.At
	}
	return reminder
}

// dueOn says the rule's day is the one values are for: any day but a Weekly
// rule's.
func (r discordRule) dueOn(values ruleValues) bool {
	switch {
	case r.When != momentWeekly:
		return true
	case r.Day == lastWorkDay:
		return values["lastworkday"] == "yes"
	}
	return strings.EqualFold(values["weekday"], r.Day)
}

// fillInDef is a fill-in: its name, what it holds, and the moments that know
// it.
type fillInDef struct {
	name, about string
	at          []string
}

var everyMoment = []string{momentDaily, momentPush}

// fillIns are every fill-in, in the order the legend lists them.
var fillIns = []fillInDef{
	{"date", "today; after a push, the entry's day", everyMoment},
	{"today", "today's date", everyMoment},
	{"weekday", "today: Mon to Sun", everyMoment},
	{"weekend", "yes on Saturday and Sunday", everyMoment},
	{"target", "480, a full day", everyMoment},
	{"weekfrom", "the week's Monday", everyMoment},
	{"weekto", "the week's Sunday", everyMoment},
	{"logged", "min logged (pushed to GitHub) today", everyMoment},
	{"left", "min still to log today", everyMoment},
	{"saved", "min today in all, drafts included", everyMoment},
	{"leftafter", "min left once the drafts are pushed", everyMoment},
	{"drafts", "today's draft logs saved here", everyMoment},
	{"draftmins", "their minutes", everyMoment},
	{"entries", "saved entries waiting to push", everyMoment},
	{"entrymins", "their minutes", everyMoment},
	{"commits", "unlogged commits (Repos in Settings)", []string{momentDaily}},
	{"weekexported", "yes once this week is exported", []string{momentDaily}},
	{"lastworkday", "yes on the week's last day of work", []string{momentDaily}},
	{"issue", "the pushed entry's issue", []string{momentPush}},
	{"title", "that issue's title", []string{momentPush}},
	{"minutes", "the entry's minutes", []string{momentPush}},
	{"remarks", "its remarks, on one line", []string{momentPush}},
	{"url", "link to the pushed Worklog on GitHub", []string{momentPush}},
}

// fillInAliases are older names still read: {pushed} was {logged}.
var fillInAliases = map[string]string{"pushed": "logged"}

// lookupFillIn is the fill-in named name, any case, an alias read as what it
// stands for.
func lookupFillIn(name string) (fillInDef, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if real, ok := fillInAliases[name]; ok {
		name = real
	}
	for _, f := range fillIns {
		if f.name == name {
			return f, true
		}
	}
	return fillInDef{}, false
}

// knownAt says the fill-in is known at moment. Weekly rules know what the
// daily ones do.
func (f fillInDef) knownAt(moment string) bool {
	if moment == momentWeekly {
		moment = momentDaily
	}
	for _, m := range f.at {
		if m == moment {
			return true
		}
	}
	return false
}

// notKnownAt words why a fill-in cannot be used at moment.
func (f fillInDef) notKnownAt(string) error {
	var where []string
	for _, m := range f.at {
		if m == momentPush {
			where = append(where, "after a push")
		} else {
			where = append(where, "in Daily and Weekly rules")
		}
	}
	return fmt.Errorf("{%s} is only known %s", f.name, joinParts(where))
}

// ruleValues are what a moment knows, by fill-in. One left out is not known
// this time (the commits, when they could not be read): a comparison with it
// does not hold, and a message shows it as "?".
type ruleValues map[string]string

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// commonValues are what every moment knows on day.
func commonValues(day string) ruleValues {
	monday := backend.WeekStartOf(day)
	weekday := day
	if t, err := time.Parse(time.DateOnly, day); err == nil {
		weekday = t.Weekday().String()[:3]
	}
	return ruleValues{
		"date": day, "today": day, "weekday": weekday, "weekend": yesNo(backend.IsWeekend(day)),
		"target": strconv.Itoa(backend.Target), "weekfrom": monday, "weekto": backend.AddDays(monday, 6),
	}
}

// addDay adds day's figures from p. Logged is what is on GitHub: the day's
// minutes less the drafts saved here and not pushed yet.
func (v ruleValues) addDay(p backend.PendingWork) {
	logged := p.Minutes - p.DraftMinutes
	for name, n := range map[string]int{
		"logged": logged, "left": max(0, backend.Target-logged), "saved": p.Minutes,
		"leftafter": max(0, backend.Target-p.Minutes), "drafts": p.Drafts, "draftmins": p.DraftMinutes,
		"entries": p.Entries, "entrymins": p.EntryMinutes,
	} {
		v[name] = strconv.Itoa(n)
	}
}

// addEntry adds the pushed entry e. Its {date} is its own day.
func (v ruleValues) addEntry(e pushedEntry) {
	oneLine := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	v["date"], v["issue"], v["url"] = e.Date, e.Issue, e.URL
	v["title"], v["remarks"] = oneLine(clip(e.Title, 120)), oneLine(clip(e.Remarks, 300))
	v["minutes"] = strconv.Itoa(e.Minutes)
}

// fillInPattern finds a fill-in in text: {name}, or {{name}}.
var fillInPattern = regexp.MustCompile(`\{\{?\s*([A-Za-z_]+)\s*\}?\}`)

// render is message with values filled in, each line's spaces single, so a
// fill-in left blank leaves no gap, and the lines it empties dropped.
func render(message string, values ruleValues) string {
	text := fillInPattern.ReplaceAllStringFunc(message, func(m string) string {
		f, ok := lookupFillIn(fillInPattern.FindStringSubmatch(m)[1])
		if !ok {
			return m
		}
		if v, known := values[f.name]; known {
			return v
		}
		return "?"
	})
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// maxPost is the most Discord takes in one post.
const maxPost = 2000

// composePost is the post rules make at moment from values: the message of
// each rule that is on for it, due on values' day and whose condition holds,
// in order, a divider between them. A rule whose condition does not read is
// left out; Save does not let one through.
func composePost(rules []discordRule, moment string, values ruleValues) string {
	var parts []string
	for _, r := range rules {
		if !r.On || r.When != moment || !r.dueOn(values) {
			continue
		}
		if cond, err := parseCondition(r.If); err != nil || !cond.holds(values) {
			continue
		}
		if text := render(r.Message, values); text != "" {
			parts = append(parts, text)
		}
	}
	return joinPost(parts...)
}

// postDivider is the line under each message of a post. Discord draws no
// rule of its own, and shows posts that follow each other as one block, so
// without it one message runs into the next. It is short enough not to wrap
// on a phone.
var postDivider = strings.Repeat("─", 20)

// joinPost is one post of parts, a divider between them.
func joinPost(parts ...string) string { return strings.Join(parts, "\n"+postDivider+"\n") }

// closePost is post as it is sent: cut to what Discord takes, with the
// divider that sets it apart from the next post at its foot.
func closePost(post string) string {
	foot := "\n" + postDivider
	if room := maxPost - utf8.RuneCountInString(foot); utf8.RuneCountInString(post) > room {
		post = string([]rune(post)[:room-1]) + "…"
	}
	return post + foot
}

// groupPost is what a group's buttons post of rules, ticked on, as values
// fill them in: for Trigger the messages of those that hold, due today with
// their conditions met, as the real post has them; for Send test (all) every
// message. It also says which hold.
func groupPost(rules []discordRule, values ruleValues, all bool) (string, []bool) {
	var parts []string
	holds := make([]bool, len(rules))
	for i, r := range rules {
		cond, err := parseCondition(r.If)
		holds[i] = err == nil && cond.holds(values) && r.dueOn(values)
		if !holds[i] && !all {
			continue
		}
		if text := render(r.Message, values); text != "" {
			parts = append(parts, text)
		}
	}
	return joinPost(parts...), holds
}

// uses says a rule on at moment uses one of names, in its condition or its
// message: what the moment has to read first.
func uses(rules []discordRule, moment string, names ...string) bool {
	for _, r := range rules {
		if !r.On || r.When != moment {
			continue
		}
		for _, m := range fillInPattern.FindAllStringSubmatch(r.Message, -1) {
			if f, ok := lookupFillIn(m[1]); ok && contains(names, f.name) {
				return true
			}
		}
		if cond, err := parseCondition(r.If); err == nil {
			for _, name := range cond.names() {
				if contains(names, name) {
					return true
				}
			}
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// dayFigures are the fill-ins a push has to count the day for.
var dayFigures = []string{"logged", "left", "saved", "leftafter", "drafts", "draftmins", "entries", "entrymins"}

// check says what stops r from being saved, if anything: a day or time not
// offered, a condition that does not read, a fill-in its moment does not
// know, or no message.
func (r discordRule) check() error {
	if r.When == momentWeekly && !contains(ruleDays, r.Day) {
		return errors.New("pick the day it posts")
	}
	if timed(r.When) && timeName(r.At) == "" {
		return errors.New("pick the time it posts")
	}
	cond, err := parseCondition(r.If)
	if err != nil {
		return err
	}
	for _, name := range cond.names() {
		if f, _ := lookupFillIn(name); !f.knownAt(r.When) {
			return f.notKnownAt(r.When)
		}
	}
	for _, m := range fillInPattern.FindAllStringSubmatch(r.Message, -1) {
		f, ok := lookupFillIn(m[1])
		if !ok {
			return fmt.Errorf("there is no fill-in {%s}", strings.TrimSpace(m[1]))
		}
		if !f.knownAt(r.When) {
			return f.notKnownAt(r.When)
		}
	}
	if strings.TrimSpace(r.Message) == "" {
		return errors.New("write the message it posts")
	}
	return nil
}

// The rules' defaults, as a new reminder starts and an older one is read.
// oldExportIf was the export reminder's condition before Weekly rules had a
// day: the week's last day of work is its day now.
const (
	pendingIf   = "{saved} < {target} and {weekend} == no or {entries} > 0 or {commits} > 0"
	shortIf     = "{saved} < {target} and {weekend} == no"
	exportIf    = "{weekexported} == no"
	oldExportIf = "{weekexported} == no and ({lastworkday} == yes or {weekday} == Sun)"
	congratsIf  = "{date} == {today} and {logged} >= {target}"
)

// legacyRules are the rules a reminder saved before rules existed says, its
// cards' switches and ticks setting which are on; a new reminder starts with
// them all off. Every rule of the old cards is listed, so turning one on
// later is a tick.
func legacyRules(r discordReminder) []discordRule {
	m := r.Messages
	// What counted as pending, and its opposite, from the checks ticked.
	var pending, clear []string
	if !m.NoShort {
		pending, clear = append(pending, shortIf), append(clear, "({saved} >= {target} or {weekend} == yes)")
	}
	if !m.NoEntries {
		pending, clear = append(pending, "{entries} > 0"), append(clear, "{entries} == 0")
	}
	if !m.NoCommits {
		pending, clear = append(pending, "{commits} > 0"), append(clear, "{commits} == 0")
	}
	heading := orDefault(m.Heading, defaultReminderHeading)
	if !m.NoSummary {
		heading += "\n" + orDefault(m.Summary, defaultSummaryLine)
	}
	headingIf := strings.Join(pending, " or ")
	if headingIf == "" {
		headingIf = pendingIf
	}
	// With every check unticked nothing was pending: the all-clear always went.
	allClear := strings.Join(clear, " and ")
	day, week, push := r.Enabled, r.Weekly, r.Pushes
	return []discordRule{
		{On: day && len(pending) > 0, When: momentDaily, If: headingIf, Message: heading},
		{On: day && !m.NoShort, When: momentDaily, If: shortIf, Message: orDefault(m.Short, defaultShortLine)},
		{On: day && !m.NoEntries, When: momentDaily, If: "{entries} > 0", Message: orDefault(m.Entries, defaultEntriesLine)},
		{On: day && !m.NoCommits, When: momentDaily, If: "{commits} > 0", Message: orDefault(m.Commits, defaultCommitsLine)},
		{On: day && !m.NoAllClear, When: momentDaily, If: allClear, Message: orDefault(m.AllClear, defaultAllClearLine)},
		{On: week && !m.NoExport, When: momentWeekly, Day: lastWorkDay, If: exportIf, Message: orDefault(m.Export, defaultExportLine)},
		{On: push && !m.NoPushDone, When: momentPush, If: congratsIf, Message: orDefault(m.PushDone, defaultPushDone)},
		{On: push, When: momentPush, Message: orDefault(m.PushLine, defaultPushLine)},
		{On: push && m.WithPushEntries, When: momentPush, If: "{entries} > 0", Message: orDefault(m.PushEntries, defaultPushEntries)},
		{On: push && m.WithPushLeft, When: momentPush, If: "{left} > 0", Message: orDefault(m.PushLeft, defaultPushLeft)},
	}
}

// rulesFile is where the rules are kept, in the data folder; the webhook,
// which is secret, stays in Credential Manager.
func rulesFile(dataDir string) string { return filepath.Join(dataDir, "discord-rules.json") }

// savedRules is the rules file: the groups switched off, by moment, and the
// rules.
type savedRules struct {
	Off   []string      `json:"off,omitempty"`
	Rules []discordRule `json:"rules"`
}

// withRules is r with its rules: an older reminder's read from its cards, a
// new one's from the rules file, or the defaults, all off, when there is none.
// Rules from before Weekly rules had a day post on the week's last day of
// work, and the week-exported posts, which are gone, are left out.
func (r discordReminder) withRules(dataDir string) (discordReminder, error) {
	if r.Version < reminderVersion {
		r.upgrade()
		r.Rules = legacyRules(r)
		r.Version = reminderVersion
		r.Enabled, r.Weekly, r.Pushes, r.Messages = false, false, false, reminderMessages{}
		return r, nil
	}
	data, err := os.ReadFile(rulesFile(dataDir))
	if errors.Is(err, fs.ErrNotExist) {
		r.Rules = legacyRules(discordReminder{})
		return r, nil
	}
	if err != nil {
		return r, fmt.Errorf("read the Discord rules: %w", err)
	}
	var saved savedRules
	if err := json.Unmarshal(data, &saved); err != nil {
		return r, errors.New("the saved Discord rules could not be read")
	}
	r.Off = saved.Off
	r.Rules = []discordRule{}
	for _, rule := range saved.Rules {
		// The week's export reminder was a daily rule before the page had
		// groups.
		if rule.When == momentDaily && rule.If == oldExportIf {
			rule.When = momentWeekly
		}
		if rule.When == momentWeekly && rule.Day == "" {
			rule.Day = lastWorkDay
			if rule.If == oldExportIf {
				rule.If = exportIf
			}
		}
		if rule.When == momentPush && rule.Message == oldDefaultPushLine {
			rule.Message = defaultPushLine
		}
		if groupOf(rule.When) >= 0 {
			r.Rules = append(r.Rules, rule)
		}
	}
	return r, nil
}

// writeRules keeps r's rules and the groups switched off in dataDir,
// replacing the file whole.
func writeRules(dataDir string, r discordReminder) error {
	rules := r.Rules
	if rules == nil {
		rules = []discordRule{}
	}
	data, err := json.MarshalIndent(savedRules{Off: r.Off, Rules: rules}, "", "  ")
	if err != nil {
		return err
	}
	return writeFileWhole(rulesFile(dataDir), append(data, '\n'))
}

// writeFileWhole writes data to path through a file beside it, so a reader
// never meets half of it.
func writeFileWhole(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".discord-rules-*.tmp")
	if err != nil {
		return err
	}
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// A condition: fill-ins and values compared with == != < <= > >=, joined with
// and, or, not and brackets. A blank one always holds. A fill-in is written
// {name}, {{name}} or name. Two sides that are both numbers compare as
// numbers, anything else as text, any case ("yes", "Sun", a date).

type condition interface {
	holds(ruleValues) bool
	names() []string
}

type always struct{}

func (always) holds(ruleValues) bool { return true }
func (always) names() []string       { return nil }

type logic struct {
	and  bool
	l, r condition
}

func (c logic) holds(v ruleValues) bool {
	if c.and {
		return c.l.holds(v) && c.r.holds(v)
	}
	return c.l.holds(v) || c.r.holds(v)
}
func (c logic) names() []string { return append(c.l.names(), c.r.names()...) }

type negation struct{ x condition }

func (c negation) holds(v ruleValues) bool { return !c.x.holds(v) }
func (c negation) names() []string         { return c.x.names() }

// operand is a fill-in (fill) or a value written out (text).
type operand struct{ fill, text string }

func (o operand) value(v ruleValues) (string, bool) {
	if o.fill == "" {
		return o.text, true
	}
	s, ok := v[o.fill]
	return s, ok
}

func (o operand) names() []string {
	if o.fill == "" {
		return nil
	}
	return []string{o.fill}
}

func (o operand) String() string {
	if o.fill != "" {
		return "{" + o.fill + "}"
	}
	return o.text
}

// truth is an operand alone: it holds unless blank, 0, no or false.
type truth struct{ a operand }

func (c truth) holds(v ruleValues) bool {
	s, ok := c.a.value(v)
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "0", "no", "false":
		return false
	}
	return true
}
func (c truth) names() []string { return c.a.names() }

type comparison struct {
	op   string
	a, b operand
}

func (c comparison) names() []string { return append(c.a.names(), c.b.names()...) }

func (c comparison) holds(v ruleValues) bool {
	a, okA := c.a.value(v)
	b, okB := c.b.value(v)
	if !okA || !okB {
		return false
	}
	order := 0
	x, errX := strconv.ParseFloat(strings.TrimSpace(a), 64)
	y, errY := strconv.ParseFloat(strings.TrimSpace(b), 64)
	if errX == nil && errY == nil {
		switch {
		case x < y:
			order = -1
		case x > y:
			order = 1
		}
	} else {
		order = strings.Compare(strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b)))
	}
	switch c.op {
	case "==":
		return order == 0
	case "!=":
		return order != 0
	case "<":
		return order < 0
	case "<=":
		return order <= 0
	case ">":
		return order > 0
	}
	return order >= 0
}

type token struct {
	kind string // "fill", "value", "op", "and", "or", "not", "(", ")"
	text string
}

// comparisons are the comparison operators, = and <> read as == and !=.
var comparisons = map[string]string{"==": "==", "=": "==", "!=": "!=", "<>": "!=", "<": "<", "<=": "<=", ">": ">", ">=": ">="}

func tokenize(s string) ([]token, error) {
	var out []token
	rs := []rune(s)
	for i := 0; i < len(rs); {
		c := rs[i]
		switch {
		case unicode.IsSpace(c):
			i++
		case c == '(' || c == ')':
			out = append(out, token{kind: string(c)})
			i++
		case c == '{':
			j := i
			for j < len(rs) && rs[j] != '}' {
				j++
			}
			if j == len(rs) {
				return nil, fmt.Errorf("close %s with }", string(rs[i:]))
			}
			name := strings.Trim(string(rs[i:j]), "{ \t")
			for j < len(rs) && rs[j] == '}' {
				j++
			}
			f, ok := lookupFillIn(name)
			if !ok {
				return nil, fmt.Errorf("there is no fill-in {%s}", name)
			}
			out = append(out, token{kind: "fill", text: f.name})
			i = j
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(rs) && rs[j] != c {
				j++
			}
			if j == len(rs) {
				return nil, fmt.Errorf("close the text %s with %c", string(rs[i:]), c)
			}
			out = append(out, token{kind: "value", text: string(rs[i+1 : j])})
			i = j + 1
		case strings.ContainsRune("=!<>&|", c):
			two := ""
			if i+1 < len(rs) {
				two = string(rs[i : i+2])
			}
			switch {
			case two == "&&":
				out, i = append(out, token{kind: "and"}), i+2
			case two == "||":
				out, i = append(out, token{kind: "or"}), i+2
			case comparisons[two] != "":
				out, i = append(out, token{kind: "op", text: comparisons[two]}), i+2
			case comparisons[string(c)] != "":
				out, i = append(out, token{kind: "op", text: comparisons[string(c)]}), i+1
			case c == '!':
				out, i = append(out, token{kind: "not"}), i+1
			default:
				return nil, fmt.Errorf("write and or or, not %c alone", c)
			}
		default:
			j := i
			for j < len(rs) && (unicode.IsLetter(rs[j]) || unicode.IsDigit(rs[j]) || strings.ContainsRune("_-.:", rs[j])) {
				j++
			}
			if j == i {
				return nil, fmt.Errorf("%q is not part of a condition", string(c))
			}
			word := string(rs[i:j])
			switch lower := strings.ToLower(word); {
			case lower == "and" || lower == "or" || lower == "not":
				out = append(out, token{kind: lower})
			default:
				if f, ok := lookupFillIn(word); ok && !strings.ContainsAny(word, "-.:") {
					out = append(out, token{kind: "fill", text: f.name})
				} else {
					out = append(out, token{kind: "value", text: word})
				}
			}
			i = j
		}
	}
	return out, nil
}

// parseCondition reads a condition, or says what is wrong with it.
func parseCondition(s string) (condition, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return always{}, nil
	}
	tokens, err := tokenize(s)
	if err != nil {
		return nil, err
	}
	p := &condParser{tokens: tokens}
	c, err := p.or()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.tokens) {
		return nil, p.unexpected()
	}
	return c, nil
}

type condParser struct {
	tokens []token
	pos    int
}

func (p *condParser) peek() token {
	if p.pos < len(p.tokens) {
		return p.tokens[p.pos]
	}
	return token{}
}

func (p *condParser) unexpected() error {
	t := p.peek()
	switch t.kind {
	case "":
		return errors.New("the condition stops too soon")
	case ")":
		return errors.New("a ) has no ( before it")
	case "fill", "value":
		return fmt.Errorf("put ==, <, > or and / or before %s", operand{fill: fillOf(t), text: t.text})
	}
	return fmt.Errorf("%s is out of place", tokenWord(t))
}

func fillOf(t token) string {
	if t.kind == "fill" {
		return t.text
	}
	return ""
}

func tokenWord(t token) string {
	if t.kind == "op" {
		return t.text
	}
	return t.kind
}

func (p *condParser) or() (condition, error) {
	l, err := p.and()
	for err == nil && p.peek().kind == "or" {
		p.pos++
		var r condition
		if r, err = p.and(); err == nil {
			l = logic{and: false, l: l, r: r}
		}
	}
	return l, err
}

func (p *condParser) and() (condition, error) {
	l, err := p.not()
	for err == nil && p.peek().kind == "and" {
		p.pos++
		var r condition
		if r, err = p.not(); err == nil {
			l = logic{and: true, l: l, r: r}
		}
	}
	return l, err
}

func (p *condParser) not() (condition, error) {
	if p.peek().kind == "not" {
		p.pos++
		x, err := p.not()
		return negation{x}, err
	}
	return p.compare()
}

func (p *condParser) compare() (condition, error) {
	if p.peek().kind == "(" {
		p.pos++
		c, err := p.or()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != ")" {
			if p.pos >= len(p.tokens) {
				return nil, errors.New("close the bracket with )")
			}
			return nil, p.unexpected()
		}
		p.pos++
		return c, nil
	}
	a, err := p.operand()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != "op" {
		return truth{a}, nil
	}
	op := p.tokens[p.pos].text
	p.pos++
	b, err := p.operand()
	if err != nil {
		return nil, fmt.Errorf("put a fill-in or a value after %s", op)
	}
	return comparison{op: op, a: a, b: b}, nil
}

func (p *condParser) operand() (operand, error) {
	t := p.peek()
	switch t.kind {
	case "fill":
		p.pos++
		return operand{fill: t.text}, nil
	case "value":
		p.pos++
		return operand{text: t.text}, nil
	}
	return operand{}, p.unexpected()
}

// usesCommits says a Daily or Weekly rule uses {commits}: the task reads them
// from GitHub first.
func usesCommits(rules []discordRule) bool {
	return uses(rules, momentDaily, "commits") || uses(rules, momentWeekly, "commits")
}
