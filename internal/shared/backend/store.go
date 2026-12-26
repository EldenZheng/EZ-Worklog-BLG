package backend

import (
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

// ---- the weekday support placeholder, remembered per week ----

// The placeholder is saved as the Monday of each week it is ticked for, in a
// file of its own (a few dozen bytes). A week is dropped once its Friday has
// passed, or once every weekday in it already holds a logged support shift —
// past that point it would pencil nothing in. The file is removed when empty.

const SupportWeeksFile = "support-weeks.json"

func (s *Store) LoadSupportWeeks() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]bool{}
	raw, err := os.ReadFile(filepath.Join(s.Dir, SupportWeeksFile))
	if err != nil {
		return out
	}
	var weeks []string
	if json.Unmarshal(raw, &weeks) == nil {
		for _, w := range weeks {
			if ValidPlannerDate(w) {
				out[WeekStartOf(w)] = true
			}
		}
	}
	return out
}

func (s *Store) SaveSupportWeeks(weeks map[string]bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.Dir, SupportWeeksFile)
	list := make([]string, 0, len(weeks))
	for w, on := range weeks {
		if on {
			list = append(list, w)
		}
	}
	if len(list) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	sort.Strings(list)
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

const (
	Target    = 480  // payable minutes per day
	DayMax    = 900  // most the SOP lets a day hold: 15 hours
	Divisor   = 21   // base salary covers this many working days
	RemarkCap = 1024 // GitHub project text field cutoff
	// bodyCap is GitHub's own limit on an issue body, the only ceiling a
	// description split off from the remarks still has.
	BodyCap = 65536
)

// FieldOrder is the exact CSV column order, matching the Python version.
// parent_repo and parent_title are only filled for an "independent" entry: the
// repository and base title for the issue created on the first push.
//
// parent_issue is the issue (owner/repo#123) the user picked for a meeting's or
// bulk review's Worklog to go under; parent_ref is the one the last push left
// it under, picked or created.
//
// issue_body is the Worklog's description when it was split off from the
// worklog remarks. Empty means the two are one text, which is every row
// written before the split existed and every row that never outgrew remarkCap.
var FieldOrder = []string{
	"id", "date", "minutes", "type", "description", "refs", "issue",
	"owner", "remarks", "mode", "issue_url", "item_id", "pushed_at", "logged_at",
	"parent_repo", "parent_title", "issue_body", "issue_title", "meeting_title", "meeting_recording", "display_title",
	"legacy", "ref_state", "ref_note", "merged_refs", "commit_date", "worklog_title", "commit_time",
	"independent_ad_hoc", "independent_batch", "independent_number", "parent_issue", "parent_ref",
}

// FillCommitTimes writes commit_time, the author time of an entry's earliest
// commit, on waiting entries that lack it, from times (PendingResult.Times).
// Entries saved before the column existed get theirs from the first fetch
// that sees their commits, and keep it once those commits are older than the
// fetch looks back. It returns how many entries it filled.
func (s *Store) FillCommitTimes(times map[string]string) (int, error) {
	if len(times) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.readRowsLocked()
	if err != nil {
		return 0, err
	}
	filled := 0
	for _, r := range rows {
		if r["pushed_at"] != "" || strings.TrimSpace(r["commit_time"]) != "" {
			continue
		}
		var first time.Time
		var stamp string
		for _, ref := range ParseCommitRefs(r["refs"]) {
			ts := times[CommitTimeKey(ref.Repo, ref.Sha)]
			if t, err := time.Parse(time.RFC3339Nano, ts); err == nil && (first.IsZero() || t.Before(first)) {
				first, stamp = t, ts
			}
		}
		if stamp != "" {
			r["commit_time"] = stamp
			filled++
		}
	}
	if filled == 0 {
		return 0, nil
	}
	return filled, s.writeRowsLocked(rows)
}

