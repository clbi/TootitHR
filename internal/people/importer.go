package people

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/httpx"
)

const (
	maxImportBytes = 5 << 20
	maxImportRows  = 2000
)

// importColumns maps a normalised column heading to a PersonInput field,
// or to one of the special columns "name", "unit" and "manager".
var importColumns = map[string]string{
	"epost": "email", "email": "email", "mail": "email", "epostarbete": "email", "arbetsepost": "email",
	"förnamn": "firstName", "fornamn": "firstName", "firstname": "firstName",
	"efternamn": "lastName", "lastname": "lastName",
	"namn": "name", "name": "name", "fulltnamn": "name",
	"titel": "title", "befattning": "title", "roll": "title", "title": "title",
	"anställningsform": "employmentType", "anstallningsform": "employmentType", "employmenttype": "employmentType", "typ": "employmentType",
	"avdelning": "unit", "team": "unit", "enhet": "unit", "unit": "unit", "department": "unit",
	"chef": "manager", "chefensepost": "manager", "chefepost": "manager", "manager": "manager", "manageremail": "manager",
	"startdatum": "startDate", "anställd": "startDate", "anställningsdatum": "startDate", "startdate": "startDate",
	"slutdatum": "endDate", "enddate": "endDate",
	"telefon": "workPhone", "telefonarbete": "workPhone", "arbetstelefon": "workPhone", "mobil": "workPhone", "workphone": "workPhone", "phone": "workPhone",
	"kontor": "location", "kontorort": "location", "arbetsort": "location", "plats": "location", "location": "location",
	"anställningsnummer": "employeeNumber", "anstnr": "employeeNumber", "anställningsnr": "employeeNumber", "employeenumber": "employeeNumber",
	"konsultbolag": "company", "bolag": "company", "företag": "company", "company": "company",
	"anhörig": "emergencyContact", "anhöriga": "emergencyContact", "nödkontakt": "emergencyContact", "emergencycontact": "emergencyContact",
	"personnummer": "personalNumber", "personnr": "personalNumber", "personalnumber": "personalNumber",
	"födelsedatum": "birthDate", "birthdate": "birthDate",
	"privatepost": "privateEmail", "privateemail": "privateEmail",
	"privattelefon": "privatePhone", "privatephone": "privatePhone",
	"adress": "streetAddress", "gatuadress": "streetAddress", "streetaddress": "streetAddress", "address": "streetAddress",
	"postnummer": "postalCode", "postnr": "postalCode", "postalcode": "postalCode",
	"postort": "city", "ort": "city", "stad": "city", "city": "city",
	"bankkonto": "bankAccount", "kontonummer": "bankAccount", "bankaccount": "bankAccount",
	"anteckningar": "hrNotes", "hranteckningar": "hrNotes", "notes": "hrNotes",
}

// employmentTypeNames are the Swedish names of the employment types, as
// people write them in a sheet.
var employmentTypeNames = map[string]string{
	"tillsvidare": "permanent", "tillsvidareanställd": "permanent", "fast": "permanent", "fastanställd": "permanent",
	"visstid": "fixed_term", "visstidsanställd": "fixed_term", "tidsbegränsad": "fixed_term",
	"provanställning": "probation", "provanställd": "probation",
	"timanställd": "hourly", "timanställning": "hourly", "tim": "hourly",
	"konsult": "consultant", "inhyrd": "consultant",
}

func normaliseHeading(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '_', '.', '/', '(', ')', ':':
			return -1
		}
		return r
	}, strings.ToLower(strings.TrimSpace(s)))
}

// ImportRow is the outcome of one row of an import.
type ImportRow struct {
	Line   int      `json:"line"`
	Email  string   `json:"email"`
	Name   string   `json:"name"`
	Action string   `json:"action"` // create, update, unchanged or error
	Fields []string `json:"fields"`
	Error  string   `json:"error,omitempty"`
}

// ImportResult is the outcome of an import. Nothing is saved unless
// Applied: a dry run, or an import with errors, changes nothing.
type ImportResult struct {
	Applied   bool        `json:"applied"`
	Created   int         `json:"created"`
	Updated   int         `json:"updated"`
	Unchanged int         `json:"unchanged"`
	Failed    int         `json:"failed"`
	Units     []string    `json:"units"`
	Ignored   []string    `json:"ignoredColumns"`
	Rows      []ImportRow `json:"rows"`
}

