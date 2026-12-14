package backend

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// The weekly email to the CEO has the same shape every week: a greeting, the
// short summary, the board links and the sign-off. The board links and the
// line naming the clients helped are worked out already (WeekBoardMailText,
// the ad hoc line); the rest of the summary is what the week was about, and
// that is written by the AI Settings names, from the week's worklogs and
// commits.

// SupportOrg is the organisation client support issues are filed under. Its
// repositories name the clients in the ad hoc line.
const SupportOrg = "BigLedger-Support"

// DefaultEmailGreeting opens the weekly email when Settings names no other.
const DefaultEmailGreeting = "Dear Mr. Vincent"

// EmailGreeting is the greeting Settings names, or the default.
func EmailGreeting(cfg Config) string {
	return OrDefault(strings.TrimSpace(cfg.EmailGreeting), DefaultEmailGreeting)
}

// EmailWork is one worklog as the email's AI reads it: on the board, or
// saved here and not pushed yet.
type EmailWork struct {
	Date    string
	Minutes int
	Repo    string // owner/repo the work is filed in
	Issue   string // the parent issue's title
	Title   string // the worklog's own title, when it has one
	Remarks string
	Review  bool // a code review
	Draft   bool // saved here, not pushed yet
}

// Client is work filed in a client's support repository.
func (w EmailWork) Client() bool { return IsSupportRepo(w.Repo) }

// ClientReview is a code review of a client's work: filed under a client's
// issue, or a bulk review whose pull requests are all in client repositories.
// The email leaves these out: the ad hoc line is about the clients' issues,
// not the reviews of them.
func (w EmailWork) ClientReview() bool {
	if !w.Review {
		return false
	}
	if w.Client() {
		return true
	}
	links := githubOwnerRe.FindAllStringSubmatch(w.Remarks, -1)
	for _, m := range links {
		if !strings.EqualFold(m[1], SupportOrg) {
			return false
		}
	}
	return len(links) > 0
}

// githubOwnerRe reads the owner off each GitHub link in a text.
var githubOwnerRe = regexp.MustCompile(`github\.com/([A-Za-z0-9-]+)/`)

// IsSupportRepo says whether owner/repo, or an issue link or ref in it, is a
// client support repository.
func IsSupportRepo(s string) bool {
	s = strings.TrimSpace(s)
	if ref, err := IssueRefFromAny(s); err == nil {
		s = ref
	}
	owner, _, _ := strings.Cut(s, "/")
	return strings.EqualFold(owner, SupportOrg)
}

// codeReviewTitleRe matches every title the app gives a review: "Code
// Review: <date>", "Alex - Code Review: <what>", "Alex Code Review: <date>"
// and "Alex - Bulk (6) Code Reviews: <date>".
var codeReviewTitleRe = regexp.MustCompile(`(?i)\bcode reviews?:`)

// WorklogItemIsCodeReview says whether a board worklog is a code review.
func WorklogItemIsCodeReview(it WorklogItem) bool {
	return codeReviewTitleRe.MatchString(it.Title) ||
		RowIsSingleCodeReview(Row{"description": it.Title, "remarks": it.Remarks})
}

// EmailWorkFromItem is a board worklog as the email reads it.
func EmailWorkFromItem(it WorklogItem) EmailWork {
	title := strings.TrimSpace(it.Title)
	if strings.HasPrefix(title, "Worklog: ") {
		title = "" // the default title says only the date
	}
	parent := strings.TrimSpace(it.ParentTitle)
	if parent == "" {
		parent, title = title, ""
	}
	return EmailWork{Date: it.Date, Minutes: it.Minutes, Repo: it.Repo(), Issue: parent, Title: title,
		Remarks: WorklogRemarks(it.Remarks), Review: WorklogItemIsCodeReview(it)}
}

// WeekEmailBrief is everything the AI reads to write the week's summary.
type WeekEmailBrief struct {
	From, To string
	Work     []EmailWork
	Commits  []Commit
	// IssueTitles names the issues the commits point at, by ref.
	IssueTitles map[string]string
	// Clients are the clients named in the ad hoc line, which the AI is
	// told not to list again.
	Clients []string
}

// EmailVoice is how an email's summary reads, from the emails sent so far.
const EmailVoice = `Write as me, in the first person, in the same plain, casual voice as these bullet points from earlier weeks:
- I upgraded the organization applet to angular 21 and currently testing on staging
- I fixed the deployment issues for the doc item and customer applets, the new angular build uses gzip and our deployment broke the styling, so I updated the script and the documentation
- there were some issues in the shared utilities where a translation variable was merged without updating the resource bundle, causing a compile time error, which I fixed
- Most of my time I spent on the angular upgrade while also checking the PC Image issues
- I did a lot of code reviews for the translation feature
`