// TrimRemarks keeps leading Markdown indentation and hard breaks within
// the text while dropping blank lines around it.
func TrimRemarks(text string) string {
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	for {
		first, rest, ok := strings.Cut(text, "\n")
		if !ok || strings.TrimSpace(first) != "" {
			return text
		}
		text = rest
	}
}

// CapRemarks fits text to RemarkCap, the board's Worklog Remarks field,
// keeping whole lines while they fit; a first line longer than the cap is cut
// at it. Nothing is lost: the Worklog's description carries the whole text.
func CapRemarks(text string) string {
	text = TrimRemarks(text)
	if len(text) <= RemarkCap {
		return text
	}
	var kept []string
	size := 0
	for _, line := range strings.Split(text, "\n") {
		add := len(line)
		if len(kept) > 0 {
			add++ // the newline before it
		}
		if size+add > RemarkCap {
			break
		}
		kept = append(kept, line)
		size += add
	}
	if capped := TrimRemarks(strings.Join(kept, "\n")); capped != "" {
		return capped
	}
	return TrimRemarks(strings.ToValidUTF8(text[:RemarkCap], ""))
}

// Config mirrors config.json so data carries over from the Python app.
type Config struct {
	GithubAuthor           string         `json:"github_author"`
	Repos                  []string       `json:"repos"`
	BaseSalary             float64        `json:"base_salary_per_21_days"`
	SupportSetPay          float64        `json:"support_set_pay"`
	SupportSetPayFromNov30 float64        `json:"support_set_pay_from_2026_11_30"`
	WeekdaySupportMins     int            `json:"weekday_support_minutes,omitempty"`
	WeekdayMinsFromNov30   int            `json:"weekday_support_minutes_from_2026_11_30,omitempty"`
	MeetingRepo            string         `json:"meeting_repo"`
	BulkCodeReviewRepo     string         `json:"bulk_code_review_repo"`
	BoardViewURLs          []string       `json:"board_view_urls"`
	KanbanBoards           []KanbanSource `json:"kanban_boards"`
	Currency               string         `json:"currency"`
	DisplayCurrency        string         `json:"display_currency"`
	FxRate                 float64        `json:"fx_rate"`
	FxUpdated              string         `json:"fx_updated"`
	// HideConversion takes the Display in figures off the Report. A hide rather
	// than a show, so a config saved before this option keeps its conversion.
	HideConversion bool `json:"hide_conversion,omitempty"`
	LookbackDays   int  `json:"lookback_days"`
	// CleanupDays is how long ignored commits and the commit lists on pushed
	// entries are kept. Zero, the default, keeps them forever.
	CleanupDays      int      `json:"cleanup_days,omitempty"`
	WorklogOwner     string   `json:"worklog_owner"`
	DefaultMode      string   `json:"default_mode"`
	ProjectURL       string   `json:"project_url"`
	ExtraProjectURLs []string `json:"extra_project_urls"`
	// DisplayName is the name a meeting issue is titled with — "Alex" in
	// "Alex Meeting & ad hocs: 2026-08-25". Blank means derive it from the
	// worklog owner; see displayName.
	DisplayName string `json:"display_name"`
	// OrgColors overrides the default palette colour for named organisations,
	// as "#RRGGBB" hex. Anything absent falls back to orgPalette in the order
	// the org appears under Repos.
	OrgColors map[string]string `json:"org_colors,omitempty"`
	// ReportMonths is how many months the Projects finished report shows at a
	// time. Zero means one.
	ReportMonths int `json:"finished_report_months,omitempty"`
	// KanbanNextSprints is how many sprints after the current one Kanban's
	// sidebar lists before Show More. Zero means DefaultKanbanNextSprints.
	KanbanNextSprints int    `json:"kanban_next_sprints,omitempty"`
	ArchiveDir        string `json:"history_archive_directory,omitempty"`
	// SOPLegacyTagged records that the entries waiting to be pushed when the
	// worklog SOP began were tagged legacy (see TagLegacyDrafts), so it runs
	// once.
	SOPLegacyTagged bool `json:"sop_legacy_tagged,omitempty"`
	// PatchNotesSeen is the ID of the last patch notes the user ticked "Don't
	// show this again" on. Notes with another ID open at start-up.
	PatchNotesSeen string `json:"patch_notes_seen,omitempty"`
	// RepoFolders hold the user's clones. Adding a Worklog's reference to its
	// commits rewrites them there (see commit_rewrite.go).
	RepoFolders []string `json:"repo_folders,omitempty"`
	// PushMinutesTo is which issue minutes fields a push writes: blank or
	// "reported", "approved", or "both" (see PushMinutesFields).
	PushMinutesTo string `json:"push_minutes_to,omitempty"`
	// TitleCLI is the AI command-line assistant Suggest asks for a Worklog
	// title ("claude", "codex", "gemini"); blank turns Suggest off.
	TitleCLI string `json:"title_cli,omitempty"`
	// EmailGreeting opens the weekly email Log List drafts; blank uses
	// DefaultEmailGreeting.
	EmailGreeting string `json:"email_greeting,omitempty"`
	// The team epics last used to save support slates.
	WeekendSlateEpic string `json:"weekend_slate_epic,omitempty"`
	WeekdaySlateEpic string `json:"weekday_slate_epic,omitempty"`
	// The EZ Chats menu's agents run every command without asking unless
	// AgentLimited. Remote control reaches them only once the user turns it on,
	// since whoever is signed in to the account can then run commands here. It is
	// written down on or off: a file without it is an older build's (remoteKept).
	AgentLimited bool `json:"agent_limited,omitempty"`
	AgentRemote  bool `json:"agent_remote"`
	// AgentsAtOnce is how many chats work at the same time; zero means
	// DefaultAgentsAtOnce.
	AgentsAtOnce int `json:"agents_at_once,omitempty"`
	// LimitWaitOff leaves a chat that ran out of usage stopped, rather than
	// having it go on by itself once the limit resets.
	LimitWaitOff bool `json:"agent_limit_wait_off,omitempty"`
	// PromptTemplates and SavedPaths are the buttons over a chat's message
	// box. Null templates means the defaults; an empty list means none.
	PromptTemplates []PromptTemplate `json:"prompt_templates"`
	SavedPaths      []SavedPath      `json:"saved_paths,omitempty"`
	// ChatFolders are folders whose chats are listed beside those of the repo
	// folders. Null means the user's home folder; an empty list means none.
	ChatFolders []string `json:"chat_folders"`
	// AgentCommands are other agents, opened in a terminal.
	AgentCommands []AgentCommand `json:"agent_commands,omitempty"`
	// EnhancementOff takes EZ Worklog Enhancement off the bar.
	EnhancementOff bool `json:"enhancement_off,omitempty"`
	// HiddenMenus are the other menus taken off the bar, by name; StartMenu is
	// the one the app opens on, blank for Log Work.
	HiddenMenus []string `json:"hidden_menus,omitempty"`
	StartMenu   string   `json:"start_menu,omitempty"`
	// Mica shows the wallpaper, blurred and tinted by Windows 11, in the gaps
	// between panels. It is read as the app starts.
	Mica bool `json:"mica,omitempty"`
	// BlackTheme uses opaque black surfaces independently of the desktop theme.
	// It is the default, so the file has to say when it is off.
	BlackTheme bool `json:"black_theme"`
	// ChatFiguresOff hides the limits and figures beside a chat.
	ChatFiguresOff bool `json:"chat_figures_off,omitempty"`
}

