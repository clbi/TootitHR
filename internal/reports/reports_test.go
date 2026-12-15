package reports

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/clbi/tootithr/internal/absence"
	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/testdb"
)

func date(s string) pgtype.Date {
	if s == "" {
		return pgtype.Date{}
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return pgtype.Date{Time: t, Valid: true}
}

func person(first, typ, start, end string) dbq.ReportPeopleRow {
	return dbq.ReportPeopleRow{ID: uuid.New(), FirstName: first, LastName: "Test", Email: strings.ToLower(first) + "@example.com", EmploymentType: typ, StartDate: date(start), EndDate: date(end)}
}

func TestComputeHeadcount(t *testing.T) {
	unit := uuid.New()
	inUnit := func(p dbq.ReportPeopleRow) dbq.ReportPeopleRow {
		p.OrgUnitID = uuid.NullUUID{UUID: unit, Valid: true}
		p.UnitName = "Utveckling"
		return p
	}
	people := []dbq.ReportPeopleRow{
		inUnit(person("Ada", "permanent", "2020-01-01", "")),
		inUnit(person("Bo", "permanent", "2026-03-01", "")),    // joined this year
		person("Cy", "consultant", "2026-06-01", "2027-06-30"), // consultant
		person("Di", "permanent", "2019-01-01", "2026-05-31"),  // left
		person("Ek", "fixed_term", "2025-01-01", "2026-12-15"), // last day today: still here
		person("Fi", "probation", "2026-12-20", ""),            // starts soon
		person("Gu", "permanent", "", ""),                      // no dates: counts
		person("Hj", "consultant", "2024-01-01", "2025-11-30"), // left before the period
	}
	h := ComputeHeadcount(people, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC), "company")
	if h.Total != 5 || h.Employees != 4 || h.Consultants != 1 {
		t.Errorf("total %d employees %d consultants %d", h.Total, h.Employees, h.Consultants)
	}
	if h.Joined12m != 2 || h.Left12m != 1 {
		t.Errorf("joined %d left %d", h.Joined12m, h.Left12m)
	}
	// Employees a year ago: Ada, Di, Ek, Gu = 4; today 4; one left: 25 %.
	if h.TurnoverPercent == nil || *h.TurnoverPercent != 25 {
		t.Errorf("turnover %v", h.TurnoverPercent)
	}
	if len(h.UpcomingStarts) != 1 || h.UpcomingStarts[0].Name != "Fi Test" || h.UpcomingStarts[0].Date != "2026-12-20" {
		t.Errorf("starts %+v", h.UpcomingStarts)
	}
	if len(h.UpcomingEnds) != 1 || h.UpcomingEnds[0].Name != "Ek Test" {
		t.Errorf("ends %+v", h.UpcomingEnds)
	}
	if len(h.ByUnit) != 2 || h.ByUnit[0].Count != 3 || h.ByUnit[0].Label != noUnit || h.ByUnit[1].Label != "Utveckling" {
		t.Errorf("units %+v", h.ByUnit)
	}
	if h.ByEmploymentType[0].Key != "permanent" || h.ByEmploymentType[0].Count != 3 || h.ByEmploymentType[0].Label != "Tillsvidare" {
		t.Errorf("types %+v", h.ByEmploymentType)
	}
	if empty := ComputeHeadcount(nil, time.Now(), "team"); empty.TurnoverPercent != nil || empty.ByUnit == nil {
		t.Errorf("empty %+v", empty)
	}
}

