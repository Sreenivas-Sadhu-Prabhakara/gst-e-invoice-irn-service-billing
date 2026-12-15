package billing

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Register is everything the tool keeps: the operator's own details, the
// statutory parameters they have entered, the service catalogue they own, any
// corrections they have made to the state table, and the invoices.
type Register struct {
	Supplier   Party     `json:"supplier"`
	Params     Params    `json:"params"`
	Catalogue  Catalogue `json:"catalogue"`
	StateRows  []State   `json:"stateRows"`
	Invoices   []Invoice `json:"invoices"`
	DataFormat string    `json:"dataFormat"`
}

// DataFormat names the shape of the data file, so a file written by this
// version can be told apart from one written by a later one.
const DataFormat = "openmsme-field-service-einvoice-register-v1"

// New starts an empty register. The service catalogue starts empty and the
// statutory parameters start unset, which is the only honest starting state: a
// tool that shipped with a SAC code or a turnover threshold in it would be
// shipping a guess.
func New() *Register {
	return &Register{DataFormat: DataFormat, Invoices: []Invoice{}}
}

// Normalise tidies a register after it has been loaded from disk.
func (r *Register) Normalise() {
	r.DataFormat = DataFormat
	r.Supplier = r.Supplier.Normalise()
	if r.Invoices == nil {
		r.Invoices = []Invoice{}
	}
	for i := range r.Catalogue.Services {
		r.Catalogue.Services[i] = r.Catalogue.Services[i].Normalise()
	}
	r.Catalogue.sort()
	for i := range r.StateRows {
		r.StateRows[i].Code = NormaliseStateCode(r.StateRows[i].Code)
	}
	for i := range r.Invoices {
		r.Invoices[i].Normalise()
	}
	r.sortInvoices()
}

// States is the state table in force: the seed with the operator's rows over it.
func (r *Register) States() *StateTable { return NewStateTable(r.StateRows) }

// PutState records the operator's own version of a state row.
func (r *Register) PutState(in State) (State, error) {
	code, err := ValidateStateCode(in.Code)
	if err != nil {
		return State{}, err
	}
	in.Code = code
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	if in.Name == "" {
		return State{}, errors.New("give the state a name so you recognise it in the list")
	}
	for i, existing := range r.StateRows {
		if existing.Code == code {
			r.StateRows[i] = in
			return in, nil
		}
	}
	r.StateRows = append(r.StateRows, in)
	sort.Slice(r.StateRows, func(i, j int) bool { return r.StateRows[i].Code < r.StateRows[j].Code })
	return in, nil
}

// Find looks an invoice up by number. It returns a pointer into the register so
// a caller under the store's write lock can change it; callers under the read
// lock must not.
func (r *Register) Find(number string) (*Invoice, bool) {
	want := strings.ToUpper(strings.TrimSpace(number))
	for i := range r.Invoices {
		if r.Invoices[i].Number == want {
			return &r.Invoices[i], true
		}
	}
	return nil, false
}

// Put adds or replaces an invoice.
//
// Three rules are enforced here and nowhere else:
//
//   - An invoice that carries an IRN cannot be changed. The portal has issued a
//     reference against that exact document; altering the document behind it
//     would leave the two disagreeing, which is the state the whole mechanism
//     exists to prevent. A correction is a credit note or a fresh invoice.
//   - An invoice number is unique within a financial year. Rule 46 requires a
//     consecutive serial number unique for a financial year, and the portal
//     rejects a number it has already issued an IRN against.
//   - An invoice that has been prepared or marked uploaded drops back to draft
//     when its figures change, because the payload the operator is holding no
//     longer matches the invoice. It is never silently left at "prepared".
func (r *Register) Put(in Invoice, now time.Time) (*Invoice, error) {
	in.Normalise()
	if err := ValidateNumber(in.Number); err != nil {
		return nil, err
	}
	if in.Date.Zero() {
		return nil, errors.New("the invoice needs a date")
	}
	if err := in.Recipient.Validate("recipient"); err != nil {
		return nil, err
	}
	if _, err := ParsePosBasis(string(in.Basis)); err != nil {
		return nil, err
	}
	if _, err := ValidateStateCode(in.PlaceOfSupply); err != nil {
		return nil, fmt.Errorf("place of supply: %w", err)
	}
	if len(in.Lines) == 0 {
		return nil, errors.New("an invoice with no lines is not an invoice")
	}

	existing, found := r.Find(in.Number)
	if found {
		if existing.Locked() {
			return nil, fmt.Errorf("invoice %s carries IRN %s from the portal and cannot be changed; raise a credit note or a fresh invoice that references it",
				existing.Number, existing.Portal.IRN)
		}
		// Keep what the register owns, not what the form sent.
		in.CreatedAt = existing.CreatedAt
		in.Portal = nil
		in.SupersededBy = existing.SupersededBy
		// Any change to the figures invalidates a payload already prepared.
		in.Status = StatusDraft
		in.PreparedAt = nil
		in.UploadedOn = Day{}
		in.UploadMarkedAt = nil
		in.UploadChannel = ""
		*existing = in
		r.sortInvoices()
		saved, _ := r.Find(in.Number)
		return saved, nil
	}

	// A number already used in the same financial year is refused even if that
	// invoice has since been superseded: the number was spent.
	for i := range r.Invoices {
		if r.Invoices[i].Number == in.Number && r.Invoices[i].Date.FinancialYear() == in.Date.FinancialYear() {
			return nil, fmt.Errorf("invoice number %s has already been used in %s", in.Number, in.Date.FinancialYear())
		}
	}
	in.CreatedAt = now
	in.Status = StatusDraft
	r.Invoices = append(r.Invoices, in)
	r.sortInvoices()
	saved, _ := r.Find(in.Number)
	return saved, nil
}