// MaxReportMonths is the longest page Settings takes for the finished report.
const MaxReportMonths = 120

// FinishedReportMonths is cfg's finished report page length, one by default.
func FinishedReportMonths(cfg Config) int {
	if cfg.ReportMonths < 1 {
		return 1
	}
	return cfg.ReportMonths
}

func DefaultConfig() Config {
	return Config{
		// No salary is assumed. It used to default to one person's figure, which
		// meant a fresh install opened the Report on a full month of money that
		// was quietly wrong for whoever was reading it — and wrong in a way that
		// looks right, because every other number on the tab is real. Zero reads
		// as "not set yet", which is what it is.
		BaseSalary:             0,
		SupportSetPayFromNov30: 400,
		Currency:               "RM",
		DisplayCurrency:        "USD",
		LookbackDays:           7,
		DefaultMode:            "subissue",
		BlackTheme:             true,
	}
}

// Row is one worklog line. All values are strings for CSV fidelity.
type Row map[string]string

func (r Row) Minutes() int {
	n, _ := strconv.Atoi(strings.TrimSpace(r["minutes"]))
	return n
}

// Store owns the on-disk files and guards them with a mutex.
type Store struct {
	activity sync.Map                    // repository name to branchActivity, in memory only
	clones   atomic.Pointer[[]repoClone] // see lastClones, in memory only
	imageMu  sync.Mutex
	Dir      string
	config   string
	logf     string
	ignoref  string
	mu       sync.Mutex
}

