// Package documents keeps files about a person (track 4 in docs/plan.md):
// contracts, certificates, review notes. Files are stored in Postgres
// (docs/adr/0003), so a backup holds them with the rest.
//
// Who sees a document depends on its visibility and the viewer's
// people.Level for the person:
//
//   - HR sees and changes every document.
//   - The person sees their own documents, except those marked HR only.
//   - Managers see the documents of their reports that are marked for
//     managers.
//
// Uploads come from HR (any visibility), the person themselves (not HR
// only) and their managers (always visible to managers and the person).
// The uploader may delete what they uploaded while they can still see it;
// HR may delete anything. Downloads are written to the audit log too.
package documents

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/httpx"
	"github.com/clbi/tootithr/internal/people"
	"github.com/clbi/tootithr/internal/platform"
)

// MaxFileSize is the largest file that can be uploaded.
const MaxFileSize = 25 << 20

// Categories and visibilities, as in the documents table.
var (
	categories   = []string{"contract", "certificate", "review", "other"}
	visibilities = []string{"person", "manager", "hr"}
)

// Register adds the document routes.
func Register(r platform.Router, d platform.Deps) []platform.Job {
	s := &service{pool: d.Pool, log: d.Log}
	r.HandleAPI("GET /api/v1/documents", s.handleList)
	r.HandleAPI("GET /api/v1/documents/people", s.handlePeople)
	r.HandleAPI("POST /api/v1/people/{personId}/documents", s.handleUpload)
	r.HandleAPI("GET /api/v1/documents/{documentId}", s.handleGet)
	r.HandleAPI("PATCH /api/v1/documents/{documentId}", s.handleUpdate)
	r.HandleAPI("DELETE /api/v1/documents/{documentId}", s.handleDelete)
	r.HandleAPI("GET /api/v1/documents/{documentId}/content", s.handleContent)
	return nil
}

type service struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

// Document is a document's metadata in the API.
type Document struct {
	ID             uuid.UUID  `json:"id"`
	PersonID       uuid.UUID  `json:"personId"`
	PersonName     string     `json:"personName"`
	Category       string     `json:"category"`
	Visibility     string     `json:"visibility"`
	Name           string     `json:"name"`
	ContentType    string     `json:"contentType"`
	Size           int64      `json:"size"`
	UploadedBy     *uuid.UUID `json:"uploadedBy,omitempty"`
	UploadedByName string     `json:"uploadedByName"`
	CreatedAt      time.Time  `json:"createdAt"`
	// CanDelete and CanEdit tell the client which buttons to show.
	CanDelete bool `json:"canDelete"`
	CanEdit   bool `json:"canEdit"`
}

func toDocument(r dbq.GetDocumentRow, u dbq.User, level people.Level) Document {
	d := Document{
		ID: r.ID, PersonID: r.PersonID, PersonName: r.PersonName, Category: r.Category,
		Visibility: r.Visibility, Name: r.Name, ContentType: r.ContentType, Size: r.Size,
		UploadedByName: r.UploadedByName, CreatedAt: r.CreatedAt,
	}
	if r.UploadedBy.Valid {
		id := r.UploadedBy.UUID
		d.UploadedBy = &id
	}
	d.CanEdit = level == people.HR
	d.CanDelete = canDelete(level, r.UploadedBy, u)
	return d
}

// canSee reports whether a viewer at level may see a document.
func canSee(level people.Level, visibility string) bool {
	switch level {
	case people.HR:
		return true
	case people.Self:
		return visibility != "hr"
	case people.Manager:
		return visibility == "manager"
	}
	return false
}

func canDelete(level people.Level, uploadedBy uuid.NullUUID, u dbq.User) bool {
	if level == people.HR {
		return true
	}
	return level.CanSeeHRData() && uploadedBy.Valid && uploadedBy.UUID == u.ID
}