// EmailSignOff ends every email the app drafts.
const EmailSignOff = "Thank you\nWith Regards,\n"

// weekEmailRules is what the weekly email's summary says and leaves out.
const weekEmailRules = `
Rules:
- 3 to 7 bullet points, one line each, each starting with "- ". Most time first.
- One bullet point per piece of work: merge its worklogs and commits into it. Never one per commit or per day.
- Say what I did and where it stands (done, merged, testing on staging, pending review, continuing next week). Use the project, applet and feature names from the worklogs.
- No minutes, hours, dates, issue numbers, links or commit hashes.
- Work marked [client] is client support. A line naming those clients is already in the email, so do not list them or their routine fixes again; give client work a bullet point only for something that stands out, such as a server issue or a fix that took much of the week.
- Never mention code reviews of client work (pull requests in github.com/BigLedger-Support).
- Leave out daily meetings and weekday support shifts. Mention weekend support if I was on it.
- No greeting, headings, sign-off or closing remarks. Reply with the bullet points only.
`

// emailRemarksCap keeps one worklog's remarks from crowding out the rest.
const emailRemarksCap = 600

// emailCommitCap is how many commits the prompt lists; a week of more says
// no more about what it was about.
const emailCommitCap = 150

// WeekEmailPrompt asks for the summary's bullet points.
func WeekEmailPrompt(b WeekEmailBrief) string {
	var s strings.Builder
	fmt.Fprintf(&s, "Write the short summary of my weekly update email to my manager for the week %s to %s, "+
		"from my worklogs and commits below.\n\n", b.From, b.To)
	s.WriteString(EmailVoice + weekEmailRules)
	if len(b.Clients) > 0 {
		fmt.Fprintf(&s, "\nThe email already says: I did some adhoc issues for %s.\n", JoinNames(b.Clients))
	}
	WriteEmailWork(&s, b.Work)
	WriteEmailCommits(&s, b.Commits, b.IssueTitles)
	return s.String()
}

// WriteEmailWork lists worklogs for an email's AI, oldest first: those on the
// board, then those saved here. Code reviews of client work are left out.
func WriteEmailWork(s *strings.Builder, list []EmailWork) {
	work := append([]EmailWork(nil), list...)
	sort.SliceStable(work, func(i, j int) bool {
		if work[i].Date != work[j].Date {
			return work[i].Date < work[j].Date
		}
		return work[i].Minutes > work[j].Minutes
	})
	var logged, drafts []string
	for _, w := range work {
		if w.ClientReview() {
			continue // never in the email
		}
		line := emailWorkLine(w)
		if w.Draft {
			drafts = append(drafts, line)
		} else {
			logged = append(logged, line)
		}
	}
	s.WriteString("\nWorklogs (date, minutes, repository, issue — worklog title):\n")
	if len(logged) == 0 {
		s.WriteString("(none on the board)\n")
	}
	for _, l := range logged {
		s.WriteString(l)
	}
	if len(drafts) > 0 {
		s.WriteString("\nWorklogs saved but not pushed yet (same work, counts the same):\n")
		for _, l := range drafts {
			s.WriteString(l)
		}
	}
}

// WriteEmailCommits lists commits for an email's AI; titles names the
// issues they point at, by ref. Nothing is written when there are none.
func WriteEmailCommits(s *strings.Builder, commits []Commit, titles map[string]string) {
	if lines := emailCommitLines(commits, titles); len(lines) > 0 {
		s.WriteString("\nCommits (date, repository, issue — message):\n")
		for _, l := range lines {
			s.WriteString(l)
		}
	}
}

func emailWorkLine(w EmailWork) string {
	var b strings.Builder
	fmt.Fprintf(&b, "- %s · %dm · %s", w.Date, w.Minutes, OrDefault(w.Repo, "?"))
	if w.Client() {
		b.WriteString(" [client]")
	}
	if w.Review {
		b.WriteString(" [code review]")
	}
	b.WriteString(" · " + OrDefault(oneLine(w.Issue), "(no issue)"))
	if t := oneLine(w.Title); t != "" && !strings.EqualFold(t, oneLine(w.Issue)) {
		b.WriteString(" — " + t)
	}
	b.WriteByte('\n')
	if r := oneLine(w.Remarks); r != "" {
		b.WriteString("  remarks: " + clip(r, emailRemarksCap) + "\n")
	}
	return b.String()
}