func NewStore(dir string) *Store {
	return &Store{
		Dir:     dir,
		config:  filepath.Join(dir, "config.json"),
		logf:    filepath.Join(dir, "worklog.csv"),
		ignoref: filepath.Join(dir, "ignored.json"),
	}
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- config ----

// LoadConfig returns (config, exists). When the file is missing, exists is false
// and a default config is returned.
func (s *Store) LoadConfig() (Config, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := DefaultConfig()
	data, err := os.ReadFile(s.config)
	if err != nil {
		return cfg, false
	}
	// Unmarshal over defaults so missing keys keep their fallback.
	_ = json.Unmarshal(data, &cfg)
	if remoteKept(data) {
		cfg.AgentRemote = true
	}
	// Settings turns one off for the other, and a file from before Black was
	// the default leaves out that Black is off.
	if cfg.Mica {
		cfg.BlackTheme = false
	}
	return cfg, true
}

// remoteKept says a config file from before agent_remote goes on with remote
// control. Builds up to v2.7.0 had it on for everyone and wrote down only that
// it was turned off, so such a file holds no choice and counts as off. A
// computer the app is built on is the exception: its developer keeps it on.
func remoteKept(data []byte) bool {
	var file struct {
		Remote *bool `json:"agent_remote"`
		Off    bool  `json:"agent_remote_off"`
	}
	if err := json.Unmarshal(data, &file); err != nil || file.Remote != nil || file.Off {
		return false
	}
	_, builtHere := FindAppSource()
	return builtHere
}

func (s *Store) SaveConfig(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.config, data, 0o644)
}

// ---- csv rows ----

func (s *Store) ReadRows() ([]Row, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readRowsLocked()
}

