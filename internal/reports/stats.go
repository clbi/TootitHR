package reports

import (
	"cmp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/clbi/tootithr/internal/db/dbq"
)

// Employment types in the order reports list them (people.employment_type).
var employmentTypes = []string{"permanent", "fixed_term", "probation", "hourly", "consultant"}

// day is a calendar date at midnight UTC; reports work in whole days.
func day(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }

func dateOf(d pgtype.Date) (time.Time, bool) {
	if !d.Valid {
		return time.Time{}, false
	}
	return day(d.Time), true
}

// activeOn reports whether p works for the company on day d: started (or
// no start date) and not yet ended (the end date is the last day).
func activeOn(p dbq.ReportPeopleRow, d time.Time) bool {
	if s, ok := dateOf(p.StartDate); ok && s.After(d) {
		return false
	}
	if e, ok := dateOf(p.EndDate); ok && e.Before(d) {
		return false
	}
	return true
}

// activeBetween reports whether p works for the company on some day in
// [from, to].
func activeBetween(p dbq.ReportPeopleRow, from, to time.Time) bool {
	if s, ok := dateOf(p.StartDate); ok && s.After(to) {
		return false
	}
	if e, ok := dateOf(p.EndDate); ok && e.Before(from) {
		return false
	}
	return true
}

func within(d pgtype.Date, from, to time.Time) bool {
	t, ok := dateOf(d)
	return ok && !t.Before(from) && !t.After(to)
}

// Count is a number of people for a key such as an employment type.
type Count struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// Change is a person who starts or ends in a period.
type Change struct {
	PersonID string `json:"personId"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	Unit     string `json:"unit"`
	Date     string `json:"date"`
}

// Headcount is the staff statistics of a group of people on a day.
type Headcount struct {
	AsOf  string `json:"asOf"`
	Scope string `json:"scope"` // company or team
	Total int    `json:"total"`
	// Employees and Consultants split Total.
	Employees        int     `json:"employees"`
	Consultants      int     `json:"consultants"`
	ByEmploymentType []Count `json:"byEmploymentType"`
	ByUnit           []Count `json:"byUnit"`
	// The last twelve months, up to and including AsOf.
	Joined12m int `json:"joined12m"`
	Left12m   int `json:"left12m"`
	// TurnoverPercent is employees (not consultants) who left in the last
	// twelve months, as a share of the average number of employees on the
	// first and last day of the period. Null when there were none.
	TurnoverPercent *float64 `json:"turnoverPercent"`
	// The next 30 days after AsOf.
	UpcomingStarts []Change `json:"upcomingStarts"`
	UpcomingEnds   []Change `json:"upcomingEnds"`
}

const noUnit = "Ingen avdelning"

var typeLabels = map[string]string{
	"permanent":  "Tillsvidare",
	"fixed_term": "Visstid",
	"probation":  "Provanställning",
	"hourly":     "Timanställd",
	"consultant": "Konsult",
}

func typeLabel(t string) string {
	if l, ok := typeLabels[t]; ok {
		return l
	}
	return t
}

func fullName(p dbq.ReportPeopleRow) string {
	switch {
	case p.FirstName != "" && p.LastName != "":
		return p.FirstName + " " + p.LastName
	case p.FirstName != "" || p.LastName != "":
		return p.FirstName + p.LastName
	}
	return p.Email
}

// ComputeHeadcount computes the statistics of people on day asOf.
func ComputeHeadcount(people []dbq.ReportPeopleRow, asOf time.Time, scope string) Headcount {
	asOf = day(asOf)
	h := Headcount{AsOf: asOf.Format(time.DateOnly), Scope: scope, ByEmploymentType: []Count{}, ByUnit: []Count{}, UpcomingStarts: []Change{}, UpcomingEnds: []Change{}}
	yearAgo := asOf.AddDate(-1, 0, 0)
	periodStart := yearAgo.AddDate(0, 0, 1)
	soon := asOf.AddDate(0, 0, 30)

	byType := map[string]int{}
	units := map[string]*Count{}
	employeesAtStart, employeesAtEnd, employeesLeft := 0, 0, 0
	for _, p := range people {
		consultant := p.EmploymentType == "consultant"
		if activeOn(p, asOf) {
			h.Total++
			if consultant {
				h.Consultants++
			} else {
				h.Employees++
				employeesAtEnd++
			}
			byType[p.EmploymentType]++
			key, label := "", noUnit
			if p.OrgUnitID.Valid {
				key, label = p.OrgUnitID.UUID.String(), p.UnitName
			}
			if units[key] == nil {
				units[key] = &Count{Key: key, Label: label}
			}
			units[key].Count++
		}
		if !consultant && activeOn(p, yearAgo) {
			employeesAtStart++
		}
		if within(p.StartDate, periodStart, asOf) {
			h.Joined12m++
		}
		if within(p.EndDate, yearAgo, asOf.AddDate(0, 0, -1)) {
			// Someone whose last day is today still works here.
			h.Left12m++
			if !consultant {
				employeesLeft++
			}
		}
		if within(p.StartDate, asOf.AddDate(0, 0, 1), soon) {
			h.UpcomingStarts = append(h.UpcomingStarts, change(p, p.StartDate))
		}
		if within(p.EndDate, asOf, soon) {
			h.UpcomingEnds = append(h.UpcomingEnds, change(p, p.EndDate))
		}
	}
	for _, t := range employmentTypes {
		if byType[t] > 0 {
			h.ByEmploymentType = append(h.ByEmploymentType, Count{Key: t, Label: typeLabel(t), Count: byType[t]})
		}
	}
	for _, c := range units {
		h.ByUnit = append(h.ByUnit, *c)
	}
	slices.SortFunc(h.ByUnit, func(a, b Count) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Label, b.Label))
	})
	byDate := func(a, b Change) int { return cmp.Or(cmp.Compare(a.Date, b.Date), cmp.Compare(a.Name, b.Name)) }
	slices.SortFunc(h.UpcomingStarts, byDate)
	slices.SortFunc(h.UpcomingEnds, byDate)
	if avg := float64(employeesAtStart+employeesAtEnd) / 2; avg > 0 {
		pct := float64(int(float64(employeesLeft)/avg*1000+0.5)) / 10
		h.TurnoverPercent = &pct
	}
	return h
}

func change(p dbq.ReportPeopleRow, d pgtype.Date) Change {
	t, _ := dateOf(d)
	return Change{PersonID: p.ID.String(), Name: fullName(p), Title: p.Title, Unit: p.UnitName, Date: t.Format(time.DateOnly)}
}

// NewColleagues are the people who started in the last 30 days or start
// in the next 30, earliest first. Only directory information.
func NewColleagues(people []dbq.ReportPeopleRow, today time.Time) []Change {
	today = day(today)
	out := []Change{}
	for _, p := range people {
		if e, ok := dateOf(p.EndDate); ok && e.Before(today) {
			continue
		}
		if within(p.StartDate, today.AddDate(0, 0, -30), today.AddDate(0, 0, 30)) {
			out = append(out, change(p, p.StartDate))
		}
	}
	slices.SortFunc(out, func(a, b Change) int { return cmp.Or(cmp.Compare(a.Date, b.Date), cmp.Compare(a.Name, b.Name)) })
	return out
}
