package backend

import (
	"slices"
	"testing"
)

func TestUnloggedCommitsOnUsesWorklogDate(t *testing.T) {
	original := Gh
	t.Cleanup(func() { Gh = original })
	Gh = func(args []string, _ ...string) (string, error) {
		if args[1] != "repos/work/app/commits" {
			return "", nil
		}
		if !slices.Contains(args, "since=2026-12-03T16:00:00Z") ||
			!slices.Contains(args, "until=2026-12-04T15:59:59Z") {
			return "", GhErr("wrong workday window: %v", args)
		}
		return `[
			{"sha":"1111111","date":"2026-12-03T15:59:59Z","message":"Previous workday"},
			{"sha":"2222222","date":"2026-12-03T16:00:00Z","message":"Unlogged"},
			{"sha":"2222222","date":"2026-12-03T16:00:00Z","message":"Duplicate"},
			{"sha":"3333333","date":"2026-12-04T15:00:00Z","message":"Logged"},
			{"sha":"4444444","date":"2026-12-04T15:00:00Z","message":"Ignored"},
			{"sha":"5555555","date":"2026-12-04T16:00:00Z","message":"Next workday"}
		]`, nil
	}
	store := NewStore(t.TempDir())
	if err := store.WriteRows([]Row{{"date": "2026-12-04", "refs": "work/app@3333333"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetIgnored("4444444", true); err != nil {
		t.Fatal(err)
	}
	cfg := Config{GithubAuthor: "tester", Repos: []string{"work/app"}}
	count, err := store.UnloggedCommitsOn(cfg, "2026-12-04")
	if err != nil || count != 1 {
		t.Fatalf("UnloggedCommitsOn = %d, %v; want one unlogged commit", count, err)
	}
}

// The reminder counts what Log Work shows as pending: unlogged commits over the
// look-back days, and saved entries up to the day not pushed yet. Pushed,
// legacy and later-dated entries are not owed tonight.
func TestPendingOnCountsLookbackCommitsAndUnpushedEntries(t *testing.T) {
	original := Gh
	t.Cleanup(func() { Gh = original })
	Gh = func(args []string, _ ...string) (string, error) {
		if args[1] != "repos/work/app/commits" {
			return "", nil
		}
		if !slices.Contains(args, "since=2026-12-01T16:00:00Z") ||
			!slices.Contains(args, "until=2026-12-04T15:59:59Z") {
			return "", GhErr("wrong look-back window: %v", args)
		}
		return `[
			{"sha":"1111111","date":"2026-12-02T03:00:00Z","message":"Two days back"},
			{"sha":"2222222","date":"2026-12-04T03:00:00Z","message":"Today"},
			{"sha":"3333333","date":"2026-12-04T04:00:00Z","message":"Logged"}
		]`, nil
	}
	store := NewStore(t.TempDir())
	if err := store.WriteRows([]Row{
		{"date": "2026-12-04", "refs": "work/app@3333333", "pushed_at": "2026-12-04T10:00:00"},
		{"date": "2026-12-04", "type": "codereview", "minutes": "30"},
		{"date": "2026-12-03", "type": "other", "minutes": "60"},
		{"date": "2026-12-02", "type": "other", "minutes": "60", "legacy": "1"},
		{"date": "2026-12-06", "type": "other", "minutes": "60"},
	}); err != nil {
		t.Fatal(err)
	}
	cfg := Config{GithubAuthor: "tester", Repos: []string{"work/app"}, LookbackDays: 3}
	got, err := store.PendingOn(cfg, "2026-12-04", true)
	want := PendingWork{Minutes: 30, Short: true, Drafts: 1, DraftMinutes: 30, Commits: 2, Entries: 2, EntryMinutes: 90}
	if err != nil || got != want {
		t.Fatalf("PendingOn = %+v, %v; want %+v", got, err, want)
	}
}

// A day at 480 is not short. A weekend day is short only once something is
// logged on it: an empty one is a day off.
func TestPendingOnShortOfTarget(t *testing.T) {
	original := Gh
	t.Cleanup(func() { Gh = original })
	Gh = func([]string, ...string) (string, error) { return "", nil }
	store := NewStore(t.TempDir())
	pushed := "2026-12-01T10:00:00"
	if err := store.WriteRows([]Row{
		{"date": "2026-12-03", "minutes": "300", "pushed_at": pushed},
		{"date": "2026-12-03", "minutes": "180", "pushed_at": pushed},
		{"date": "2026-12-06", "minutes": "120", "pushed_at": pushed},
	}); err != nil {
		t.Fatal(err)
	}
	cfg := Config{GithubAuthor: "tester", Repos: []string{"work/app"}}
	for _, tt := range []struct {
		day   string
		short bool
	}{
		{"2026-12-03", false}, // Thursday at 480
		{"2026-12-04", true},  // Friday with nothing
		{"2026-12-05", false}, // Saturday with nothing: a day off
		{"2026-12-06", true},  // Sunday with 120 logged
	} {
		got, err := store.PendingOn(cfg, tt.day, true)
		if err != nil || got.Short != tt.short {
			t.Errorf("PendingOn(%s) = %+v, %v; want Short %v", tt.day, got, err, tt.short)
		}
	}
}