func (s *Store) readRowsLocked() ([]Row, error) {
	f, err := os.Open(s.logf)
	if err != nil {
		if os.IsNotExist(err) {
			return []Row{}, nil
		}
		return nil, err
	}
	defer f.Close()
	rd := csv.NewReader(f)
	rd.FieldsPerRecord = -1
	records, err := rd.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return []Row{}, nil
	}
	header := records[0]
	out := make([]Row, 0, len(records)-1)
	for _, rec := range records[1:] {
		r := Row{}
		for _, k := range FieldOrder {
			r[k] = ""
		}
		for i, k := range header {
			if i < len(rec) {
				r[k] = rec[i]
			}
		}
		if r["id"] == "" {
			r["id"] = newID()
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Store) writeRowsLocked(rows []Row) error {
	f, err := os.Create(s.logf)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write(FieldOrder); err != nil {
		return err
	}
	for _, r := range rows {
		rec := make([]string, len(FieldOrder))
		for i, k := range FieldOrder {
			rec[i] = r[k]
		}
		if err := w.Write(rec); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func (s *Store) WriteRows(rows []Row) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeRowsLocked(rows)
}

// AppendRows fills in id + logged_at and returns the created rows.
func (s *Store) AppendRows(newRows []Row) ([]Row, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.readRowsLocked()
	if err != nil {
		return nil, err
	}
	return s.appendRowsLocked(rows, newRows)
}

// AppendIndependentBatch saves the worklogs together so they can share a parent on push.
func (s *Store) AppendIndependentBatch(rows []Row) ([]Row, error) {
	batch := newID()
	for i, row := range rows {
		row["independent_batch"] = batch
		row["independent_number"] = strconv.Itoa(i + 1)
	}
	return s.AppendRows(rows)
}

func (s *Store) appendRowsLocked(rows, newRows []Row) ([]Row, error) {
	made := make([]Row, 0, len(newRows))
	now := time.Now().Format("2006-01-02T15:04:05")
	for _, n := range newRows {
		row := Row{}
		for _, k := range FieldOrder {
			row[k] = ""
		}
		for k, v := range n {
			row[k] = v
		}
		row["id"] = newID()
		row["logged_at"] = now
		rows = append(rows, row)
		made = append(made, row)
	}
	if err := s.writeRowsLocked(rows); err != nil {
		return nil, err
	}
	return made, nil
}

func (s *Store) UpdateRow(id string, patch Row) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.readRowsLocked()
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r["id"] == id {
			for k, v := range patch {
				r[k] = v
			}
		}
	}
	return s.writeRowsLocked(rows)
}

// UpdateIssueTitles fills the durable title cache on every row for the named
// issues. It deliberately leaves an existing title alone: the migration can be
// retried after a partial GitHub lookup without overwriting data already saved,
// and old rows only need fetching once.
//
// The first successful backfill keeps the pre-migration CSV beside the live
// file. Removing the new column is therefore a file restore, not a reverse
// migration that has to guess at the old bytes.
func (s *Store) UpdateIssueTitles(titles map[string]string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.readRowsLocked()
	if err != nil {
		return 0, err
	}
	byRef := map[string]string{}
	for ref, title := range titles {
		ref = strings.ToLower(strings.TrimSpace(ref))
		title = strings.TrimSpace(title)
		if ref != "" && title != "" {
			byRef[ref] = title
		}
	}
	updated := 0
	for _, r := range rows {
		if strings.TrimSpace(r["issue_title"]) != "" {
			continue
		}
		if title := byRef[strings.ToLower(strings.TrimSpace(r["issue"]))]; title != "" {
			r["issue_title"] = title
			updated++
		}
	}
	if updated == 0 {
		return 0, nil
	}
	if err := s.backupBeforeIssueTitlesLocked(); err != nil {
		return 0, err
	}
	return updated, s.writeRowsLocked(rows)
}

func (s *Store) backupBeforeIssueTitlesLocked() error {
	data, err := os.ReadFile(s.logf)
	if err != nil {
		return err
	}
	backup := s.logf + ".pre-issue-title.bak"
	f, err := os.OpenFile(backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if os.IsExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(backup)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(backup)
		return err
	}
	return nil
}

func (s *Store) DeleteRow(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.readRowsLocked()
	if err != nil {
		return err
	}
	kept := make([]Row, 0, len(rows))
	for _, r := range rows {
		if r["id"] != id {
			kept = append(kept, r)
		}
	}
	return s.writeRowsLocked(kept)
}

// ---- ignored commits ----

// The pending list only knows two states: a commit is logged, or it is waiting.
// Some commits are neither — a revert, a formatting sweep, work already covered
// by another entry — and the only way to clear them was to log time against
// them. Their shas live in their own file rather than in the CSV, because there
// is no worklog row to hang them off and no minutes to invent for one.

// IgnoredShas is the set of commit shas deliberately kept out of the list.
func (s *Store) IgnoredShas() (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readIgnoredLocked()
}

func (s *Store) readIgnoredLocked() (map[string]bool, error) {
	set := map[string]bool{}
	data, err := os.ReadFile(s.ignoref)
	if err != nil {
		if os.IsNotExist(err) {
			return set, nil // nothing ignored yet is not a failure
		}
		return nil, err
	}
	var shas []string
	if err := json.Unmarshal(data, &shas); err != nil {
		return nil, err
	}
	for _, sha := range shas {
		if sha = strings.TrimSpace(sha); sha != "" {
			set[sha] = true
		}
	}
	return set, nil
}

