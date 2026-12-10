package backend

import (
	"os"
	"path/filepath"
	"testing"
)

// The export is due on the week's last day of work: Friday, or the Saturday
// or Sunday once anything is saved on it.
func TestLastWorkDay(t *testing.T) {
	for _, tt := range []struct {
		name  string
		dates []string
		want  string
	}{
		{"weekdays only", []string{"2026-11-30", "2026-12-04"}, "2026-12-04"},
		{"Saturday", []string{"2026-12-04", "2026-12-05"}, "2026-12-05"},
		{"Sunday", []string{"2026-12-06"}, "2026-12-06"},
		{"both weekend days", []string{"2026-12-05", "2026-12-06"}, "2026-12-06"},
		{"next week's Saturday", []string{"2026-12-12"}, "2026-12-04"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := NewStore(t.TempDir())
			var rows []Row
			for _, d := range tt.dates {
				rows = append(rows, Row{"date": d, "minutes": "60", "description": "work"})
			}
			if err := s.WriteRows(rows); err != nil {
				t.Fatal(err)
			}
			for _, day := range []string{"2026-11-30", "2026-12-03", "2026-12-06"} {
				if got, err := s.LastWorkDay(day); err != nil || got != tt.want {
					t.Errorf("LastWorkDay(%s) = %s, %v; want %s", day, got, err, tt.want)
				}
			}
		})
	}
}

// An export is kept until twelve newer weeks push it out.
func TestRecordWeekExport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "EZ-Worklog", "week-exports.json")
	old := WeekExportsPath
	WeekExportsPath = func() string { return path }
	t.Cleanup(func() { WeekExportsPath = old })
	dir := t.TempDir()
	if WeekExported(dir, "1999-01-04", "1999-01-10") {
		t.Fatal("nothing exported yet")
	}
	if err := RecordWeekExport("1999-01-04", "1999-01-10", 5, 300); err != nil {
		t.Fatal(err)
	}
	if !WeekExported(dir, "1999-01-04", "1999-01-10") || WeekExported(dir, "1999-01-11", "1999-01-17") {
		t.Fatal("only the recorded week is exported")
	}
	monday := "1999-01-11"
	for range keptWeekExports {
		if err := RecordWeekExport(monday, AddDays(monday, 6), 1, 60); err != nil {
			t.Fatal(err)
		}
		monday = AddDays(monday, 7)
	}
	if WeekExported(dir, "1999-01-04", "1999-01-10") {
		t.Fatal("the oldest week should be dropped")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
