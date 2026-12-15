package absence

// Kind is a kind of absence and its rules.
type Kind struct {
	Code string `json:"code"`
	// Name is the Swedish name shown in the app.
	Name string `json:"name"`
	// NeedsApproval: requested and approved by the manager. Otherwise the
	// absence is reported and needs no decision.
	NeedsApproval bool `json:"needsApproval"`
	// UsesVacation: counts against the vacation balance.
	UsesVacation bool `json:"usesVacation"`
	// HealthRelated: notes are sensitive and shown only to the person and
	// HR (docs/permissions.md). The absence may be open-ended until the
	// person reports back.
	HealthRelated bool `json:"healthRelated"`
}

// Kinds are the kinds of absence, in the order the app lists them. The
// codes are stored in absences.kind and are part of the API.
var Kinds = []Kind{
	{Code: "vacation", Name: "Semester", NeedsApproval: true, UsesVacation: true},
	{Code: "sick", Name: "Sjukfrånvaro", HealthRelated: true},
	{Code: "vab", Name: "Vård av barn (VAB)", HealthRelated: true},
	{Code: "parental", Name: "Föräldraledighet", NeedsApproval: true},
	{Code: "leave", Name: "Tjänstledighet", NeedsApproval: true},
	{Code: "other", Name: "Annan frånvaro", NeedsApproval: true},
}

// KindByCode returns the kind with the given code.
func KindByCode(code string) (Kind, bool) {
	for _, k := range Kinds {
		if k.Code == code {
			return k, true
		}
	}
	return Kind{}, false
}

// Statuses of an absence.
const (
	StatusPending   = "pending"
	StatusApproved  = "approved"
	StatusRejected  = "rejected"
	StatusReported  = "reported"
	StatusCancelled = "cancelled"
)

// DefaultVacationDays is the yearly entitlement when HR has set none: the
// minimum under the Swedish Annual Leave Act.
const DefaultVacationDays = 25