func TestNewColleagues(t *testing.T) {
	got := NewColleagues([]dbq.ReportPeopleRow{
		person("Old", "permanent", "2026-10-01", ""),
		person("New", "permanent", "2026-12-01", ""),
		person("Soon", "permanent", "2026-12-20", ""),
		person("Gone", "consultant", "2026-11-20", "2026-12-10"),
		person("Later", "permanent", "2027-03-01", ""),
	}, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	if len(got) != 2 || got[0].Name != "New Test" || got[1].Name != "Soon Test" {
		t.Errorf("%+v", got)
	}
}

func TestStaffTable(t *testing.T) {
	all := []dbq.ReportPeopleRow{
		person("Ada", "permanent", "2020-01-01", ""),
		person("Bo", "permanent", "2026-12-10", ""),
		person("Cy", "consultant", "2026-01-01", ""),
		person("Di", "permanent", "2019-01-01", "2026-12-31"),
		person("Ek", "permanent", "2019-01-01", "2026-11-30"),
		person("Fi", "hourly", "2027-01-01", ""),
	}
	month := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	ids := map[uuid.UUID]dbq.PayrollIdentityRow{all[0].ID: {ID: all[0].ID, EmployeeNumber: "1001", PersonalNumber: "19800101-0000"}}
	absences := []dbq.ReportAbsencesRow{
		{PersonID: all[0].ID, Kind: "vacation", StartDate: date("2026-11-30"), EndDate: date("2026-12-04"), Extent: 100}, // 4 days in December
		{PersonID: all[0].ID, Kind: "vab", StartDate: date("2026-12-07"), EndDate: date("2026-12-07"), Extent: 50},
		{PersonID: all[3].ID, Kind: "sick", StartDate: date("2026-12-14"), Extent: 100}, // open: to today, the 15th
	}
	d := exportData{people: all, ids: ids, absences: absences, month: month, today: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)}
	tab := StaffTable(d, false)
	var names, events []string
	for _, r := range tab.Rows {
		names = append(names, r[2].(string))
		events = append(events, r[11].(string))
	}
	if strings.Join(names, ",") != "Ada,Bo,Di" || strings.Join(events, ",") != ",Börjar,Slutar" {
		t.Errorf("%v %v", names, events)
	}
	ada, di := tab.Rows[0], tab.Rows[2]
	col := func(name string) int { return slices.Index(tab.Columns, name) }
	if ada[0] != "1001" || ada[1] != "19800101-0000" || ada[col("Semester (dagar)")] != 4.0 || ada[col("Vård av barn (VAB) (dagar)")] != 0.5 || ada[col("Sjukfrånvaro (dagar)")] != nil {
		t.Errorf("ada %v", ada)
	}
	if di[0] != "" || di[col("Sjukfrånvaro (dagar)")] != 2.0 {
		t.Errorf("di %v", di)
	}
	if n := len(StaffTable(d, true).Rows); n != 4 {
		t.Errorf("with consultants: %d rows", n)
	}
}

func TestCSV(t *testing.T) {
	var b bytes.Buffer
	tab := Table{Columns: []string{"Namn", "Tal", "Datum"}, Rows: [][]any{{"=cmd()", 1.5, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)}, {"Åsa; \"Å\"", 3, nil}}}
	if err := tab.WriteCSV(&b); err != nil {
		t.Fatal(err)
	}
	want := "\xef\xbb\xbfNamn;Tal;Datum\r\n'=cmd();1,5;2026-01-02\r\n\"Åsa; \"\"Å\"\"\";3;\r\n"
	if b.String() != want {
		t.Errorf("%q", b.String())
	}
}

func TestXLSX(t *testing.T) {
	var b bytes.Buffer
	tab := Table{Sheet: "Personal: 2026/12", Columns: []string{"Namn", "Start"}, Rows: [][]any{{"A & <B>", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}, {nil, 7}}}
	if err := tab.WriteXLSX(&b); err != nil {
		t.Fatal(err)
	}
	sheet := unzip(t, b.Bytes(), "xl/worksheets/sheet1.xml")
	for _, want := range []string{`<c r="A2" t="inlineStr"><is><t xml:space="preserve">A &amp; &lt;B&gt;</t></is></c>`, `<c r="B2" s="2"><v>46357</v></c>`, `<c r="B3"><v>7</v></c>`, `s="1"`} {
		if !strings.Contains(sheet, want) {
			t.Errorf("sheet lacks %s:\n%s", want, sheet)
		}
	}
	if wb := unzip(t, b.Bytes(), "xl/workbook.xml"); !strings.Contains(wb, `name="Personal 202612"`) {
		t.Errorf("workbook %s", wb)
	}
	if colName(0) != "A" || colName(25) != "Z" || colName(26) != "AA" || colName(701) != "ZZ" || colName(702) != "AAA" {
		t.Error("colName")
	}
}

