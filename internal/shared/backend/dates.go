package backend

import (
	"strings"
	"time"
)

// Keep range traversal finite if a malformed persisted date reaches the UI.
func ValidPlannerDate(date string) bool { _, err := time.Parse("2006-01-02", date); return err == nil }

// MalaysiaTime is the timezone for worklog dates, including GitHub timestamps.
var MalaysiaTime = time.FixedZone("MYT", 8*60*60)

const (
	WeekColMinHeight = 168 // a floor for an empty day, not a ceiling for a full one
	weekCardChars    = 44  // the card's own title, which wraps rather than elides

	// How much green a finished day takes. A day finished on GitHub is stated;
	// one only finished by counting drafts is a paler claim, because it is one.
	WeekDoneTint  = 0.22
	WeekDraftTint = 0.10

	// How long a Copy button says "Copied" before going back to its own label.
	CopiedFlash = 1500 * time.Millisecond

	// The new weekday shifts and weekend set payment start on the same Monday.
	supportChangeDate = "2026-11-30"
)

// WeekdaySupportMinutes returns the length of one rota slot on the work date.
func (cfg Config) WeekdaySupportMinutes(date string) int {
	if date < supportChangeDate {
		if cfg.WeekdaySupportMins > 0 {
			return cfg.WeekdaySupportMins
		}
		return 180
	}
	if cfg.WeekdayMinsFromNov30 > 0 {
		return cfg.WeekdayMinsFromNov30
	}
	return 270 // 09:00–13:30 or 13:30–18:00
}

// WorkDate is the calendar date at the given instant in Malaysia.
func WorkDate(t time.Time) string {
	return t.In(MalaysiaTime).Format(time.DateOnly)
}

// WeekStartOf is the Monday of the week a date falls in.
func WeekStartOf(date string) string {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(date))
	if err != nil {
		t = time.Now().In(MalaysiaTime)
	}
	off := (int(t.Weekday()) + 6) % 7 // Sunday is 0 in Go, and last here
	return t.AddDate(0, 0, -off).Format("2006-01-02")
}
