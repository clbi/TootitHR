package absence

import (
	"testing"
	"time"
)

func TestHolidays(t *testing.T) {
	h := Holidays(2026)
	for d, want := range map[string]string{
		"2026-04-03": "Långfredagen",
		"2026-04-06": "Annandag påsk",
		"2026-05-14": "Kristi himmelsfärdsdag",
		"2026-06-19": "Midsommarafton",
		"2026-10-31": "Alla helgons dag",
		"2026-12-24": "Julafton",
	} {
		day, _ := ParseDate(d)
		if h[day] != want {
			t.Errorf("%s = %q, want %q", d, h[day], want)
		}
	}
	if e := easter(2027); e.Format(dateLayout) != "2027-03-28" {
		t.Errorf("easter 2027 = %s", e.Format(dateLayout))
	}
}

func TestWorkDays(t *testing.T) {
	d := func(s string) time.Time {
		v, err := ParseDate(s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		from, to string
		want     int
	}{
		{"2026-12-14", "2026-12-18", 5},  // a plain week
		{"2026-12-19", "2026-12-20", 0},  // a weekend
		{"2026-12-21", "2027-01-08", 10}, // 15 weekdays; 24, 25, 31, 1 and 6 off
		{"2026-03-30", "2026-04-10", 8},  // Good Friday and Easter Monday off
		{"2026-06-15", "2026-06-19", 4},  // Midsummer Eve off
		{"2026-07-01", "2026-07-01", 1},  // one day
	} {
		if got := WorkDays(d(c.from), d(c.to)); got != c.want {
			t.Errorf("%s–%s: %d, want %d", c.from, c.to, got, c.want)
		}
	}
}