func (s *service) handleList(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	params := dbq.ListDocumentsParams{Reports: []uuid.UUID{}}
	if v := r.URL.Query().Get("personId"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			httpx.WriteInvalid(w, r, "personId", "personId is not a valid id")
			return
		}
		level, err := people.Access(ctx, s.pool, p.User, id)
		if err != nil {
			s.internal(w, r, "check access", err)
			return
		}
		if !level.CanSeeHRData() {
			httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "person not found")
			return
		}
		params.PersonID = uuid.NullUUID{UUID: id, Valid: true}
	}
	if p.User.IsHr || p.User.IsAdmin {
		params.SeeAll = true
	} else {
		me, found, err := people.Me(ctx, s.pool, p.User)
		if err != nil {
			s.internal(w, r, "find person", err)
			return
		}
		if found {
			params.Me = me.ID
			if params.Reports, err = dbq.New(s.pool).ReportIDs(ctx, me.ID); err != nil {
				s.internal(w, r, "list reports", err)
				return
			}
		}
	}
	rows, err := dbq.New(s.pool).ListDocuments(ctx, params)
	if err != nil {
		s.internal(w, r, "list documents", err)
		return
	}
	out := make([]Document, 0, len(rows))
	for _, row := range rows {
		level := people.HR
		if !params.SeeAll {
			level = people.Manager
			if row.PersonID == params.Me {
				level = people.Self
			}
		}
		out = append(out, toDocument(dbq.GetDocumentRow(row), p.User, level))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"documents": out})
}

// Person is a person the caller can file documents for.
type Person struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
	// Self is the caller themselves.
	Self bool `json:"self"`
}

// handlePeople lists the persons the caller can file documents for:
// themselves and their reports, or everyone for HR.
func (s *service) handlePeople(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	q := dbq.New(s.pool)
	params := dbq.PeopleNamedParams{SeeAll: p.User.IsHr || p.User.IsAdmin, Ids: []uuid.UUID{}}
	me, found, err := people.Me(ctx, s.pool, p.User)
	if err != nil {
		s.internal(w, r, "find person", err)
		return
	}
	if found && !params.SeeAll {
		if params.Ids, err = q.ReportIDs(ctx, me.ID); err != nil {
			s.internal(w, r, "list reports", err)
			return
		}
		params.Ids = append(params.Ids, me.ID)
	}
	rows, err := q.PeopleNamed(ctx, params)
	if err != nil {
		s.internal(w, r, "list people", err)
		return
	}
	out := make([]Person, 0, len(rows))
	for _, row := range rows {
		out = append(out, Person{ID: row.ID, Name: row.Name, Email: row.Email, Self: found && row.ID == me.ID})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"people": out})
}

// load returns the document in the path if the caller may see it, or
// writes the error and returns false.
func (s *service) load(w http.ResponseWriter, r *http.Request) (dbq.User, dbq.GetDocumentRow, people.Level, bool) {
	p, ok := auth.Require(w, r)
	if !ok {
		return dbq.User{}, dbq.GetDocumentRow{}, 0, false
	}
	notFound := func() {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "document not found")
	}
	id, err := uuid.Parse(r.PathValue("documentId"))
	if err != nil {
		notFound()
		return p.User, dbq.GetDocumentRow{}, 0, false
	}
	doc, err := dbq.New(s.pool).GetDocument(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		notFound()
		return p.User, doc, 0, false
	}
	if err != nil {
		s.internal(w, r, "get document", err)
		return p.User, doc, 0, false
	}
	level, err := people.Access(r.Context(), s.pool, p.User, doc.PersonID)
	if err != nil {
		s.internal(w, r, "check access", err)
		return p.User, doc, 0, false
	}
	if !canSee(level, doc.Visibility) {
		notFound()
		return p.User, doc, 0, false
	}
	return p.User, doc, level, true
}

func (s *service) handleGet(w http.ResponseWriter, r *http.Request) {
	u, doc, level, ok := s.load(w, r)
	if ok {
		httpx.WriteJSON(w, http.StatusOK, toDocument(doc, u, level))
	}
}

