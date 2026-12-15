package people

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// readSheet reads the rows of a CSV file or of the first sheet of an Excel
// (.xlsx) workbook. CSV may use commas, semicolons or tabs and may start
// with a byte order mark; it must be UTF-8 (Excel's "CSV UTF-8").
func readSheet(data []byte) ([][]string, error) {
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		return readXLSX(data)
	}
	return readCSV(data)
}

func readCSV(data []byte) ([][]string, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		return nil, errors.New("filen är inte UTF-8; spara den som ”CSV UTF-8” eller som Excel-fil")
	}
	first, _, _ := bytes.Cut(data, []byte("\n"))
	sep := ','
	for _, c := range []rune{';', '\t'} {
		if bytes.Count(first, []byte(string(c))) > bytes.Count(first, []byte(string(sep))) {
			sep = c
		}
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = sep
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("kunde inte läsa CSV: %w", err)
	}
	return rows, nil
}

// readXLSX reads the first worksheet of a workbook. Dates come out as
// YYYY-MM-DD when the cell's number format is a date.
func readXLSX(data []byte) ([][]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("kunde inte öppna Excel-filen")
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	read := func(name string, v any) error {
		f, ok := files[name]
		if !ok {
			return fmt.Errorf("%s saknas i Excel-filen", name)
		}
		if f.UncompressedSize64 > 50<<20 {
			return errors.New("Excel-filen är för stor")
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		defer rc.Close()
		return xml.NewDecoder(io.LimitReader(rc, 50<<20)).Decode(v)
	}

	// The first sheet, through the workbook's relationships.
	var wb struct {
		Sheets []struct {
			RID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	var rels struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := read("xl/workbook.xml", &wb); err != nil || len(wb.Sheets) == 0 {
		return nil, errors.New("Excel-filen har inga blad")
	}
	sheetPath := "xl/worksheets/sheet1.xml"
	if read("xl/_rels/workbook.xml.rels", &rels) == nil {
		for _, r := range rels.Rels {
			if r.ID == wb.Sheets[0].RID {
				if strings.HasPrefix(r.Target, "/") {
					sheetPath = strings.TrimPrefix(r.Target, "/")
				} else {
					sheetPath = path.Join("xl", r.Target)
				}
			}
		}
	}

	var shared struct {
		Items []struct {
			T string `xml:"t"`
			R []struct {
				T string `xml:"t"`
			} `xml:"r"`
		} `xml:"si"`
	}
	var strs []string
	if _, ok := files["xl/sharedStrings.xml"]; ok {
		if err := read("xl/sharedStrings.xml", &shared); err != nil {
			return nil, err
		}
		for _, si := range shared.Items {
			s := si.T
			for _, r := range si.R {
				s += r.T
			}
			strs = append(strs, s)
		}
	}

	dateStyles := map[int]bool{}
	var styles struct {
		NumFmts []struct {
			ID   int    `xml:"numFmtId,attr"`
			Code string `xml:"formatCode,attr"`
		} `xml:"numFmts>numFmt"`
		Xfs []struct {
			NumFmtID int `xml:"numFmtId,attr"`
		} `xml:"cellXfs>xf"`
	}
	if _, ok := files["xl/styles.xml"]; ok && read("xl/styles.xml", &styles) == nil {
		custom := map[int]bool{}
		for _, f := range styles.NumFmts {
			c := strings.ToLower(f.Code)
			custom[f.ID] = strings.Contains(c, "yy") || strings.Contains(c, "d") && strings.Contains(c, "m") && !strings.Contains(c, "h")
		}
		for i, xf := range styles.Xfs {
			id := xf.NumFmtID
			dateStyles[i] = (id >= 14 && id <= 17) || id == 22 || custom[id]
		}
	}

	var sheet struct {
		Rows []struct {
			Cells []struct {
				Ref    string `xml:"r,attr"`
				Type   string `xml:"t,attr"`
				Style  int    `xml:"s,attr"`
				V      string `xml:"v"`
				Inline struct {
					T string `xml:"t"`
				} `xml:"is"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := read(sheetPath, &sheet); err != nil {
		return nil, err
	}
	var rows [][]string
	for _, xr := range sheet.Rows {
		var row []string
		for i, c := range xr.Cells {
			col := i
			if c.Ref != "" {
				col = columnIndex(c.Ref)
			}
			for len(row) < col {
				row = append(row, "")
			}
			var v string
			switch c.Type {
			case "s":
				n, err := strconv.Atoi(c.V)
				if err == nil && n >= 0 && n < len(strs) {
					v = strs[n]
				}
			case "inlineStr":
				v = c.Inline.T
			case "b":
				v = map[string]string{"1": "ja", "0": "nej"}[c.V]
			default:
				v = c.V
				if f, err := strconv.ParseFloat(c.V, 64); err == nil && (c.Type == "" || c.Type == "n") && dateStyles[c.Style] {
					v = excelDate(f)
				}
			}
			row = append(row, v)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// columnIndex is the zero-based column of a cell reference such as "C7".
func columnIndex(ref string) int {
	n := 0
	for _, c := range ref {
		if c < 'A' || c > 'Z' {
			break
		}
		n = n*26 + int(c-'A'+1)
	}
	return n - 1
}

// excelDate turns an Excel date number (days since 1899-12-30) into
// YYYY-MM-DD.
func excelDate(f float64) string {
	return time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(f)).Format(time.DateOnly)
}