// SetIgnored adds a commit to the ignore set, or takes it back out.
func (s *Store) SetIgnored(sha string, ignored bool) error {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	set, err := s.readIgnoredLocked()
	if err != nil {
		return err
	}
	if set[sha] == ignored {
		return nil
	}
	if ignored {
		set[sha] = true
	} else {
		delete(set, sha)
	}
	if err := s.writeIgnoredLocked(set); err != nil {
		return err
	}
	dates, err := s.readIgnoredDatesLocked()
	if err != nil {
		return err
	}
	if ignored {
		dates[sha] = time.Now().Format("2006-01-02")
	} else {
		delete(dates, sha)
	}
	return s.writeIgnoredDatesLocked(dates)
}

// SetKept remembers that a chore commit, which starts out ignored, was brought
// back (kept true), or forgets it (false). It shares ignored.json and its
// dates, so it is cleaned up with the ignored commits.
func (s *Store) SetKept(sha string, kept bool) error {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return nil
	}
	key := KeptKey(sha)
	s.mu.Lock()
	defer s.mu.Unlock()
	set, err := s.readIgnoredLocked()
	if err != nil {
		return err
	}
	if set[key] == kept {
		return nil
	}
	dates, err := s.readIgnoredDatesLocked()
	if err != nil {
		return err
	}
	if kept {
		set[key] = true
		dates[key] = time.Now().Format("2006-01-02")
	} else {
		delete(set, key)
		delete(dates, key)
	}
	if err := s.writeIgnoredLocked(set); err != nil {
		return err
	}
	return s.writeIgnoredDatesLocked(dates)
}

func (s *Store) writeIgnoredLocked(set map[string]bool) error {
	shas := make([]string, 0, len(set))
	for k := range set {
		shas = append(shas, k)
	}
	sort.Strings(shas) // a stable file, so the same set writes the same bytes
	data, err := json.MarshalIndent(shas, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.ignoref, data, 0o644)
}

// ignored-dates.json says when each commit was ignored. It is its own file so
// ignored.json stays the plain list of shas that older versions read.
func (s *Store) ignoredDatesPath() string { return filepath.Join(s.Dir, "ignored-dates.json") }

func (s *Store) readIgnoredDatesLocked() (map[string]string, error) {
	dates := map[string]string{}
	data, err := os.ReadFile(s.ignoredDatesPath())
	if os.IsNotExist(err) {
		return dates, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &dates); err != nil {
		return nil, err
	}
	return dates, nil
}

func (s *Store) writeIgnoredDatesLocked(dates map[string]string) error {
	data, err := json.MarshalIndent(dates, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.ignoredDatesPath(), data, 0o644)
}

// cleanupCutoff is the date before which a commit can be forgotten, and false when
// clean up is off. Never inside the lookback: a commit forgotten while the sweep
// can still find it would come back as pending work.
func cleanupCutoff(keepDays, lookbackDays int, today string) (string, bool) {
	if keepDays <= 0 {
		return "", false
	}
	return AddDays(today, -max(keepDays, lookbackDays)), true
}