// emailCommitLines lists the week's commits once each, oldest first, without
// merges, which say nothing a commit of their own has not.
func emailCommitLines(commits []Commit, titles map[string]string) []string {
	sorted := append([]Commit(nil), commits...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Date != sorted[j].Date {
			return sorted[i].Date < sorted[j].Date
		}
		return sorted[i].Time < sorted[j].Time
	})
	seen := map[string]bool{}
	var lines []string
	for _, c := range sorted {
		msg := firstLine(c.Message)
		if msg == "" || strings.HasPrefix(msg, "Merge ") {
			continue
		}
		key := strings.ToLower(c.Repo + "\x00" + msg)
		if seen[key] {
			continue
		}
		seen[key] = true
		line := fmt.Sprintf("- %s · %s", c.Date, OrDefault(c.Repo, "?"))
		if IsSupportRepo(c.Repo) {
			line += " [client]"
		}
		if t := oneLine(titles[c.Issue]); t != "" {
			line += " · " + t
		}
		lines = append(lines, line+" — "+clip(msg, 200)+"\n")
		if len(lines) == emailCommitCap {
			break
		}
	}
	return lines
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(s)
}

// oneLine flattens s onto one line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// SuggestWeekEmailSummary asks the AI Settings names for the summary's
// bullet points, without their bullets. status is as in SuggestWorklogTitle.
func SuggestWeekEmailSummary(ctx context.Context, command string, b WeekEmailBrief, status func(string)) ([]string, error) {
	if len(b.Work) == 0 && len(b.Commits) == 0 {
		return nil, fmt.Errorf("nothing logged or committed from %s to %s to write about", b.From, b.To)
	}
	return SuggestEmailPoints(ctx, command, WeekEmailPrompt(b), status)
}

// SuggestEmailPoints puts prompt to the AI Settings names and returns the
// bullet points of its answer, without their bullets.
func SuggestEmailPoints(ctx context.Context, command, prompt string, status func(string)) ([]string, error) {
	out, label, err := askCLI(ctx, command, prompt, status)
	if err != nil {
		return nil, err
	}
	points := CleanBullets(out)
	if len(points) == 0 {
		return nil, fmt.Errorf("%s gave no summary", label)
	}
	return points, nil
}

// EmailRule is the line an answer puts between its bullet points and its
// closing lines.
const EmailRule = "---"

// SuggestEmailParts puts prompt to the AI Settings names and returns its
// answer's bullet points and, after a line of EmailRule, its closing lines.
func SuggestEmailParts(ctx context.Context, command, prompt string, status func(string)) (points, closing []string, err error) {
	out, label, err := askCLI(ctx, command, prompt, status)
	if err != nil {
		return nil, nil, err
	}
	points, closing = EmailParts(out)
	if len(points) == 0 {
		return nil, nil, fmt.Errorf("%s gave no summary", label)
	}
	return points, closing, nil
}

// EmailParts splits an answer at its first EmailRule line: the bullet points
// before it, without their bullets, and the closing lines after it. An
// answer with no rule is all bullet points.
func EmailParts(out string) (points, closing []string) {
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) != EmailRule {
			continue
		}
		for _, c := range lines[i+1:] {
			c = strings.TrimSpace(c)
			if c == "" || strings.HasPrefix(c, "```") || c == EmailRule {
				continue
			}
			if note, ok := bulletText(c); ok {
				c = note
			}
			if c != "" {
				closing = append(closing, c)
			}
		}
		return CleanBullets(strings.Join(lines[:i], "\n")), closing
	}
	return CleanBullets(out), nil
}

// AILabel names the AI Settings picked, for progress text.
func AILabel(command string) string {
	if c, ok := TitleCLIByCommand(command); ok {
		return c.Label
	}
	return "the AI"
}

// JoinNames lists names as a sentence does: "A", "A and B", "A, B, and C".
func JoinNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	}
	return strings.Join(names[:len(names)-1], ", ") + ", and " + names[len(names)-1]
}

// AdHocLine names the clients helped this week, or nothing when there were none.
func AdHocLine(clients []string) string {
	if len(clients) == 0 {
		return ""
	}
	return "I did some adhoc issues for " + JoinNames(clients) + "."
}

// WeekEmailText is the whole email: greeting, the short summary (the ad hoc
// line, then the AI's points), the week's board links and the sign-off.
func WeekEmailText(cfg Config, owner, fromDate, toDate string, clients, points []string) string {
	var b strings.Builder
	b.WriteString(EmailGreeting(cfg) + "\n\nFor the short summary this week:\n")
	if line := AdHocLine(clients); line != "" {
		b.WriteString("- " + line + "\n")
	}
	for _, p := range points {
		if p = strings.TrimSpace(p); p != "" {
			b.WriteString("- " + p + "\n")
		}
	}
	b.WriteString("\n" + WeekBoardMailText(cfg, owner, fromDate, toDate))
	b.WriteString("\n\n" + EmailSignOff)
	return b.String()
}
