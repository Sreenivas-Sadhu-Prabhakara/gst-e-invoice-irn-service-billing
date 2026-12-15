package billing

import (
	"fmt"
	"sort"
	"strings"
)

// State is one entry in the state-code table: the two-digit code that opens a
// GSTIN and that the place of supply is recorded against.
//
// The table is reference data, not law this tool has verified. It is seeded so
// the interface has something in its dropdowns on the first run, every seeded
// entry is marked unverified, and the operator can correct or add any row. The
// tax decision itself never depends on a name: it compares the supplier's code
// with the place-of-supply code and nothing else. The only thing the table is
// load-bearing for is whether the state half of an intra-state supply is
// labelled SGST or UTGST, and that flag is editable for the same reason.
type State struct {
	Code string `json:"code"` // the two digits that open a GSTIN, e.g. "29"
	Name string `json:"name"`
	// LevySGST is true where the state half of an intra-state supply is SGST,
	// false where it is UTGST. Union territories with their own legislature
	// levy SGST; the rest levy UTGST. Seeded as this tool reads it, unverified,
	// and the operator's to correct.
	LevySGST bool `json:"levySGST"`
	// Verified is set by the operator once they have checked the row against
	// the current published list. Seeded rows ship false and the interface says
	// so wherever the row is used.
	Verified bool `json:"verified"`
	// Note carries anything the operator wants to remember about the row, and
	// carries this tool's own caveats on the seeded rows.
	Note string `json:"note,omitempty"`
}

// seedStates is the starting state-code table. It is this tool's own reading of
// the GST state codes, NOT a copy of a published list, and every row ships
// unverified. Check it against the current list on the GST portal before you
// rely on a code; correct any row under Settings. The codes drive which of
// CGST+SGST and IGST applies only through an equality test, so a wrong *name*
// is harmless and a wrong *code* on your own GSTIN is not.
var seedStates = []State{
	{Code: "01", Name: "Jammu and Kashmir", LevySGST: true},
	{Code: "02", Name: "Himachal Pradesh", LevySGST: true},
	{Code: "03", Name: "Punjab", LevySGST: true},
	{Code: "04", Name: "Chandigarh", LevySGST: false, Note: "union territory; this tool reads the state half as UTGST"},
	{Code: "05", Name: "Uttarakhand", LevySGST: true},
	{Code: "06", Name: "Haryana", LevySGST: true},
	{Code: "07", Name: "Delhi", LevySGST: true, Note: "union territory with a legislature; this tool reads the state half as SGST"},
	{Code: "08", Name: "Rajasthan", LevySGST: true},
	{Code: "09", Name: "Uttar Pradesh", LevySGST: true},
	{Code: "10", Name: "Bihar", LevySGST: true},
	{Code: "11", Name: "Sikkim", LevySGST: true},
	{Code: "12", Name: "Arunachal Pradesh", LevySGST: true},
	{Code: "13", Name: "Nagaland", LevySGST: true},
	{Code: "14", Name: "Manipur", LevySGST: true},
	{Code: "15", Name: "Mizoram", LevySGST: true},
	{Code: "16", Name: "Tripura", LevySGST: true},
	{Code: "17", Name: "Meghalaya", LevySGST: true},
	{Code: "18", Name: "Assam", LevySGST: true},
	{Code: "19", Name: "West Bengal", LevySGST: true},
	{Code: "20", Name: "Jharkhand", LevySGST: true},
	{Code: "21", Name: "Odisha", LevySGST: true},
	{Code: "22", Name: "Chhattisgarh", LevySGST: true},
	{Code: "23", Name: "Madhya Pradesh", LevySGST: true},
	{Code: "24", Name: "Gujarat", LevySGST: true},
	{Code: "26", Name: "Dadra and Nagar Haveli and Daman and Diu", LevySGST: false, Note: "union territory; the two former territories were merged, so code 25 may appear on older documents"},
	{Code: "27", Name: "Maharashtra", LevySGST: true},
	{Code: "29", Name: "Karnataka", LevySGST: true},
	{Code: "30", Name: "Goa", LevySGST: true},
	{Code: "31", Name: "Lakshadweep", LevySGST: false, Note: "union territory; this tool reads the state half as UTGST"},
	{Code: "32", Name: "Kerala", LevySGST: true},
	{Code: "33", Name: "Tamil Nadu", LevySGST: true},
	{Code: "34", Name: "Puducherry", LevySGST: true, Note: "union territory with a legislature; this tool reads the state half as SGST"},
	{Code: "35", Name: "Andaman and Nicobar Islands", LevySGST: false, Note: "union territory; this tool reads the state half as UTGST"},
	{Code: "36", Name: "Telangana", LevySGST: true},
	{Code: "37", Name: "Andhra Pradesh", LevySGST: true},
	{Code: "38", Name: "Ladakh", LevySGST: false, Note: "union territory; this tool reads the state half as UTGST"},
	{Code: "97", Name: "Other Territory", LevySGST: false, Note: "used for supplies outside the states and union territories"},
}

// SeedStates returns a copy of the starting table, so a caller cannot change
// the seed for everybody else.
func SeedStates() []State {
	out := make([]State, len(seedStates))
	copy(out, seedStates)
	return out
}

// StateTable is the table actually in force: the seed with the operator's own
// corrections and additions laid over it.
type StateTable struct {
	byCode map[string]State
}

// NewStateTable lays the operator's rows over the seed. A row with a code that
// is already in the seed replaces it outright; one with a new code is added.
func NewStateTable(operatorRows []State) *StateTable {
	t := &StateTable{byCode: make(map[string]State, len(seedStates)+len(operatorRows))}
	for _, s := range seedStates {
		t.byCode[s.Code] = s
	}
	for _, s := range operatorRows {
		code := NormaliseStateCode(s.Code)
		if code == "" {
			continue
		}
		s.Code = code
		t.byCode[code] = s
	}
	return t
}

// Lookup finds a code. found is false when the code is not in the table at all,
// which the caller must surface rather than quietly assuming a state: a code
// this tool has never seen is a code it cannot label SGST or UTGST.
func (t *StateTable) Lookup(code string) (state State, found bool) {
	state, found = t.byCode[NormaliseStateCode(code)]
	return state, found
}

// All returns the table in code order, for the interface's dropdowns.
func (t *StateTable) All() []State {
	out := make([]State, 0, len(t.byCode))
	for _, s := range t.byCode {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// NormaliseStateCode trims a code and pads a single digit, so "9" and "09" are
// the same state and a stray space does not create a second Karnataka.
func NormaliseStateCode(raw string) string {
	code := strings.TrimSpace(raw)
	if len(code) == 1 && code[0] >= '0' && code[0] <= '9' {
		return "0" + code
	}
	return code
}

// ValidateStateCode refuses anything that is not two digits. It does not check
// that the code exists — that is Lookup's job, and the distinction matters:
// "34" is a well-formed code whether or not this tool's table knows it.
func ValidateStateCode(raw string) (string, error) {
	code := NormaliseStateCode(raw)
	if code == "" {
		return "", fmt.Errorf("a state code is required (the two digits that open the GSTIN)")
	}
	if len(code) != 2 || code[0] < '0' || code[0] > '9' || code[1] < '0' || code[1] > '9' {
		return "", fmt.Errorf("%q is not a two-digit state code", strings.TrimSpace(raw))
	}
	return code, nil
}