// PruneIgnored forgets commits ignored more than keepDays ago and reports how many
// went. keepDays of zero (Settings left blank) forgets nothing. A commit with no
// date yet starts its clock today either way: it may be recent, and forgetting it
// too early would put it back on the pending list.
func (s *Store) PruneIgnored(keepDays, lookbackDays int, today string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set, err := s.readIgnoredLocked()
	if err != nil {
		return 0, err
	}
	dates, err := s.readIgnoredDatesLocked()
	if err != nil {
		return 0, err
	}
	cutoff, cleaning := cleanupCutoff(keepDays, lookbackDays, today)
	removed, datesChanged := 0, false
	for sha := range set {
		date, known := dates[sha]
		switch {
		case !known:
			dates[sha] = today
			datesChanged = true
		case cleaning && date < cutoff:
			delete(set, sha)
			delete(dates, sha)
			removed++
			datesChanged = true
		}
	}
	for sha := range dates {
		if !set[sha] {
			delete(dates, sha)
			datesChanged = true
		}
	}
	if removed > 0 {
		if err := s.writeIgnoredLocked(set); err != nil {
			return 0, err
		}
	}
	if datesChanged {
		if err := s.writeIgnoredDatesLocked(dates); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// PruneCommitRefs empties the refs column of entries older than keepDays and
// reports how many changed. keepDays of zero changes nothing.
//
// Only the list of commits goes; the entry itself is the user's record of the
// work and stays whole. An entry not yet pushed keeps its refs however old it is:
// it is still in hand, and deleting it has to put its commits back on the list.
// Age is the newest date on the row, so an old entry just re-pushed still counts
// as recent, and neither a backdated entry nor one with no dates is forgotten early.
func (s *Store) PruneCommitRefs(keepDays, lookbackDays int, today string) (int, error) {
	cutoff, cleaning := cleanupCutoff(keepDays, lookbackDays, today)
	if !cleaning {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.readRowsLocked()
	if err != nil {
		return 0, err
	}
	cleared := 0
	for _, r := range rows {
		if r["refs"] == "" || r["pushed_at"] == "" {
			continue
		}
		newest := ""
		for _, stamp := range []string{r["date"], r["logged_at"], r["pushed_at"]} {
			if len(stamp) >= 10 && stamp[:10] > newest {
				newest = stamp[:10]
			}
		}
		if newest != "" && newest < cutoff {
			r["refs"] = ""
			cleared++
		}
	}
	if cleared == 0 {
		return 0, nil
	}
	return cleared, s.writeRowsLocked(rows)
}

// CommitRef is one entry in a row's refs column: a commit, and the repo it is
// actually in.
//
// The repo used to be left out, and the row editor rebuilt it from the issue the
// entry was filed against. Those are not the same repo and usually cannot be: an
// issue lives in a tracker like Example-Support/sample-finance while the commit
// under it is in whichever applet was changed, so every sha on a saved entry
// linked to a commit URL in the wrong repository and answered 404.
type CommitRef struct{ Repo, Sha string }

// FormatCommitRef writes one entry of the refs column.
func FormatCommitRef(repo, sha string) string {
	if repo = strings.TrimSpace(repo); repo == "" {
		return strings.TrimSpace(sha)
	}
	return repo + "@" + strings.TrimSpace(sha)
}

// ParseCommitRefs reads the refs column, in either spelling.
//
// A bare sha with no repo is how every row written before this looked, and those
// rows are still on disk — they come back with an empty Repo so the caller can
// fall back the way the editor always did, rather than being dropped.
func ParseCommitRefs(refs string) []CommitRef {
	var out []CommitRef
	for _, entry := range strings.Split(refs, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if repo, sha, ok := strings.Cut(entry, "@"); ok {
			out = append(out, CommitRef{Repo: strings.TrimSpace(repo), Sha: strings.TrimSpace(sha)})
			continue
		}
		out = append(out, CommitRef{Sha: entry})
	}
	return out
}

// LoggedShas is the set of commit shas already recorded (from the refs column).
func (s *Store) LoggedShas() (map[string]bool, error) {
	rows, err := s.ReadRows()
	if err != nil {
		return nil, err
	}
	return loggedShas(rows), nil
}

func loggedShas(rows []Row) map[string]bool {
	set := map[string]bool{}
	for _, r := range rows {
		// The sha alone: this is matched against the shas coming back from
		// GitHub, which carry no repo of their own in that comparison.
		for _, ref := range ParseCommitRefs(r["refs"]) {
			if ref.Sha != "" {
				set[ref.Sha] = true
			}
		}
	}
	return set
}