func (s *service) handleContent(w http.ResponseWriter, r *http.Request) {
	u, doc, _, ok := s.load(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	data, err := dbq.New(s.pool).GetDocumentContent(ctx, doc.ID)
	if err != nil {
		s.internal(w, r, "read document", err)
		return
	}
	if err := audit.Record(ctx, s.pool, r, audit.Entry{
		Actor: u.ID, Action: "document.download", TargetType: "document", TargetID: doc.ID.String(),
		Details: map[string]any{"personId": doc.PersonID, "name": doc.Name},
	}); err != nil {
		s.internal(w, r, "audit download", err)
		return
	}
	disposition := "attachment"
	if r.URL.Query().Get("inline") == "1" && inlineSafe(doc.ContentType) {
		disposition = "inline"
	}
	h := w.Header()
	h.Set("Content-Type", doc.ContentType)
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": doc.Name}))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self'; style-src 'unsafe-inline'")
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", doc.CreatedAt, bytes.NewReader(data))
}

// inlineSafe reports whether a browser may show the type in the page:
// PDFs and plain images, never HTML or SVG.
func inlineSafe(contentType string) bool {
	switch contentType {
	case "application/pdf", "image/png", "image/jpeg", "image/gif", "image/webp", "text/plain":
		return true
	}
	return false
}

func (s *service) handleUpload(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	personID, err := uuid.Parse(r.PathValue("personId"))
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "person not found")
		return
	}
	level, err := people.Access(ctx, s.pool, p.User, personID)
	if err != nil {
		s.internal(w, r, "check access", err)
		return
	}
	if !level.CanSeeHRData() {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "person not found")
		return
	}
	if _, err := dbq.New(s.pool).GetPerson(ctx, personID); errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "person not found")
		return
	} else if err != nil {
		s.internal(w, r, "get person", err)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, MaxFileSize+64<<10)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteError(w, r, http.StatusRequestEntityTooLarge, httpx.CodeTooLarge, "the file is larger than 25 MB")
			return
		}
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "send the file as multipart/form-data")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	file, header, err := r.FormFile("file")
	if err != nil {
		httpx.WriteInvalid(w, r, "file", "choose a file")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxFileSize+1))
	if err != nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "could not read the file")
		return
	}
	if len(data) > MaxFileSize {
		httpx.WriteError(w, r, http.StatusRequestEntityTooLarge, httpx.CodeTooLarge, "the file is larger than 25 MB")
		return
	}

	name := cleanName(r.FormValue("name"))
	if name == "" {
		name = cleanName(header.Filename)
	}
	if name == "" {
		httpx.WriteInvalid(w, r, "name", "the file needs a name")
		return
	}
	category := r.FormValue("category")
	if category == "" {
		category = "other"
	}
	if !contains(categories, category) {
		httpx.WriteInvalid(w, r, "category", "unknown category")
		return
	}
	visibility := r.FormValue("visibility")
	switch {
	case level == people.Manager:
		// What a manager files is for the person and their managers.
		visibility = "manager"
	case visibility == "":
		visibility = "person"
	case !contains(visibilities, visibility):
		httpx.WriteInvalid(w, r, "visibility", "unknown visibility")
		return
	case visibility == "hr" && level != people.HR:
		httpx.WriteInvalid(w, r, "visibility", "only HR can file documents for HR only")
		return
	}
	sum := sha256.Sum256(data)

	var created dbq.InsertDocumentRow
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		var err error
		created, err = q.InsertDocument(ctx, dbq.InsertDocumentParams{
			PersonID: personID, Category: category, Visibility: visibility, Name: name,
			ContentType: contentType(header.Header.Get("Content-Type"), data), Size: int64(len(data)),
			Sha256: sum[:], UploadedBy: uuid.NullUUID{UUID: p.User.ID, Valid: true},
		})
		if err != nil {
			return err
		}
		if err := q.InsertDocumentContent(ctx, dbq.InsertDocumentContentParams{DocumentID: created.ID, Data: data}); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{
			Actor: p.User.ID, Action: "document.upload", TargetType: "document", TargetID: created.ID.String(),
			Details: map[string]any{"personId": personID, "name": name, "category": category, "visibility": visibility, "size": len(data)},
		})
	})
	if err != nil {
		s.internal(w, r, "save document", err)
		return
	}
	doc, err := dbq.New(s.pool).GetDocument(ctx, created.ID)
	if err != nil {
		s.internal(w, r, "get document", err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toDocument(doc, p.User, level))
}