var errRollback = errors.New("roll back")

// handleImport adds and updates people from a CSV or Excel file. People are
// matched by work email; empty cells leave a field as it is. Units are
// found by name and made at the top level when missing; the manager
// column holds the manager's email and may name someone in the same file.
func (s *service) handleImport(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.RequireHR(w, r)
	if !ok {
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImportBytes))
	if err != nil {
		httpx.WriteError(w, r, http.StatusRequestEntityTooLarge, httpx.CodeTooLarge, "filen är större än 5 MB")
		return
	}
	rows, err := readSheet(data)
	if err != nil {
		httpx.WriteInvalid(w, r, "file", err.Error())
		return
	}
	for len(rows) > 0 && blank(rows[0]) {
		rows = rows[1:]
	}
	if len(rows) < 2 {
		httpx.WriteInvalid(w, r, "file", "filen behöver en rad med rubriker och minst en rad med personer")
		return
	}
	if len(rows) > maxImportRows+1 {
		httpx.WriteInvalid(w, r, "file", fmt.Sprintf("högst %d personer per import", maxImportRows))
		return
	}
	cols := make([]string, len(rows[0]))
	res := ImportResult{Units: []string{}, Ignored: []string{}, Rows: []ImportRow{}}
	hasEmail := false
	for i, h := range rows[0] {
		cols[i] = importColumns[normaliseHeading(h)]
		if cols[i] == "" && strings.TrimSpace(h) != "" {
			res.Ignored = append(res.Ignored, strings.TrimSpace(h))
		}
		hasEmail = hasEmail || cols[i] == "email"
	}
	if !hasEmail {
		httpx.WriteInvalid(w, r, "file", "filen saknar en kolumn för e-post (till exempel ”E-post”)")
		return
	}
	dryRun := r.URL.Query().Get("dryRun") != "false"

	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		s.internal(w, r, "begin import", err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	imp := &importer{s: s, tx: tx, r: r, actor: p.User.ID, units: map[string]uuid.UUID{}, res: &res}
	if err := imp.run(ctx, rows[1:], cols); err != nil {
		s.internal(w, r, "import people", err)
		return
	}
	if !dryRun && res.Failed == 0 {
		if err := audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "person.import", TargetType: "person",
			Details: map[string]any{"created": res.Created, "updated": res.Updated, "units": res.Units}}); err != nil {
			s.internal(w, r, "audit import", err)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			s.internal(w, r, "commit import", err)
			return
		}
		res.Applied = true
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func blank(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

type importer struct {
	s     *service
	tx    pgx.Tx
	r     *http.Request
	actor uuid.UUID
	units map[string]uuid.UUID
	res   *ImportResult
}

type pendingManager struct {
	line   int
	person uuid.UUID
	email  string
}

func (imp *importer) run(ctx context.Context, rows [][]string, cols []string) error {
	var managers []pendingManager
	for i, cells := range rows {
		if blank(cells) {
			continue
		}
		row := ImportRow{Line: i + 2, Fields: []string{}}
		id, manager, err := imp.row(ctx, cells, cols, &row)
		if err != nil {
			var fe *fieldError
			if !errors.As(err, &fe) && !isUserError(err) {
				return err
			}
			row.Action, row.Error = "error", userMessage(err)
			imp.res.Failed++
		}
		imp.res.Rows = append(imp.res.Rows, row)
		if err == nil && manager != "" {
			managers = append(managers, pendingManager{row.Line, id, manager})
		}
	}
	// Managers last, so that they may be anywhere in the file.
	for _, m := range managers {
		row := imp.rowAt(m.line)
		if err := imp.setManager(ctx, m.person, m.email, row); err != nil {
			var fe *fieldError
			if !errors.As(err, &fe) {
				return err
			}
			if row.Action != "error" {
				imp.res.Failed++
				imp.uncount(row.Action)
			}
			row.Action, row.Error = "error", userMessage(err)
		}
	}
	return nil
}

func (imp *importer) rowAt(line int) *ImportRow {
	for i := range imp.res.Rows {
		if imp.res.Rows[i].Line == line {
			return &imp.res.Rows[i]
		}
	}
	return nil
}

func (imp *importer) uncount(action string) {
	switch action {
	case "create":
		imp.res.Created--
	case "update":
		imp.res.Updated--
	case "unchanged":
		imp.res.Unchanged--
	}
}

// row imports one row in a savepoint and returns the person's id and the
// manager's email, if given.
func (imp *importer) row(ctx context.Context, cells []string, cols []string, row *ImportRow) (uuid.UUID, string, error) {
	var in PersonInput
	vals := map[string]*string{}
	var unit, manager string
	for i, c := range cells {
		if i >= len(cols) || cols[i] == "" {
			continue
		}
		v := strings.TrimSpace(c)
		if v == "" {
			continue
		}
		switch cols[i] {
		case "unit":
			unit = v
		case "manager":
			manager = v
		case "name":
			first, last, _ := strings.Cut(v, " ")
			if vals["firstName"] == nil {
				vals["firstName"] = &first
			}
			if l := strings.TrimSpace(last); vals["lastName"] == nil && l != "" {
				vals["lastName"] = &l
			}
		case "employmentType":
			if t, ok := employmentTypeNames[strings.ToLower(v)]; ok {
				v = t
			}
			vals[cols[i]] = &v
		case "startDate", "endDate", "birthDate":
			d := normaliseDate(v)
			vals[cols[i]] = &d
		default:
			vals[cols[i]] = &v
		}
	}
	in = PersonInput{
		Email: vals["email"], FirstName: vals["firstName"], LastName: vals["lastName"], Title: vals["title"],
		EmploymentType: vals["employmentType"], StartDate: vals["startDate"], EndDate: vals["endDate"],
		WorkPhone: vals["workPhone"], Location: vals["location"], EmployeeNumber: vals["employeeNumber"],
		Company: vals["company"], EmergencyContact: vals["emergencyContact"], PersonalNumber: vals["personalNumber"],
		BirthDate: vals["birthDate"], PrivateEmail: vals["privateEmail"], PrivatePhone: vals["privatePhone"],
		StreetAddress: vals["streetAddress"], PostalCode: vals["postalCode"], City: vals["city"],
		BankAccount: vals["bankAccount"], HRNotes: vals["hrNotes"],
	}
	if in.Email == nil {
		return uuid.Nil, "", invalid("email", "e-post saknas")
	}
	row.Email = *in.Email

	sp, err := imp.tx.Begin(ctx)
	if err != nil {
		return uuid.Nil, "", err
	}
	defer func() { _ = sp.Rollback(ctx) }()
	q := dbq.New(sp)

	if unit != "" {
		id, err := imp.unit(ctx, sp, unit)
		if err != nil {
			return uuid.Nil, "", err
		}
		s := id.String()
		in.OrgUnitID = &s
	}

	cur, err := q.GetPersonByEmail(ctx, *in.Email)
	isNew := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !isNew {
		return uuid.Nil, "", err
	}
	params := dbq.UpdatePersonParams{EmploymentType: "permanent"}
	if !isNew {
		params = paramsOf(cur)
	}
	changed, err := in.Apply(&params, false, imp.s.today())
	if err != nil {
		return uuid.Nil, "", err
	}
	row.Name = DisplayName(params.FirstName, params.LastName, params.Email)
	row.Fields = append(row.Fields, changed...)
	id := cur.ID
	switch {
	case isNew:
		if id, err = q.CreatePerson(ctx, dbq.CreatePersonParams(withoutID(params))); err != nil {
			return uuid.Nil, "", err
		}
		row.Action = "create"
	case len(changed) > 0:
		if err := q.UpdatePerson(ctx, params); err != nil {
			return uuid.Nil, "", err
		}
		row.Action = "update"
	default:
		row.Action = "unchanged"
	}
	if row.Action != "unchanged" {
		if err := audit.Record(ctx, sp, imp.r, audit.Entry{Actor: imp.actor, Action: "person." + row.Action, TargetType: "person", TargetID: id.String(),
			Details: map[string]any{"name": row.Name, "fields": changed, "import": true}}); err != nil {
			return uuid.Nil, "", err
		}
	}
	if err := sp.Commit(ctx); err != nil {
		return uuid.Nil, "", err
	}
	switch row.Action {
	case "create":
		imp.res.Created++
	case "update":
		imp.res.Updated++
	default:
		imp.res.Unchanged++
	}
	return id, manager, nil
}

// unit finds a unit by name, or makes it at the top level.
func (imp *importer) unit(ctx context.Context, tx pgx.Tx, name string) (uuid.UUID, error) {
	key := strings.ToLower(name)
	if id, ok := imp.units[key]; ok {
		return id, nil
	}
	q := dbq.New(tx)
	found, err := q.FindOrgUnitsByName(ctx, name)
	if err != nil {
		return uuid.Nil, err
	}
	switch len(found) {
	case 0:
		u, err := q.CreateOrgUnit(ctx, dbq.CreateOrgUnitParams{Name: name})
		if err != nil {
			return uuid.Nil, err
		}
		if err := audit.Record(ctx, tx, imp.r, audit.Entry{Actor: imp.actor, Action: "org_unit.create", TargetType: "org_unit", TargetID: u.ID.String(),
			Details: map[string]any{"name": u.Name, "import": true}}); err != nil {
			return uuid.Nil, err
		}
		imp.res.Units = append(imp.res.Units, u.Name)
		imp.units[key] = u.ID
		return u.ID, nil
	case 1:
		imp.units[key] = found[0].ID
		return found[0].ID, nil
	}
	return uuid.Nil, invalid("unit", "flera avdelningar heter ”%s”; byt namn på en av dem först", name)
}

func (imp *importer) setManager(ctx context.Context, person uuid.UUID, email string, row *ImportRow) error {
	sp, err := imp.tx.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = sp.Rollback(ctx) }()
	q := dbq.New(sp)
	boss, err := q.GetPersonByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return invalid("manager", "chefen %s finns inte i registret eller i filen", email)
	}
	if err != nil {
		return err
	}
	cur, err := q.GetPerson(ctx, person)
	if err != nil {
		return err
	}
	if cur.ManagerID.Valid && cur.ManagerID.UUID == boss.ID {
		return nil
	}
	params := paramsOf(cur)
	params.ManagerID = uuid.NullUUID{UUID: boss.ID, Valid: true}
	if err := checkReferences(ctx, sp, person, params); err != nil {
		return err
	}
	if err := q.UpdatePerson(ctx, params); err != nil {
		return err
	}
	if err := audit.Record(ctx, sp, imp.r, audit.Entry{Actor: imp.actor, Action: "person.update", TargetType: "person", TargetID: person.String(),
		Details: map[string]any{"name": row.Name, "fields": []string{"managerId"}, "import": true}}); err != nil {
		return err
	}
	if err := sp.Commit(ctx); err != nil {
		return err
	}
	row.Fields = append(row.Fields, "managerId")
	if row.Action == "unchanged" {
		row.Action = "update"
		imp.res.Unchanged--
		imp.res.Updated++
	}
	return nil
}

