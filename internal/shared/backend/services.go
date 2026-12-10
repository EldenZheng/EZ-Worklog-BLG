package backend

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"
)

// ---- currency ----

// FetchRate reads today's exchange rate from a public API. A variable so the
// tests can stay offline.
var FetchRate = fetchRate

// CurrencyCode is a saved currency as the rate service spells it. "RM" is the
// salary label this app has always defaulted to; the code for it is MYR.
func CurrencyCode(currency string) string {
	code := strings.ToUpper(strings.TrimSpace(currency))
	if code == "RM" {
		return "MYR"
	}
	return code
}

func fetchRate(base, target string) (float64, error) {
	url := "https://open.er-api.com/v6/latest/" + base
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return 0, GhErr("Could not reach the rate service: %v", err)
	}
	defer resp.Body.Close()
	var data struct {
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return 0, GhErr("Could not reach the rate service: %v", err)
	}
	rate, ok := data.Rates[target]
	if !ok || rate == 0 {
		return 0, GhErr("No rate for %s->%s.", base, target)
	}
	return rate, nil
}

// ---- reporting ----

type dayEntry struct {
	Date    string
	Minutes int
	// A day past Target only: its place among the period's ExtraDaysTop
	// highest days (1 is the highest; 0 is outside them, and its time past
	// Target does not count), and the days that time adds.
	Rank      int
	ExtraDays float64
}

// Report mirrors the /api/report payload.
type Report struct {
	Currency        string
	DisplayCurrency string
	FxRate          float64
	FxUpdated       string
	BaseSalary      float64
	DailyRate       float64
	DaysLogged      int
	DaysComplete    int
	TotalMin        int
	PayableDays     float64 // days paid: each day up to Target, plus ExtraDays
	OvertimeMin     int
	ExtraDays       float64 // what time past Target adds, on the top days only
	Receivable      float64
	Totals          map[string]int
	Incomplete      []dayEntry
	Over            []dayEntry
	Unpushed        int
}

func dayTotals(rows []Row) map[string]int {
	t := map[string]int{}
	for _, r := range rows {
		t[r["date"]] += r.Minutes()
	}
	return t
}

func monthReport(cfg Config, month string, allRows []Row) Report {
	var monthRows []Row
	for _, r := range allRows {
		if strings.HasPrefix(r["date"], month) {
			monthRows = append(monthRows, r)
		}
	}
	rep := ReportFromTotals(cfg, dayTotals(monthRows))
	for _, r := range monthRows {
		if r["issue"] != "" && r["pushed_at"] == "" {
			rep.Unpushed++
		}
	}
	return rep
}

func round2(f float64) float64 {
	return float64(int64(f*100+0.5)) / 100
}

// WorkingDaysProgress counts Mon–Fri days in a payroll period and how many of
// them are already behind you.
//
// The total is the calendar's, not the pay divisor's: a 21st-to-20th window
// holds 21, 22 or 23 weekdays depending on where the weekends land, while the
// salary always divides by 21. A period running over is normal and is exactly
// what this is meant to show.
//
// Today counts as remaining, not as gone — there are still hours to log in it.
// Before the period opens nothing has gone; after it closes everything has, so
// a finished period reads n/n with zero left.
func WorkingDaysProgress(fromDate, toDate, asOf string) (gone, total int) {
	start, err1 := time.Parse("2006-01-02", fromDate)
	end, err2 := time.Parse("2006-01-02", toDate)
	if err1 != nil || err2 != nil || end.Before(start) {
		return 0, 0
	}
	now, err := time.Parse("2006-01-02", asOf)
	if err != nil {
		now = end.AddDate(0, 0, 1) // unreadable date: treat the period as closed
	}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		total++
		if d.Before(now) {
			gone++
		}
	}
	return gone, total
}

