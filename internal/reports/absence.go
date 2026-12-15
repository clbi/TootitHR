package reports

import (
	"cmp"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/clbi/tootithr/internal/absence"
	"github.com/clbi/tootithr/internal/db/dbq"
)

// Repeated short sick leave: six or more sick periods in twelve months is
// the usual signal for a rehabilitation talk.
const repeatedSickPeriods = 6

// longSickDays is the calendar length from which a sick leave counts as
// long (from day 15 the Swedish Social Insurance Agency pays).
const longSickDays = 15

// absenceSpan is the part of an absence inside a period, in working days.
type absenceSpan struct {
	from, to time.Time
	// workDays in the span, and days weighted by extent (half days 0.5).
	workDays int
	days     float64
	open     bool // no end date yet
}

// clip returns the part of a inside [from, to]. An open absence runs to
// today. ok is false when nothing is left.
func clip(a dbq.ReportAbsencesRow, from, to, today time.Time) (absenceSpan, bool) {
	s, _ := dateOf(a.StartDate)
	e, hasEnd := dateOf(a.EndDate)
	if !hasEnd {
		e = today
	}
	if s.Before(from) {
		s = from
	}
	if e.After(to) {
		e = to
	}
	if e.Before(s) {
		return absenceSpan{}, false
	}
	n := absence.WorkDays(s, e)
	return absenceSpan{from: s, to: e, workDays: n, days: float64(n) * float64(a.Extent) / 100, open: !hasEnd}, true
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }

// KindDays is the absence of one kind in a period.
type KindDays struct {
	Kind    string  `json:"kind"`
	Label   string  `json:"label"`
	Days    float64 `json:"days"`
	People  int     `json:"people"`
	Periods int     `json:"periods"`
}

// UnitSickness is the sick leave of the employees of one unit.
type UnitSickness struct {
	Key           string   `json:"key"`
	Label         string   `json:"label"`
	Employees     int      `json:"employees"`
	SickDays      float64  `json:"sickDays"`
	SickPercent   *float64 `json:"sickPercent"`
	AvailableDays int      `json:"availableDays"`
}

// SickFlag is a person to follow up for rehabilitation.
type SickFlag struct {
	PersonID string `json:"personId"`
	Name     string `json:"name"`
	Unit     string `json:"unit"`
	// Periods of sick leave in the twelve months up to To.
	Periods int `json:"periods"`
	// OngoingSince is set when the person is on sick leave of at least 15
	// calendar days that has not ended.
	OngoingSince string `json:"ongoingSince,omitempty"`
}

// AbsenceReport is the absence of a group of people in a period.
type AbsenceReport struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Scope string `json:"scope"`
	// WorkDays are the working days in the period.
	WorkDays int        `json:"workDays"`
	ByKind   []KindDays `json:"byKind"`
	// Sick leave (sick, not VAB) of employees as a share of the working
	// days they were employed in the period. Null when there were none.
	SickPercent *float64       `json:"sickPercent"`
	SickByUnit  []UnitSickness `json:"sickByUnit"`
	FollowUp    []SickFlag     `json:"followUp"`
	// AbsentToday is the number of people away today (any kind).
	AbsentToday   int `json:"absentToday"`
	AvailableDays int `json:"availableDays"`
}

// availableDays are the working days in [from, to] that p is employed.
func availableDays(p dbq.ReportPeopleRow, from, to time.Time) int {
	if s, ok := dateOf(p.StartDate); ok && s.After(from) {
		from = s
	}
	if e, ok := dateOf(p.EndDate); ok && e.Before(to) {
		to = e
	}
	if to.Before(from) {
		return 0
	}
	return absence.WorkDays(from, to)
}

func percent(part float64, whole int) *float64 {
	if whole == 0 {
		return nil
	}
	p := round1(part / float64(whole) * 100)
	return &p
}