// normaliseDate turns the usual ways of writing a date into YYYY-MM-DD;
// anything else is left for the validation to reject.
func normaliseDate(s string) string {
	for _, layout := range []string{time.DateOnly, "2006-01-02 15:04:05", "2006/01/02", "20060102", "02.01.2006", "2/1/2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(time.DateOnly)
		}
	}
	// A date cell without a date format comes out as Excel's day number.
	if f, err := strconv.ParseFloat(s, 64); err == nil && f > 3000 && f < 100000 {
		return excelDate(f)
	}
	return s
}

// isUserError reports whether err is a constraint the row broke, such as a
// duplicate employee number, rather than a fault of the server.
func isUserError(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "23505" || pgErr.Code == "23514")
}

func userMessage(err error) string {
	var fe *fieldError
	if errors.As(err, &fe) {
		return fieldLabels[fe.field] + ": " + fe.msg
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "employee_number") {
		return "en annan person har samma anställningsnummer"
	}
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return "en annan person har samma e-postadress"
	}
	return "ogiltigt värde"
}

// fieldLabels are the Swedish names of the fields, for import errors.
var fieldLabels = map[string]string{
	"email": "E-post", "firstName": "Förnamn", "lastName": "Efternamn", "title": "Befattning",
	"employmentType": "Anställningsform", "orgUnitId": "Avdelning", "unit": "Avdelning", "managerId": "Chef", "manager": "Chef",
	"startDate": "Startdatum", "endDate": "Slutdatum", "workPhone": "Telefon", "location": "Kontor",
	"employeeNumber": "Anställningsnummer", "company": "Konsultbolag", "emergencyContact": "Anhörig",
	"personalNumber": "Personnummer", "birthDate": "Födelsedatum", "privateEmail": "Privat e-post",
	"privatePhone": "Privat telefon", "streetAddress": "Adress", "postalCode": "Postnummer", "city": "Postort",
	"bankAccount": "Bankkonto", "hrNotes": "Anteckningar",
}