// CalendarDaysProgress includes weekends. Only finished calendar dates count
// as gone, matching workingDaysProgress: today remains available to log work.
func CalendarDaysProgress(fromDate, toDate, asOf string) (gone, total int) {
	start, err1 := time.Parse("2006-01-02", fromDate)
	end, err2 := time.Parse("2006-01-02", toDate)
	if err1 != nil || err2 != nil || end.Before(start) {
		return 0, 0
	}
	now, err := time.Parse("2006-01-02", asOf)
	if err != nil {
		now = end.AddDate(0, 0, 1)
	}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		total++
		if d.Before(now) {
			gone++
		}
	}
	return gone, total
}

// TotalsFromItems sums project worklog minutes per date for one month.
func TotalsFromItems(items []WorklogItem, month string) map[string]int {
	t := map[string]int{}
	for _, it := range items {
		if strings.HasPrefix(it.Date, month) {
			t[it.Date] += it.Minutes
		}
	}
	return t
}

// ReportFromTotals runs the pay math on a pre-aggregated day→minutes map.
//
// Each day pays up to Target. Time past it pays only on the period's
// ExtraDaysTop highest days, in half-day steps (ExtraDays). The SOP's fee cap
// is not applied: pay above it is claimed from the management.
func ReportFromTotals(cfg Config, totals map[string]int) Report {
	rate := cfg.BaseSalary / Divisor
	payable, totalMin, daysLogged, daysComplete, overtime := 0, 0, 0, 0, 0
	var incomplete, over []dayEntry
	for d, m := range totals {
		p := m
		if p > Target {
			p = Target
		}
		if p < 0 {
			p = 0
		}
		payable += p
		totalMin += m
		if m > 0 {
			daysLogged++
		}
		if m >= Target {
			daysComplete++
		}
		if m > Target {
			overtime += m - Target
			over = append(over, dayEntry{Date: d, Minutes: m})
		}
		if m > 0 && m < Target {
			incomplete = append(incomplete, dayEntry{Date: d, Minutes: m})
		}
	}
	sort.Slice(incomplete, func(i, j int) bool { return incomplete[i].Date < incomplete[j].Date })
	sort.Slice(over, func(i, j int) bool { return over[i].Date < over[j].Date })
	extra := claimExtraDays(over)
	payableDays := float64(payable)/Target + extra
	return Report{
		Currency: cfg.Currency, DisplayCurrency: cfg.DisplayCurrency,
		FxRate: cfg.FxRate, FxUpdated: cfg.FxUpdated,
		BaseSalary: cfg.BaseSalary, DailyRate: rate,
		DaysLogged: daysLogged, DaysComplete: daysComplete, TotalMin: totalMin,
		PayableDays: round2(payableDays), OvertimeMin: overtime,
		ExtraDays:  extra,
		Receivable: round2(payableDays * rate),
		Totals:     totals, Incomplete: incomplete, Over: over, Unpushed: 0,
	}
}

// Time past Target, as the Freelancer (Worklog Method) page and the decision
// on blg-intranet#7373 (4 Dec 2026) count it.
const (
	ExtraStep    = 240 // every full 4 hours past Target adds half a day
	ExtraDaysTop = 5   // only the period's five highest days count past Target
)

// ExtraDays is what a day's time past Target adds: half a day for every full
// ExtraStep, counted up to DayMax. 12h adds half a day; so does 15h, since the
// next step (16h) is past the cap.
func ExtraDays(minutes int) float64 {
	past := min(minutes, DayMax) - Target
	if past <= 0 {
		return 0
	}
	return float64(past/ExtraStep) * 0.5
}

// claimExtraDays marks the ExtraDaysTop days of over with the most time logged
// (the earlier date first on a tie) and what each adds, and returns the sum.
func claimExtraDays(over []dayEntry) float64 {
	ranked := make([]int, len(over))
	for i := range ranked {
		ranked[i] = i
	}
	sort.SliceStable(ranked, func(a, b int) bool {
		x, y := over[ranked[a]], over[ranked[b]]
		if x.Minutes != y.Minutes {
			return x.Minutes > y.Minutes
		}
		return x.Date < y.Date
	})
	total := 0.0
	for rank, i := range ranked[:min(len(ranked), ExtraDaysTop)] {
		over[i].Rank = rank + 1
		over[i].ExtraDays = ExtraDays(over[i].Minutes)
		total += over[i].ExtraDays
	}
	return total
}