// ComputeAbsence reports the absence of people in [from, to]. absences
// must cover the twelve months up to to as well, for the follow-up list.
func ComputeAbsence(people []dbq.ReportPeopleRow, absences []dbq.ReportAbsencesRow, from, to, today time.Time, scope string) AbsenceReport {
	from, to, today = day(from), day(to), day(today)
	r := AbsenceReport{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), Scope: scope, WorkDays: absence.WorkDays(from, to), ByKind: []KindDays{}, SickByUnit: []UnitSickness{}, FollowUp: []SickFlag{}}
	byID := make(map[uuid.UUID]dbq.ReportPeopleRow, len(people))
	for _, p := range people {
		byID[p.ID] = p
	}

	type kindAcc struct {
		days    float64
		periods int
		people  map[uuid.UUID]bool
	}
	kinds := map[string]*kindAcc{}
	sickByPerson := map[uuid.UUID]float64{}
	periods12m := map[uuid.UUID]int{}
	ongoing := map[uuid.UUID]time.Time{}
	absentToday := map[uuid.UUID]bool{}
	yearStart := to.AddDate(-1, 0, 1)
	for _, a := range absences {
		p, ok := byID[a.PersonID]
		if !ok {
			continue
		}
		if a.Kind == "sick" {
			if s, ok := dateOf(a.StartDate); ok && !s.Before(yearStart) && !s.After(to) {
				periods12m[p.ID]++
			}
			if s, _ := dateOf(a.StartDate); !a.EndDate.Valid && !s.After(today) && today.Sub(s) >= (longSickDays-1)*24*time.Hour {
				ongoing[p.ID] = s
			}
		}
		if s, _ := dateOf(a.StartDate); !s.After(today) {
			if e, ok := dateOf(a.EndDate); !ok || !e.Before(today) {
				absentToday[p.ID] = true
			}
		}
		span, ok := clip(a, from, to, today)
		if !ok || span.days == 0 {
			continue
		}
		k := kinds[a.Kind]
		if k == nil {
			k = &kindAcc{people: map[uuid.UUID]bool{}}
			kinds[a.Kind] = k
		}
		k.days += span.days
		k.periods++
		k.people[p.ID] = true
		if a.Kind == "sick" && p.EmploymentType != "consultant" {
			sickByPerson[p.ID] += span.days
		}
	}
	for _, kind := range absence.Kinds {
		if k := kinds[kind.Code]; k != nil {
			r.ByKind = append(r.ByKind, KindDays{Kind: kind.Code, Label: kind.Name, Days: round1(k.days), People: len(k.people), Periods: k.periods})
		}
	}

	units := map[string]*UnitSickness{}
	var sickTotal float64
	for _, p := range people {
		if p.EmploymentType == "consultant" {
			continue
		}
		avail := availableDays(p, from, to)
		if avail == 0 {
			continue
		}
		key, label := "", noUnit
		if p.OrgUnitID.Valid {
			key, label = p.OrgUnitID.UUID.String(), p.UnitName
		}
		u := units[key]
		if u == nil {
			u = &UnitSickness{Key: key, Label: label}
			units[key] = u
		}
		u.Employees++
		u.AvailableDays += avail
		u.SickDays += sickByPerson[p.ID]
		r.AvailableDays += avail
		sickTotal += sickByPerson[p.ID]
	}
	r.SickPercent = percent(sickTotal, r.AvailableDays)
	for _, u := range units {
		u.SickDays = round1(u.SickDays)
		u.SickPercent = percent(u.SickDays, u.AvailableDays)
		r.SickByUnit = append(r.SickByUnit, *u)
	}
	slices.SortFunc(r.SickByUnit, func(a, b UnitSickness) int {
		return cmp.Or(cmp.Compare(b.SickDays, a.SickDays), cmp.Compare(a.Label, b.Label))
	})

	for _, p := range people {
		n, since := periods12m[p.ID], ongoing[p.ID]
		if n < repeatedSickPeriods && since.IsZero() {
			continue
		}
		f := SickFlag{PersonID: p.ID.String(), Name: fullName(p), Unit: p.UnitName, Periods: n}
		if !since.IsZero() {
			f.OngoingSince = since.Format(time.DateOnly)
		}
		r.FollowUp = append(r.FollowUp, f)
	}
	slices.SortFunc(r.FollowUp, func(a, b SickFlag) int { return cmp.Or(cmp.Compare(b.Periods, a.Periods), cmp.Compare(a.Name, b.Name)) })
	r.AbsentToday = len(absentToday)
	return r
}

// AbsenceTable is one row per absence in the month for payroll: who, what,
// which days and how many working days, weighted by extent. Notes are
// never exported (sick leave and VAB notes are health related).
func AbsenceTable(people []dbq.ReportPeopleRow, ids map[uuid.UUID]dbq.PayrollIdentityRow, absences []dbq.ReportAbsencesRow, month, today time.Time, consultants bool) Table {
	from := day(month)
	to := from.AddDate(0, 1, -1)
	t := Table{
		Sheet:   "Frånvaro " + from.Format("2006-01"),
		Columns: []string{"Anställningsnummer", "Personnummer", "Förnamn", "Efternamn", "Avdelning", "Frånvarotyp", "Från", "Till", "Omfattning %", "Arbetsdagar", "Frånvarodagar", "Pågår"},
		Rows:    [][]any{},
	}
	byID := make(map[uuid.UUID]dbq.ReportPeopleRow, len(people))
	for _, p := range people {
		byID[p.ID] = p
	}
	for _, a := range absences {
		p, ok := byID[a.PersonID]
		if !ok || !consultants && p.EmploymentType == "consultant" {
			continue
		}
		span, ok := clip(a, from, to, today)
		if !ok || span.workDays == 0 {
			continue
		}
		label := a.Kind
		if k, ok := absence.KindByCode(a.Kind); ok {
			label = k.Name
		}
		open := ""
		if span.open {
			open = "Ja"
		}
		id := ids[p.ID]
		t.Rows = append(t.Rows, []any{id.EmployeeNumber, id.PersonalNumber, p.FirstName, p.LastName, p.UnitName, label, span.from, span.to, int(a.Extent), span.workDays, span.days, open})
	}
	slices.SortStableFunc(t.Rows, func(a, b []any) int {
		return cmp.Or(cmp.Compare(a[3].(string), b[3].(string)), cmp.Compare(a[2].(string), b[2].(string)), a[6].(time.Time).Compare(b[6].(time.Time)))
	})
	return t
}