func unzip(t *testing.T, b []byte, name string) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(f)
	return string(data)
}

type router map[string]http.HandlerFunc

func (r router) HandleAPI(pattern string, h http.HandlerFunc) { r[pattern] = h }

func TestHandlers(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	q := dbq.New(pool)
	add := func(email string, manager *dbq.Person, start string) dbq.Person {
		t.Helper()
		var m uuid.NullUUID
		if manager != nil {
			m = uuid.NullUUID{UUID: manager.ID, Valid: true}
		}
		p, err := q.InsertPerson(ctx, dbq.InsertPersonParams{Email: email, FirstName: strings.Split(email, "@")[0], EmploymentType: "permanent", ManagerID: m, StartDate: date(start)})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	ceo := add("ceo@example.com", nil, "2020-01-01")
	boss := add("boss@example.com", &ceo, "2020-01-01")
	add("ada@example.com", &boss, "2026-12-01")
	ada2 := add("bob@example.com", &boss, "2021-01-01")
	add("dev@example.com", &ada2, "2022-01-01")

	user := func(email string, hr bool) dbq.User {
		u, err := q.CreateUser(ctx, dbq.CreateUserParams{Email: email, Name: email})
		if err != nil {
			t.Fatal(err)
		}
		u.IsHr = hr
		return u
	}
	hr, bossU, ada, outsider := user("hr@example.com", true), user("boss@example.com", false), user("ada@example.com", false), user("x@example.com", false)

	s := &service{pool: pool, log: nil, now: func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }}
	s.log = discard()
	rt := router{}
	s.routes(rt)
	call := func(pattern string, u dbq.User, query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/x?"+query, nil)
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{User: u}))
		rec := httptest.NewRecorder()
		rt[pattern](rec, req)
		return rec
	}
	headcount := func(u dbq.User) (int, Headcount) {
		rec := call("GET /api/v1/reports/headcount", u, "")
		var h Headcount
		_ = json.Unmarshal(rec.Body.Bytes(), &h)
		return rec.Code, h
	}

	if code, h := headcount(hr); code != 200 || h.Scope != "company" || h.Total != 5 {
		t.Errorf("hr: %d %+v", code, h)
	}
	if code, h := headcount(bossU); code != 200 || h.Scope != "team" || h.Total != 3 {
		t.Errorf("boss: %d %+v", code, h)
	}
	for _, u := range []dbq.User{ada, outsider} {
		if code, _ := headcount(u); code != http.StatusForbidden {
			t.Errorf("%s: %d", u.Email, code)
		}
	}
	if rec := call("GET /api/v1/reports/headcount", hr, "date=15/12"); rec.Code != 400 {
		t.Errorf("bad date: %d", rec.Code)
	}

	rec := call("GET /api/v1/reports/new-colleagues", outsider, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"ada"`) || strings.Contains(rec.Body.String(), "boss") {
		t.Errorf("new colleagues: %d %s", rec.Code, rec.Body)
	}

	if rec := call("GET /api/v1/reports/staff-export", bossU, ""); rec.Code != http.StatusForbidden {
		t.Errorf("export as manager: %d", rec.Code)
	}
	if rec := call("GET /api/v1/reports/staff-export", hr, "format=pdf"); rec.Code != 400 {
		t.Errorf("bad format: %d", rec.Code)
	}
	rec = call("GET /api/v1/reports/staff-export", hr, "format=csv&month=2026-12")
	if rec.Code != 200 || rec.Header().Get("Content-Disposition") != `attachment; filename="personal-2026-12.csv"` || strings.Count(rec.Body.String(), "\r\n") != 6 {
		t.Errorf("csv: %d %v %q", rec.Code, rec.Header(), rec.Body)
	}
	rec = call("GET /api/v1/reports/staff-export", hr, "")
	if rec.Code != 200 || !strings.Contains(unzip(t, rec.Body.Bytes(), "xl/workbook.xml"), "Personal 2026-12") {
		t.Errorf("xlsx: %d", rec.Code)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO absences (person_id, kind, start_date, end_date, status, note) VALUES
		($1, 'sick', '2026-12-14', NULL, 'reported', 'secret note'),
		($1, 'vacation', '2026-12-21', '2026-12-23', 'pending', '')`, ada2.ID); err != nil {
		t.Fatal(err)
	}
	absenceReport := func(u dbq.User, query string) (int, AbsenceReport) {
		rec := call("GET /api/v1/reports/absence", u, query)
		var a AbsenceReport
		_ = json.Unmarshal(rec.Body.Bytes(), &a)
		return rec.Code, a
	}
	if code, a := absenceReport(hr, ""); code != 200 || a.From != "2026-01-01" || a.To != "2026-12-15" || a.AbsentToday != 1 || len(a.ByKind) != 1 || a.ByKind[0].Days != 2 {
		t.Errorf("hr absence: %d %+v", code, a)
	}
	if code, a := absenceReport(bossU, "from=2026-12-01&to=2026-12-31"); code != 200 || a.Scope != "team" || a.AbsentToday != 1 {
		t.Errorf("boss absence: %d %+v", code, a)
	}
	if code, _ := absenceReport(ada, ""); code != http.StatusForbidden {
		t.Errorf("ada absence: %d", code)
	}
	if code, _ := absenceReport(hr, "from=2026-12-01&to=2026-11-01"); code != 400 {
		t.Errorf("backwards period: %d", code)
	}
	if rec := call("GET /api/v1/reports/absence-export", bossU, ""); rec.Code != http.StatusForbidden {
		t.Errorf("absence export as manager: %d", rec.Code)
	}
	rec = call("GET /api/v1/reports/absence-export", hr, "format=csv")
	if rec.Code != 200 || rec.Header().Get("Content-Disposition") != `attachment; filename="franvaro-2026-12.csv"` || !strings.Contains(rec.Body.String(), "Sjukfrånvaro;2026-12-14;2026-12-15;100;2;2;Ja") || strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "Semester") {
		t.Errorf("absence csv: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}

	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_log WHERE action = 'report.export' AND actor_id = $1", hr.ID).Scan(&n); err != nil || n != 3 {
		t.Errorf("audit: %d %v", n, err)
	}
}

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

