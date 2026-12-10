package backend

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// A week is exported on Log List to be mailed on its last day of work. The
// Discord reminder asks after weeks that were not, so each export is kept,
// out of the data folder, beside the history archive.

// WeekExportRecord is one week's latest export.
type WeekExportRecord struct {
	To      string    `json:"to"`
	At      time.Time `json:"at"`
	Entries int       `json:"entries"`
	Minutes int       `json:"minutes"`
}

// keptWeekExports is how many weeks of exports are remembered.
const keptWeekExports = 12

var weekExportsMu sync.Mutex

// WeekExportsPath is where the exports are kept.
var WeekExportsPath = func() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base, _ = os.UserHomeDir()
	}
	return filepath.Join(base, "EZ-Worklog", "week-exports.json")
}

func readWeekExports() map[string]WeekExportRecord {
	out := map[string]WeekExportRecord{}
	if data, err := os.ReadFile(WeekExportsPath()); err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

// RecordWeekExport keeps that the week from..to was exported now with
// entries entries and minutes minutes.
func RecordWeekExport(from, to string, entries, minutes int) error {
	weekExportsMu.Lock()
	defer weekExportsMu.Unlock()
	records := readWeekExports()
	records[from] = WeekExportRecord{To: to, At: time.Now(), Entries: entries, Minutes: minutes}
	weeks := make([]string, 0, len(records))
	for week := range records {
		weeks = append(weeks, week)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(weeks)))
	for _, week := range weeks[min(len(weeks), keptWeekExports):] {
		delete(records, week)
	}
	data, err := json.Marshal(records)
	if err != nil {
		return err
	}
	path := WeekExportsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// WeekExported reports whether the week from..to was exported: kept by
// RecordWeekExport, or its file still in the folder exports go to, for a week
// exported before exports were kept.
func WeekExported(dataDir, from, to string) bool {
	weekExportsMu.Lock()
	_, kept := readWeekExports()[from]
	weekExportsMu.Unlock()
	if kept {
		return true
	}
	_, err := os.Stat(filepath.Join(DownloadsDir(dataDir), WeekExportName(from, to)))
	return err == nil
}

// WeekExportName is the file ExportWeek writes for the week from..to.
func WeekExportName(from, to string) string {
	return "worklog-" + from + "-to-" + to + ".tsv"
}

// LastWorkDay is the last day of work in the week holding day, the day its
// export is due: the Sunday when anything is saved on it, else the Saturday
// when anything is saved on that, else the Friday.
func (s *Store) LastWorkDay(day string) (string, error) {
	monday := WeekStartOf(day)
	saturday, sunday := AddDays(monday, 5), AddDays(monday, 6)
	rows, err := s.ReadRows()
	if err != nil {
		return AddDays(monday, 4), err
	}
	worked := map[string]bool{}
	for _, r := range rows {
		if r.Minutes() > 0 {
			worked[r["date"]] = true
		}
	}
	switch {
	case worked[sunday]:
		return sunday, nil
	case worked[saturday]:
		return saturday, nil
	}
	return AddDays(monday, 4), nil
}
