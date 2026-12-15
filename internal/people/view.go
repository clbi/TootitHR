package people

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/clbi/tootithr/internal/db/dbq"
)

// row is a person with the names of their unit and manager.
type row = dbq.ListPeopleRow

// PersonView is a person as the API shows it. The directory part is always
// there; Employment, Private and HR only when the viewer's level allows.
type PersonView struct {
	ID             uuid.UUID  `json:"id"`
	Email          string     `json:"email"`
	FirstName      string     `json:"firstName"`
	LastName       string     `json:"lastName"`
	Name           string     `json:"name"`
	Title          string     `json:"title"`
	EmploymentType string     `json:"employmentType"`
	OrgUnitID      *uuid.UUID `json:"orgUnitId"`
	OrgUnitName    string     `json:"orgUnitName"`
	ManagerID      *uuid.UUID `json:"managerId"`
	ManagerName    string     `json:"managerName"`
	WorkPhone      string     `json:"workPhone"`
	Location       string     `json:"location"`
	Status         string     `json:"status"`
	Access         string     `json:"access"`

	Employment *EmploymentView `json:"employment,omitempty"`
	Private    *PrivateView    `json:"private,omitempty"`
	HR         *HRView         `json:"hr,omitempty"`
}

// EmploymentView is seen by managers, the person and HR.
type EmploymentView struct {
	EmployeeNumber   string  `json:"employeeNumber"`
	Company          string  `json:"company"`
	StartDate        *string `json:"startDate"`
	EndDate          *string `json:"endDate"`
	EmergencyContact string  `json:"emergencyContact"`
}

// PrivateView holds the sensitive fields, seen by the person and HR only.
type PrivateView struct {
	PersonalNumber string  `json:"personalNumber"`
	BirthDate      *string `json:"birthDate"`
	PrivateEmail   string  `json:"privateEmail"`
	PrivatePhone   string  `json:"privatePhone"`
	StreetAddress  string  `json:"streetAddress"`
	PostalCode     string  `json:"postalCode"`
	City           string  `json:"city"`
	BankAccount    string  `json:"bankAccount"`
}

// HRView is seen by HR only.
type HRView struct {
	Notes      string `json:"notes"`
	HasAccount bool   `json:"hasAccount"`
}

var levelNames = map[Level]string{Directory: "directory", Manager: "manager", Self: "self", HR: "hr"}

func (l Level) String() string { return levelNames[l] }

// DisplayName is "First Last", or the email when the person has no name.
func DisplayName(first, last, email string) string {
	if n := strings.TrimSpace(first + " " + last); n != "" {
		return n
	}
	return email
}

// Status is "upcoming" before the start date, "former" after the end date
// and "current" otherwise.
func Status(start, end pgtype.Date, today time.Time) string {
	d := today.Format(time.DateOnly)
	switch {
	case start.Valid && start.Time.Format(time.DateOnly) > d:
		return "upcoming"
	case end.Valid && end.Time.Format(time.DateOnly) < d:
		return "former"
	}
	return "current"
}

func view(p row, l Level, today time.Time) PersonView {
	v := PersonView{
		ID: p.ID, Email: p.Email, FirstName: p.FirstName, LastName: p.LastName,
		Name: DisplayName(p.FirstName, p.LastName, p.Email), Title: p.Title, EmploymentType: p.EmploymentType,
		OrgUnitID: optUUID(p.OrgUnitID), OrgUnitName: p.OrgUnitName,
		ManagerID: optUUID(p.ManagerID), ManagerName: p.ManagerName,
		WorkPhone: p.WorkPhone, Location: p.Location,
		Status: Status(p.StartDate, p.EndDate, today), Access: l.String(),
	}
	if l.CanSeeHRData() {
		v.Employment = &EmploymentView{
			EmployeeNumber: p.EmployeeNumber, Company: p.Company,
			StartDate: optDate(p.StartDate), EndDate: optDate(p.EndDate), EmergencyContact: p.EmergencyContact,
		}
	}
	if l.CanSeeSensitive() {
		v.Private = &PrivateView{
			PersonalNumber: p.PersonalNumber, BirthDate: optDate(p.BirthDate), PrivateEmail: p.PrivateEmail,
			PrivatePhone: p.PrivatePhone, StreetAddress: p.StreetAddress, PostalCode: p.PostalCode, City: p.City,
			BankAccount: p.BankAccount,
		}
	}
	if l == HR {
		v.HR = &HRView{Notes: p.HrNotes, HasAccount: p.UserID.Valid}
	}
	return v
}

func optUUID(u uuid.NullUUID) *uuid.UUID {
	if !u.Valid {
		return nil
	}
	return &u.UUID
}

func optDate(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	s := d.Time.Format(time.DateOnly)
	return &s
}
