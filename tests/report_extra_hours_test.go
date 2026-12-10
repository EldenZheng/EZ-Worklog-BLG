package tests

import (
	"testing"

	"worklog/internal/shared/backend"
)

// Hours past 8 add half a day for every full 4, counted up to the 15h cap
// (blg-intranet#7373, 4 Dec 2026).
func TestExtraHoursCountInHalfDaySteps(t *testing.T) {
	for _, tc := range []struct {
		minutes int
		days    float64
	}{
		{240, 0}, {480, 0}, {600, 0}, {719, 0}, {720, 0.5}, {900, 0.5}, {1000, 0.5},
	} {
		if got := backend.ExtraDays(tc.minutes); got != tc.days {
			t.Fatalf("ExtraDays(%d) = %v, want %v", tc.minutes, got, tc.days)
		}
	}
}

// Only the period's five highest days count past 480, and the SOP's fee cap
// is not applied: pay above it is claimed from the management.
func TestExtraHoursTopFiveDaysWithoutFeeCap(t *testing.T) {
	cfg := backend.Config{BaseSalary: 2100}
	totals := map[string]int{}
	for _, d := range []string{"2026-11-23", "2026-11-24", "2026-11-25", "2026-11-26", "2026-11-27", "2026-11-30"} {
		totals[d] = 720
	}
	totals["2026-12-01"] = 900
	rep := backend.ReportFromTotals(cfg, totals)
	// 7 days, five of them adding half a day each.
	if rep.ExtraDays != 2.5 || rep.PayableDays != 9.5 || rep.Receivable != 950 {
		t.Fatalf("only the five highest days should count past 480: %+v", rep)
	}
	ranked := 0
	for _, x := range rep.Over {
		if x.Rank > 0 {
			ranked++
		}
		if x.Date == "2026-12-01" && x.Rank != 1 {
			t.Fatalf("the highest day should rank first: %+v", x)
		}
		// Ties go to the earlier date: the last 720 day is the one left out.
		if x.Date == "2026-11-30" && (x.Rank != 0 || x.ExtraDays != 0) {
			t.Fatalf("the sixth day should add nothing: %+v", x)
		}
	}
	if ranked != backend.ExtraDaysTop {
		t.Fatalf("%d days ranked, want %d", ranked, backend.ExtraDaysTop)
	}

	// 23 full days plus 2.5 extra is 25.5 days, paid in full.
	full := map[string]int{}
	for i := 1; i <= 23; i++ {
		day := "2026-10-" + string(rune('0'+i/10)) + string(rune('0'+i%10))
		full[day] = 480
		if i <= 5 {
			full[day] = 720
		}
	}
	uncapped := backend.ReportFromTotals(cfg, full)
	if uncapped.PayableDays != 25.5 || uncapped.Receivable != 2550 {
		t.Fatalf("the fee cap should not cut the pay: %+v", uncapped)
	}
}