// Remove deletes an invoice that has not been to the portal. One that has is
// not deletable: an IRN was issued against it, and the register has to go on
// showing that it existed.
func (r *Register) Remove(number string) error {
	want := strings.ToUpper(strings.TrimSpace(number))
	for i := range r.Invoices {
		if r.Invoices[i].Number != want {
			continue
		}
		if r.Invoices[i].Locked() {
			return fmt.Errorf("invoice %s carries an IRN from the portal; it stays on the register", want)
		}
		r.Invoices = append(r.Invoices[:i], r.Invoices[i+1:]...)
		return nil
	}
	return fmt.Errorf("there is no invoice %s on this register", want)
}

// Supersede records that one document corrects another. The original stays
// exactly as it was and is marked as superseded, which is what a credit note
// does in the world.
func (r *Register) Supersede(original, by string) error {
	from, found := r.Find(original)
	if !found {
		return fmt.Errorf("there is no invoice %s on this register", strings.ToUpper(strings.TrimSpace(original)))
	}
	to, found := r.Find(by)
	if !found {
		return fmt.Errorf("there is no invoice %s on this register to supersede it with", strings.ToUpper(strings.TrimSpace(by)))
	}
	if from.Number == to.Number {
		return errors.New("an invoice cannot supersede itself")
	}
	from.SupersededBy = to.Number
	return nil
}

// NextNumber suggests the next number in a series the operator is already
// using, by finding the highest numeric tail on a number that shares the
// prefix in the same financial year. It is a suggestion the operator can
// overwrite, not an allocation: the register does not hand out numbers, because
// a number handed out and not used is a gap in a consecutive series.
func (r *Register) NextNumber(prefix string, on Day) string {
	prefix = strings.ToUpper(strings.TrimSpace(prefix))
	if prefix == "" {
		return ""
	}
	year := on.FinancialYear()
	highest, width := int64(0), 0
	for i := range r.Invoices {
		inv := &r.Invoices[i]
		if inv.Date.FinancialYear() != year || !strings.HasPrefix(inv.Number, prefix) {
			continue
		}
		tail := inv.Number[len(prefix):]
		if tail == "" {
			continue
		}
		digits := true
		for _, c := range tail {
			if c < '0' || c > '9' {
				digits = false
				break
			}
		}
		if !digits {
			continue
		}
		var value int64
		for _, c := range tail {
			value = value*10 + int64(c-'0')
		}
		if value >= highest {
			highest, width = value, len(tail)
		}
	}
	if width == 0 {
		width = 3
	}
	return fmt.Sprintf("%s%0*d", prefix, width, highest+1)
}

// CostAll costs every invoice on the register, for the GSTR-1 export and for
// the list view. Invoices that will not cost — a line naming a service the
// catalogue no longer holds, for instance — come back as errors keyed by
// number, because an invoice that cannot be costed has to be visible as a
// problem and not quietly missing from a return.
func (r *Register) CostAll(asOf Day) (costed []*Costed, failures map[string]string) {
	failures = map[string]string{}
	table := r.States()
	for i := range r.Invoices {
		out, err := Cost(&r.Invoices[i], r.Supplier, &r.Catalogue, r.Params, table, asOf)
		if err != nil {
			failures[r.Invoices[i].Number] = err.Error()
			continue
		}
		costed = append(costed, out)
	}
	return costed, failures
}

// Summary is the count of invoices by status, for the interface.
type Summary struct {
	Draft       int `json:"draft"`
	Prepared    int `json:"prepared"`
	Uploaded    int `json:"uploaded"`
	IRNRecorded int `json:"irnRecorded"`
	Total       int `json:"total"`
	// WillNotCost is how many invoices could not be costed at all. It is shown
	// beside the rest so a broken invoice cannot hide behind a tidy count.
	WillNotCost int `json:"willNotCost"`
}

// Summarise counts the register.
func (r *Register) Summarise(failures map[string]string) Summary {
	out := Summary{Total: len(r.Invoices), WillNotCost: len(failures)}
	for i := range r.Invoices {
		switch r.Invoices[i].Status {
		case StatusPrepared:
			out.Prepared++
		case StatusUploaded:
			out.Uploaded++
		case StatusIRNRecorded:
			out.IRNRecorded++
		default:
			out.Draft++
		}
	}
	return out
}

func (r *Register) sortInvoices() {
	sort.SliceStable(r.Invoices, func(i, j int) bool {
		if r.Invoices[i].Date != r.Invoices[j].Date {
			return r.Invoices[j].Date.Before(r.Invoices[i].Date)
		}
		return r.Invoices[i].Number > r.Invoices[j].Number
	})
}