type updateRequest struct {
	Name       *string `json:"name"`
	Category   *string `json:"category"`
	Visibility *string `json:"visibility"`
}

func (s *service) handleUpdate(w http.ResponseWriter, r *http.Request) {
	u, doc, level, ok := s.load(w, r)
	if !ok {
		return
	}
	if level != people.HR {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only HR can change documents")
		return
	}
	var req updateRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	changed := map[string]any{}
	if req.Name != nil {
		name := cleanName(*req.Name)
		if name == "" {
			httpx.WriteInvalid(w, r, "name", "the file needs a name")
			return
		}
		if name != doc.Name {
			changed["name"] = name
			doc.Name = name
		}
	}
	if req.Category != nil && *req.Category != doc.Category {
		if !contains(categories, *req.Category) {
			httpx.WriteInvalid(w, r, "category", "unknown category")
			return
		}
		changed["category"] = *req.Category
		doc.Category = *req.Category
	}
	if req.Visibility != nil && *req.Visibility != doc.Visibility {
		if !contains(visibilities, *req.Visibility) {
			httpx.WriteInvalid(w, r, "visibility", "unknown visibility")
			return
		}
		changed["visibility"] = *req.Visibility
		doc.Visibility = *req.Visibility
	}
	if len(changed) > 0 {
		ctx := r.Context()
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := dbq.New(tx).UpdateDocument(ctx, dbq.UpdateDocumentParams{ID: doc.ID, Name: doc.Name, Category: doc.Category, Visibility: doc.Visibility}); err != nil {
				return err
			}
			changed["personId"] = doc.PersonID
			return audit.Record(ctx, tx, r, audit.Entry{
				Actor: u.ID, Action: "document.update", TargetType: "document", TargetID: doc.ID.String(), Details: changed,
			})
		})
		if err != nil {
			s.internal(w, r, "update document", err)
			return
		}
	}
	httpx.WriteJSON(w, http.StatusOK, toDocument(doc, u, level))
}

func (s *service) handleDelete(w http.ResponseWriter, r *http.Request) {
	u, doc, level, ok := s.load(w, r)
	if !ok {
		return
	}
	if !canDelete(level, doc.UploadedBy, u) {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only HR and the uploader can delete a document")
		return
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := dbq.New(tx).DeleteDocument(ctx, doc.ID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{
			Actor: u.ID, Action: "document.delete", TargetType: "document", TargetID: doc.ID.String(),
			Details: map[string]any{"personId": doc.PersonID, "name": doc.Name},
		})
	})
	if err != nil {
		s.internal(w, r, "delete document", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *service) internal(w http.ResponseWriter, r *http.Request, what string, err error) {
	s.log.Error(what, "error", err, "request_id", httpx.RequestID(r.Context()))
	httpx.WriteInternal(w, r)
}

// cleanName keeps the base name of an uploaded file, without control
// characters, at most 200 characters.
func cleanName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(strings.TrimSpace(name))
	if name == "." || name == "/" {
		return ""
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	name = strings.TrimSpace(name)
	for utf8.RuneCountInString(name) > 200 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name
}

// contentType is the declared type when it parses, else a sniffed one.
func contentType(declared string, data []byte) string {
	if mt, _, err := mime.ParseMediaType(declared); err == nil && mt != "application/octet-stream" {
		return mt
	}
	mt, _, _ := mime.ParseMediaType(http.DetectContentType(data))
	return mt
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