func TestComputeAbsence(t *testing.T) {
	ada := person("Ada", "permanent", "2020-01-01", "")
	bo := person("Bo", "consultant", "2020-01-01", "")
	cy := person("Cy", "permanent", "2026-11-01", "")
	var absences []dbq.ReportAbsencesRow
	sickDays := []string{"2026-02-03", "2026-03-03", "2026-04-14", "2026-05-05", "2026-09-08", "2026-10-06"}
	for _, d := range sickDays {
		if !absence.IsWorkDay(date(d).Time) {
			t.Fatalf("%s is not a working day", d)
		}
		absences = append(absences, dbq.ReportAbsencesRow{PersonID: ada.ID, Kind: "sick", StartDate: date(d), EndDate: date(d), Extent: 100})
	}
	absences = append(absences,
		dbq.ReportAbsencesRow{PersonID: cy.ID, Kind: "sick", StartDate: date("2026-11-30"), Extent: 100},
		dbq.ReportAbsencesRow{PersonID: bo.ID, Kind: "sick", StartDate: date("2026-06-02"), EndDate: date("2026-06-03"), Extent: 100},
		dbq.ReportAbsencesRow{PersonID: ada.ID, Kind: "vacation", StartDate: date("2026-07-06"), EndDate: date("2026-07-10"), Extent: 50},
		dbq.ReportAbsencesRow{PersonID: uuid.New(), Kind: "sick", StartDate: date("2026-06-02"), EndDate: date("2026-06-03"), Extent: 100}, // outside the scope
	)
	from, to := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	r := ComputeAbsence([]dbq.ReportPeopleRow{ada, bo, cy}, absences, from, to, to, "company")

	cySick := absence.WorkDays(date("2026-11-30").Time, to)
	if len(r.ByKind) != 2 || r.ByKind[0].Kind != "vacation" || r.ByKind[0].Days != 2.5 || r.ByKind[1].Kind != "sick" || r.ByKind[1].Periods != 8 || r.ByKind[1].People != 3 || r.ByKind[1].Days != float64(6+cySick+2) {
		t.Errorf("by kind %+v", r.ByKind)
	}
	avail := absence.WorkDays(from, to) + absence.WorkDays(date("2026-11-01").Time, to)
	if r.AvailableDays != avail || r.SickPercent == nil || *r.SickPercent != round1(float64(6+cySick)/float64(avail)*100) {
		t.Errorf("sick %v of %d (want %d)", r.SickPercent, r.AvailableDays, avail)
	}
	if len(r.FollowUp) != 2 || r.FollowUp[0].Name != "Ada Test" || r.FollowUp[0].Periods != 6 || r.FollowUp[1].OngoingSince != "2026-11-30" {
		t.Errorf("follow up %+v", r.FollowUp)
	}
	if r.AbsentToday != 1 || len(r.SickByUnit) != 1 || r.SickByUnit[0].Employees != 2 {
		t.Errorf("today %d units %+v", r.AbsentToday, r.SickByUnit)
	}
}

