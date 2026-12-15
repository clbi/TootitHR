package absence

import (
	"fmt"
	"sync"
	"time"
)

// Dates are civil dates, held as midnight UTC.

const dateLayout = "2006-01-02"

// ParseDate parses YYYY-MM-DD.
func ParseDate(s string) (time.Time, error) {
	d, err := time.Parse(dateLayout, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("use the form YYYY-MM-DD")
	}
	return d, nil
}

// Day returns the civil date of t in loc, as midnight UTC.
func Day(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// easter returns Easter Sunday of year y (anonymous Gregorian algorithm).
func easter(y int) time.Time {
	a := y % 19
	b, c := y/100, y%100
	d, e := b/4, b%4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i, k := c/4, c%4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	month := (h + l - 7*m + 114) / 31
	day := (h+l-7*m+114)%31 + 1
	return date(y, time.Month(month), day)
}

// Holidays returns the days in year y that are not working days although
// they fall on a weekday or Saturday: the Swedish public holidays, and
// Midsummer Eve, Christmas Eve and New Year's Eve, which are days off under
// most agreements. Names are Swedish, as shown in the calendar.
func Holidays(y int) map[time.Time]string {
	e := easter(y)
	h := map[time.Time]string{
		date(y, 1, 1):       "Nyårsdagen",
		date(y, 1, 6):       "Trettondedag jul",
		e.AddDate(0, 0, -2): "Långfredagen",
		e:                   "Påskdagen",
		e.AddDate(0, 0, 1):  "Annandag påsk",
		date(y, 5, 1):       "Första maj",
		e.AddDate(0, 0, 39): "Kristi himmelsfärdsdag",
		e.AddDate(0, 0, 49): "Pingstdagen",
		date(y, 6, 6):       "Sveriges nationaldag",
		date(y, 12, 24):     "Julafton",
		date(y, 12, 25):     "Juldagen",
		date(y, 12, 26):     "Annandag jul",
		date(y, 12, 31):     "Nyårsafton",
	}
	// Midsummer Day is the Saturday between 20 and 26 June; All Saints'
	// Day the Saturday between 31 October and 6 November.
	for d := date(y, 6, 20); ; d = d.AddDate(0, 0, 1) {
		if d.Weekday() == time.Saturday {
			h[d.AddDate(0, 0, -1)] = "Midsommarafton"
			h[d] = "Midsommardagen"
			break
		}
	}
	for d := date(y, 10, 31); ; d = d.AddDate(0, 0, 1) {
		if d.Weekday() == time.Saturday {
			h[d] = "Alla helgons dag"
			break
		}
	}
	return h
}

var (
	holidayMu    sync.Mutex
	holidayCache = map[int]map[time.Time]string{}
)

func holiday(d time.Time) bool {
	holidayMu.Lock()
	h, ok := holidayCache[d.Year()]
	if !ok {
		h = Holidays(d.Year())
		holidayCache[d.Year()] = h
	}
	holidayMu.Unlock()
	_, ok = h[d]
	return ok
}

// IsWorkDay reports whether d is a working day: Monday to Friday and not a
// holiday.
func IsWorkDay(d time.Time) bool {
	wd := d.Weekday()
	return wd != time.Saturday && wd != time.Sunday && !holiday(d)
}

// WorkDays counts the working days from from to to, both included.
func WorkDays(from, to time.Time) int {
	n := 0
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		if IsWorkDay(d) {
			n++
		}
	}
	return n
}
