package people_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/people"
)

func (a *api) upload(u dbq.User, query string, file []byte) (int, people.ImportResult) {
	a.t.Helper()
	r := httptest.NewRequest("POST", "/api/v1/people/import"+query, bytes.NewReader(file))
	r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{User: u}))
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	var res people.ImportResult
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			a.t.Fatal(err)
		}
	}
	return w.Code, res
}

func TestImportCSV(t *testing.T) {
	a, q := newAPI(t)
	hr := user(t, q, "hr@example.com", true)
	ada := user(t, q, "ada@example.com", false)

	csv := "\xef\xbb\xbfE-post;Namn;Befattning;Avdelning;Chef;Anställningsform;Startdatum;Personnummer;Skostorlek\n" +
		"ada@example.com;Ada Lovelace;Utvecklare;Utveckling;boss@example.com;Tillsvidare;2020-01-01;811218-9876;38\n" +
		";;;;;;;;\n" +
		"boss@example.com;Berit Chef;Utvecklingschef;Utveckling;;fast;2019-05-01;;44\n" +
		"bo@konsult.se;Bo Ström;Arkitekt;Utveckling;boss@example.com;Konsult;2099-09-01;;42\n"

	if c, _ := a.upload(ada, "", []byte(csv)); c != 403 {
		t.Errorf("non-HR import: %d", c)
	}

	// A dry run shows what would happen and saves nothing.
	c, res := a.upload(hr, "", []byte(csv))
	if c != 200 || res.Applied || res.Created != 3 || res.Failed != 0 || len(res.Units) != 1 || len(res.Ignored) != 1 || res.Ignored[0] != "Skostorlek" {
		t.Fatalf("dry run: %d %+v", c, res)
	}
	var list struct{ People []people.PersonView }
	a.do(hr, "GET", "/api/v1/people", nil, &list)
	if len(list.People) != 0 {
		t.Fatalf("dry run saved %d people", len(list.People))
	}

	c, res = a.upload(hr, "?dryRun=false", []byte(csv))
	if c != 200 || !res.Applied || res.Created != 3 {
		t.Fatalf("import: %d %+v", c, res)
	}
	a.do(hr, "GET", "/api/v1/people", nil, &list)
	byEmail := map[string]people.PersonView{}
	for _, p := range list.People {
		byEmail[p.Email] = p
	}
	if p := byEmail["ada@example.com"]; p.ManagerName != "Berit Chef" || p.OrgUnitName != "Utveckling" || p.LastName != "Lovelace" {
		t.Errorf("ada: %+v", p)
	}
	if p := byEmail["bo@konsult.se"]; p.EmploymentType != "consultant" || p.Status != "upcoming" {
		t.Errorf("bo: %+v", p)
	}

	// Again with a change and an error: nothing is saved.
	csv2 := "email,title,manager\nada@example.com,Arkitekt,\nboss@example.com,,ada@example.com\nnew@example.com,X,nobody@example.com\n"
	c, res = a.upload(hr, "?dryRun=false", []byte(csv2))
	if c != 200 || res.Applied || res.Failed != 2 || res.Updated != 1 {
		t.Fatalf("errors: %d %+v", c, res)
	}
	if !strings.Contains(res.Rows[1].Error, "Chef") || !strings.Contains(res.Rows[2].Error, "nobody@example.com") {
		t.Errorf("row errors: %+v", res.Rows)
	}
	var p people.PersonView
	a.do(hr, "GET", "/api/v1/people/"+byEmail["ada@example.com"].ID.String(), nil, &p)
	if p.Title != "Utvecklare" {
		t.Errorf("failed import saved a change: %q", p.Title)
	}

	if c, _ := a.upload(hr, "", []byte("namn\nAda\n")); c != 400 {
		t.Errorf("no email column: %d", c)
	}
}

func TestImportExcel(t *testing.T) {
	a, q := newAPI(t)
	hr := user(t, q, "hr@example.com", true)
	c, res := a.upload(hr, "?dryRun=false", xlsx(t))
	if c != 200 || !res.Applied || res.Created != 1 {
		t.Fatalf("import: %d %+v", c, res)
	}
	var list struct{ People []people.PersonView }
	a.do(hr, "GET", "/api/v1/people", nil, &list)
	var p people.PersonView
	a.do(hr, "GET", "/api/v1/people/"+list.People[0].ID.String(), nil, &p)
	if p.Name != "Ada Lovelace" || p.Employment == nil || p.Employment.StartDate == nil || *p.Employment.StartDate != "2021-01-11" {
		t.Errorf("person: %+v %+v", p, p.Employment)
	}
}

// xlsx is a small workbook as Excel writes it: shared strings and a date
// cell with a date number format.
func xlsx(t *testing.T) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	files := map[string]string{
		"xl/workbook.xml":            `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Personal" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><si><t>E-post</t></si><si><t>Förnamn</t></si><si><t>Efternamn</t></si><si><t>Startdatum</t></si><si><t>ada@example.com</t></si><si><r><t>Ada</t></r></si></sst>`,
		"xl/styles.xml":              `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><cellXfs count="2"><xf numFmtId="0"/><xf numFmtId="14"/></cellXfs></styleSheet>`,
		"xl/worksheets/sheet1.xml": `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` +
			`<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="s"><v>2</v></c><c r="D1" t="s"><v>3</v></c></row>` +
			`<row r="2"><c r="A2" t="s"><v>4</v></c><c r="B2" t="s"><v>5</v></c><c r="C2" t="inlineStr"><is><t>Lovelace</t></is></c><c r="D2" s="1" t="n"><v>44207</v></c></row>` +
			`</sheetData></worksheet>`,
	}
	for name, content := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(content))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