func TestAbsenceTable(t *testing.T) {
	ada := person("Ada", "permanent", "2020-01-01", "")
	bo := person("Bo", "consultant", "2020-01-01", "")
	ids := map[uuid.UUID]dbq.PayrollIdentityRow{ada.ID: {EmployeeNumber: "7"}}
	abs := []dbq.ReportAbsencesRow{
		{PersonID: ada.ID, Kind: "sick", StartDate: date("2026-12-14"), Extent: 100},
		{PersonID: ada.ID, Kind: "parental", StartDate: date("2026-11-02"), EndDate: date("2026-12-31"), Extent: 25},
		{PersonID: ada.ID, Kind: "vacation", StartDate: date("2026-12-24"), EndDate: date("2026-12-26"), Extent: 100}, // holidays only
		{PersonID: bo.ID, Kind: "vab", StartDate: date("2026-12-01"), EndDate: date("2026-12-01"), Extent: 100},
	}
	month, today := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	tab := AbsenceTable([]dbq.ReportPeopleRow{ada, bo}, ids, abs, month, today, false)
	if len(tab.Rows) != 2 {
		t.Fatalf("%v", tab.Rows)
	}
	parental, sick := tab.Rows[0], tab.Rows[1]
	if parental[5] != "Föräldraledighet" || parental[6].(time.Time).Day() != 1 || parental[7].(time.Time).Day() != 31 || parental[8] != 25 || parental[10] != float64(parental[9].(int))/4 {
		t.Errorf("parental %v", parental)
	}
	if sick[0] != "7" || sick[7].(time.Time).Day() != 15 || sick[9] != 2 || sick[11] != "Ja" {
		t.Errorf("sick %v", sick)
	}
	if n := len(AbsenceTable([]dbq.ReportPeopleRow{ada, bo}, ids, abs, month, today, true).Rows); n != 3 {
		t.Errorf("with consultants %d", n)
	}
}
